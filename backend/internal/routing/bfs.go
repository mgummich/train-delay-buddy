package routing

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/verspaetungsbegleiter/backend/internal/hafas"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

// maxMidJourneyTransferStops caps parallel HAFAS onward searches from upcoming stops
// when the passenger is already aboard a running train.
const maxMidJourneyTransferStops = 3

// BFSEngine computes the passenger's reference journey and boardable faster alternatives,
// scanning upcoming reachable stopovers when the train is already en route.
type BFSEngine struct {
	hafas *hafas.Client
}

// NewBFSEngine creates a BFSEngine.
func NewBFSEngine(h *hafas.Client) *BFSEngine {
	return &BFSEngine{hafas: h}
}

func (e *BFSEngine) Route(ctx context.Context, req RoutingRequest) (*RoutingResult, error) {
	now := req.DepartureAfter
	date := hafas.BerlinDate(now)

	// Non-fatal: fromID falls back to req.FromStationID when the trip is not found.
	trip, tripErr := e.hafas.SearchTripByLineName(ctx, req.TrainNumber, date)

	fromID := req.FromStationID
	originDeparture := now
	if trip != nil {
		if fromID == "" && trip.Origin.ID != "" {
			fromID = trip.Origin.ID
		}
		if dep := tripDepartureAtOrFirst(trip, fromID); dep != nil && dep.Before(originDeparture) {
			originDeparture = *dep
		}
	}

	onTrain := req.IAmOnThisTrain == nil || *req.IAmOnThisTrain
	plausibility := computePlausibility(trip, tripErr, req.ToStationID, now, onTrain)

	var hafasJourneys []hafas.HAFASJourney
	if fromID != "" {
		var err error
		hafasJourneys, err = e.hafas.SearchJourneys(ctx, fromID, req.ToStationID, originDeparture, 10)
		if err != nil {
			return nil, err
		}
	}

	toStationName := resolveDestinationName(req.ToStationName, req.ToStationID, trip, hafasJourneys)

	origIdx := findOriginalIndex(hafasJourneys, req.TrainNumber)
	var (
		origHAFASJourney hafas.HAFASJourney
		originalJourney  journey.Journey
		hasOrigHAFAS     = true
	)
	if origIdx >= 0 {
		origHAFASJourney = hafasJourneys[origIdx]
	} else if synth, ok := synthesizeJourneyFromTrip(trip, fromID, req.ToStationID); ok {
		// Delayed trains can drop out of HAFAS's top-10 origin search even when directly serving the destination.
		origHAFASJourney = synth
	} else if req.AllowRecovery && req.FallbackOriginal != nil && len(hafasJourneys) > 0 {
		// When a cancelled or severely disrupted train disappears from HAFAS during recovery re-routing,
		// retain the persisted journey as baseline so passengers still receive valid recovery routes.
		originalJourney = *req.FallbackOriginal
		hasOrigHAFAS = false
	} else {
		return nil, fmt.Errorf("%w: train %q not found for route %s→%s",
			ErrTrainNotFound, req.TrainNumber, fromID, req.ToStationID)
	}

	if hasOrigHAFAS {
		originalJourney = hafas.MapHAFASJourney(
			origHAFASJourney,
			journey.NewID(), req.InstallID, req.TrainNumber,
			journey.StationRef{ID: req.ToStationID, Name: toStationName},
			req.Filters, nil, now,
		)
	}

	origETA := &originalJourney.Summary.ETA
	alreadyDepartedOrigin := originDeparture.Before(now.Add(-time.Minute)) && onTrain

	rawCandidates := make([]hafas.HAFASJourney, 0, len(hafasJourneys))
	for i, hj := range hafasJourneys {
		if i == origIdx || len(hj.Legs) == 0 {
			continue
		}
		// Never suggest a train from the origin that has already departed while the user is aboard another train.
		if alreadyDepartedOrigin {
			dep := firstNonNilTime(hj.Legs[0].Departure, hj.Legs[0].PlannedDeparture)
			if dep != nil && dep.Before(now) {
				continue
			}
		}
		rawCandidates = append(rawCandidates, hj)
	}

	// Mid-journey rerouting: scan upcoming reachable stops on the passenger's active leg
	// and stitch the remaining current-train ride with faster onward HAFAS connections.
	if alreadyDepartedOrigin && hasOrigHAFAS && len(origHAFASJourney.Legs) > 0 {
		activeLeg := selectActiveHAFASLeg(origHAFASJourney.Legs, req.TrainNumber, now)
		midCandidates := e.searchMidJourneyTransfers(ctx, activeLeg, req, now)
		rawCandidates = append(rawCandidates, midCandidates...)
	}

	seenKeys := make(map[string]bool)
	var candidates []journey.Journey
	for _, hj := range rawCandidates {
		if req.Filters.DBOnly && !hafas.IsDBOnlyJourney(hj.Legs) {
			continue
		}
		if req.Filters.MaxTransfers != nil && countTransfers(hj.Legs) > *req.Filters.MaxTransfers {
			continue
		}
		mapped := hafas.MapHAFASJourney(
			hj,
			journey.NewID(), req.InstallID, req.TrainNumber,
			journey.StationRef{ID: req.ToStationID, Name: toStationName},
			req.Filters, origETA, now,
		)
		// Discard unviable candidates (cancelled leg or negative transfer buffer).
		if mapped.Summary.Status == journey.StatusFailed {
			continue
		}
		key := candidateSignature(mapped)
		if seenKeys[key] {
			continue
		}
		seenKeys[key] = true
		candidates = append(candidates, mapped)
	}

	allowRecovery := req.AllowRecovery || originalJourney.Summary.Status == journey.StatusFailed
	if !allowRecovery {
		candidates = FilterBetterThan(candidates, originalJourney.Summary.ETA)
	}
	Sort(candidates)

	limit := 5
	if len(candidates) < limit {
		limit = len(candidates)
	}
	alts := make([]journey.Alternative, limit)
	for i, c := range candidates[:limit] {
		alts[i] = journey.Alternative{
			JourneyID: c.ID,
			Summary:   c.Summary,
			Legs:      c.Legs,
		}
	}

	if len(alts) > 0 {
		originalJourney.Summary.AlternativeAvailable = true
	}

	return &RoutingResult{
		Original:     originalJourney,
		Alternatives: alts,
		Plausibility: plausibility,
	}, nil
}

// searchMidJourneyTransfers picks up to maxMidJourneyTransferStops upcoming intermediate stops
// along currentLeg, queries onward HAFAS connections from each, and prepends the partial current leg.
func (e *BFSEngine) searchMidJourneyTransfers(
	ctx context.Context,
	currentLeg hafas.HAFASLeg,
	req RoutingRequest,
	now time.Time,
) []hafas.HAFASJourney {
	stops := selectUpcomingTransferStops(currentLeg.Stopovers, req.ToStationID, now, maxMidJourneyTransferStops)
	if len(stops) == 0 {
		return nil
	}

	minBuf := time.Duration(journey.SafetyThresholdMinutes(req.Filters.SafetyLevel)) * time.Minute

	var (
		mu  sync.Mutex
		out []hafas.HAFASJourney
	)

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(3)
	for _, ts := range stops {
		ts := ts
		g.Go(func() error {
			arr := firstNonNilTime(ts.stopover.Arrival, ts.stopover.PlannedArrival)
			if arr == nil {
				return nil
			}
			onward, err := e.hafas.SearchJourneys(gctx, ts.stopover.Stop.ID, req.ToStationID, arr.Add(minBuf), 5)
			if err != nil || len(onward) == 0 {
				return nil
			}
			prefixLeg := sliceLegToStop(currentLeg, ts.index)
			normCurrent := hafas.NormalizeTrainNumber(req.TrainNumber)

			var stitched []hafas.HAFASJourney
			for _, oj := range onward {
				if len(oj.Legs) == 0 {
					continue
				}
				// Skip onward journeys that merely re-board the exact same train at the transfer stop.
				if oj.Legs[0].Line != nil && hafas.TrainNumberMatches(oj.Legs[0].Line.Name, normCurrent) {
					continue
				}
				legs := make([]hafas.HAFASLeg, 0, 1+len(oj.Legs))
				legs = append(legs, prefixLeg)
				legs = append(legs, oj.Legs...)
				stitched = append(stitched, hafas.HAFASJourney{Type: "journey", Legs: legs})
			}

			if len(stitched) > 0 {
				mu.Lock()
				out = append(out, stitched...)
				mu.Unlock()
			}
			return nil
		})
	}
	_ = g.Wait()
	return out
}

type indexedStopover struct {
	index    int
	stopover hafas.HAFASStopover
}

func selectUpcomingTransferStops(stopovers []hafas.HAFASStopover, destID string, now time.Time, maxStops int) []indexedStopover {
	var hubs, others []indexedStopover
	for i, s := range stopovers {
		if i == 0 || s.Cancelled || s.Stop.ID == "" || s.Stop.ID == destID {
			continue
		}
		arr := firstNonNilTime(s.Arrival, s.PlannedArrival)
		if arr == nil || arr.Before(now) {
			continue
		}
		item := indexedStopover{index: i, stopover: s}
		if hafas.IsMajorHub(s.Stop.ID) {
			hubs = append(hubs, item)
		} else {
			others = append(others, item)
		}
	}
	selected := append(hubs, others...)
	if len(selected) > maxStops {
		selected = selected[:maxStops]
	}
	return selected
}

func sliceLegToStop(leg hafas.HAFASLeg, stopIndex int) hafas.HAFASLeg {
	end := stopoversSlice(leg.Stopovers, stopIndex+1)
	last := leg.Stopovers[stopIndex]
	sliced := leg
	sliced.Destination = last.Stop
	sliced.PlannedArrival = last.PlannedArrival
	sliced.Arrival = last.Arrival
	sliced.ArrivalDelay = last.ArrivalDelay
	sliced.PlannedArrivalPlatform = last.PlannedArrivalPlatform
	sliced.ArrivalPlatform = last.ArrivalPlatform
	sliced.Stopovers = end
	return sliced
}

func stopoversSlice(ss []hafas.HAFASStopover, n int) []hafas.HAFASStopover {
	if n > len(ss) {
		n = len(ss)
	}
	cp := make([]hafas.HAFASStopover, n)
	copy(cp, ss[:n])
	return cp
}

func selectActiveHAFASLeg(legs []hafas.HAFASLeg, trainNumber string, now time.Time) hafas.HAFASLeg {
	norm := hafas.NormalizeTrainNumber(trainNumber)
	// 1. Prefer a transit leg matching trainNumber whose arrival is still in the future.
	for _, leg := range legs {
		if leg.Walking || leg.Line == nil || !hafas.TrainNumberMatches(leg.Line.Name, norm) {
			continue
		}
		arr := firstNonNilTime(leg.Arrival, leg.PlannedArrival)
		if arr == nil || arr.After(now) {
			return leg
		}
	}
	// 2. Prefer any transit leg currently en route at `now`.
	for _, leg := range legs {
		if leg.Walking {
			continue
		}
		dep := firstNonNilTime(leg.Departure, leg.PlannedDeparture)
		arr := firstNonNilTime(leg.Arrival, leg.PlannedArrival)
		if (dep == nil || !now.Before(*dep)) && (arr == nil || arr.After(now)) {
			return leg
		}
	}
	// 3. Fall back to any leg matching trainNumber, then legs[0].
	for _, leg := range legs {
		if !leg.Walking && leg.Line != nil && hafas.TrainNumberMatches(leg.Line.Name, norm) {
			return leg
		}
	}
	return legs[0]
}

func synthesizeJourneyFromTrip(trip *hafas.HAFASTrip, fromStationID, toStationID string) (hafas.HAFASJourney, bool) {
	if trip == nil || len(trip.Stopovers) < 2 {
		return hafas.HAFASJourney{}, false
	}
	destIdx := -1
	for i, s := range trip.Stopovers {
		if s.Stop.ID == toStationID && i > 0 {
			destIdx = i
			break
		}
	}
	if destIdx < 0 {
		return hafas.HAFASJourney{}, false
	}
	startIdx := 0
	if fromStationID != "" {
		for i := 0; i < destIdx; i++ {
			if trip.Stopovers[i].Stop.ID == fromStationID {
				startIdx = i
				break
			}
		}
	}
	first := trip.Stopovers[startIdx]
	last := trip.Stopovers[destIdx]
	line := trip.Line
	tripID := trip.ID
	slice := make([]hafas.HAFASStopover, destIdx-startIdx+1)
	copy(slice, trip.Stopovers[startIdx:destIdx+1])
	leg := hafas.HAFASLeg{
		Origin:                   first.Stop,
		Destination:              last.Stop,
		Departure:                first.Departure,
		DepartureDelay:           first.DepartureDelay,
		PlannedDeparture:         first.PlannedDeparture,
		Arrival:                  last.Arrival,
		ArrivalDelay:             last.ArrivalDelay,
		PlannedArrival:           last.PlannedArrival,
		DeparturePlatform:        first.DeparturePlatform,
		PlannedDeparturePlatform: first.PlannedDeparturePlatform,
		ArrivalPlatform:          last.ArrivalPlatform,
		PlannedArrivalPlatform:   last.PlannedArrivalPlatform,
		Line:                     &line,
		TripId:                   &tripID,
		Stopovers:                slice,
		Cancelled:                first.Cancelled || last.Cancelled,
	}
	return hafas.HAFASJourney{Type: "journey", Legs: []hafas.HAFASLeg{leg}}, true
}

func tripDepartureAtOrFirst(trip *hafas.HAFASTrip, fromStationID string) *time.Time {
	if fromStationID != "" {
		for _, s := range trip.Stopovers {
			if s.Stop.ID == fromStationID {
				if dep := firstNonNilTime(s.PlannedDeparture, s.Departure); dep != nil {
					return dep
				}
			}
		}
	}
	if trip.Departure != nil {
		return trip.Departure
	}
	if len(trip.Stopovers) > 0 {
		return firstNonNilTime(trip.Stopovers[0].PlannedDeparture, trip.Stopovers[0].Departure)
	}
	return nil
}

func resolveDestinationName(explicit, toStationID string, trip *hafas.HAFASTrip, journeys []hafas.HAFASJourney) string {
	if explicit != "" {
		return explicit
	}
	if trip != nil {
		for _, s := range trip.Stopovers {
			if s.Stop.ID == toStationID && s.Stop.Name != "" {
				return s.Stop.Name
			}
		}
	}
	for _, hj := range journeys {
		for _, leg := range hj.Legs {
			if leg.Destination.ID == toStationID && leg.Destination.Name != "" {
				return leg.Destination.Name
			}
			if leg.Origin.ID == toStationID && leg.Origin.Name != "" {
				return leg.Origin.Name
			}
		}
	}
	return ""
}

func candidateSignature(j journey.Journey) string {
	var b strings.Builder
	for _, l := range j.Legs {
		b.WriteString(l.VehicleNumber)
		b.WriteByte('|')
	}
	b.WriteString(j.Summary.ETA.UTC().Format(time.RFC3339))
	return b.String()
}

func findOriginalIndex(journeys []hafas.HAFASJourney, trainNumber string) int {
	norm := hafas.NormalizeTrainNumber(trainNumber)
	for i, j := range journeys {
		for _, leg := range j.Legs {
			if leg.Line != nil && hafas.TrainNumberMatches(leg.Line.Name, norm) {
				return i
			}
		}
	}
	return -1
}

func countTransfers(legs []hafas.HAFASLeg) int {
	transfers := 0
	for _, leg := range legs {
		if !leg.Walking {
			transfers++
		}
	}
	if transfers > 0 {
		return transfers - 1
	}
	return 0
}

func computePlausibility(trip *hafas.HAFASTrip, tripErr error, toStationID string, now time.Time, onTrain bool) journey.Plausibility {
	if !onTrain {
		r := "passenger indicated not yet aboard train"
		return journey.Plausibility{OnTrainConfidence: "high", Reason: &r}
	}
	if tripErr != nil {
		r := "train lookup temporarily unavailable"
		return journey.Plausibility{OnTrainConfidence: "unknown", Reason: &r}
	}
	if trip == nil {
		r := "train not found in HAFAS"
		return journey.Plausibility{OnTrainConfidence: "unknown", Reason: &r}
	}
	for _, s := range trip.Stopovers {
		if s.Stop.ID == toStationID {
			if s.Cancelled {
				r := "destination stop is cancelled"
				return journey.Plausibility{OnTrainConfidence: "low", Reason: &r}
			}
			arr := firstNonNilTime(s.Arrival, s.PlannedArrival)
			if arr != nil && arr.Before(now.Add(-5*time.Minute)) {
				r := "train has already passed destination"
				return journey.Plausibility{OnTrainConfidence: "low", Reason: &r}
			}
			return journey.Plausibility{OnTrainConfidence: "high"}
		}
	}
	r := "destination is not a stop on this train"
	return journey.Plausibility{OnTrainConfidence: "low", Reason: &r}
}

func firstNonNilTime(a, b *time.Time) *time.Time {
	if a != nil {
		return a
	}
	return b
}

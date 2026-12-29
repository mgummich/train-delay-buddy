package journey

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/metrics"
	"github.com/verspaetungsbegleiter/backend/internal/reqid"
)

// TripUpdate holds realtime data for one trip.
type TripUpdate struct {
	Stopovers []StopoverUpdate
}

// StopoverUpdate holds per-stop realtime fields for ApplyTripUpdates.
type StopoverUpdate struct {
	StationID          string
	ActualArrival      *time.Time
	ArrivalDelaySecs   *int
	ArrivalPlatform    *string
	ActualDeparture    *time.Time
	DepartureDelaySecs *int
	DeparturePlatform  *string
	Cancelled          *bool
}

// FetchTripUpdatesFn fetches realtime trip updates for the given legs.
// Injected from main.go to avoid an import cycle (journey ← routing ← hafas ← journey).
type FetchTripUpdatesFn func(ctx context.Context, legs []Leg) map[string]TripUpdate

// RecomputeAlternativesFn re-routes and returns fresh alternatives for a journey.
type RecomputeAlternativesFn func(ctx context.Context, j *Journey) []Alternative

// CircuitStateFn returns the HAFAS circuit breaker state (0=closed, 1=half-open, 2=open).
type CircuitStateFn func() int

// SummaryChanged reports whether a meaningful state change occurred between old and new.
func SummaryChanged(old, new Summary) bool {
	return !old.ETA.Equal(new.ETA) ||
		old.Status != new.Status ||
		old.CriticalTransfer != new.CriticalTransfer ||
		old.AlternativeAvailable != new.AlternativeAvailable ||
		old.DataConfidence != new.DataConfidence ||
		!nextStepEqual(old.NextStep, new.NextStep)
}

func nextStepEqual(a, b *NextStep) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type &&
		a.StationID == b.StationID &&
		strPtrEqual(a.TrainNumber, b.TrainNumber) &&
		strPtrEqual(a.Platform, b.Platform) &&
		intPtrEqual(a.BufferMinutes, b.BufferMinutes)
}

func strPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// lookupStopover returns a pointer into stopovers using linear scan for typical trips (≤16 stops)
// to avoid per-leg map allocations and struct copies on hot 30s poll ticks.
func lookupStopover(stopovers []StopoverUpdate, stopMap map[string]*StopoverUpdate, stationID string) *StopoverUpdate {
	if stopMap != nil {
		return stopMap[stationID]
	}
	for i := range stopovers {
		if stopovers[i].StationID == stationID {
			return &stopovers[i]
		}
	}
	return nil
}

// ApplyTripUpdates applies realtime HAFAS data to legs and their intermediate stops.
// Returns updated legs and whether legs structurally changed (platform or cancellation).
func ApplyTripUpdates(legs []Leg, updates map[string]TripUpdate) ([]Leg, bool) {
	out := make([]Leg, len(legs))
	copy(out, legs)
	legsChanged := false

	for i, leg := range out {
		trip, ok := updates[leg.TripID]
		if !ok || len(leg.Stops) == 0 {
			continue
		}

		var stopMap map[string]*StopoverUpdate
		if len(trip.Stopovers) > 16 {
			stopMap = make(map[string]*StopoverUpdate, len(trip.Stopovers))
			for k := range trip.Stopovers {
				stopMap[trip.Stopovers[k].StationID] = &trip.Stopovers[k]
			}
		}

		stopsCopy := make([]Stop, len(leg.Stops))
		copy(stopsCopy, leg.Stops)
		for sIdx := range stopsCopy {
			su := lookupStopover(trip.Stopovers, stopMap, stopsCopy[sIdx].StationID)
			if su == nil {
				continue
			}
			if su.ActualArrival != nil {
				stopsCopy[sIdx].ArrivalTimeActual = su.ActualArrival
			}
			if su.ActualDeparture != nil {
				stopsCopy[sIdx].DepartureTimeActual = su.ActualDeparture
			}
			if su.ArrivalDelaySecs != nil {
				mins := *su.ArrivalDelaySecs / 60
				stopsCopy[sIdx].DelayMinutes = &mins
			} else if su.DepartureDelaySecs != nil {
				mins := *su.DepartureDelaySecs / 60
				stopsCopy[sIdx].DelayMinutes = &mins
			}
			if su.DeparturePlatform != nil {
				stopsCopy[sIdx].PlatformActual = su.DeparturePlatform
			} else if su.ArrivalPlatform != nil {
				stopsCopy[sIdx].PlatformActual = su.ArrivalPlatform
			}
		}
		out[i].Stops = stopsCopy

		// Apply origin stopover updates (boarding time, boarding platform, cancellation).
		origID := stopsCopy[0].StationID
		if orig := lookupStopover(trip.Stopovers, stopMap, origID); orig != nil {
			if orig.ActualDeparture != nil {
				out[i].DepartureTimeActual = orig.ActualDeparture
			}
			if orig.DeparturePlatform != nil {
				if !strPtrEqual(leg.PlatformActual, orig.DeparturePlatform) {
					out[i].PlatformActual = orig.DeparturePlatform
					legsChanged = true
				}
			}
			if orig.Cancelled != nil && *orig.Cancelled && out[i].Status != LegStatusCancelled {
				out[i].Status = LegStatusCancelled
				legsChanged = true
			}
		}

		// Apply destination stopover updates (arrival time, delay, arrival platform, cancellation).
		destID := stopsCopy[len(stopsCopy)-1].StationID
		if dest := lookupStopover(trip.Stopovers, stopMap, destID); dest != nil {
			if dest.ActualArrival != nil {
				out[i].ArrivalTimeActual = dest.ActualArrival
			}
			if dest.ArrivalDelaySecs != nil {
				mins := *dest.ArrivalDelaySecs / 60
				out[i].DelayMinutes = &mins
				if mins > 0 && (out[i].Status == LegStatusRunning || out[i].Status == LegStatusPlanned) {
					out[i].Status = LegStatusDelayed
				} else if mins <= 0 && out[i].Status == LegStatusDelayed {
					out[i].Status = LegStatusRunning
				}
			}
			if dest.ArrivalPlatform != nil {
				if !strPtrEqual(leg.ArrivalPlatformActual, dest.ArrivalPlatform) {
					out[i].ArrivalPlatformActual = dest.ArrivalPlatform
					legsChanged = true
				}
				// Single-stop or departure-platform-less legs fall back to arrival platform.
				if len(stopsCopy) == 1 || (out[i].PlatformActual == nil && leg.PlatformActual == nil) {
					if !strPtrEqual(leg.PlatformActual, dest.ArrivalPlatform) {
						out[i].PlatformActual = dest.ArrivalPlatform
						legsChanged = true
					}
				}
			}
			if dest.Cancelled != nil && *dest.Cancelled && out[i].Status != LegStatusCancelled {
				out[i].Status = LegStatusCancelled
				legsChanged = true
			}
		}
	}
	return out, legsChanged
}

// PollerManager manages one goroutine per locally-leased active journey plus the shared worker pool.
type PollerManager struct {
	ctx           context.Context
	store         Store
	fetchUpdates  FetchTripUpdatesFn
	recomputeAlts RecomputeAlternativesFn
	circuitState  CircuitStateFn
	pool          *WorkerPool
	leaser        LeaseCoordinator
	interval      time.Duration
	ttlHours      int
	logger        *slog.Logger
	mu            sync.Mutex
	cancels       map[string]context.CancelFunc
}

// NewPollerManager creates a PollerManager. ctx should be the server lifetime context.
// fetchUpdates, recomputeAlts, and circuitState are injected from main to avoid import cycles.
func NewPollerManager(
	ctx context.Context,
	store Store,
	fetchUpdates FetchTripUpdatesFn,
	recomputeAlts RecomputeAlternativesFn,
	circuitState CircuitStateFn,
	pool *WorkerPool,
	interval time.Duration,
	ttlHours int,
	logger *slog.Logger,
) *PollerManager {
	return &PollerManager{
		ctx:           ctx,
		store:         store,
		fetchUpdates:  fetchUpdates,
		recomputeAlts: recomputeAlts,
		circuitState:  circuitState,
		pool:          pool,
		interval:      interval,
		ttlHours:      ttlHours,
		logger:        logger,
		cancels:       make(map[string]context.CancelFunc),
	}
}

// WithLeaseCoordinator attaches distributed lease coordination for multi-replica deployments.
func (pm *PollerManager) WithLeaseCoordinator(lc LeaseCoordinator) *PollerManager {
	pm.leaser = lc
	return pm
}

// Start launches a poller goroutine for journeyID. Idempotent — noop if already running locally.
func (pm *PollerManager) Start(journeyID string) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if _, ok := pm.cancels[journeyID]; ok {
		return
	}
	ctx, cancel := context.WithCancel(pm.ctx)
	pm.cancels[journeyID] = cancel
	metrics.ActiveJourneys.Inc()
	go pm.loop(ctx, journeyID)
}

// Stop cancels the poller goroutine for journeyID and releases its distributed lease if owned.
func (pm *PollerManager) Stop(journeyID string) {
	pm.stopInternal(journeyID, true)
}

func (pm *PollerManager) stopInternal(journeyID string, releaseLease bool) {
	pm.mu.Lock()
	cancel, ok := pm.cancels[journeyID]
	if ok {
		cancel()
		delete(pm.cancels, journeyID)
		metrics.ActiveJourneys.Dec()
	}
	leaser := pm.leaser
	pm.mu.Unlock()

	if releaseLease && leaser != nil {
		relCtx, relCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer relCancel()
		if err := leaser.Release(relCtx, journeyID); err == nil {
			metrics.PollerLeaseTotal.WithLabelValues("released").Inc()
		}
	}
}

// Shutdown stops all locally running pollers and releases their distributed leases
// so peer replicas can adopt active journeys immediately during rolling deployments.
func (pm *PollerManager) Shutdown(ctx context.Context) {
	pm.mu.Lock()
	ids := make([]string, 0, len(pm.cancels))
	for id, cancel := range pm.cancels {
		ids = append(ids, id)
		cancel()
		delete(pm.cancels, id)
		metrics.ActiveJourneys.Dec()
	}
	leaser := pm.leaser
	pm.mu.Unlock()

	if leaser == nil {
		return
	}
	for _, id := range ids {
		if err := leaser.Release(ctx, id); err == nil {
			metrics.PollerLeaseTotal.WithLabelValues("released").Inc()
		}
	}
}

// StartReconciler periodically scans Postgres for unleased active journeys (e.g. orphaned
// when a sibling replica crashes or scales down) and adopts them on this instance.
func (pm *PollerManager) StartReconciler(reconcileInterval time.Duration) {
	if reconcileInterval <= 0 {
		reconcileInterval = pm.interval
	}
	go func() {
		ticker := time.NewTicker(reconcileInterval)
		defer ticker.Stop()
		for {
			select {
			case <-pm.ctx.Done():
				return
			case <-ticker.C:
				pm.ReconcileOnce(pm.ctx)
			}
		}
	}()
}

// ReconcileOnce claims and starts polling any active journey in Store not currently leased by a peer.
func (pm *PollerManager) ReconcileOnce(ctx context.Context) int {
	active, err := pm.store.GetActive(ctx, pm.ttlHours)
	if err != nil {
		pm.logger.Warn("poller reconcile GetActive error", "error", err)
		return 0
	}
	adopted := 0
	for i := range active {
		if ctx.Err() != nil {
			break
		}
		id := active[i].ID
		if pm.isRunning(id) {
			continue
		}
		if pm.leaser != nil {
			ok, err := pm.leaser.Acquire(ctx, id)
			if err != nil {
				metrics.PollerLeaseTotal.WithLabelValues("error").Inc()
				continue
			}
			if !ok {
				metrics.PollerLeaseTotal.WithLabelValues("contended").Inc()
				continue
			}
			metrics.PollerLeaseTotal.WithLabelValues("acquired").Inc()
		}
		pm.Start(id)
		metrics.PollerReconcileAdoptedTotal.Inc()
		adopted++
	}
	return adopted
}

func (pm *PollerManager) isRunning(journeyID string) bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	_, ok := pm.cancels[journeyID]
	return ok
}

// ActiveCount returns the number of running poller goroutines on this instance.
func (pm *PollerManager) ActiveCount() int {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return len(pm.cancels)
}

func (pm *PollerManager) loop(ctx context.Context, journeyID string) {
	// Release cancel func and gauge even when the parent context cancels (bypassing Stop).
	defer func() {
		pm.mu.Lock()
		if cancel, ok := pm.cancels[journeyID]; ok {
			cancel()
			delete(pm.cancels, journeyID)
			metrics.ActiveJourneys.Dec()
		}
		pm.mu.Unlock()
	}()

	// Claim distributed lease immediately on loop entry so peer reconcilers see ownership
	// before the first 30s poll interval elapses; yield cleanly if a peer already owns it.
	if pm.leaser != nil {
		acquired, err := pm.leaser.Acquire(ctx, journeyID)
		if err != nil {
			metrics.PollerLeaseTotal.WithLabelValues("error").Inc()
			pm.logger.Warn("initial poller lease acquire failed — will retry on tick", "journeyId", journeyID, "error", err)
		} else if !acquired {
			metrics.PollerLeaseTotal.WithLabelValues("contended").Inc()
			return
		} else {
			metrics.PollerLeaseTotal.WithLabelValues("acquired").Inc()
		}
	}

	ticker := time.NewTicker(pm.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			submitted := pm.pool.Submit(func() { pm.poll(ctx, journeyID) })
			if !submitted {
				pm.logger.Warn("worker pool full — skipping poll tick", "journeyId", journeyID)
			}
		}
	}
}

func (pm *PollerManager) poll(ctx context.Context, journeyID string) {
	ctx = reqid.Set(ctx, reqid.New())

	if pm.leaser != nil {
		acquired, err := pm.leaser.Acquire(ctx, journeyID)
		if err != nil {
			metrics.PollerLeaseTotal.WithLabelValues("error").Inc()
			pm.logger.Warn("poller lease renewal error — skipping tick", "journeyId", journeyID, "error", err)
			return
		}
		if !acquired {
			metrics.PollerLeaseTotal.WithLabelValues("contended").Inc()
			// Another replica owns this journey; stop our local loop without touching the peer's lease.
			pm.stopInternal(journeyID, false)
			return
		}
		metrics.PollerLeaseTotal.WithLabelValues("acquired").Inc()
	}

	j, err := pm.store.Get(ctx, journeyID)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrTerminated) {
			pm.Stop(journeyID)
			return
		}
		pm.logger.Warn("transient store.Get error during poll — will retry", "journeyId", journeyID, "error", err)
		return
	}

	if time.Since(j.CreatedAt) > time.Duration(pm.ttlHours)*time.Hour {
		pm.Stop(journeyID)
		return
	}

	now := time.Now()
	tripUpdates := pm.fetchUpdates(ctx, j.Legs)
	updatedLegs, legsChanged := ApplyTripUpdates(j.Legs, tripUpdates)

	newSummary := ComputeSummary(updatedLegs, j.Destination, j.Filters, j.OriginalETA, now)
	if j.PreviousRouteETA != nil {
		g := int(j.PreviousRouteETA.Sub(newSummary.ETA).Minutes())
		newSummary.TimeGainVsCurrentRouteMinutes = &g
	} else {
		newSummary.TimeGainVsCurrentRouteMinutes = j.Summary.TimeGainVsCurrentRouteMinutes
	}
	newSummary.DataFetchedAt = now
	newSummary.LastUpdatedAt = j.Summary.LastUpdatedAt
	newSummary.AlternativeAvailable = j.Summary.AlternativeAvailable

	if !SummaryChanged(j.Summary, newSummary) && !legsChanged {
		return
	}
	newSummary.LastUpdatedAt = now

	// Recompute alternatives on degraded, critical, or failed routes before persisting
	// so AlternativeAvailable is accurate in a single atomic state write.
	var freshAlts []Alternative
	recomputed := false
	if newSummary.Status == StatusCritical || newSummary.Status == StatusFailed || newSummary.CriticalTransfer {
		freshAlts = pm.recomputeAlts(ctx, j)
		recomputed = true
		newSummary.AlternativeAvailable = len(freshAlts) > 0
	}

	// Always persist updatedLegs when state changes so delay deltas on legs and stops stay current.
	if err := pm.store.UpdateState(ctx, j, newSummary, updatedLegs, true); err != nil {
		pm.logger.Warn("store.UpdateState failed", "journeyId", journeyID, "error", err)
		return
	}

	pm.logger.Info("poll_state_change",
		"journeyId", journeyID,
		"requestId", reqid.Get(ctx),
		"status", newSummary.Status,
		"dataFetchedAt", newSummary.DataFetchedAt,
	)

	if recomputed {
		if freshAlts == nil {
			freshAlts = []Alternative{}
		}
		if err := pm.store.UpdateAlternatives(ctx, j.ID, freshAlts); err != nil {
			pm.logger.Warn("store.UpdateAlternatives failed", "journeyId", journeyID, "error", err)
		}
	}

	if pm.circuitState != nil {
		metrics.HAFASCircuitState.Set(float64(pm.circuitState()))
	}
}

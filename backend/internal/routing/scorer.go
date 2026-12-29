package routing

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

// Sort sorts journeys stably in-place without heap allocations by:
// 1. ETA ascending
// 2. Direct (1 transit leg / 0 transfers) ahead of transfer connections
// 3. MinTransferBufferMinutes descending (nil/unknown buffer last)
// 4. CriticalTransfer false ahead of true
// 5. Total legs ascending
func Sort(journeys []journey.Journey) {
	n := len(journeys)
	if n <= 1 {
		return
	}
	// Candidate lists have ≤25 entries; pointer-compared insertion sort avoids both
	// sort.SliceStable reflection allocations and slices.SortStableFunc value copies.
	if n <= 32 {
		for i := 1; i < n; i++ {
			cur := journeys[i]
			j := i - 1
			for j >= 0 && compareJourneyPtrs(&cur, &journeys[j]) < 0 {
				journeys[j+1] = journeys[j]
				j--
			}
			journeys[j+1] = cur
		}
		return
	}
	slices.SortStableFunc(journeys, func(a, b journey.Journey) int {
		return compareJourneyPtrs(&a, &b)
	})
}

func compareJourneyPtrs(a, b *journey.Journey) int {
	if c := a.Summary.ETA.Compare(b.Summary.ETA); c != 0 {
		return c
	}
	if c := cmp.Compare(effectiveBuffer(b), effectiveBuffer(a)); c != 0 {
		return c
	}
	if a.Summary.CriticalTransfer != b.Summary.CriticalTransfer {
		if !a.Summary.CriticalTransfer {
			return -1
		}
		return 1
	}
	return cmp.Compare(len(a.Legs), len(b.Legs))
}

// FilterBetterThan returns only journeys whose ETA is strictly before referenceETA.
func FilterBetterThan(journeys []journey.Journey, referenceETA time.Time) []journey.Journey {
	var out []journey.Journey
	for i := range journeys {
		if journeys[i].Summary.ETA.Before(referenceETA) {
			out = append(out, journeys[i])
		}
	}
	return out
}

func effectiveBuffer(j *journey.Journey) int {
	if j.Summary.MinTransferBufferMinutes != nil {
		return *j.Summary.MinTransferBufferMinutes
	}
	transitLegs := 0
	for i := range j.Legs {
		if !j.Legs[i].IsWalkingSegment {
			transitLegs++
		}
	}
	if transitLegs == 1 {
		return math.MaxInt
	}
	return -1
}

package routing

import (
	"math"
	"sort"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

// Sort sorts journeys in-place by:
// 1. ETA ascending
// 2. Direct (1 transit leg / 0 transfers) ahead of transfer connections
// 3. MinTransferBufferMinutes descending (nil/unknown buffer last)
// 4. CriticalTransfer false ahead of true
// 5. Total legs ascending
func Sort(journeys []journey.Journey) {
	sort.SliceStable(journeys, func(i, j int) bool {
		a, b := journeys[i].Summary, journeys[j].Summary
		if !a.ETA.Equal(b.ETA) {
			return a.ETA.Before(b.ETA)
		}
		aBuf := effectiveBuffer(journeys[i])
		bBuf := effectiveBuffer(journeys[j])
		if aBuf != bBuf {
			return aBuf > bBuf
		}
		if a.CriticalTransfer != b.CriticalTransfer {
			return !a.CriticalTransfer
		}
		return len(journeys[i].Legs) < len(journeys[j].Legs)
	})
}

// FilterBetterThan returns only journeys whose ETA is strictly before referenceETA.
func FilterBetterThan(journeys []journey.Journey, referenceETA time.Time) []journey.Journey {
	var out []journey.Journey
	for _, j := range journeys {
		if j.Summary.ETA.Before(referenceETA) {
			out = append(out, j)
		}
	}
	return out
}

func effectiveBuffer(j journey.Journey) int {
	if j.Summary.MinTransferBufferMinutes != nil {
		return *j.Summary.MinTransferBufferMinutes
	}
	// A single non-walking leg has zero transfers and cannot miss a connection.
	transitLegs := 0
	for _, leg := range j.Legs {
		if !leg.IsWalkingSegment {
			transitLegs++
		}
	}
	if transitLegs == 1 {
		return math.MaxInt
	}
	return -1 // unknown/missing buffer sorts worse than any known buffer
}

package routing_test

import (
	"testing"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/routing"
)

func BenchmarkSort(b *testing.B) {
	base := time.Date(2026, 6, 10, 17, 0, 0, 0, time.UTC)
	buf5, buf12, buf3 := 5, 12, 3
	template := []journey.Journey{
		{Summary: journey.Summary{ETA: base.Add(20 * time.Minute), MinTransferBufferMinutes: &buf5}, Legs: make([]journey.Leg, 2)},
		{Summary: journey.Summary{ETA: base.Add(10 * time.Minute), MinTransferBufferMinutes: &buf12}, Legs: make([]journey.Leg, 2)},
		{Summary: journey.Summary{ETA: base.Add(10 * time.Minute)}, Legs: make([]journey.Leg, 1)},
		{Summary: journey.Summary{ETA: base.Add(10 * time.Minute), MinTransferBufferMinutes: &buf3, CriticalTransfer: true}, Legs: make([]journey.Leg, 3)},
		{Summary: journey.Summary{ETA: base.Add(5 * time.Minute), MinTransferBufferMinutes: &buf5}, Legs: make([]journey.Leg, 2)},
		{Summary: journey.Summary{ETA: base.Add(15 * time.Minute)}, Legs: make([]journey.Leg, 1)},
	}
	work := make([]journey.Journey, len(template))

	b.ReportAllocs()
	for b.Loop() {
		copy(work, template)
		routing.Sort(work)
	}
}

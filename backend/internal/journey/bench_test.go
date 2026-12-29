package journey_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

func BenchmarkNewID(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = journey.NewID()
	}
}

func BenchmarkApplyTripUpdates_MultiLeg(b *testing.B) {
	base := time.Date(2026, 6, 13, 10, 0, 0, 0, time.UTC)
	legs := make([]journey.Leg, 3)
	updates := make(map[string]journey.TripUpdate, 3)

	for i := range 3 {
		stops := make([]journey.Stop, 8)
		stopUpdates := make([]journey.StopoverUpdate, 8)
		for s := range 8 {
			sid := fmt.Sprintf("8000%d%02d", i, s)
			arr := base.Add(time.Duration(i*60+s*7) * time.Minute)
			actual := arr.Add(4 * time.Minute)
			delay := 240
			plat := "7"
			stops[s] = journey.Stop{
				StationID:          sid,
				StationName:        "Station " + sid,
				ArrivalTimePlanned: arr,
			}
			stopUpdates[s] = journey.StopoverUpdate{
				StationID:        sid,
				ActualArrival:    &actual,
				ArrivalDelaySecs: &delay,
				ArrivalPlatform:  &plat,
			}
		}
		tripID := fmt.Sprintf("trip-%d", i)
		legs[i] = journey.Leg{
			LegID:                fmt.Sprintf("leg_%02d", i+1),
			TripID:               tripID,
			VehicleNumber:        fmt.Sprintf("ICE %d", 100+i),
			DepartureTimePlanned: stops[0].ArrivalTimePlanned,
			ArrivalTimePlanned:   stops[7].ArrivalTimePlanned,
			Status:               journey.LegStatusRunning,
			Stops:                stops,
		}
		updates[tripID] = journey.TripUpdate{Stopovers: stopUpdates}
	}

	dest := journey.StationRef{ID: "8000207", Name: "Destination"}
	filters := journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal}
	origETA := base.Add(4 * time.Hour)

	b.ReportAllocs()
	for b.Loop() {
		updated, _ := journey.ApplyTripUpdates(legs, updates)
		_ = journey.ComputeSummary(updated, dest, filters, &origETA, base.Add(45*time.Minute))
		_ = journey.CollectStopsFromLegs(updated)
	}
}

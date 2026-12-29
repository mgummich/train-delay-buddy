package journey_test

import (
	"testing"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

func TestActiveLegContext_MultiLegAndEdgeCases(t *testing.T) {
	t0 := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	t1Arr := t0.Add(80 * time.Minute)  // 10:20
	t2Dep := t0.Add(95 * time.Minute)  // 10:35
	t2Arr := t0.Add(210 * time.Minute) // 12:30

	j := &journey.Journey{
		ID:          "jrn_multileg00001",
		TrainNumber: "ICE 101",
		Legs: []journey.Leg{
			{
				LegID:                "leg-1",
				VehicleNumber:        "ICE 101",
				LineName:             "ICE 101",
				DepartureTimePlanned: t0,
				ArrivalTimePlanned:   t1Arr,
				Status:               journey.LegStatusRunning,
				Stops: []journey.Stop{
					{StationID: "8002549", StationName: "Hamburg Hbf"},
					{StationID: "8000152", StationName: "Hannover Hbf"},
				},
			},
			{
				LegID:            "walk-1",
				IsWalkingSegment: true,
			},
			{
				LegID:                "leg-2",
				VehicleNumber:        "IC 2020",
				LineName:             "IC 2020",
				DepartureTimePlanned: t2Dep,
				ArrivalTimePlanned:   t2Arr,
				Status:               journey.LegStatusPlanned,
				Stops: []journey.Stop{
					{StationID: "8000152", StationName: "Hannover Hbf"},
					{StationID: "8000105", StationName: "Frankfurt (Main) Hbf"},
				},
			},
		},
	}

	// 1. Before Leg 1 departs origin (08:45): not yet aboard Leg 1.
	train, from, onTrain := journey.ActiveLegContext(j, t0.Add(-15*time.Minute))
	if train != "ICE 101" || from != "8002549" || onTrain {
		t.Errorf("before leg 1: got (%q, %q, %v), want (ICE 101, 8002549, false)", train, from, onTrain)
	}

	// 2. En route on Leg 1 (09:45): aboard ICE 101 from Hamburg.
	train, from, onTrain = journey.ActiveLegContext(j, t0.Add(45*time.Minute))
	if train != "ICE 101" || from != "8002549" || !onTrain {
		t.Errorf("during leg 1: got (%q, %q, %v), want (ICE 101, 8002549, true)", train, from, onTrain)
	}

	// 3. Waiting on transfer platform at Hannover (10:25): skips walking leg, selects Leg 2 (onTrain=false).
	train, from, onTrain = journey.ActiveLegContext(j, t0.Add(85*time.Minute))
	if train != "IC 2020" || from != "8000152" || onTrain {
		t.Errorf("transfer wait: got (%q, %q, %v), want (IC 2020, 8000152, false)", train, from, onTrain)
	}

	// 4. En route on Leg 2 (11:15): aboard IC 2020 from Hannover.
	train, from, onTrain = journey.ActiveLegContext(j, t0.Add(135*time.Minute))
	if train != "IC 2020" || from != "8000152" || !onTrain {
		t.Errorf("during leg 2: got (%q, %q, %v), want (IC 2020, 8000152, true)", train, from, onTrain)
	}

	// 5. Cancelled Leg 2 at 11:15: onTrain must be false.
	cancelledCopy := *j
	cancelledLegs := append([]journey.Leg(nil), j.Legs...)
	cancelledLegs[2].Status = journey.LegStatusCancelled
	cancelledCopy.Legs = cancelledLegs
	_, _, onTrain = journey.ActiveLegContext(&cancelledCopy, t0.Add(135*time.Minute))
	if onTrain {
		t.Error("expected onTrain=false when active leg is cancelled")
	}

	// 6. Empty legs fallback.
	empty := &journey.Journey{TrainNumber: "ICE 999"}
	train, from, onTrain = journey.ActiveLegContext(empty, t0)
	if train != "ICE 999" || from != "" || !onTrain {
		t.Errorf("empty legs fallback: got (%q, %q, %v)", train, from, onTrain)
	}
}

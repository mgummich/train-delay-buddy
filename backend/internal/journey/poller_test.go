package journey_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

func TestApplyTripUpdates_UpdatesDelay(t *testing.T) {
	dep, _ := time.Parse(time.RFC3339, "2026-06-10T14:00:00Z")
	arr, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	actualArr, _ := time.Parse(time.RFC3339, "2026-06-10T17:12:00Z")

	legs := []journey.Leg{
		{
			LegID:              "leg_01",
			TripID:             "trip-abc",
			ArrivalTimePlanned: arr,
			Stops: []journey.Stop{
				{StationID: "8000261", StationName: "München Hbf", ArrivalTimePlanned: dep},
				{StationID: "8000105", StationName: "Frankfurt (Main) Hbf", ArrivalTimePlanned: arr},
			},
			Status: journey.LegStatusRunning,
		},
	}

	arrivalDelaySecs := 720
	updates := map[string]journey.TripUpdate{
		"trip-abc": {
			Stopovers: []journey.StopoverUpdate{
				{StationID: "8000105", ActualArrival: &actualArr, ArrivalDelaySecs: &arrivalDelaySecs},
			},
		},
	}

	updated, legsChanged := journey.ApplyTripUpdates(legs, updates)

	if updated[0].ArrivalTimeActual == nil {
		t.Fatal("ArrivalTimeActual should be set after update")
	}
	if !updated[0].ArrivalTimeActual.Equal(actualArr) {
		t.Errorf("ArrivalTimeActual: got %v, want %v", updated[0].ArrivalTimeActual, actualArr)
	}
	if updated[0].DelayMinutes == nil || *updated[0].DelayMinutes != 12 {
		t.Errorf("DelayMinutes: got %v, want 12", updated[0].DelayMinutes)
	}
	if legsChanged {
		t.Error("legsChanged should be false for delay-only update")
	}
}

func TestApplyTripUpdates_DetectsPlatformChange(t *testing.T) {
	arr, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	oldPlatform := "3"
	newPlatform := "7"

	legs := []journey.Leg{
		{
			LegID:              "leg_01",
			TripID:             "trip-abc",
			ArrivalTimePlanned: arr,
			PlatformActual:     &oldPlatform,
			Stops: []journey.Stop{
				{StationID: "8000105", ArrivalTimePlanned: arr},
			},
		},
	}

	updates := map[string]journey.TripUpdate{
		"trip-abc": {
			Stopovers: []journey.StopoverUpdate{
				{StationID: "8000105", ActualArrival: &arr, ArrivalPlatform: &newPlatform},
			},
		},
	}

	_, legsChanged := journey.ApplyTripUpdates(legs, updates)

	if !legsChanged {
		t.Error("legsChanged should be true when platform changes")
	}
}

func TestApplyTripUpdates_DetectsCancellation(t *testing.T) {
	arr, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	cancelled := true

	legs := []journey.Leg{
		{
			LegID:              "leg_01",
			TripID:             "trip-abc",
			ArrivalTimePlanned: arr,
			Status:             journey.LegStatusRunning,
			Stops:              []journey.Stop{{StationID: "8000105", ArrivalTimePlanned: arr}},
		},
	}

	updates := map[string]journey.TripUpdate{
		"trip-abc": {
			Stopovers: []journey.StopoverUpdate{
				{StationID: "8000105", Cancelled: &cancelled},
			},
		},
	}

	updated, legsChanged := journey.ApplyTripUpdates(legs, updates)

	if updated[0].Status != journey.LegStatusCancelled {
		t.Errorf("Status should be cancelled, got %q", updated[0].Status)
	}
	if !legsChanged {
		t.Error("legsChanged should be true for cancellation")
	}
}

func TestSummaryChanged_DetectsETAChange(t *testing.T) {
	base := time.Date(2026, 6, 10, 17, 0, 0, 0, time.UTC)
	old := journey.Summary{ETA: base, Status: journey.StatusOK}
	newS := journey.Summary{ETA: base.Add(5 * time.Minute), Status: journey.StatusOK}
	if !journey.SummaryChanged(old, newS) {
		t.Error("ETA change should be detected")
	}
}

func TestSummaryChanged_NoChangeReturnsFalse(t *testing.T) {
	base := time.Date(2026, 6, 10, 17, 0, 0, 0, time.UTC)
	s := journey.Summary{ETA: base, Status: journey.StatusOK, DataConfidence: journey.DataConfidenceHigh}
	if journey.SummaryChanged(s, s) {
		t.Error("identical summaries should not trigger a state change")
	}
}

func TestApplyTripUpdates_UpdatesDepartureAndPreservesBoardingPlatform(t *testing.T) {
	dep, _ := time.Parse(time.RFC3339, "2026-06-10T14:00:00Z")
	actualDep, _ := time.Parse(time.RFC3339, "2026-06-10T14:08:00Z")
	arr, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	boardPlat := "4"
	newBoardPlat := "5"
	arrPlat := "12"

	legs := []journey.Leg{
		{
			LegID:                "leg_02",
			TripID:               "trip-conn",
			DepartureTimePlanned: dep,
			ArrivalTimePlanned:   arr,
			PlatformActual:       &boardPlat,
			Status:               journey.LegStatusPlanned,
			Stops: []journey.Stop{
				{StationID: "8000105", StationName: "Frankfurt Hbf", ArrivalTimePlanned: dep},
				{StationID: "8011160", StationName: "Berlin Hbf", ArrivalTimePlanned: arr},
			},
		},
	}

	delaySecs := 480
	updates := map[string]journey.TripUpdate{
		"trip-conn": {
			Stopovers: []journey.StopoverUpdate{
				{StationID: "8000105", ActualDeparture: &actualDep, DepartureDelaySecs: &delaySecs, DeparturePlatform: &newBoardPlat},
				{StationID: "8011160", ActualArrival: &arr, ArrivalDelaySecs: &delaySecs, ArrivalPlatform: &arrPlat},
			},
		},
	}

	updated, changed := journey.ApplyTripUpdates(legs, updates)
	if !changed {
		t.Fatal("expected legsChanged=true when departure/arrival platform changed")
	}
	if updated[0].DepartureTimeActual == nil || !updated[0].DepartureTimeActual.Equal(actualDep) {
		t.Errorf("DepartureTimeActual = %v, want %v", updated[0].DepartureTimeActual, actualDep)
	}
	if updated[0].PlatformActual == nil || *updated[0].PlatformActual != "5" {
		t.Errorf("PlatformActual (boarding) = %v, want 5 (not clobbered by arrival platform 12)", updated[0].PlatformActual)
	}
	if updated[0].ArrivalPlatformActual == nil || *updated[0].ArrivalPlatformActual != "12" {
		t.Errorf("ArrivalPlatformActual = %v, want 12", updated[0].ArrivalPlatformActual)
	}
	if updated[0].Status != journey.LegStatusDelayed {
		t.Errorf("planned leg with +8m delay should transition to delayed, got %q", updated[0].Status)
	}
}

func TestApplyTripUpdates_RoundTripJSONPreservesTripID(t *testing.T) {
	arr, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	actualArr, _ := time.Parse(time.RFC3339, "2026-06-10T17:15:00Z")
	delaySecs := 900

	original := []journey.Leg{{
		LegID:              "leg_01",
		TripID:             "1|203415|0|80|10062026",
		ArrivalTimePlanned: arr,
		Status:             journey.LegStatusRunning,
		Stops:              []journey.Stop{{StationID: "8000105", ArrivalTimePlanned: arr}},
	}}

	// Simulate Postgres legs_json / Valkey AltsRecord JSON persistence round-trip.
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal legs: %v", err)
	}
	var restored []journey.Leg
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatalf("unmarshal legs: %v", err)
	}
	if restored[0].TripID != "1|203415|0|80|10062026" {
		t.Fatalf("TripID lost across JSON round-trip: got %q", restored[0].TripID)
	}

	updated, _ := journey.ApplyTripUpdates(restored, map[string]journey.TripUpdate{
		"1|203415|0|80|10062026": {
			Stopovers: []journey.StopoverUpdate{
				{StationID: "8000105", ActualArrival: &actualArr, ArrivalDelaySecs: &delaySecs},
			},
		},
	})
	if updated[0].DelayMinutes == nil || *updated[0].DelayMinutes != 15 {
		t.Errorf("DelayMinutes after JSON round-trip = %v, want 15", updated[0].DelayMinutes)
	}
}

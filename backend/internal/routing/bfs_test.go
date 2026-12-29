package routing_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/config"
	"github.com/verspaetungsbegleiter/backend/internal/hafas"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/routing"
)

func newBFSEngine(t *testing.T, handler http.HandlerFunc) routing.Engine {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := hafas.NewClient(config.Config{
		HAFASBaseURL:         srv.URL,
		HAFASRequestTimeout:  5 * time.Second,
		HAFASCBThreshold:     5,
		HAFASCBProbeInterval: 30 * time.Second,
	}, nil)
	return routing.NewBFSEngine(client)
}

// bfsHandler builds an httptest handler that serves departure boards, trip details,
// and journeys for BFS routing tests.
func bfsHandler(
	departureLineName string, tripID string, trip hafas.HAFASTrip,
	journeys []hafas.HAFASJourney,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/departures"):
			json.NewEncoder(w).Encode(hafas.HAFASDeparturesResponse{ //nolint:errcheck
				Departures: []hafas.HAFASDeparture{{
					TripId: tripID,
					Line:   &hafas.HAFASLine{Name: departureLineName},
				}},
			})
		case strings.HasPrefix(r.URL.Path, "/trips/"):
			json.NewEncoder(w).Encode(struct { //nolint:errcheck
				Trip hafas.HAFASTrip `json:"trip"`
			}{Trip: trip})
		case r.URL.Path == "/journeys":
			json.NewEncoder(w).Encode(hafas.HAFASJourneysResponse{Journeys: journeys}) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}
}

func TestBFS_ReturnsOriginalAndAlternatives(t *testing.T) {
	dep1, _ := time.Parse(time.RFC3339, "2026-06-10T14:00:00Z")
	arr1, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	dep2, _ := time.Parse(time.RFC3339, "2026-06-10T14:30:00Z")
	arr2, _ := time.Parse(time.RFC3339, "2026-06-10T16:30:00Z")

	trip := hafas.HAFASTrip{
		ID:     "trip-ice-123",
		Line:   hafas.HAFASLine{Name: "ICE 123", Operator: &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}},
		Origin: hafas.HAFASPlace{ID: "8000261", Name: "München Hbf"},
		Stopovers: []hafas.HAFASStopover{
			{Stop: hafas.HAFASPlace{ID: "8000261"}, PlannedDeparture: &dep1},
			{Stop: hafas.HAFASPlace{ID: "8000105"}, PlannedArrival: &arr1},
		},
	}
	journeys := []hafas.HAFASJourney{
		{Legs: []hafas.HAFASLeg{{
			Origin: hafas.HAFASPlace{ID: "8000261"}, Destination: hafas.HAFASPlace{ID: "8000105"},
			PlannedDeparture: &dep1, PlannedArrival: &arr1,
			Line: &hafas.HAFASLine{Name: "ICE 123", Operator: &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}},
		}}},
		{Legs: []hafas.HAFASLeg{{
			Origin: hafas.HAFASPlace{ID: "8000261"}, Destination: hafas.HAFASPlace{ID: "8000105"},
			PlannedDeparture: &dep2, PlannedArrival: &arr2,
			Line: &hafas.HAFASLine{Name: "ICE 456", Operator: &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}},
		}}},
	}

	engine := newBFSEngine(t, bfsHandler("ICE 123", "trip-ice-123", trip, journeys))

	result, err := engine.Route(context.Background(), routing.RoutingRequest{
		TrainNumber:    "ICE 123",
		FromStationID:  "8000261",
		ToStationID:    "8000105",
		ToStationName:  "Frankfurt (Main) Hbf",
		DepartureAfter: dep1,
		Filters:        journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		InstallID:      "test-install",
	})
	if err != nil {
		t.Fatalf("Route error: %v", err)
	}
	if result.Original.TrainNumber != "ICE 123" {
		t.Errorf("original train: got %q", result.Original.TrainNumber)
	}
	if len(result.Alternatives) != 1 {
		t.Errorf("expected 1 alternative, got %d", len(result.Alternatives))
	}
}

func TestBFS_DBOnlyFilterExcludesNonDB(t *testing.T) {
	dep, _ := time.Parse(time.RFC3339, "2026-06-10T14:00:00Z")
	arrOrig, _ := time.Parse(time.RFC3339, "2026-06-10T17:00:00Z")
	arrAlt, _ := time.Parse(time.RFC3339, "2026-06-10T16:00:00Z")

	trip := hafas.HAFASTrip{
		ID:     "trip-ice-1",
		Line:   hafas.HAFASLine{Name: "ICE 1", Operator: &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}},
		Origin: hafas.HAFASPlace{ID: "A"},
		Stopovers: []hafas.HAFASStopover{
			{Stop: hafas.HAFASPlace{ID: "A"}, PlannedDeparture: &dep},
		},
	}
	journeys := []hafas.HAFASJourney{
		{Legs: []hafas.HAFASLeg{{
			Origin: hafas.HAFASPlace{ID: "A"}, Destination: hafas.HAFASPlace{ID: "B"},
			PlannedDeparture: &dep, PlannedArrival: &arrOrig,
			Line: &hafas.HAFASLine{Name: "ICE 1", Operator: &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}},
		}}},
		{Legs: []hafas.HAFASLeg{{
			Origin: hafas.HAFASPlace{ID: "A"}, Destination: hafas.HAFASPlace{ID: "B"},
			PlannedDeparture: &dep, PlannedArrival: &arrAlt,
			Line: &hafas.HAFASLine{Name: "FLX 1", Operator: &hafas.HAFASOperator{Name: "Flixtrain"}},
		}}},
	}

	engine := newBFSEngine(t, bfsHandler("ICE 1", "trip-ice-1", trip, journeys))

	result, err := engine.Route(context.Background(), routing.RoutingRequest{
		TrainNumber: "ICE 1", FromStationID: "A", ToStationID: "B",
		DepartureAfter: dep,
		Filters:        journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		InstallID:      "test",
	})
	if err != nil {
		t.Fatalf("Route error: %v", err)
	}
	if len(result.Alternatives) != 0 {
		t.Errorf("Flixtrain should be filtered out; got %d alternatives", len(result.Alternatives))
	}
}

func TestBFS_MidJourney_DiscardsPastOriginAndFindsUpcomingStopTransfer(t *testing.T) {
	tOrigin, _ := time.Parse(time.RFC3339, "2026-06-10T08:00:00Z")
	tPastAlt, _ := time.Parse(time.RFC3339, "2026-06-10T08:30:00Z")
	tNow, _ := time.Parse(time.RFC3339, "2026-06-10T10:00:00Z")
	tHubArr, _ := time.Parse(time.RFC3339, "2026-06-10T10:30:00Z")
	tHubDep, _ := time.Parse(time.RFC3339, "2026-06-10T10:45:00Z")
	tOrigDestArr, _ := time.Parse(time.RFC3339, "2026-06-10T13:30:00Z") // delayed ETA
	tFastDestArr, _ := time.Parse(time.RFC3339, "2026-06-10T12:45:00Z") // 45m faster

	dbOp := &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}
	trip := hafas.HAFASTrip{
		ID:     "trip-ice-123",
		Line:   hafas.HAFASLine{Name: "ICE 123", Operator: dbOp},
		Origin: hafas.HAFASPlace{ID: "8002549", Name: "Hamburg Hbf"},
		Stopovers: []hafas.HAFASStopover{
			{Stop: hafas.HAFASPlace{ID: "8002549", Name: "Hamburg Hbf"}, PlannedDeparture: &tOrigin},
			{Stop: hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"}, PlannedArrival: &tHubArr},
			{Stop: hafas.HAFASPlace{ID: "8000261", Name: "München Hbf"}, PlannedArrival: &tOrigDestArr},
		},
	}

	engine := newBFSEngine(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/departures"):
			json.NewEncoder(w).Encode(hafas.HAFASDeparturesResponse{
				Departures: []hafas.HAFASDeparture{{TripId: "trip-ice-123", Line: &hafas.HAFASLine{Name: "ICE 123"}}},
			})
		case strings.HasPrefix(r.URL.Path, "/trips/"):
			json.NewEncoder(w).Encode(struct {
				Trip hafas.HAFASTrip `json:"trip"`
			}{Trip: trip})
		case r.URL.Path == "/journeys":
			from := r.URL.Query().Get("from")
			if from == "8002549" {
				// Origin search returns original ICE 123 + an 08:30 train that already left 90m ago.
				json.NewEncoder(w).Encode(hafas.HAFASJourneysResponse{Journeys: []hafas.HAFASJourney{
					{Legs: []hafas.HAFASLeg{{
						Origin:           hafas.HAFASPlace{ID: "8002549", Name: "Hamburg Hbf"},
						Destination:      hafas.HAFASPlace{ID: "8000261", Name: "München Hbf"},
						PlannedDeparture: &tOrigin, PlannedArrival: &tOrigDestArr,
						Line:      &hafas.HAFASLine{Name: "ICE 123", Operator: dbOp},
						Stopovers: trip.Stopovers,
					}}},
					{Legs: []hafas.HAFASLeg{{
						Origin:           hafas.HAFASPlace{ID: "8002549", Name: "Hamburg Hbf"},
						Destination:      hafas.HAFASPlace{ID: "8000261", Name: "München Hbf"},
						PlannedDeparture: &tPastAlt, PlannedArrival: &tFastDestArr,
						Line: &hafas.HAFASLine{Name: "ICE 999", Operator: dbOp},
					}}},
				}})
				return
			}
			if from == "8000152" {
				// Mid-journey onward search from Hannover Hbf finds ICE 555 arriving 45m earlier.
				json.NewEncoder(w).Encode(hafas.HAFASJourneysResponse{Journeys: []hafas.HAFASJourney{
					{Legs: []hafas.HAFASLeg{{
						Origin:           hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"},
						Destination:      hafas.HAFASPlace{ID: "8000261", Name: "München Hbf"},
						PlannedDeparture: &tHubDep, PlannedArrival: &tFastDestArr,
						Line: &hafas.HAFASLine{Name: "ICE 555", Operator: dbOp},
						Stopovers: []hafas.HAFASStopover{
							{Stop: hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"}, PlannedDeparture: &tHubDep},
							{Stop: hafas.HAFASPlace{ID: "8000261", Name: "München Hbf"}, PlannedArrival: &tFastDestArr},
						},
					}}},
				}})
				return
			}
			json.NewEncoder(w).Encode(hafas.HAFASJourneysResponse{})
		default:
			http.NotFound(w, r)
		}
	})

	result, err := engine.Route(context.Background(), routing.RoutingRequest{
		TrainNumber:    "ICE 123",
		ToStationID:    "8000261",
		DepartureAfter: tNow,
		Filters:        journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		InstallID:      "test",
	})
	if err != nil {
		t.Fatalf("Route error: %v", err)
	}
	if len(result.Alternatives) != 1 {
		t.Fatalf("expected 1 boardable mid-journey alternative (past 08:30 ICE 999 excluded), got %d", len(result.Alternatives))
	}
	alt := result.Alternatives[0]
	if len(alt.Legs) != 2 || alt.Legs[0].VehicleNumber != "ICE 123" || alt.Legs[1].VehicleNumber != "ICE 555" {
		t.Errorf("expected stitched [ICE 123 -> ICE 555] legs, got %+v", alt.Legs)
	}
}

func TestBFS_PreservesExplicitFromStationIDAndSupportsFallbackRecovery(t *testing.T) {
	tBremenDep, _ := time.Parse(time.RFC3339, "2026-06-10T08:00:00Z")
	tHannoverDep, _ := time.Parse(time.RFC3339, "2026-06-10T10:35:00Z")
	tNow, _ := time.Parse(time.RFC3339, "2026-06-10T10:25:00Z")
	tFastDep, _ := time.Parse(time.RFC3339, "2026-06-10T10:31:00Z")
	tFastArr, _ := time.Parse(time.RFC3339, "2026-06-10T12:40:00Z")
	tBrokenETA, _ := time.Parse(time.RFC3339, "2026-06-10T13:30:00Z")

	dbOp := &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}
	// IC 2020 originated in Bremen (8000050) earlier, but the passenger is waiting to board at Hannover (8000152).
	trip := hafas.HAFASTrip{
		ID:     "trip-ic-2020",
		Line:   hafas.HAFASLine{Name: "IC 2020", Operator: dbOp},
		Origin: hafas.HAFASPlace{ID: "8000050", Name: "Bremen Hbf"},
		Stopovers: []hafas.HAFASStopover{
			{Stop: hafas.HAFASPlace{ID: "8000050", Name: "Bremen Hbf"}, PlannedDeparture: &tBremenDep},
			{Stop: hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"}, PlannedDeparture: &tHannoverDep},
			{Stop: hafas.HAFASPlace{ID: "8000105", Name: "Frankfurt (Main) Hbf"}, PlannedArrival: &tBrokenETA},
		},
	}

	var queriedFrom []string
	engine := newBFSEngine(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/departures"):
			json.NewEncoder(w).Encode(hafas.HAFASDeparturesResponse{
				Departures: []hafas.HAFASDeparture{{TripId: "trip-ic-2020", Line: &hafas.HAFASLine{Name: "IC 2020"}}},
			})
		case strings.HasPrefix(r.URL.Path, "/trips/"):
			json.NewEncoder(w).Encode(struct {
				Trip hafas.HAFASTrip `json:"trip"`
			}{Trip: trip})
		case r.URL.Path == "/journeys":
			from := r.URL.Query().Get("from")
			queriedFrom = append(queriedFrom, from)
			// Simulate IC 2020 cancelled/dropped from /journeys while ICE 77 is available from Hannover.
			json.NewEncoder(w).Encode(hafas.HAFASJourneysResponse{Journeys: []hafas.HAFASJourney{
				{Legs: []hafas.HAFASLeg{{
					Origin:           hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"},
					Destination:      hafas.HAFASPlace{ID: "8000105", Name: "Frankfurt (Main) Hbf"},
					PlannedDeparture: &tFastDep, PlannedArrival: &tFastArr,
					Line: &hafas.HAFASLine{Name: "ICE 77", Operator: dbOp},
					Stopovers: []hafas.HAFASStopover{
						{Stop: hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"}, PlannedDeparture: &tFastDep},
						{Stop: hafas.HAFASPlace{ID: "8000105", Name: "Frankfurt (Main) Hbf"}, PlannedArrival: &tFastArr},
					},
				}}},
			}})
		default:
			http.NotFound(w, r)
		}
	})

	onTrain := false
	result, err := engine.Route(context.Background(), routing.RoutingRequest{
		TrainNumber:    "IC 2020",
		FromStationID:  "8000152",
		ToStationID:    "8000105",
		ToStationName:  "Frankfurt (Main) Hbf",
		DepartureAfter: tNow,
		Filters:        journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		InstallID:      "test",
		IAmOnThisTrain: &onTrain,
	})
	if err != nil {
		t.Fatalf("Route error: %v", err)
	}
	if len(queriedFrom) == 0 || queriedFrom[0] != "8000152" {
		t.Fatalf("expected HAFAS search from Hannover (8000152), got %v", queriedFrom)
	}
	if len(result.Alternatives) != 1 || result.Alternatives[0].Legs[0].VehicleNumber != "ICE 77" {
		t.Fatalf("expected ICE 77 alternative from Hannover, got %+v", result.Alternatives)
	}
}

func TestBFS_FallbackOriginalWhenCancelledTrainVanishesFromHAFAS(t *testing.T) {
	tNow, _ := time.Parse(time.RFC3339, "2026-06-10T10:25:00Z")
	tRecDep, _ := time.Parse(time.RFC3339, "2026-06-10T10:40:00Z")
	tRecArr, _ := time.Parse(time.RFC3339, "2026-06-10T13:15:00Z")
	dbOp := &hafas.HAFASOperator{Name: "DB Fernverkehr AG"}

	// HAFAS no longer returns the cancelled train in departure boards or journeys.
	engine := newBFSEngine(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/departures"):
			json.NewEncoder(w).Encode(hafas.HAFASDeparturesResponse{})
		case r.URL.Path == "/journeys":
			json.NewEncoder(w).Encode(hafas.HAFASJourneysResponse{Journeys: []hafas.HAFASJourney{
				{Legs: []hafas.HAFASLeg{{
					Origin:           hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"},
					Destination:      hafas.HAFASPlace{ID: "8000105", Name: "Frankfurt (Main) Hbf"},
					PlannedDeparture: &tRecDep, PlannedArrival: &tRecArr,
					Line: &hafas.HAFASLine{Name: "ICE 881", Operator: dbOp},
					Stopovers: []hafas.HAFASStopover{
						{Stop: hafas.HAFASPlace{ID: "8000152", Name: "Hannover Hbf"}, PlannedDeparture: &tRecDep},
						{Stop: hafas.HAFASPlace{ID: "8000105", Name: "Frankfurt (Main) Hbf"}, PlannedArrival: &tRecArr},
					},
				}}},
			}})
		default:
			http.NotFound(w, r)
		}
	})

	fallback := &journey.Journey{
		ID:          "jrn_broken00000001",
		TrainNumber: "IC 9999",
		Destination: journey.StationRef{ID: "8000105", Name: "Frankfurt (Main) Hbf"},
		Summary: journey.Summary{
			ETA:    tNow.Add(2 * time.Hour),
			Status: journey.StatusFailed,
		},
	}
	onTrain := false
	result, err := engine.Route(context.Background(), routing.RoutingRequest{
		TrainNumber:      "IC 9999",
		FromStationID:    "8000152",
		ToStationID:      "8000105",
		ToStationName:    "Frankfurt (Main) Hbf",
		DepartureAfter:   tNow,
		Filters:          journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		InstallID:        "test",
		IAmOnThisTrain:   &onTrain,
		AllowRecovery:    true,
		FallbackOriginal: fallback,
	})
	if err != nil {
		t.Fatalf("expected FallbackOriginal recovery to succeed, got error: %v", err)
	}
	if len(result.Alternatives) != 1 || result.Alternatives[0].Legs[0].VehicleNumber != "ICE 881" {
		t.Fatalf("expected ICE 881 recovery alternative, got %+v", result.Alternatives)
	}
}

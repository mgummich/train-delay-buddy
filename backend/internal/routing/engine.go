package routing

import (
	"context"
	"errors"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

// ErrTrainNotFound indicates the requested train number could not be matched on the route.
var ErrTrainNotFound = errors.New("routing: train not found on route")

// RoutingRequest carries all inputs for a routing computation.
type RoutingRequest struct {
	TrainNumber      string
	FromStationID    string // origin or active boarding/transfer station of the passenger's leg
	ToStationID      string // user's destination (HAFAS station ID)
	ToStationName    string
	DepartureAfter   time.Time
	Filters          journey.Filters
	InstallID        string
	IAmOnThisTrain   *bool            // nil or true = passenger is aboard; false = not yet boarded
	AllowRecovery    bool             // keep reachable alternatives even if slower than broken original ETA
	FallbackOriginal *journey.Journey // persisted baseline journey when a broken train drops out of HAFAS
}

// RoutingResult holds the user's current journey and the ranked alternatives.
type RoutingResult struct {
	Original     journey.Journey
	Alternatives []journey.Alternative
	Plausibility journey.Plausibility
}

// Engine is the routing interface.
type Engine interface {
	Route(ctx context.Context, req RoutingRequest) (*RoutingResult, error)
}

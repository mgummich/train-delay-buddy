package journey

import "time"

// ActiveLegContext resolves the passenger's active or next transit leg at `now`
// so re-routing on multi-leg or adopted journeys searches from the passenger's
// current train and boarding/transfer station rather than always assuming Legs[0].
func ActiveLegContext(j *Journey, now time.Time) (trainNumber string, fromStationID string, onTrain bool) {
	if j == nil {
		return "", "", true
	}

	var lastTransit *Leg
	for i := range j.Legs {
		leg := &j.Legs[i]
		if leg.IsWalkingSegment {
			continue
		}
		lastTransit = leg

		arr := leg.ArrivalTimePlanned
		if leg.ArrivalTimeActual != nil {
			arr = *leg.ArrivalTimeActual
		}
		if arr.IsZero() || arr.After(now) {
			return extractLegRoutingContext(j, leg, now)
		}
	}

	if lastTransit != nil {
		train, from, _ := extractLegRoutingContext(j, lastTransit, now)
		return train, from, true
	}
	return j.TrainNumber, "", true
}

func extractLegRoutingContext(j *Journey, leg *Leg, now time.Time) (string, string, bool) {
	train := leg.VehicleNumber
	if train == "" {
		train = leg.LineName
	}
	if train == "" {
		train = j.TrainNumber
	}

	from := ""
	if len(leg.Stops) > 0 {
		from = leg.Stops[0].StationID
	}

	dep := leg.DepartureTimePlanned
	if leg.DepartureTimeActual != nil {
		dep = *leg.DepartureTimeActual
	}
	aboard := (dep.IsZero() || !now.Before(dep)) && leg.Status != LegStatusCancelled
	return train, from, aboard
}

package journey

import "time"

// ComputeSummary derives a journey Summary from legs and current time.
// Called by hafas.MapHAFASJourney and by the poller after applying trip updates.
func ComputeSummary(legs []Leg, destination StationRef, filters Filters, originalETA *time.Time, now time.Time) Summary {
	if len(legs) == 0 {
		return Summary{}
	}
	first := legs[0]
	last := legs[len(legs)-1]

	eta := last.ArrivalTimePlanned
	if last.ArrivalTimeActual != nil {
		eta = *last.ArrivalTimeActual
	}

	minBuf := computeMinTransferBuffer(legs)
	threshold := SafetyThresholdMinutes(filters.SafetyLevel)
	criticalTransfer := minBuf != nil && *minBuf < threshold

	var timeGain *int
	if originalETA != nil {
		g := int(originalETA.Sub(eta).Minutes())
		timeGain = &g
	}

	fromStation := ""
	if len(first.Stops) > 0 {
		fromStation = first.Stops[0].StationName
	}

	return Summary{
		FromStation:               fromStation,
		FromTime:                  first.DepartureTimePlanned,
		ToStation:                 destination.Name,
		ToTime:                    last.ArrivalTimePlanned,
		ETA:                       eta,
		TimeGainVsOriginalMinutes: timeGain,
		MinTransferBufferMinutes:  minBuf,
		Status:                    computeStatus(legs, minBuf, criticalTransfer),
		CriticalTransfer:          criticalTransfer,
		DataConfidence:            computeDataConfidence(legs),
		NextStep:                  computeNextStep(legs, now, destination.ID),
		DataFetchedAt:             now,
		LastUpdatedAt:             now,
	}
}

// CollectStopsFromLegs builds a deduplicated stop sequence across legs and stamps
// TransferBufferMinutes onto each transfer station so timeline UIs can render transfer blocks.
func CollectStopsFromLegs(legs []Leg) []Stop {
	totalStops := 0
	for i := range legs {
		totalStops += len(legs[i].Stops)
	}
	if totalStops == 0 {
		return []Stop{}
	}
	stops := make([]Stop, 0, totalStops)
	for i, leg := range legs {
		var transferBuf *int
		if i+1 < len(legs) {
			currArr := nilCoalesceTime(leg.ArrivalTimeActual, &leg.ArrivalTimePlanned)
			nextDep := nilCoalesceTime(legs[i+1].DepartureTimeActual, &legs[i+1].DepartureTimePlanned)
			if currArr != nil && nextDep != nil {
				b := int(nextDep.Sub(*currArr).Minutes())
				transferBuf = &b
			}
		}
		for sIdx, s := range leg.Stops {
			stopCopy := s
			if sIdx == len(leg.Stops)-1 && transferBuf != nil {
				stopCopy.TransferBufferMinutes = transferBuf
			}
			if len(stops) > 0 && stops[len(stops)-1].StationID == stopCopy.StationID {
				// Merge departure details from the onward leg onto the transfer stop.
				prev := &stops[len(stops)-1]
				if prev.TransferBufferMinutes == nil && stopCopy.TransferBufferMinutes != nil {
					prev.TransferBufferMinutes = stopCopy.TransferBufferMinutes
				}
				if stopCopy.DepartureTimePlanned != nil {
					prev.DepartureTimePlanned = stopCopy.DepartureTimePlanned
				}
				if stopCopy.DepartureTimeActual != nil {
					prev.DepartureTimeActual = stopCopy.DepartureTimeActual
				}
				if prev.Latitude == nil && stopCopy.Latitude != nil {
					prev.Latitude = stopCopy.Latitude
					prev.Longitude = stopCopy.Longitude
				}
				continue
			}
			stops = append(stops, stopCopy)
		}
	}
	if stops == nil {
		return []Stop{}
	}
	return stops
}

func computeMinTransferBuffer(legs []Leg) *int {
	var minBuf *int
	for i := 0; i < len(legs)-1; i++ {
		curr, next := legs[i], legs[i+1]
		currArr := nilCoalesceTime(curr.ArrivalTimeActual, &curr.ArrivalTimePlanned)
		nextDep := nilCoalesceTime(next.DepartureTimeActual, &next.DepartureTimePlanned)
		if currArr == nil || nextDep == nil {
			continue
		}
		buf := int(nextDep.Sub(*currArr).Minutes())
		if minBuf == nil || buf < *minBuf {
			b := buf
			minBuf = &b
		}
	}
	return minBuf
}

func computeStatus(legs []Leg, minBuf *int, criticalTransfer bool) Status {
	hasDelayed := false
	for _, leg := range legs {
		if leg.Status == LegStatusCancelled {
			return StatusFailed
		}
		if leg.Status == LegStatusDelayed {
			hasDelayed = true
		}
	}
	// A negative transfer buffer means the connecting service departed before arrival.
	if minBuf != nil && *minBuf < 0 {
		return StatusFailed
	}
	if criticalTransfer || hasDelayed {
		return StatusCritical
	}
	return StatusOK
}

func computeDataConfidence(legs []Leg) DataConfidence {
	hasRealtime, missing := false, false
	for _, leg := range legs {
		if leg.DepartureTimeActual != nil || leg.ArrivalTimeActual != nil {
			hasRealtime = true
		} else {
			missing = true
		}
	}
	if hasRealtime && !missing {
		return DataConfidenceHigh
	}
	if hasRealtime {
		return DataConfidenceLow
	}
	return DataConfidenceUnavailable
}

func computeNextStep(legs []Leg, now time.Time, destinationID string) *NextStep {
	for i, leg := range legs {
		dep := nilCoalesceTime(leg.DepartureTimeActual, &leg.DepartureTimePlanned)
		arr := nilCoalesceTime(leg.ArrivalTimeActual, &leg.ArrivalTimePlanned)
		if dep == nil || arr == nil {
			continue
		}
		if now.After(*dep) && now.Before(*arr) {
			if i+1 < len(legs) {
				next := legs[i+1]
				nextDep := nilCoalesceTime(next.DepartureTimeActual, &next.DepartureTimePlanned)
				buf := 0
				if arr != nil && nextDep != nil {
					buf = int(nextDep.Sub(*arr).Minutes())
				}
				transferStation := ""
				transferStationID := ""
				if len(leg.Stops) > 0 {
					last := leg.Stops[len(leg.Stops)-1]
					transferStation = last.StationName
					transferStationID = last.StationID
				}
				tn := next.VehicleNumber
				plat := next.PlatformActual
				if plat == nil {
					plat = next.PlatformPlanned
				}
				return &NextStep{
					Type:          NextStepTransfer,
					StationName:   transferStation,
					StationID:     transferStationID,
					TrainNumber:   &tn,
					DepartureTime: nextDep,
					BufferMinutes: &buf,
					Platform:      plat,
				}
			}
			dest := ""
			destID := destinationID
			if len(leg.Stops) > 0 {
				last := leg.Stops[len(leg.Stops)-1]
				dest = last.StationName
			}
			return &NextStep{Type: NextStepDisembark, StationName: dest, StationID: destID}
		}
		if now.Before(*dep) {
			tn := leg.VehicleNumber
			origin := ""
			originID := ""
			if len(leg.Stops) > 0 {
				origin = leg.Stops[0].StationName
				originID = leg.Stops[0].StationID
			}
			return &NextStep{
				Type:        NextStepRide,
				StationName: origin,
				StationID:   originID,
				TrainNumber: &tn,
			}
		}
	}
	return nil
}

func nilCoalesceTime(a, b *time.Time) *time.Time {
	if a != nil {
		return a
	}
	return b
}

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/metrics"
	"github.com/verspaetungsbegleiter/backend/internal/problem"
	"github.com/verspaetungsbegleiter/backend/internal/routing"
)

// AlternativesHandler handles GET and POST /v1/journeys/{id}/alternatives.
type AlternativesHandler struct {
	store          journey.Store
	engine         routing.Engine
	triggerTimeout time.Duration
	serverCtx      context.Context
	pool           *journey.WorkerPool
}

func NewAlternativesHandler(store journey.Store, engine routing.Engine, triggerTimeout time.Duration, serverCtx context.Context) *AlternativesHandler {
	return &AlternativesHandler{store: store, engine: engine, triggerTimeout: triggerTimeout, serverCtx: serverCtx}
}

// WithWorkerPool routes manual recomputation tasks through the bounded HAFAS worker pool.
func (h *AlternativesHandler) WithWorkerPool(pool *journey.WorkerPool) *AlternativesHandler {
	h.pool = pool
	return h
}

type alternativesResponse struct {
	Data       []journey.Alternative `json:"data"`
	TotalCount int                   `json:"totalCount"`
}

type triggerAlternativesRequest struct {
	Filters *journey.Filters `json:"filters"`
}

// Get returns the cached alternatives list. ETag-cached.
func (h *AlternativesHandler) Get(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	limit := 5
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, _ := strconv.Atoi(l); v >= 1 && v <= 20 {
			limit = v
		}
	}

	if _, err := resolveJourney(r, h.store, id); errors.Is(err, journey.ErrNotFound) {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:journey-not-found",
			Title:  "Journey Not Found",
			Status: http.StatusNotFound,
			Detail: fmt.Sprintf("Journey %s does not exist or has expired.", id),
		})
		return
	}

	alts, altsETag, err := h.store.GetAlternatives(r.Context(), id)
	if err != nil {
		alts = []journey.Alternative{}
		altsETag = fmt.Sprintf("%s:alts:0", id)
	}

	etagHeader := `"` + altsETag + `"`
	w.Header().Set("Cache-Control", "private, no-cache, must-revalidate")

	if r.Header.Get("If-None-Match") == etagHeader {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	total := len(alts)
	if len(alts) > limit {
		alts = alts[:limit]
	}
	if alts == nil {
		alts = []journey.Alternative{}
	}
	for i := range alts {
		if alts[i].Legs == nil {
			alts[i].Legs = []journey.Leg{}
		}
	}

	w.Header().Set("ETag", etagHeader)
	writeJSON(w, http.StatusOK, alternativesResponse{Data: alts, TotalCount: total})
}

// Trigger kicks off a fresh alternatives recomputation (optionally updating journey filters).
// Returns 202 immediately once queued on the worker pool.
func (h *AlternativesHandler) Trigger(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	j, err := resolveJourney(r, h.store, id)
	if errors.Is(err, journey.ErrNotFound) {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:journey-not-found",
			Title:  "Journey Not Found",
			Status: http.StatusNotFound,
			Detail: fmt.Sprintf("Journey %s does not exist or has expired.", id),
		})
		return
	}
	if err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:internal-error",
			Title:  "Internal Server Error",
			Status: http.StatusInternalServerError,
		})
		return
	}

	// Optional filter payload lets clients apply FilterSheet changes before recomputing.
	activeFilters := j.Filters
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		var body triggerAlternativesRequest
		if decErr := json.NewDecoder(r.Body).Decode(&body); decErr != nil && !errors.Is(decErr, io.EOF) {
			problem.Write(w, r, problem.Problem{
				Type:   "urn:verspbegl:error:malformed-request",
				Title:  "Malformed Request",
				Status: http.StatusBadRequest,
				Detail: "Request body is not valid JSON.",
			})
			return
		} else if body.Filters != nil {
			validated, filterErrs := normalizeAndValidateFilters(body.Filters)
			if len(filterErrs) > 0 {
				problem.Write(w, r, problem.Problem{
					Type:   "urn:verspbegl:error:validation-error",
					Title:  "Validation Error",
					Status: http.StatusUnprocessableEntity,
					Errors: filterErrs,
				})
				return
			}
			activeFilters = validated
			if updater, ok := h.store.(journey.FilterUpdater); ok {
				if updated, uErr := updater.UpdateFilters(r.Context(), j, activeFilters); uErr == nil && updated != nil {
					j = updated
				}
			}
		}
	}

	jobSnapshot := *j
	jobSnapshot.Filters = activeFilters
	task := func() {
		ctx, cancel := context.WithTimeout(h.serverCtx, h.triggerTimeout)
		defer cancel()
		now := time.Now()
		trainNum, fromID, onTrain := journey.ActiveLegContext(&jobSnapshot, now)
		result, routeErr := h.engine.Route(ctx, routing.RoutingRequest{
			TrainNumber:      trainNum,
			FromStationID:    fromID,
			ToStationID:      jobSnapshot.Destination.ID,
			ToStationName:    jobSnapshot.Destination.Name,
			DepartureAfter:   now,
			Filters:          jobSnapshot.Filters,
			InstallID:        jobSnapshot.InstallID,
			IAmOnThisTrain:   &onTrain,
			AllowRecovery:    jobSnapshot.Summary.Status == journey.StatusFailed,
			FallbackOriginal: &jobSnapshot,
		})
		if routeErr != nil {
			return
		}
		alts := result.Alternatives
		if alts == nil {
			alts = []journey.Alternative{}
		}
		_ = h.store.UpdateAlternatives(ctx, id, alts)
		if hasAlts := len(alts) > 0; jobSnapshot.Summary.AlternativeAvailable != hasAlts {
			nextSummary := jobSnapshot.Summary
			nextSummary.AlternativeAvailable = hasAlts
			nextSummary.LastUpdatedAt = time.Now()
			_ = h.store.UpdateState(ctx, &jobSnapshot, nextSummary, jobSnapshot.Legs, false)
		}
	}

	if h.pool != nil {
		if !h.pool.Submit(task) {
			metrics.WorkerPoolDroppedTotal.Inc()
			problem.Write(w, r, problem.Problem{
				Type:   "urn:verspbegl:error:capacity-exceeded",
				Title:  "Service Unavailable",
				Status: http.StatusServiceUnavailable,
				Detail: "Routing worker queue is temporarily full.",
			})
			return
		}
	} else {
		go task()
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"status":   "computing",
		"pollPath": "/v1/journeys/" + id + "/alternatives",
	})
}

package handlers

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	mw "github.com/verspaetungsbegleiter/backend/internal/api/middleware"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/problem"
	"github.com/verspaetungsbegleiter/backend/internal/routing"
)

// resolveJourney reuses the ownership-verified journey attached to ctx by JourneyOwnership,
// falling back to store.Get when the handler is invoked directly in unit tests.
func resolveJourney(r *http.Request, store journey.Store, id string) (*journey.Journey, error) {
	if j := mw.JourneyFromContext(r.Context()); j != nil && j.ID == id {
		return j, nil
	}
	return store.Get(r.Context(), id)
}

// normalizeAndValidateFilters applies defaults and validates routing filter fields.
func normalizeAndValidateFilters(raw *journey.Filters) (journey.Filters, []problem.FieldError) {
	filters := journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal}
	if raw == nil {
		return filters, nil
	}
	filters = *raw
	if filters.SafetyLevel == "" {
		filters.SafetyLevel = journey.SafetyLevelNormal
	}
	var errs []problem.FieldError
	switch filters.SafetyLevel {
	case journey.SafetyLevelAggressive, journey.SafetyLevelNormal, journey.SafetyLevelCautious:
	default:
		errs = append(errs, problem.FieldError{
			Field:   "filters.safetyLevel",
			Message: "must be one of: aggressive, normal, cautious",
		})
	}
	if filters.MaxTransfers != nil && *filters.MaxTransfers < 0 {
		errs = append(errs, problem.FieldError{
			Field:   "filters.maxTransfers",
			Message: "must be >= 0",
		})
	}
	return filters, errs
}

// JourneysHandler handles POST/GET/DELETE /v1/journeys[/{id}].
type JourneysHandler struct {
	store     journey.Store
	engine    routing.Engine
	poller    *journey.PollerManager // nil = no polling (tests)
	maxActive int
}

func NewJourneysHandler(store journey.Store, engine routing.Engine, poller *journey.PollerManager, maxActive int) *JourneysHandler {
	return &JourneysHandler{store: store, engine: engine, poller: poller, maxActive: maxActive}
}

type createRequest struct {
	TrainNumber    string           `json:"trainNumber"`
	Destination    string           `json:"destination"`
	IAmOnThisTrain *bool            `json:"iAmOnThisTrain"`
	Filters        *journey.Filters `json:"filters"`
}

type adoptRequest struct {
	AlternativeID string `json:"alternativeId"`
}

type createResponse struct {
	JourneyID    string                `json:"journeyId"`
	Plausibility journey.Plausibility  `json:"plausibility"`
	Summary      journey.Summary       `json:"summary"`
	Alternatives []journey.Alternative `json:"alternatives"`
}

// Create handles POST /v1/journeys.
func (h *JourneysHandler) Create(w http.ResponseWriter, r *http.Request) {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:malformed-request",
			Title:  "Malformed Request",
			Status: http.StatusBadRequest,
			Detail: "Content-Type must be application/json.",
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var req createRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			problem.Write(w, r, problem.Problem{
				Type:   "urn:verspbegl:error:malformed-request",
				Title:  "Malformed Request",
				Status: http.StatusRequestEntityTooLarge,
				Detail: "Request body too large.",
			})
			return
		}
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:malformed-request",
			Title:  "Malformed Request",
			Status: http.StatusBadRequest,
			Detail: "Request body is not valid JSON.",
		})
		return
	}

	var fieldErrors []problem.FieldError
	if req.TrainNumber == "" {
		fieldErrors = append(fieldErrors, problem.FieldError{Field: "trainNumber", Message: "required"})
	}
	if req.Destination == "" {
		fieldErrors = append(fieldErrors, problem.FieldError{Field: "destination", Message: "required"})
	}
	filters, filterErrs := normalizeAndValidateFilters(req.Filters)
	fieldErrors = append(fieldErrors, filterErrs...)
	if len(fieldErrors) > 0 {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:validation-error",
			Title:  "Validation Error",
			Status: http.StatusUnprocessableEntity,
			Errors: fieldErrors,
		})
		return
	}

	// Idempotency-Key handling.
	// Cache key is namespaced by X-Install-Id so that two installs using the same
	// client-chosen Idempotency-Key never replay each other's responses
	// (which would also disclose the journeyId of the original creator).
	installID := r.Header.Get("X-Install-Id")
	rawIdempKey := r.Header.Get("Idempotency-Key")
	idempKey := ""
	if rawIdempKey != "" {
		idempKey = installID + ":" + rawIdempKey
	}
	bodyHash := ""
	if idempKey != "" {
		bodyHash = hashBody(req)
		existing, err := h.store.GetIdempotency(r.Context(), idempKey)
		if err != nil {
			problem.Write(w, r, problem.Problem{
				Type:   "urn:verspbegl:error:internal-error",
				Title:  "Internal Server Error",
				Status: http.StatusInternalServerError,
			})
			return
		}
		if existing != nil {
			if existing.BodyHash != bodyHash {
				problem.Write(w, r, problem.Problem{
					Type:   "urn:verspbegl:error:idempotency-conflict",
					Title:  "Idempotency Conflict",
					Status: http.StatusConflict,
					Detail: "Idempotency-Key was already used with a different request body.",
				})
				return
			}
			// Replay cached response
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Idempotency-Replayed", "true")
			w.WriteHeader(existing.StatusCode)
			w.Write(existing.ResponseBody) // nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter
			return
		}
	}

	count, countErr := h.store.CountActive(r.Context())
	if countErr != nil {
		slog.WarnContext(r.Context(), "active journey count check failed", "error", countErr)
	} else if count >= h.maxActive {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:capacity-exceeded",
			Title:  "Service Unavailable",
			Status: http.StatusServiceUnavailable,
			Detail: "Maximum active journey limit reached.",
		})
		return
	}

	result, err := h.engine.Route(r.Context(), routing.RoutingRequest{
		TrainNumber:    req.TrainNumber,
		ToStationID:    req.Destination,
		DepartureAfter: time.Now(),
		Filters:        filters,
		InstallID:      installID,
		IAmOnThisTrain: req.IAmOnThisTrain,
	})
	if err != nil {
		if errors.Is(err, routing.ErrTrainNotFound) {
			problem.Write(w, r, problem.Problem{
				Type:   "urn:verspbegl:error:train-not-found",
				Title:  "Train Not Found",
				Status: http.StatusNotFound,
				Detail: fmt.Sprintf("Train %s was not found serving destination %s.", req.TrainNumber, req.Destination),
			})
			return
		}
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:upstream-unavailable",
			Title:  "Service Unavailable",
			Status: http.StatusServiceUnavailable,
			Detail: "Routing data temporarily unavailable.",
		})
		return
	}

	j := result.Original
	j.InstallID = installID

	if err := h.store.Create(r.Context(), &j, result.Alternatives); err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:internal-error",
			Title:  "Internal Server Error",
			Status: http.StatusInternalServerError,
		})
		return
	}

	if h.poller != nil {
		h.poller.Start(j.ID)
	}

	resp := createResponse{
		JourneyID:    j.ID,
		Plausibility: result.Plausibility,
		Summary:      j.Summary,
		Alternatives: result.Alternatives,
	}

	var respBody []byte
	respBody, err = json.Marshal(resp)
	if err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:internal-error",
			Title:  "Internal Server Error",
			Status: http.StatusInternalServerError,
		})
		return
	}

	if idempKey != "" {
		if err := h.store.SetIdempotency(r.Context(), idempKey, journey.IdempotencyEntry{
			JourneyID:    j.ID,
			BodyHash:     bodyHash,
			StatusCode:   http.StatusCreated,
			ResponseBody: respBody,
		}); err != nil {
			slog.WarnContext(r.Context(), "idempotency cache write failed; replay will not work for this key",
				"idempotencyKey", idempKey, "journeyId", j.ID, "error", err)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Location", "/v1/journeys/"+j.ID)
	w.WriteHeader(http.StatusCreated)
	w.Write(respBody) // nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter
}

// Get handles GET /v1/journeys/{id}.
func (h *JourneysHandler) Get(w http.ResponseWriter, r *http.Request) {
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
	out := *j
	if out.Legs == nil {
		out.Legs = []journey.Leg{}
	}
	if out.Stops == nil {
		out.Stops = []journey.Stop{}
	}
	writeJSON(w, http.StatusOK, &out)
}

// Adopt handles POST /v1/journeys/{id}/adopt — promotes a candidate alternative
// into a persisted, live-polled journey and terminates the superseded journey.
func (h *JourneysHandler) Adopt(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:malformed-request",
			Title:  "Malformed Request",
			Status: http.StatusBadRequest,
			Detail: "Content-Type must be application/json.",
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var req adoptRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:malformed-request",
			Title:  "Malformed Request",
			Status: http.StatusBadRequest,
			Detail: "Request body is not valid JSON.",
		})
		return
	}
	if req.AlternativeID == "" {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:validation-error",
			Title:  "Validation Error",
			Status: http.StatusUnprocessableEntity,
			Errors: []problem.FieldError{{Field: "alternativeId", Message: "required"}},
		})
		return
	}

	parent, err := resolveJourney(r, h.store, id)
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

	// Idempotent retry safety: if the target alternative was already promoted by this install, return it.
	if existing, getErr := h.store.Get(r.Context(), req.AlternativeID); getErr == nil && existing.InstallID == parent.InstallID {
		w.Header().Set("Location", "/v1/journeys/"+existing.ID)
		writeJSON(w, http.StatusCreated, existing)
		return
	}

	alts, _, err := h.store.GetAlternatives(r.Context(), id)
	if err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:journey-not-found",
			Title:  "Journey Not Found",
			Status: http.StatusNotFound,
			Detail: fmt.Sprintf("Alternative %s not found for journey %s.", req.AlternativeID, id),
		})
		return
	}

	var chosen *journey.Alternative
	for i := range alts {
		if alts[i].JourneyID == req.AlternativeID {
			chosen = &alts[i]
			break
		}
	}
	if chosen == nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:journey-not-found",
			Title:  "Journey Not Found",
			Status: http.StatusNotFound,
			Detail: fmt.Sprintf("Alternative %s does not exist for journey %s.", req.AlternativeID, id),
		})
		return
	}

	now := time.Now()
	origETA := parent.OriginalETA
	if origETA == nil && !parent.Summary.ETA.IsZero() {
		t := parent.Summary.ETA
		origETA = &t
	}
	var prevETA *time.Time
	if !parent.Summary.ETA.IsZero() {
		t := parent.Summary.ETA
		prevETA = &t
	}

	trainNumber := parent.TrainNumber
	for _, l := range chosen.Legs {
		if !l.IsWalkingSegment && l.VehicleNumber != "" {
			trainNumber = l.VehicleNumber
			break
		}
	}

	legs := chosen.Legs
	if legs == nil {
		legs = []journey.Leg{}
	}
	stops := journey.CollectStopsFromLegs(legs)
	summary := chosen.Summary
	summary.AlternativeAvailable = false
	if prevETA != nil && !summary.ETA.IsZero() {
		gain := int(prevETA.Sub(summary.ETA).Minutes())
		summary.TimeGainVsCurrentRouteMinutes = &gain
	}

	adopted := journey.Journey{
		ID:               chosen.JourneyID,
		InstallID:        parent.InstallID,
		TrainNumber:      trainNumber,
		Destination:      parent.Destination,
		Filters:          parent.Filters,
		Summary:          summary,
		Legs:             legs,
		Stops:            stops,
		OriginalETA:      origETA,
		PreviousRouteETA: prevETA,
		ETagEpoch:        now.Unix(),
		ETagCounter:      1,
		CreatedAt:        now,
	}

	if err := h.store.Create(r.Context(), &adopted, []journey.Alternative{}); err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:internal-error",
			Title:  "Internal Server Error",
			Status: http.StatusInternalServerError,
		})
		return
	}

	if h.poller != nil {
		h.poller.Stop(parent.ID)
	}
	_ = h.store.Terminate(r.Context(), parent.ID)
	if h.poller != nil {
		h.poller.Start(adopted.ID)
	}

	w.Header().Set("Location", "/v1/journeys/"+adopted.ID)
	writeJSON(w, http.StatusCreated, &adopted)
}

// Delete handles DELETE /v1/journeys/{id}.
func (h *JourneysHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := h.store.Terminate(r.Context(), id)
	if errors.Is(err, journey.ErrNotFound) {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:journey-not-found",
			Title:  "Journey Not Found",
			Status: http.StatusNotFound,
			Detail: fmt.Sprintf("Journey %s does not exist or has already been terminated.", id),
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

	if h.poller != nil {
		h.poller.Stop(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func hashBody(req createRequest) string {
	b, _ := json.Marshal(req)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

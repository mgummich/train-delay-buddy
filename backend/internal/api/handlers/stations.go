package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"github.com/verspaetungsbegleiter/backend/internal/hafas"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/metrics"
	"github.com/verspaetungsbegleiter/backend/internal/problem"
)

// StationsHandler handles GET /v1/stations.
type StationsHandler struct {
	hafas *hafas.Client
	redis *redis.Client
	sf    singleflight.Group
}

func NewStationsHandler(h *hafas.Client, rdb *redis.Client) *StationsHandler {
	return &StationsHandler{hafas: h, redis: rdb}
}

type stationsResponse struct {
	Stations []journey.StationRef `json:"stations"`
}

// Search proxies GET /v1/stations?q=...&limit=... to the HAFAS sidecar with Redis caching
// and singleflight coalescing across concurrent autocomplete requests.
func (h *StationsHandler) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:malformed-request",
			Title:  "Malformed Request",
			Status: http.StatusBadRequest,
			Detail: "Query parameter 'q' must be at least 2 characters.",
		})
		return
	}

	limit := 10
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v >= 1 && v <= 50 {
			limit = v
		}
	}

	cacheKey := fmt.Sprintf("stations:%s:%d", strings.ToLower(q), limit)

	if h.redis != nil {
		if cached, err := h.redis.Get(r.Context(), cacheKey).Bytes(); err == nil {
			metrics.CacheRequestsTotal.WithLabelValues("stations", "hit").Inc()
			writeStationsPayload(w, cached)
			return
		}
		metrics.CacheRequestsTotal.WithLabelValues("stations", "miss").Inc()
	}

	ch := h.sf.DoChan(cacheKey, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
		defer cancel()
		results, fetchErr := h.hafas.SearchStations(sfCtx, q, limit)
		if fetchErr != nil {
			return nil, fetchErr
		}
		body, marshalErr := json.Marshal(stationsResponse{Stations: hafas.MapStations(results)})
		if marshalErr != nil {
			return nil, marshalErr
		}
		if h.redis != nil {
			cacheCtx, cacheCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cacheCancel()
			_ = h.redis.Set(cacheCtx, cacheKey, body, 5*time.Minute).Err()
		}
		return body, nil
	})

	var res singleflight.Result
	select {
	case <-r.Context().Done():
		return
	case res = <-ch:
	}
	if res.Err != nil {
		problem.Write(w, r, problem.Problem{
			Type:   "urn:verspbegl:error:upstream-unavailable",
			Title:  "Service Unavailable",
			Status: http.StatusServiceUnavailable,
			Detail: "Station search is temporarily unavailable.",
		})
		return
	}

	writeStationsPayload(w, res.Val.([]byte))
}

func writeStationsPayload(w http.ResponseWriter, payload []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload) // nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter
}

package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// hafasProbeCacheTTL prevents frequent Kubernetes/Compose /readyz probes from flooding
// the upstream HAFAS API while keeping Redis and Postgres checks uncached.
const hafasProbeCacheTTL = 15 * time.Second

// HealthHandler serves GET /health (liveness) and GET /readyz (readiness).
type HealthHandler struct {
	db           *pgxpool.Pool
	rdb          *redis.Client
	hafasBaseURL string
	httpClient   *http.Client

	probeMu       sync.Mutex
	lastProbeOK   bool
	lastProbeTime time.Time
}

func NewHealthHandler(db *pgxpool.Pool, rdb *redis.Client, hafasBaseURL string) *HealthHandler {
	return &HealthHandler{
		db:           db,
		rdb:          rdb,
		hafasBaseURL: hafasBaseURL,
		httpClient:   &http.Client{Timeout: 3 * time.Second},
	}
}

// Liveness handles GET /health. Always returns 200 while the process is running.
func (h *HealthHandler) Liveness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type readinessResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// Readiness handles GET /readyz. Checks Redis, Postgres, and HAFAS concurrently within 3 s.
// Returns 503 when Redis or Postgres is unreachable (HAFAS failure downgrades status to "degraded").
func (h *HealthHandler) Readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	var (
		wg         sync.WaitGroup
		redisOK    = true
		postgresOK = true
		hafasOK    = true
	)

	if h.rdb != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			redisOK = h.rdb.Ping(ctx).Err() == nil
		}()
	}

	if h.db != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.db.Exec(ctx, "SELECT 1")
			postgresOK = err == nil
		}()
	}

	if h.hafasBaseURL != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hafasOK = h.probeHAFAS(ctx)
		}()
	}

	wg.Wait()

	checks := map[string]string{
		"redis":    statusLabel(redisOK),
		"postgres": statusLabel(postgresOK),
		"hafas":    statusLabel(hafasOK),
	}
	coreDegraded := !redisOK || !postgresOK

	overall := "ok"
	if coreDegraded || !hafasOK {
		overall = "degraded"
	}

	code := http.StatusOK
	if coreDegraded {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, readinessResponse{Status: overall, Checks: checks})
}

func (h *HealthHandler) probeHAFAS(ctx context.Context) bool {
	h.probeMu.Lock()
	if h.lastProbeOK && time.Since(h.lastProbeTime) < hafasProbeCacheTTL {
		h.probeMu.Unlock()
		return true
	}
	h.probeMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		h.hafasBaseURL+"/locations?query=test&results=1&stops=true&addresses=false&poi=false", nil)
	if err != nil {
		return false
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()

	ok := resp.StatusCode < 500
	if ok {
		h.probeMu.Lock()
		h.lastProbeOK = true
		h.lastProbeTime = time.Now()
		h.probeMu.Unlock()
	}
	return ok
}

func statusLabel(ok bool) string {
	if ok {
		return "ok"
	}
	return "error"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

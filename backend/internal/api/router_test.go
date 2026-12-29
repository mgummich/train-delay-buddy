package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/verspaetungsbegleiter/backend/internal/api"
	"github.com/verspaetungsbegleiter/backend/internal/api/handlers"
	mw "github.com/verspaetungsbegleiter/backend/internal/api/middleware"
)

func TestNewRouter_HealthMetricsAndRateLimitedRoutes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	memInstall := mw.NewMemoryLimiter(mw.NewRateLimiter(60))
	memIP := mw.NewMemoryLimiter(mw.NewRateLimiter(120))

	router := api.NewRouter(api.Deps{
		Health:             handlers.NewHealthHandler(nil, nil, ""),
		Stations:           handlers.NewStationsHandler(nil, nil),
		Logger:             logger,
		CORSOrigins:        []string{"http://localhost:5173"},
		InstallRateLimiter: memInstall,
		IPRateLimiter:      memIP,
		PerInstallLimit:    60,
		PerIPLimit:         120,
	})

	// 1. /health liveness endpoint
	reqHealth := httptest.NewRequest(http.MethodGet, "/health", nil)
	recHealth := httptest.NewRecorder()
	router.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("/health: got %d, want 200", recHealth.Code)
	}

	// 2. /v1/stations short query triggers 400 validation + records http_requests_total metric
	reqStations := httptest.NewRequest(http.MethodGet, "/v1/stations?q=a", nil)
	reqStations.Header.Set("X-Install-Id", "inst-router-test")
	recStations := httptest.NewRecorder()
	router.ServeHTTP(recStations, reqStations)
	if recStations.Code != http.StatusBadRequest {
		t.Fatalf("/v1/stations?q=a: got %d, want 400", recStations.Code)
	}
	if recStations.Header().Get("X-RateLimit-Limit") == "" {
		t.Error("expected X-RateLimit-Limit header on /v1 route")
	}

	// 3. /metrics exposes registered Prometheus HTTP & domain metrics
	reqMetrics := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	recMetrics := httptest.NewRecorder()
	router.ServeHTTP(recMetrics, reqMetrics)
	if recMetrics.Code != http.StatusOK {
		t.Fatalf("/metrics: got %d, want 200", recMetrics.Code)
	}
	body := recMetrics.Body.String()
	if !strings.Contains(body, "http_requests_total") || !strings.Contains(body, "http_request_duration_seconds") {
		t.Errorf("/metrics missing HTTP request metrics; got snippet: %.200s", body)
	}
}

package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/verspaetungsbegleiter/backend/internal/api/handlers"
	"github.com/verspaetungsbegleiter/backend/internal/api/openapitest"
)

func TestLiveness_Returns200(t *testing.T) {
	h := handlers.NewHealthHandler(nil, nil, "")
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()

	v := openapitest.New(t)
	v.Wrap(http.HandlerFunc(h.Liveness)).ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200", rr.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("body.status: got %q, want %q", body["status"], "ok")
	}
}

func TestLiveness_ContentType(t *testing.T) {
	h := handlers.NewHealthHandler(nil, nil, "")
	rr := httptest.NewRecorder()
	h.Liveness(rr, httptest.NewRequest(http.MethodGet, "/health", nil))

	ct := rr.Header().Get("Content-Type")
	if ct != "application/json" {
		t.Errorf("Content-Type: got %q, want %q", ct, "application/json")
	}
}

func TestReadiness_CachesHealthyHAFASProbe(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	h := handlers.NewHealthHandler(nil, nil, srv.URL)
	v := openapitest.New(t)

	for range 3 {
		rr := httptest.NewRecorder()
		v.Wrap(http.HandlerFunc(h.Readiness)).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rr.Code)
		}
	}
	if hits != 1 {
		t.Errorf("expected healthy HAFAS probe cached across burst (1 upstream hit), got %d", hits)
	}
}

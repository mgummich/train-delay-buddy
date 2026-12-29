package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/verspaetungsbegleiter/backend/internal/config"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

// TestServerWriteTimeout_AllowsSlowHandler is a regression test for the
// `WriteTimeout: 20s` bug that caused nginx 502 ("upstream prematurely closed
// connection") when hub search exceeded 20s.
func TestServerWriteTimeout_AllowsSlowHandler(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow timeout test")
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(25 * time.Second):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ReadTimeout = ServerReadTimeout
	srv.Config.WriteTimeout = ServerWriteTimeout
	srv.Config.IdleTimeout = ServerIdleTimeout
	srv.Start()
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), ServerWriteTimeout+5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	client := &http.Client{Timeout: ServerWriteTimeout + 5*time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v (server killed conn mid-write?)", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != `{"ok":true}` {
		t.Errorf("body = %q", string(body))
	}
}

func TestServerWriteTimeout_ConstantBound(t *testing.T) {
	const minBudget = 60 * time.Second
	if ServerWriteTimeout < minBudget {
		t.Errorf("ServerWriteTimeout = %s, must be >= %s to cover hub-search worst case",
			ServerWriteTimeout, minBudget)
	}
}

func TestNewLoggerAndBuildLimiters_InMemoryFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	for _, lvl := range []string{"DEBUG", "INFO", "WARN", "ERROR"} {
		if NewLogger(lvl) == nil {
			t.Fatalf("NewLogger(%q) returned nil", lvl)
		}
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	installLim, ipLim := BuildLimiters(ctx, nil, config.Config{
		RateLimitPerInstall: 10,
		RateLimitPerIP:      20,
	}, logger)
	if ok, _ := installLim.Allow(ctx, "inst-1"); !ok {
		t.Error("expected initial in-memory install limiter request allowed")
	}
	if ok, _ := ipLim.Allow(ctx, "127.0.0.1"); !ok {
		t.Error("expected initial in-memory IP limiter request allowed")
	}
}

type noopActiveStore struct {
	journey.Store
	active []journey.Journey
}

func (s noopActiveStore) GetActive(_ context.Context, _ int) ([]journey.Journey, error) {
	return s.active, nil
}
func (s noopActiveStore) Get(_ context.Context, _ string) (*journey.Journey, error) {
	return nil, journey.ErrNotFound
}

func TestBootRecovery_EmptyActiveJourneys(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool := journey.NewWorkerPool(1, 4)
	defer pool.Shutdown()

	pm := journey.NewPollerManager(ctx, noopActiveStore{}, nil, nil, nil, pool, time.Second, 6, logger)
	if err := BootRecovery(ctx, noopActiveStore{}, pm, nil, 6, logger); err != nil {
		t.Fatalf("BootRecovery empty: %v", err)
	}
	if pm.ActiveCount() != 0 {
		t.Errorf("ActiveCount = %d, want 0", pm.ActiveCount())
	}
}

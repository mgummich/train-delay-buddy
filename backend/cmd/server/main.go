package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // embed timezone data for Europe/Berlin

	"golang.org/x/sync/errgroup"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/api"
	"github.com/verspaetungsbegleiter/backend/internal/api/handlers"
	mw "github.com/verspaetungsbegleiter/backend/internal/api/middleware"
	"github.com/verspaetungsbegleiter/backend/internal/config"
	"github.com/verspaetungsbegleiter/backend/internal/hafas"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
	_ "github.com/verspaetungsbegleiter/backend/internal/metrics" // register Prometheus metrics
	"github.com/verspaetungsbegleiter/backend/internal/migrate"
	"github.com/verspaetungsbegleiter/backend/internal/routing"
)

// HTTP server timeouts. WriteTimeout must exceed the worst-case search budget
// (parallel hub scan can exceed 30s under upstream stress). Premature writes
// surface as nginx 502 (upstream prematurely closed connection).
const (
	serverReadTimeout  = 15 * time.Second
	serverWriteTimeout = 90 * time.Second
	serverIdleTimeout  = 60 * time.Second
)

func main() {
	cfg := config.Load()
	logger := newLogger(cfg.LogLevel)

	// Server lifetime context — cancelled on shutdown to stop all goroutines.
	serverCtx, serverCancel := context.WithCancel(context.Background())
	defer serverCancel()

	rdb, err := connectRedis(cfg.RedisURL)
	if err != nil {
		logger.Error("redis connect failed", "error", err)
		os.Exit(1)
	}
	defer rdb.Close()

	db, err := connectDB(context.Background(), cfg)
	if err != nil {
		logger.Error("postgres connect failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer migrateCancel()
	if err := migrate.Run(migrateCtx, db, cfg.MigrationsDir); err != nil {
		logger.Error("migration failed", "error", err)
		os.Exit(1)
	}
	logger.Info("migrations complete")

	hafasClient := hafas.NewClient(cfg, rdb)
	coalescer := &hafas.Coalescer{}
	store := journey.NewStore(db, rdb, cfg.JourneyTTLHours, cfg.DBWriteTimeout, logger)
	engine := routing.NewBFSEngine(hafasClient)

	// Functional injection — closures break the journey ← routing ← hafas ← journey cycle.
	fetchUpdates := buildFetchUpdatesFn(hafasClient, coalescer)
	recomputeAlts := buildRecomputeAltsFn(engine)

	pool := journey.NewWorkerPool(cfg.HAFASWorkerPoolSize, cfg.HAFASQueueDepth)
	pollerManager := journey.NewPollerManager(
		serverCtx, store,
		fetchUpdates, recomputeAlts, hafasClient.CircuitState,
		pool,
		30*time.Second, cfg.JourneyTTLHours, logger,
	)

	if err := bootRecovery(serverCtx, store, pollerManager, cfg.JourneyTTLHours, logger); err != nil {
		logger.Warn("boot recovery partial failure", "error", err)
	}

	installLimiter, ipLimiter := buildLimiters(serverCtx, rdb, cfg, logger)
	go gcJob(serverCtx, db, cfg.JourneyTTLHours, logger)

	router := api.NewRouter(api.Deps{
		Health:             handlers.NewHealthHandler(db, rdb, cfg.HAFASBaseURL),
		Stations:           handlers.NewStationsHandler(hafasClient, rdb),
		Trains:             handlers.NewTrainsHandler(hafasClient),
		Journeys:           handlers.NewJourneysHandler(store, engine, pollerManager, cfg.MaxActiveJourneys),
		Summary:            handlers.NewSummaryHandler(store),
		Legs:               handlers.NewLegsHandler(store),
		Alternatives:       handlers.NewAlternativesHandler(store, engine, 4*cfg.HAFASRequestTimeout, serverCtx).WithWorkerPool(pool),
		Store:              store,
		Logger:             logger,
		CORSOrigins:        cfg.CORSAllowedOrigins,
		InstallRateLimiter: installLimiter,
		IPRateLimiter:      ipLimiter,
		PerInstallLimit:    cfg.RateLimitPerInstall,
		PerIPLimit:         cfg.RateLimitPerIP,
	})

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      router,
		ReadTimeout:  serverReadTimeout,
		WriteTimeout: serverWriteTimeout,
		IdleTimeout:  serverIdleTimeout,
	}

	done := make(chan struct{})
	go func() {
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)
		sig := <-quit
		logger.Info("shutdown signal received", "signal", sig)

		httpCtx, httpCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer httpCancel()
		srv.Shutdown(httpCtx)
		serverCancel()
		pool.Shutdown()

		logger.Info("shutdown complete")
		close(done)
	}()

	logger.Info("server starting", "port", cfg.Port)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("server error", "error", err)
		os.Exit(1)
	}
	<-done
}

// buildFetchUpdatesFn returns a FetchTripUpdatesFn that queries HAFAS concurrently via the coalescer.
func buildFetchUpdatesFn(h *hafas.Client, c *hafas.Coalescer) journey.FetchTripUpdatesFn {
	return func(ctx context.Context, legs []journey.Leg) map[string]journey.TripUpdate {
		var tripIDs []string
		seen := make(map[string]bool)
		for _, leg := range legs {
			if leg.TripID == "" || leg.IsWalkingSegment || seen[leg.TripID] {
				continue
			}
			seen[leg.TripID] = true
			tripIDs = append(tripIDs, leg.TripID)
		}

		var (
			mu      sync.Mutex
			updates = make(map[string]journey.TripUpdate, len(tripIDs))
		)
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(4)
		for _, tripID := range tripIDs {
			tripID := tripID
			g.Go(func() error {
				v, err := c.Do(tripID, func() (any, error) {
					fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(gctx), 15*time.Second)
					defer cancel()
					return h.GetTrip(fetchCtx, tripID)
				})
				if err != nil || v == nil {
					return nil
				}
				hafasTrip, ok := v.(*hafas.HAFASTrip)
				if !ok || hafasTrip == nil {
					return nil
				}
				update := journey.TripUpdate{Stopovers: make([]journey.StopoverUpdate, 0, len(hafasTrip.Stopovers))}
				for _, s := range hafasTrip.Stopovers {
					su := journey.StopoverUpdate{
						StationID:          s.Stop.ID,
						ActualArrival:      s.Arrival,
						ArrivalDelaySecs:   s.ArrivalDelay,
						ArrivalPlatform:    s.ArrivalPlatform,
						ActualDeparture:    s.Departure,
						DepartureDelaySecs: s.DepartureDelay,
						DeparturePlatform:  s.DeparturePlatform,
					}
					if s.Cancelled {
						b := true
						su.Cancelled = &b
					}
					update.Stopovers = append(update.Stopovers, su)
				}
				mu.Lock()
				updates[tripID] = update
				mu.Unlock()
				return nil
			})
		}
		_ = g.Wait()
		return updates
	}
}

// buildRecomputeAltsFn returns a RecomputeAlternativesFn that calls the routing engine.
func buildRecomputeAltsFn(e routing.Engine) journey.RecomputeAlternativesFn {
	return func(ctx context.Context, j *journey.Journey) []journey.Alternative {
		result, err := e.Route(ctx, routing.RoutingRequest{
			TrainNumber:    j.TrainNumber,
			ToStationID:    j.Destination.ID,
			ToStationName:  j.Destination.Name,
			DepartureAfter: time.Now(),
			Filters:        j.Filters,
			InstallID:      j.InstallID,
			AllowRecovery:  j.Summary.Status == journey.StatusFailed,
		})
		if err != nil {
			return nil
		}
		return result.Alternatives
	}
}

// bootRecovery rehydrates Redis and restarts pollers with a staggered start.
func bootRecovery(ctx context.Context, store *journey.RedisPostgresStore, pm *journey.PollerManager, ttlHours int, logger *slog.Logger) error {
	active, err := store.GetActive(ctx, ttlHours)
	if err != nil {
		return err
	}
	if len(active) == 0 {
		logger.Info("boot recovery: no active journeys")
		return nil
	}
	logger.Info("boot recovery: rehydrating journeys", "count", len(active))

	// Spread poller launches over 10s to avoid a HAFAS burst on restart.
	delay := time.Duration(10000/len(active)) * time.Millisecond

	for _, j := range active {
		pm.Start(j.ID)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	logger.Info("boot recovery complete", "restarted", len(active))
	return nil
}

// gcJob deletes terminated or stale journeys every 30 minutes using the configured TTL.
func gcJob(ctx context.Context, db *pgxpool.Pool, ttlHours int, logger *slog.Logger) {
	if ttlHours <= 0 {
		ttlHours = 6
	}
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			res, err := db.Exec(ctx, `
				WITH to_delete AS (
					SELECT id FROM journeys
					WHERE (terminated_at IS NOT NULL OR created_at < now() - $1 * interval '1 hour')
					FOR UPDATE SKIP LOCKED
				)
				DELETE FROM journeys WHERE id IN (SELECT id FROM to_delete)
			`, ttlHours)
			if err != nil {
				logger.Warn("GC job error", "error", err)
				continue
			}
			if n := res.RowsAffected(); n > 0 {
				logger.Info("GC job complete", "deleted", n)
			}
		}
	}
}

// buildLimiters picks the rate-limit backend: Valkey/Redis when available
// (correct across multiple backend instances) or in-memory otherwise
// (single-instance dev/test). In-memory limiters are paired with a background
// cleanup goroutine that evicts entries idle for 2 minutes.
func buildLimiters(ctx context.Context, rdb *redis.Client, cfg config.Config, logger *slog.Logger) (mw.Limiter, mw.Limiter) {
	if rdb != nil {
		logger.Info("rate-limit backend: valkey/redis",
			"perInstall", cfg.RateLimitPerInstall, "perIP", cfg.RateLimitPerIP)
		return mw.NewRedisLimiter(rdb, cfg.RateLimitPerInstall, "rl:install"),
			mw.NewRedisLimiter(rdb, cfg.RateLimitPerIP, "rl:ip")
	}

	logger.Info("rate-limit backend: in-memory (single-instance only)")
	installRL := mw.NewRateLimiter(cfg.RateLimitPerInstall)
	ipRL := mw.NewRateLimiter(cfg.RateLimitPerIP)
	go rateLimiterCleanup(ctx, installRL, ipRL)
	return mw.NewMemoryLimiter(installRL), mw.NewMemoryLimiter(ipRL)
}

func rateLimiterCleanup(ctx context.Context, limiters ...*mw.RateLimiter) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, rl := range limiters {
				rl.Cleanup(2 * time.Minute)
			}
		}
	}
}

func connectRedis(rawURL string) (*redis.Client, error) {
	opt, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, err
	}
	c := redis.NewClient(opt)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c, c.Ping(ctx).Err()
}

func connectDB(ctx context.Context, cfg config.Config) (*pgxpool.Pool, error) {
	pcfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	pcfg.MaxConns = cfg.DBMaxOpenConns
	pcfg.MinConns = cfg.DBMinConns
	db, err := pgxpool.NewWithConfig(ctx, pcfg)
	if err != nil {
		return nil, err
	}
	ctx2, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.Ping(ctx2); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch strings.ToUpper(level) {
	case "DEBUG":
		l = slog.LevelDebug
	case "WARN":
		l = slog.LevelWarn
	case "ERROR":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

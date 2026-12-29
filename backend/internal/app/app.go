package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/api"
	"github.com/verspaetungsbegleiter/backend/internal/api/handlers"
	mw "github.com/verspaetungsbegleiter/backend/internal/api/middleware"
	"github.com/verspaetungsbegleiter/backend/internal/config"
	"github.com/verspaetungsbegleiter/backend/internal/hafas"
	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/migrate"
	"github.com/verspaetungsbegleiter/backend/internal/routing"
)

// HTTP server timeouts. WriteTimeout must exceed the worst-case search budget
// (parallel hub scan can exceed 30s under upstream stress). Premature writes
// surface as nginx 502 (upstream prematurely closed connection).
const (
	ServerReadTimeout  = 15 * time.Second
	ServerWriteTimeout = 90 * time.Second
	ServerIdleTimeout  = 60 * time.Second
)

// Run connects backing services, applies migrations, starts background pollers,
// and serves HTTP until ctx is cancelled.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	serverCtx, serverCancel := context.WithCancel(context.WithoutCancel(ctx))
	defer serverCancel()

	rdb, err := connectRedis(ctx, cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("redis connect failed: %w", err)
	}
	defer rdb.Close()

	db, err := connectDB(ctx, cfg)
	if err != nil {
		return fmt.Errorf("postgres connect failed: %w", err)
	}
	defer db.Close()

	migrateCtx, migrateCancel := context.WithTimeout(ctx, 30*time.Second)
	defer migrateCancel()
	if err := migrate.Run(migrateCtx, db, cfg.MigrationsDir); err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}
	logger.Info("migrations complete")

	hafasClient := hafas.NewClient(cfg, rdb)
	coalescer := &hafas.Coalescer{}
	store := journey.NewStore(db, rdb, cfg.JourneyTTLHours, cfg.DBWriteTimeout, logger)
	engine := routing.NewBFSEngine(hafasClient)

	fetchUpdates := buildFetchUpdatesFn(hafasClient, coalescer)
	recomputeAlts := buildRecomputeAltsFn(engine)

	const pollInterval = 30 * time.Second
	leaseCoord := journey.NewValkeyLeaseCoordinator(rdb, "", 3*pollInterval)

	pool := journey.NewWorkerPool(cfg.HAFASWorkerPoolSize, cfg.HAFASQueueDepth)
	pollerManager := journey.NewPollerManager(
		serverCtx, store,
		fetchUpdates, recomputeAlts, hafasClient.CircuitState,
		pool,
		pollInterval, cfg.JourneyTTLHours, logger,
	).WithLeaseCoordinator(leaseCoord)
	logger.Info("distributed poller lease coordinator enabled", "instanceId", leaseCoord.InstanceID())

	if err := BootRecovery(serverCtx, store, pollerManager, leaseCoord, cfg.JourneyTTLHours, logger); err != nil {
		logger.Warn("boot recovery partial failure", "error", err)
	}
	pollerManager.StartReconciler(pollInterval)

	installLimiter, ipLimiter := BuildLimiters(serverCtx, rdb, cfg, logger)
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
		ReadTimeout:  ServerReadTimeout,
		WriteTimeout: ServerWriteTimeout,
		IdleTimeout:  ServerIdleTimeout,
	}

	done := make(chan struct{})
	shutdownBaseCtx := context.WithoutCancel(ctx)
	go func() {
		<-ctx.Done()
		logger.Info("shutdown signal received")

		httpCtx, httpCancel := context.WithTimeout(shutdownBaseCtx, 15*time.Second)
		defer httpCancel()
		_ = srv.Shutdown(httpCtx)

		releaseCtx, releaseCancel := context.WithTimeout(shutdownBaseCtx, 3*time.Second)
		defer releaseCancel()
		pollerManager.Shutdown(releaseCtx)

		serverCancel()
		pool.Shutdown()

		logger.Info("shutdown complete")
		close(done)
	}()

	logger.Info("server starting", "port", cfg.Port)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}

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

func buildRecomputeAltsFn(e routing.Engine) journey.RecomputeAlternativesFn {
	return func(ctx context.Context, j *journey.Journey) []journey.Alternative {
		now := time.Now()
		trainNum, fromID, onTrain := journey.ActiveLegContext(j, now)
		result, err := e.Route(ctx, routing.RoutingRequest{
			TrainNumber:      trainNum,
			FromStationID:    fromID,
			ToStationID:      j.Destination.ID,
			ToStationName:    j.Destination.Name,
			DepartureAfter:   now,
			Filters:          j.Filters,
			InstallID:        j.InstallID,
			IAmOnThisTrain:   &onTrain,
			AllowRecovery:    j.Summary.Status == journey.StatusFailed,
			FallbackOriginal: j,
		})
		if err != nil {
			return nil
		}
		return result.Alternatives
	}
}

// BootRecovery scans active journeys on startup, claims unleased journeys, and staggers poller launches.
func BootRecovery(
	ctx context.Context,
	store journey.Store,
	pm *journey.PollerManager,
	leaser journey.LeaseCoordinator,
	ttlHours int,
	logger *slog.Logger,
) error {
	active, err := store.GetActive(ctx, ttlHours)
	if err != nil {
		return err
	}
	if len(active) == 0 {
		logger.Info("boot recovery: no active journeys")
		return nil
	}
	logger.Info("boot recovery: scanning active journeys", "count", len(active))

	delay := 10 * time.Second / time.Duration(len(active))
	claimed := 0

	for _, j := range active {
		if leaser != nil {
			ok, err := leaser.Acquire(ctx, j.ID)
			if err != nil || !ok {
				continue
			}
		}
		pm.Start(j.ID)
		claimed++
		if delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	logger.Info("boot recovery complete", "claimed", claimed, "totalActive", len(active))
	return nil
}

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

// BuildLimiters selects Valkey/Redis rate limiters when rdb is non-nil, or in-memory limiters otherwise.
func BuildLimiters(ctx context.Context, rdb *redis.Client, cfg config.Config, logger *slog.Logger) (mw.Limiter, mw.Limiter) {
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

func connectRedis(ctx context.Context, rawURL string) (*redis.Client, error) {
	opt, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, err
	}
	c := redis.NewClient(opt)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c, c.Ping(pingCtx).Err()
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

// NewLogger constructs a structured JSON slog.Logger for the configured level.
func NewLogger(level string) *slog.Logger {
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

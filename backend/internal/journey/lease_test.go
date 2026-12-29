package journey_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
)

func runLeaseContractSuite(t *testing.T, rdb *redis.Client) {
	t.Helper()
	ctx := context.Background()
	jID := journey.NewID()

	repA := journey.NewValkeyLeaseCoordinator(rdb, "replica-a", 80*time.Millisecond)
	repB := journey.NewValkeyLeaseCoordinator(rdb, "replica-b", 80*time.Millisecond)

	if repA.InstanceID() != "replica-a" || repB.InstanceID() != "replica-b" {
		t.Fatalf("unexpected instance IDs: %q, %q", repA.InstanceID(), repB.InstanceID())
	}

	// 1. Replica A claims unowned lease.
	ok, err := repA.Acquire(ctx, jID)
	if err != nil || !ok {
		t.Fatalf("repA initial Acquire: ok=%v err=%v", ok, err)
	}

	// 2. Replica B is rejected while Replica A holds the lease.
	ok, err = repB.Acquire(ctx, jID)
	if err != nil || ok {
		t.Fatalf("repB contending Acquire: got ok=%v err=%v, want (false, nil)", ok, err)
	}

	// 3. Replica B calling Release must NOT delete Replica A's lease.
	if err := repB.Release(ctx, jID); err != nil {
		t.Fatalf("repB Release: %v", err)
	}
	ok, err = repB.Acquire(ctx, jID)
	if err != nil || ok {
		t.Fatalf("repB Acquire after non-owner Release: got ok=%v err=%v, want (false, nil)", ok, err)
	}

	// 4. Replica A renews its own lease without self-lockout.
	ok, err = repA.Acquire(ctx, jID)
	if err != nil || !ok {
		t.Fatalf("repA renew Acquire: ok=%v err=%v", ok, err)
	}

	// 5. Explicit Release by owner allows immediate peer takeover.
	if err := repA.Release(ctx, jID); err != nil {
		t.Fatalf("repA Release: %v", err)
	}
	ok, err = repB.Acquire(ctx, jID)
	if err != nil || !ok {
		t.Fatalf("repB Acquire after owner Release: ok=%v err=%v", ok, err)
	}

	// 6. Crash simulation: stop renewing on repB and verify repA claims after TTL expiry.
	time.Sleep(100 * time.Millisecond)
	ok, err = repA.Acquire(ctx, jID)
	if err != nil || !ok {
		t.Fatalf("repA Acquire after repB TTL expiry: ok=%v err=%v", ok, err)
	}
	_ = repA.Release(ctx, jID)
}

func TestValkeyLeaseCoordinator_InMemoryContract(t *testing.T) {
	mr := newMemRedis()
	rdb := mr.Client(t)
	runLeaseContractSuite(t, rdb)

	// Verify auto-generated InstanceID fallback.
	auto := journey.NewValkeyLeaseCoordinator(rdb, "", 0)
	if auto.InstanceID() == "" {
		t.Error("expected non-empty auto-generated InstanceID")
	}
}

func TestValkeyLeaseCoordinator_LiveValkey(t *testing.T) {
	valkeyURL := os.Getenv("TEST_VALKEY_URL")
	if valkeyURL == "" {
		t.Skip("TEST_VALKEY_URL not set; skipping live Valkey lease test")
	}
	opt, err := redis.ParseURL(valkeyURL)
	if err != nil {
		t.Fatalf("redis.ParseURL: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })

	runLeaseContractSuite(t, rdb)
}

func TestPollerManager_MultiReplicaExclusivePollingAndFailover(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mr := newMemRedis()
	rdb := mr.Client(t)
	db := newMemDBPool()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := journey.NewStore(db, rdb, 6, 2*time.Second, logger)

	now := time.Now().UTC()
	arr := now.Add(90 * time.Minute)
	activeJourney := &journey.Journey{
		ID:          journey.NewID(),
		InstallID:   "inst-multi-replica",
		TrainNumber: "ICE 600",
		Destination: journey.StationRef{ID: "8011160", Name: "Berlin Hbf"},
		Filters:     journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		Summary: journey.Summary{
			ETA:            arr,
			Status:         journey.StatusOK,
			DataConfidence: journey.DataConfidenceHigh,
			DataFetchedAt:  now,
			LastUpdatedAt:  now,
		},
		Legs: []journey.Leg{{
			LegID:                "leg-1",
			VehicleNumber:        "ICE 600",
			LineName:             "ICE 600",
			DepartureTimePlanned: now.Add(-10 * time.Minute),
			ArrivalTimePlanned:   arr,
			Status:               journey.LegStatusRunning,
			TripID:               "trip-600",
			Stops: []journey.Stop{
				{StationID: "8000105", StationName: "Frankfurt Hbf", ArrivalTimePlanned: now},
				{StationID: "8011160", StationName: "Berlin Hbf", ArrivalTimePlanned: arr},
			},
		}},
		ETagEpoch:   now.Unix(),
		ETagCounter: 1,
		CreatedAt:   now,
	}
	if err := store.Create(ctx, activeJourney, nil); err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	var pollsA, pollsB atomic.Int32
	poolA := journey.NewWorkerPool(2, 16)
	t.Cleanup(poolA.Shutdown)
	poolB := journey.NewWorkerPool(2, 16)
	t.Cleanup(poolB.Shutdown)

	noopRecompute := func(_ context.Context, _ *journey.Journey) []journey.Alternative { return nil }

	pmA := journey.NewPollerManager(
		ctx, store,
		func(_ context.Context, _ []journey.Leg) map[string]journey.TripUpdate {
			pollsA.Add(1)
			return nil
		},
		noopRecompute, nil, poolA, 12*time.Millisecond, 6, logger,
	).WithLeaseCoordinator(journey.NewValkeyLeaseCoordinator(rdb, "replica-A", 120*time.Millisecond))

	pmB := journey.NewPollerManager(
		ctx, store,
		func(_ context.Context, _ []journey.Leg) map[string]journey.TripUpdate {
			pollsB.Add(1)
			return nil
		},
		noopRecompute, nil, poolB, 12*time.Millisecond, 6, logger,
	).WithLeaseCoordinator(journey.NewValkeyLeaseCoordinator(rdb, "replica-B", 120*time.Millisecond))

	// 1. Both replicas start against the same journey simultaneously (dual boot simulation).
	pmA.Start(activeJourney.ID)
	pmB.Start(activeJourney.ID)

	// Wait for at least 3 ticks and verify exclusive single-replica ownership.
	deadline := time.Now().Add(500 * time.Millisecond)
	for (pollsA.Load()+pollsB.Load() < 3 || pmA.ActiveCount()+pmB.ActiveCount() != 1) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	if totalActive := pmA.ActiveCount() + pmB.ActiveCount(); totalActive != 1 {
		t.Fatalf("expected exactly 1 replica polling across cluster, got A=%d B=%d", pmA.ActiveCount(), pmB.ActiveCount())
	}
	if pollsA.Load() > 0 && pollsB.Load() > 0 {
		t.Fatalf("duplicate HAFAS polling detected! pollsA=%d pollsB=%d", pollsA.Load(), pollsB.Load())
	}

	// Identify current owner and standby peer.
	owner, peer := pmA, pmB
	peerPolls := &pollsB
	if pmB.ActiveCount() == 1 {
		owner, peer = pmB, pmA
		peerPolls = &pollsA
	}

	// 2. While owner is healthy, peer ReconcileOnce must NOT adopt the leased journey.
	if adopted := peer.ReconcileOnce(ctx); adopted != 0 {
		t.Fatalf("expected peer ReconcileOnce to adopt 0 journeys while owner holds lease, got %d", adopted)
	}

	// 3. Rolling shutdown of owner releases lease immediately; peer ReconcileOnce takes over seamlessly.
	owner.Shutdown(ctx)
	if owner.ActiveCount() != 0 {
		t.Fatalf("expected owner ActiveCount=0 after Shutdown, got %d", owner.ActiveCount())
	}

	if adopted := peer.ReconcileOnce(ctx); adopted != 1 {
		t.Fatalf("expected peer ReconcileOnce to adopt 1 orphaned journey after owner Shutdown, got %d", adopted)
	}

	deadline = time.Now().Add(500 * time.Millisecond)
	for peerPolls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if peerPolls.Load() < 2 {
		t.Fatalf("expected surviving peer replica to take over HAFAS polling, got %d polls", peerPolls.Load())
	}

	peer.Shutdown(ctx)
}

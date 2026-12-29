package journey

import (
	"context"
	"os"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/reqid"
)

// LeaseCoordinator coordinates exclusive per-journey polling ownership across
// multiple stateless backend replicas so each active journey is polled against
// HAFAS by at most one instance at a time.
type LeaseCoordinator interface {
	// Acquire claims an unheld lease or renews the lease already held by this instance.
	// Returns (true, nil) when this instance holds ownership, (false, nil) when another
	// live replica owns the lease, or (false, err) on coordination backend errors.
	Acquire(ctx context.Context, journeyID string) (bool, error)

	// Release deletes the lease only if it is currently owned by this instance.
	Release(ctx context.Context, journeyID string) error

	// InstanceID returns this coordinator's unique replica identifier.
	InstanceID() string
}

// acquireOrRenewLeaseScript atomically claims an unowned lease or extends the TTL
// when the caller already owns it, preventing both duplicate polling and self-lockout.
var acquireOrRenewLeaseScript = redis.NewScript(`
local cur = redis.call('GET', KEYS[1])
if not cur then
  redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
  return 1
end
if cur == ARGV[1] then
  redis.call('PEXPIRE', KEYS[1], ARGV[2])
  return 1
end
return 0
`)

// releaseLeaseScript atomically deletes the lease key only when still owned by ARGV[1],
// guaranteeing a slow replica never deletes a lease already failed over to a peer.
var releaseLeaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`)

func pollLeaseKey(journeyID string) string { return "poll:lease:" + journeyID }

// ValkeyLeaseCoordinator implements LeaseCoordinator backed by Valkey/Redis.
type ValkeyLeaseCoordinator struct {
	rdb        *redis.Client
	instanceID string
	ttlMillis  int64
}

// NewValkeyLeaseCoordinator creates a Valkey-backed LeaseCoordinator.
// If instanceID is empty, a unique "<hostname>-<random>" identifier is generated.
func NewValkeyLeaseCoordinator(rdb *redis.Client, instanceID string, leaseTTL time.Duration) *ValkeyLeaseCoordinator {
	if instanceID == "" {
		host, err := os.Hostname()
		if err != nil || host == "" {
			host = "replica"
		}
		instanceID = host + "-" + reqid.New()
	}
	ms := leaseTTL.Milliseconds()
	if ms <= 0 {
		ms = (90 * time.Second).Milliseconds()
	}
	return &ValkeyLeaseCoordinator{
		rdb:        rdb,
		instanceID: instanceID,
		ttlMillis:  ms,
	}
}

func (c *ValkeyLeaseCoordinator) InstanceID() string { return c.instanceID }

func (c *ValkeyLeaseCoordinator) Acquire(ctx context.Context, journeyID string) (bool, error) {
	if c == nil || c.rdb == nil {
		return true, nil
	}
	n, err := acquireOrRenewLeaseScript.Run(
		ctx, c.rdb,
		[]string{pollLeaseKey(journeyID)},
		c.instanceID, c.ttlMillis,
	).Int64()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (c *ValkeyLeaseCoordinator) Release(ctx context.Context, journeyID string) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return releaseLeaseScript.Run(
		ctx, c.rdb,
		[]string{pollLeaseKey(journeyID)},
		c.instanceID,
	).Err()
}

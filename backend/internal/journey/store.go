package journey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/metrics"
)

// ErrNotFound is returned when a journey ID does not exist or has expired.
var ErrNotFound = errors.New("journey not found")

// ErrTerminated is returned when attempting to act on an already-terminated journey.
var ErrTerminated = errors.New("journey already terminated")

// IdempotencyEntry caches a journey-creation response for Idempotency-Key replay.
type IdempotencyEntry struct {
	JourneyID    string `json:"journeyId"`
	BodyHash     string `json:"bodyHash"`
	StatusCode   int    `json:"statusCode"`
	ResponseBody []byte `json:"responseBody"`
}

// AltsRecord wraps the alternatives list with its own ETag counter.
type AltsRecord struct {
	Counter int           `json:"counter"`
	Items   []Alternative `json:"items"`
}

// journeyCacheEntry is the Redis wire format for a Journey.
// It includes fields that are json:"-" on Journey (excluded from the public API).
type journeyCacheEntry struct {
	Journey
	CacheInstallID        string     `json:"_installId"`
	CacheOriginalETA      *time.Time `json:"_originalEta,omitempty"`
	CachePreviousRouteETA *time.Time `json:"_previousRouteEta,omitempty"`
	CacheETagEpoch        int64      `json:"_etagEpoch"`
	CacheETagCounter      int        `json:"_etagCounter"`
	CacheCreatedAt        time.Time  `json:"_createdAt"`
	CacheTerminatedAt     *time.Time `json:"_terminatedAt,omitempty"`
	CacheLastPolledAt     *time.Time `json:"_lastPolledAt,omitempty"`
}

func newCacheEntry(j *Journey) journeyCacheEntry {
	return journeyCacheEntry{
		Journey:               *j,
		CacheInstallID:        j.InstallID,
		CacheOriginalETA:      j.OriginalETA,
		CachePreviousRouteETA: j.PreviousRouteETA,
		CacheETagEpoch:        j.ETagEpoch,
		CacheETagCounter:      j.ETagCounter,
		CacheCreatedAt:        j.CreatedAt,
		CacheTerminatedAt:     j.TerminatedAt,
		CacheLastPolledAt:     j.LastPolledAt,
	}
}

func (e journeyCacheEntry) toJourney() *Journey {
	j := e.Journey
	j.InstallID = e.CacheInstallID
	j.OriginalETA = e.CacheOriginalETA
	j.PreviousRouteETA = e.CachePreviousRouteETA
	j.ETagEpoch = e.CacheETagEpoch
	j.ETagCounter = e.CacheETagCounter
	j.CreatedAt = e.CacheCreatedAt
	j.TerminatedAt = e.CacheTerminatedAt
	j.LastPolledAt = e.CacheLastPolledAt
	return &j
}

// DBPool abstracts the pgxpool.Pool query surface so RedisPostgresStore is unit-testable
// without a live Postgres daemon while remaining zero-overhead against *pgxpool.Pool.
type DBPool interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// FilterUpdater is implemented by stores capable of persisting in-place filter edits.
type FilterUpdater interface {
	UpdateFilters(ctx context.Context, base *Journey, filters Filters) (*Journey, error)
}

// Store is the persistence interface used by handlers and the poller.
type Store interface {
	// Create writes the journey and its initial alternatives (write-through: Postgres then Redis).
	Create(ctx context.Context, j *Journey, alts []Alternative) error
	// Get reads a journey by ID (Redis first, falls back to Postgres).
	Get(ctx context.Context, id string) (*Journey, error)
	// GetAlternatives returns the current alternatives list and its ETag.
	GetAlternatives(ctx context.Context, id string) ([]Alternative, string, error)
	// UpdateState writes a state change (write-through). base is the last-known journey
	// (caller already holds it), which lets the implementation update Redis without an
	// extra round-trip Get. updateLegs must be true when platform or cancellation data changed.
	UpdateState(ctx context.Context, base *Journey, summary Summary, legs []Leg, updateLegs bool) error
	// UpdateAlternatives replaces the alternatives list and increments the alts ETag counter.
	UpdateAlternatives(ctx context.Context, id string, alts []Alternative) error
	// Terminate sets terminated_at and evicts the journey from Redis.
	Terminate(ctx context.Context, id string) error
	// GetActive returns all journeys active within the last ttlHours hours (for boot recovery).
	GetActive(ctx context.Context, ttlHours int) ([]Journey, error)
	// CountActive returns the number of non-terminated journeys (for capacity check).
	CountActive(ctx context.Context) (int, error)
	// GetIdempotency retrieves a cached idempotency entry.
	GetIdempotency(ctx context.Context, key string) (*IdempotencyEntry, error)
	// SetIdempotency stores an idempotency entry with a 10-minute TTL.
	SetIdempotency(ctx context.Context, key string, entry IdempotencyEntry) error
}

// RedisPostgresStore is the production Store implementation.
type RedisPostgresStore struct {
	db       DBPool
	rdb      *redis.Client
	ttl      time.Duration
	writeTTL time.Duration
	log      *slog.Logger
}

// NewStore creates a RedisPostgresStore with the given dependencies.
func NewStore(db DBPool, rdb *redis.Client, ttlHours int, writeTimeout time.Duration, log *slog.Logger) *RedisPostgresStore {
	if log == nil {
		log = slog.Default()
	}
	return &RedisPostgresStore{
		db:       db,
		rdb:      rdb,
		ttl:      time.Duration(ttlHours) * time.Hour,
		writeTTL: writeTimeout,
		log:      log,
	}
}

func redisKey(id string) string   { return "journey:" + id }
func altsKey(id string) string    { return "alts:" + id }
func altsSeqKey(id string) string { return "alts:seq:" + id }
func idempKey(key string) string  { return "idemp:" + key }

// writeAltsScript atomically updates the per-journey alternatives ETag counter and
// writes the AltsRecord payload in a single Redis roundtrip. When ARGV[3] > 0 (authoritative
// counter from Postgres), stale out-of-order writers with seq < current are ignored.
var writeAltsScript = redis.NewScript(`
local cur = tonumber(redis.call('GET', KEYS[2]) or '0')
local nextSeq = tonumber(ARGV[3] or '0')
if nextSeq <= 0 then
  nextSeq = redis.call('INCR', KEYS[2])
  if nextSeq == 1 and redis.call('EXISTS', KEYS[1]) == 1 then
    nextSeq = redis.call('INCR', KEYS[2])
  end
elseif nextSeq < cur then
  return cur
else
  redis.call('SET', KEYS[2], nextSeq)
end
local payload = '{"counter":' .. nextSeq .. ',"items":' .. ARGV[1] .. '}'
redis.call('SET', KEYS[1], payload, 'EX', ARGV[2])
redis.call('EXPIRE', KEYS[2], ARGV[2])
return nextSeq
`)

// Create writes to Postgres synchronously, then to Redis.
func (s *RedisPostgresStore) Create(ctx context.Context, j *Journey, alts []Alternative) error {
	if alts == nil {
		alts = []Alternative{}
	}
	summaryJSON, _ := json.Marshal(j.Summary)
	legsJSON, _ := json.Marshal(j.Legs)
	stopsJSON, _ := json.Marshal(j.Stops)
	filtersJSON, _ := json.Marshal(j.Filters)
	altsJSON, _ := json.Marshal(alts)

	wctx, cancel := context.WithTimeout(ctx, s.writeTTL)
	defer cancel()

	_, err := s.db.Exec(wctx, `
		INSERT INTO journeys
			(id, install_id, train_number, destination_id, destination_name,
			 filters_json, summary_json, legs_json, stops_json,
			 alternatives_json, alts_etag_counter, original_eta, previous_route_eta,
			 etag_counter, etag_epoch)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		j.ID, j.InstallID, j.TrainNumber,
		j.Destination.ID, j.Destination.Name,
		filtersJSON, summaryJSON, legsJSON, stopsJSON,
		altsJSON, 1, j.OriginalETA, j.PreviousRouteETA,
		j.ETagCounter, j.ETagEpoch,
	)
	if err != nil {
		return fmt.Errorf("store.Create postgres: %w", err)
	}

	if err := s.writeToRedis(ctx, j, alts); err != nil {
		s.log.Warn("store.Create: redis cache write failed (non-fatal)", "error", err, "journeyId", j.ID)
	}
	return nil
}

// writeToRedis writes the journey cache entry and, when alts is non-nil, the initial alts record.
// Passing nil alts skips the alts key so UpdateState never resets the counter.
func (s *RedisPostgresStore) writeToRedis(ctx context.Context, j *Journey, alts []Alternative) error {
	if s.rdb == nil {
		return nil
	}
	entry := newCacheEntry(j)
	jBytes, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	pipe := s.rdb.Pipeline()
	pipe.Set(ctx, redisKey(j.ID), jBytes, s.ttl)

	if alts != nil {
		altsRec := AltsRecord{Counter: 1, Items: alts}
		aBytes, _ := json.Marshal(altsRec)
		pipe.Set(ctx, altsKey(j.ID), aBytes, s.ttl)
		pipe.Set(ctx, altsSeqKey(j.ID), 1, s.ttl)
	}

	_, err = pipe.Exec(ctx)
	return err
}

// Get reads from Redis; on miss or error, reconstructs from Postgres and rehydrates Redis.
func (s *RedisPostgresStore) Get(ctx context.Context, id string) (*Journey, error) {
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, redisKey(id)).Bytes()
		if err == nil {
			var entry journeyCacheEntry
			if err := json.Unmarshal(raw, &entry); err == nil {
				metrics.CacheRequestsTotal.WithLabelValues("journey", "hit").Inc()
				return entry.toJourney(), nil
			}
		}
		metrics.CacheRequestsTotal.WithLabelValues("journey", "miss").Inc()
	}
	// Redis miss or error — reconstruct from Postgres and warm the cache.
	j, pgErr := s.getFromPostgres(ctx, id)
	if pgErr != nil {
		return nil, pgErr
	}
	if err := s.writeToRedis(ctx, j, nil); err != nil {
		s.log.Warn("store.Get: redis rehydration failed (non-fatal)", "error", err, "journeyId", id)
	}
	return j, nil
}

func (s *RedisPostgresStore) getFromPostgres(ctx context.Context, id string) (*Journey, error) {
	var j Journey
	var summaryJSON, legsJSON, stopsJSON, filtersJSON []byte
	var terminatedAt *time.Time

	err := s.db.QueryRow(ctx, `
		SELECT id, install_id, train_number, destination_id, destination_name,
		       filters_json, summary_json, legs_json, stops_json,
		       original_eta, previous_route_eta,
		       etag_counter, etag_epoch, created_at, terminated_at, last_polled_at
		FROM journeys WHERE id = $1`, id,
	).Scan(
		&j.ID, &j.InstallID, &j.TrainNumber,
		&j.Destination.ID, &j.Destination.Name,
		&filtersJSON, &summaryJSON, &legsJSON, &stopsJSON,
		&j.OriginalETA, &j.PreviousRouteETA,
		&j.ETagCounter, &j.ETagEpoch, &j.CreatedAt, &terminatedAt, &j.LastPolledAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store.Get postgres: %w", err)
	}
	if terminatedAt != nil {
		return nil, ErrNotFound
	}
	if err := json.Unmarshal(summaryJSON, &j.Summary); err != nil {
		return nil, fmt.Errorf("store.Get: corrupt summary: %w", err)
	}
	if err := json.Unmarshal(legsJSON, &j.Legs); err != nil {
		return nil, fmt.Errorf("store.Get: corrupt legs: %w", err)
	}
	if err := json.Unmarshal(stopsJSON, &j.Stops); err != nil {
		return nil, fmt.Errorf("store.Get: corrupt stops: %w", err)
	}
	if err := json.Unmarshal(filtersJSON, &j.Filters); err != nil {
		return nil, fmt.Errorf("store.Get: corrupt filters: %w", err)
	}
	// Backwards-compatible fallback for rows created prior to 003_persist_alternatives_and_etas.sql.
	if j.OriginalETA == nil && !j.Summary.ETA.IsZero() {
		orig := j.Summary.ETA
		if j.Summary.TimeGainVsOriginalMinutes != nil {
			orig = orig.Add(time.Duration(*j.Summary.TimeGainVsOriginalMinutes) * time.Minute)
		}
		j.OriginalETA = &orig
	}
	return &j, nil
}

// GetAlternatives returns the alternatives list and its ETag string, falling back
// to Postgres and rehydrating Valkey when the cache entry was evicted or restarted.
func (s *RedisPostgresStore) GetAlternatives(ctx context.Context, id string) ([]Alternative, string, error) {
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, altsKey(id)).Bytes()
		if err == nil {
			var rec AltsRecord
			if err := json.Unmarshal(raw, &rec); err == nil {
				metrics.CacheRequestsTotal.WithLabelValues("alternatives", "hit").Inc()
				if rec.Items == nil {
					rec.Items = []Alternative{}
				}
				return rec.Items, fmt.Sprintf("%s:alts:%d", id, rec.Counter), nil
			}
		}
		metrics.CacheRequestsTotal.WithLabelValues("alternatives", "miss").Inc()
	}

	if s.db == nil {
		return nil, "", ErrNotFound
	}

	var altsJSON []byte
	var counter int
	var terminatedAt *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT alternatives_json, alts_etag_counter, terminated_at
		FROM journeys WHERE id = $1`, id,
	).Scan(&altsJSON, &counter, &terminatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("store.GetAlternatives postgres: %w", err)
	}
	if terminatedAt != nil {
		return nil, "", ErrNotFound
	}

	var items []Alternative
	if len(altsJSON) > 0 {
		if err := json.Unmarshal(altsJSON, &items); err != nil {
			return nil, "", fmt.Errorf("store.GetAlternatives: corrupt alternatives: %w", err)
		}
	}
	if items == nil {
		items = []Alternative{}
	}
	if counter <= 0 {
		counter = 1
	}

	if err := s.cacheAlternativesInRedis(ctx, id, items, counter); err != nil {
		s.log.Warn("store.GetAlternatives: redis rehydration failed (non-fatal)", "error", err, "journeyId", id)
	}
	return items, fmt.Sprintf("%s:alts:%d", id, counter), nil
}

func (s *RedisPostgresStore) cacheAlternativesInRedis(ctx context.Context, id string, alts []Alternative, seq int) error {
	if s.rdb == nil {
		return nil
	}
	itemsJSON, err := json.Marshal(alts)
	if err != nil {
		return err
	}
	ttlSeconds := int(s.ttl.Seconds())
	if ttlSeconds <= 0 {
		ttlSeconds = 7200
	}
	return writeAltsScript.Run(ctx, s.rdb, []string{altsKey(id), altsSeqKey(id)}, string(itemsJSON), ttlSeconds, seq).Err()
}

// UpdateState writes summary (and optionally legs) through Postgres then Redis.
func (s *RedisPostgresStore) UpdateState(ctx context.Context, base *Journey, summary Summary, legs []Leg, updateLegs bool) error {
	summaryJSON, _ := json.Marshal(summary)

	wctx, cancel := context.WithTimeout(ctx, s.writeTTL)
	defer cancel()

	var newCounter int
	var stops []Stop
	if updateLegs {
		stops = CollectStopsFromLegs(legs)
		legsJSON, _ := json.Marshal(legs)
		stopsJSON, _ := json.Marshal(stops)
		if err := s.db.QueryRow(wctx, `
			UPDATE journeys SET summary_json=$1, legs_json=$2, stops_json=$3,
			etag_counter=etag_counter+1, last_polled_at=now()
			WHERE id=$4 AND terminated_at IS NULL
			RETURNING etag_counter`,
			summaryJSON, legsJSON, stopsJSON, base.ID).Scan(&newCounter); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store.UpdateState postgres: %w", err)
		}
	} else {
		if err := s.db.QueryRow(wctx, `
			UPDATE journeys SET summary_json=$1,
			etag_counter=etag_counter+1, last_polled_at=now()
			WHERE id=$2 AND terminated_at IS NULL
			RETURNING etag_counter`,
			summaryJSON, base.ID).Scan(&newCounter); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store.UpdateState postgres: %w", err)
		}
	}

	// Build the updated cache entry from the caller-supplied base — no round-trip Get needed.
	updated := *base
	updated.Summary = summary
	if updateLegs {
		updated.Legs = legs
		updated.Stops = stops
	}
	updated.ETagCounter = newCounter
	if err := s.writeToRedis(ctx, &updated, nil); err != nil {
		s.log.Warn("store.UpdateState: redis write failed (non-fatal)", "error", err, "journeyId", base.ID)
	}
	return nil
}

// UpdateFilters persists updated journey routing filters to Postgres and Redis.
func (s *RedisPostgresStore) UpdateFilters(ctx context.Context, base *Journey, filters Filters) (*Journey, error) {
	filtersJSON, _ := json.Marshal(filters)
	wctx, cancel := context.WithTimeout(ctx, s.writeTTL)
	defer cancel()

	var newCounter int
	if err := s.db.QueryRow(wctx, `
		UPDATE journeys SET filters_json=$1, etag_counter=etag_counter+1
		WHERE id=$2 AND terminated_at IS NULL
		RETURNING etag_counter`,
		filtersJSON, base.ID).Scan(&newCounter); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("store.UpdateFilters postgres: %w", err)
	}
	updated := *base
	updated.Filters = filters
	updated.ETagCounter = newCounter
	if err := s.writeToRedis(ctx, &updated, nil); err != nil {
		s.log.Warn("store.UpdateFilters: redis write failed (non-fatal)", "error", err, "journeyId", base.ID)
	}
	return &updated, nil
}

// UpdateAlternatives writes the new alternatives list through Postgres (incrementing
// alts_etag_counter monotonically) and updates Redis atomically via writeAltsScript.
func (s *RedisPostgresStore) UpdateAlternatives(ctx context.Context, id string, alts []Alternative) error {
	if alts == nil {
		alts = []Alternative{}
	}
	itemsJSON, err := json.Marshal(alts)
	if err != nil {
		return err
	}

	newCounter := 0
	if s.db != nil {
		wctx, cancel := context.WithTimeout(ctx, s.writeTTL)
		defer cancel()
		if err := s.db.QueryRow(wctx, `
			UPDATE journeys
			SET alternatives_json = $1, alts_etag_counter = alts_etag_counter + 1
			WHERE id = $2 AND terminated_at IS NULL
			RETURNING alts_etag_counter`,
			itemsJSON, id,
		).Scan(&newCounter); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store.UpdateAlternatives postgres: %w", err)
		}
	}

	if err := s.cacheAlternativesInRedis(ctx, id, alts, newCounter); err != nil {
		if s.db == nil {
			return err
		}
		s.log.Warn("store.UpdateAlternatives: redis write failed (non-fatal)", "error", err, "journeyId", id)
	}
	return nil
}

// Terminate marks the journey terminated in Postgres and removes it from Redis.
func (s *RedisPostgresStore) Terminate(ctx context.Context, id string) error {
	wctx, cancel := context.WithTimeout(ctx, s.writeTTL)
	defer cancel()

	res, err := s.db.Exec(wctx,
		"UPDATE journeys SET terminated_at=now() WHERE id=$1 AND terminated_at IS NULL", id)
	if err != nil {
		return fmt.Errorf("store.Terminate postgres: %w", err)
	}
	if res.RowsAffected() == 0 {
		return ErrNotFound
	}
	if s.rdb != nil {
		pipe := s.rdb.Pipeline()
		pipe.Del(ctx, redisKey(id))
		pipe.Del(ctx, altsKey(id))
		pipe.Del(ctx, altsSeqKey(id))
		pipe.Del(ctx, pollLeaseKey(id))
		if _, err := pipe.Exec(ctx); err != nil {
			s.log.Warn("store.Terminate: redis eviction failed (non-fatal)", "error", err, "journeyId", id)
		}
	}
	return nil
}

// GetActive returns journeys that are not terminated and were created within ttlHours.
func (s *RedisPostgresStore) GetActive(ctx context.Context, ttlHours int) ([]Journey, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, install_id, train_number, destination_id, destination_name,
		       filters_json, summary_json, legs_json, stops_json,
		       original_eta, previous_route_eta,
		       etag_counter, etag_epoch, created_at, last_polled_at
		FROM journeys
		WHERE terminated_at IS NULL
		  AND created_at > now() - $1 * interval '1 hour'
		ORDER BY created_at`,
		ttlHours,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var journeys []Journey
	for rows.Next() {
		var j Journey
		var summaryJSON, legsJSON, stopsJSON, filtersJSON []byte
		if err := rows.Scan(
			&j.ID, &j.InstallID, &j.TrainNumber,
			&j.Destination.ID, &j.Destination.Name,
			&filtersJSON, &summaryJSON, &legsJSON, &stopsJSON,
			&j.OriginalETA, &j.PreviousRouteETA,
			&j.ETagCounter, &j.ETagEpoch, &j.CreatedAt, &j.LastPolledAt,
		); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(summaryJSON, &j.Summary); err != nil {
			s.log.Warn("store.GetActive: skipping corrupt journey", "journeyId", j.ID, "field", "summary", "error", err)
			continue
		}
		if err := json.Unmarshal(legsJSON, &j.Legs); err != nil {
			s.log.Warn("store.GetActive: skipping corrupt journey", "journeyId", j.ID, "field", "legs", "error", err)
			continue
		}
		if err := json.Unmarshal(stopsJSON, &j.Stops); err != nil {
			s.log.Warn("store.GetActive: skipping corrupt journey", "journeyId", j.ID, "field", "stops", "error", err)
			continue
		}
		if err := json.Unmarshal(filtersJSON, &j.Filters); err != nil {
			s.log.Warn("store.GetActive: skipping corrupt journey", "journeyId", j.ID, "field", "filters", "error", err)
			continue
		}
		journeys = append(journeys, j)
	}
	return journeys, rows.Err()
}

// CountActive returns the number of non-terminated journeys within the configured TTL window.
func (s *RedisPostgresStore) CountActive(ctx context.Context) (int, error) {
	ttlHours := int(s.ttl.Hours())
	if ttlHours <= 0 {
		ttlHours = 6
	}
	var count int
	err := s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM journeys
		WHERE terminated_at IS NULL
		  AND created_at > now() - $1 * interval '1 hour'`,
		ttlHours,
	).Scan(&count)
	return count, err
}

// GetIdempotency retrieves a cached idempotency entry from Redis.
func (s *RedisPostgresStore) GetIdempotency(ctx context.Context, key string) (*IdempotencyEntry, error) {
	if s.rdb == nil {
		return nil, nil
	}
	raw, err := s.rdb.Get(ctx, idempKey(key)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil // cache miss — no entry
		}
		return nil, fmt.Errorf("store.GetIdempotency redis: %w", err)
	}
	var entry IdempotencyEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return nil, err
	}
	return &entry, nil
}

// SetIdempotency stores an idempotency entry with a 10-minute TTL.
func (s *RedisPostgresStore) SetIdempotency(ctx context.Context, key string, entry IdempotencyEntry) error {
	if s.rdb == nil {
		return nil
	}
	b, _ := json.Marshal(entry)
	return s.rdb.Set(ctx, idempKey(key), b, 10*time.Minute).Err()
}

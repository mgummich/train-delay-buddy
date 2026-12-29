package journey_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/journey"
	"github.com/verspaetungsbegleiter/backend/internal/migrate"
)

// ─── In-memory RESP2 Valkey/Redis server over net.Pipe() ─────────────────────

type memRedis struct {
	mu      sync.Mutex
	data    map[string]string
	expires map[string]time.Time
}

func newMemRedis() *memRedis {
	return &memRedis{
		data:    make(map[string]string),
		expires: make(map[string]time.Time),
	}
}

func (m *memRedis) FlushAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = make(map[string]string)
	m.expires = make(map[string]time.Time)
}

func (m *memRedis) purgeIfExpiredLocked(key string) {
	if exp, ok := m.expires[key]; ok && !time.Now().Before(exp) {
		delete(m.data, key)
		delete(m.expires, key)
	}
}

func (m *memRedis) Client(t *testing.T) *redis.Client {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{
		Addr:     "pipe:6379",
		Protocol: 2,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go m.serveConn(c2)
			return c1, nil
		},
	})
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

func (m *memRedis) serveConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	for {
		args, err := readRESPArray(r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		m.mu.Lock()
		resp := m.exec(cmd, args[1:])
		m.mu.Unlock()
		if _, err := io.WriteString(conn, resp); err != nil {
			return
		}
	}
}

func readRESPArray(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimSuffix(strings.TrimSuffix(hdr, "\n"), "\r")
		length, err := strconv.Atoi(strings.TrimPrefix(hdr, "$"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, length+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:length]))
	}
	return out, nil
}

func (m *memRedis) exec(cmd string, args []string) string {
	switch cmd {
	case "PING":
		return "+PONG\r\n"
	case "CLIENT", "QUIT":
		return "+OK\r\n"
	case "HELLO":
		return "-ERR unknown command\r\n"
	case "GET":
		m.purgeIfExpiredLocked(args[0])
		val, ok := m.data[args[0]]
		if !ok {
			return "$-1\r\n"
		}
		return fmt.Sprintf("$%d\r\n%s\r\n", len(val), val)
	case "SET":
		m.data[args[0]] = args[1]
		delete(m.expires, args[0])
		for i := 2; i+1 < len(args); i += 2 {
			switch strings.ToUpper(args[i]) {
			case "EX":
				if sec, err := strconv.Atoi(args[i+1]); err == nil {
					m.expires[args[0]] = time.Now().Add(time.Duration(sec) * time.Second)
				}
			case "PX":
				if ms, err := strconv.ParseInt(args[i+1], 10, 64); err == nil {
					m.expires[args[0]] = time.Now().Add(time.Duration(ms) * time.Millisecond)
				}
			}
		}
		return "+OK\r\n"
	case "DEL":
		deleted := 0
		for _, k := range args {
			m.purgeIfExpiredLocked(k)
			if _, ok := m.data[k]; ok {
				delete(m.data, k)
				delete(m.expires, k)
				deleted++
			}
		}
		return fmt.Sprintf(":%d\r\n", deleted)
	case "EXISTS":
		m.purgeIfExpiredLocked(args[0])
		if _, ok := m.data[args[0]]; ok {
			return ":1\r\n"
		}
		return ":0\r\n"
	case "INCR":
		m.purgeIfExpiredLocked(args[0])
		cur, _ := strconv.Atoi(m.data[args[0]])
		cur++
		m.data[args[0]] = strconv.Itoa(cur)
		return fmt.Sprintf(":%d\r\n", cur)
	case "EXPIRE":
		m.purgeIfExpiredLocked(args[0])
		if _, ok := m.data[args[0]]; !ok {
			return ":0\r\n"
		}
		if sec, err := strconv.Atoi(args[1]); err == nil {
			m.expires[args[0]] = time.Now().Add(time.Duration(sec) * time.Second)
		}
		return ":1\r\n"
	case "PEXPIRE":
		m.purgeIfExpiredLocked(args[0])
		if _, ok := m.data[args[0]]; !ok {
			return ":0\r\n"
		}
		if ms, err := strconv.ParseInt(args[1], 10, 64); err == nil {
			m.expires[args[0]] = time.Now().Add(time.Duration(ms) * time.Millisecond)
		}
		return ":1\r\n"
	case "EVALSHA":
		return "-NOSCRIPT No matching script. Please use EVAL.\r\n"
	case "EVAL":
		if len(args) < 3 {
			return "-ERR bad eval args\r\n"
		}
		script := args[0]
		// 1. Distributed poll lease acquire/renew script
		if strings.Contains(script, "PEXPIRE") {
			if len(args) < 5 {
				return "-ERR bad lease acquire args\r\n"
			}
			key, owner := args[2], args[3]
			ttlMs, _ := strconv.ParseInt(args[4], 10, 64)
			m.purgeIfExpiredLocked(key)
			cur, exists := m.data[key]
			if !exists || cur == owner {
				m.data[key] = owner
				m.expires[key] = time.Now().Add(time.Duration(ttlMs) * time.Millisecond)
				return ":1\r\n"
			}
			return ":0\r\n"
		}
		// 2. Distributed poll lease compare-and-delete release script
		if strings.Contains(script, "redis.call('DEL'") {
			if len(args) < 4 {
				return "-ERR bad lease release args\r\n"
			}
			key, owner := args[2], args[3]
			m.purgeIfExpiredLocked(key)
			if cur, exists := m.data[key]; exists && cur == owner {
				delete(m.data, key)
				delete(m.expires, key)
				return ":1\r\n"
			}
			return ":0\r\n"
		}
		// 3. Alternatives writeAltsScript: EVAL <script> 2 <altsKey> <seqKey> <itemsJSON> <ttlSeconds> <nextSeq>
		if len(args) < 6 {
			return "-ERR bad eval args\r\n"
		}
		aKey, seqKey := args[2], args[3]
		itemsJSON := args[4]
		nextSeq := 0
		if len(args) >= 7 {
			nextSeq, _ = strconv.Atoi(args[6])
		}
		m.purgeIfExpiredLocked(aKey)
		m.purgeIfExpiredLocked(seqKey)
		cur, _ := strconv.Atoi(m.data[seqKey])
		if nextSeq <= 0 {
			nextSeq = cur + 1
			if nextSeq == 1 {
				if _, exists := m.data[aKey]; exists {
					nextSeq++
				}
			}
		} else if nextSeq < cur {
			return fmt.Sprintf(":%d\r\n", cur)
		}
		m.data[seqKey] = strconv.Itoa(nextSeq)
		m.data[aKey] = fmt.Sprintf(`{"counter":%d,"items":%s}`, nextSeq, itemsJSON)
		return fmt.Sprintf(":%d\r\n", nextSeq)
	default:
		return "-ERR unsupported command\r\n"
	}
}

// ─── In-memory DBPool stub ───────────────────────────────────────────────────

type memRowData struct {
	id               string
	installID        string
	trainNumber      string
	destID           string
	destName         string
	filtersJSON      []byte
	summaryJSON      []byte
	legsJSON         []byte
	stopsJSON        []byte
	alternativesJSON []byte
	altsETagCounter  int
	originalETA      *time.Time
	previousRouteETA *time.Time
	etagCounter      int
	etagEpoch        int64
	createdAt        time.Time
	terminatedAt     *time.Time
	lastPolledAt     *time.Time
}

type memDBPool struct {
	mu   sync.Mutex
	rows map[string]*memRowData
}

func newMemDBPool() *memDBPool {
	return &memDBPool{rows: make(map[string]*memRowData)}
}

type scanFuncRow func(dest ...any) error

func (f scanFuncRow) Scan(dest ...any) error { return f(dest...) }

type memRows struct {
	pgx.Rows
	items []*memRowData
	idx   int
}

func (r *memRows) Close()     {}
func (r *memRows) Err() error { return nil }
func (r *memRows) Next() bool {
	r.idx++
	return r.idx <= len(r.items)
}
func (r *memRows) Scan(dest ...any) error {
	d := r.items[r.idx-1]
	*(dest[0].(*string)) = d.id
	*(dest[1].(*string)) = d.installID
	*(dest[2].(*string)) = d.trainNumber
	*(dest[3].(*string)) = d.destID
	*(dest[4].(*string)) = d.destName
	*(dest[5].(*[]byte)) = append([]byte(nil), d.filtersJSON...)
	*(dest[6].(*[]byte)) = append([]byte(nil), d.summaryJSON...)
	*(dest[7].(*[]byte)) = append([]byte(nil), d.legsJSON...)
	*(dest[8].(*[]byte)) = append([]byte(nil), d.stopsJSON...)
	*(dest[9].(**time.Time)) = cloneTimePtr(d.originalETA)
	*(dest[10].(**time.Time)) = cloneTimePtr(d.previousRouteETA)
	*(dest[11].(*int)) = d.etagCounter
	*(dest[12].(*int64)) = d.etagEpoch
	*(dest[13].(*time.Time)) = d.createdAt
	*(dest[14].(**time.Time)) = cloneTimePtr(d.lastPolledAt)
	return nil
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func (db *memDBPool) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	db.mu.Lock()
	defer db.mu.Unlock()

	switch {
	case strings.Contains(sql, "INSERT INTO journeys"):
		id := args[0].(string)
		if _, exists := db.rows[id]; exists {
			return pgconn.CommandTag{}, errors.New("duplicate key")
		}
		db.rows[id] = &memRowData{
			id:               id,
			installID:        args[1].(string),
			trainNumber:      args[2].(string),
			destID:           args[3].(string),
			destName:         args[4].(string),
			filtersJSON:      append([]byte(nil), args[5].([]byte)...),
			summaryJSON:      append([]byte(nil), args[6].([]byte)...),
			legsJSON:         append([]byte(nil), args[7].([]byte)...),
			stopsJSON:        append([]byte(nil), args[8].([]byte)...),
			alternativesJSON: append([]byte(nil), args[9].([]byte)...),
			altsETagCounter:  args[10].(int),
			originalETA:      cloneTimePtr(args[11].(*time.Time)),
			previousRouteETA: cloneTimePtr(args[12].(*time.Time)),
			etagCounter:      args[13].(int),
			etagEpoch:        args[14].(int64),
			createdAt:        time.Now().UTC(),
		}
		return pgconn.NewCommandTag("INSERT 0 1"), nil

	case strings.Contains(sql, "SET terminated_at=now()"):
		id := args[0].(string)
		row, ok := db.rows[id]
		if !ok || row.terminatedAt != nil {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		}
		now := time.Now().UTC()
		row.terminatedAt = &now
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	return pgconn.CommandTag{}, fmt.Errorf("unexpected Exec SQL: %s", sql)
}

func (db *memDBPool) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	ttlHours := args[0].(int)
	cutoff := time.Now().UTC().Add(-time.Duration(ttlHours) * time.Hour)
	var out []*memRowData
	for _, r := range db.rows {
		if r.terminatedAt == nil && r.createdAt.After(cutoff) {
			cp := *r
			out = append(out, &cp)
		}
	}
	return &memRows{items: out}, nil
}

func (db *memDBPool) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	db.mu.Lock()
	defer db.mu.Unlock()

	switch {
	case strings.Contains(sql, "SELECT COUNT(*)"):
		ttlHours := args[0].(int)
		cutoff := time.Now().UTC().Add(-time.Duration(ttlHours) * time.Hour)
		count := 0
		for _, r := range db.rows {
			if r.terminatedAt == nil && r.createdAt.After(cutoff) {
				count++
			}
		}
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*int)) = count
			return nil
		})

	case strings.Contains(sql, "SELECT alternatives_json"):
		id := args[0].(string)
		r, ok := db.rows[id]
		if !ok {
			return scanFuncRow(func(dest ...any) error { return pgx.ErrNoRows })
		}
		cp := *r
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*[]byte)) = append([]byte(nil), cp.alternativesJSON...)
			*(dest[1].(*int)) = cp.altsETagCounter
			*(dest[2].(**time.Time)) = cloneTimePtr(cp.terminatedAt)
			return nil
		})

	case strings.Contains(sql, "SELECT id, install_id"):
		id := args[0].(string)
		r, ok := db.rows[id]
		if !ok {
			return scanFuncRow(func(dest ...any) error { return pgx.ErrNoRows })
		}
		cp := *r
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*string)) = cp.id
			*(dest[1].(*string)) = cp.installID
			*(dest[2].(*string)) = cp.trainNumber
			*(dest[3].(*string)) = cp.destID
			*(dest[4].(*string)) = cp.destName
			*(dest[5].(*[]byte)) = append([]byte(nil), cp.filtersJSON...)
			*(dest[6].(*[]byte)) = append([]byte(nil), cp.summaryJSON...)
			*(dest[7].(*[]byte)) = append([]byte(nil), cp.legsJSON...)
			*(dest[8].(*[]byte)) = append([]byte(nil), cp.stopsJSON...)
			*(dest[9].(**time.Time)) = cloneTimePtr(cp.originalETA)
			*(dest[10].(**time.Time)) = cloneTimePtr(cp.previousRouteETA)
			*(dest[11].(*int)) = cp.etagCounter
			*(dest[12].(*int64)) = cp.etagEpoch
			*(dest[13].(*time.Time)) = cp.createdAt
			*(dest[14].(**time.Time)) = cloneTimePtr(cp.terminatedAt)
			*(dest[15].(**time.Time)) = cloneTimePtr(cp.lastPolledAt)
			return nil
		})

	case strings.Contains(sql, "SET summary_json=$1, legs_json=$2"):
		id := args[3].(string)
		r, ok := db.rows[id]
		if !ok || r.terminatedAt != nil {
			return scanFuncRow(func(dest ...any) error { return pgx.ErrNoRows })
		}
		r.summaryJSON = append([]byte(nil), args[0].([]byte)...)
		r.legsJSON = append([]byte(nil), args[1].([]byte)...)
		r.stopsJSON = append([]byte(nil), args[2].([]byte)...)
		r.etagCounter++
		now := time.Now().UTC()
		r.lastPolledAt = &now
		cnt := r.etagCounter
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*int)) = cnt
			return nil
		})

	case strings.Contains(sql, "SET summary_json=$1,"):
		id := args[1].(string)
		r, ok := db.rows[id]
		if !ok || r.terminatedAt != nil {
			return scanFuncRow(func(dest ...any) error { return pgx.ErrNoRows })
		}
		r.summaryJSON = append([]byte(nil), args[0].([]byte)...)
		r.etagCounter++
		now := time.Now().UTC()
		r.lastPolledAt = &now
		cnt := r.etagCounter
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*int)) = cnt
			return nil
		})

	case strings.Contains(sql, "SET filters_json=$1"):
		id := args[1].(string)
		r, ok := db.rows[id]
		if !ok || r.terminatedAt != nil {
			return scanFuncRow(func(dest ...any) error { return pgx.ErrNoRows })
		}
		r.filtersJSON = append([]byte(nil), args[0].([]byte)...)
		r.etagCounter++
		cnt := r.etagCounter
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*int)) = cnt
			return nil
		})

	case strings.Contains(sql, "SET alternatives_json = $1"):
		id := args[1].(string)
		r, ok := db.rows[id]
		if !ok || r.terminatedAt != nil {
			return scanFuncRow(func(dest ...any) error { return pgx.ErrNoRows })
		}
		r.alternativesJSON = append([]byte(nil), args[0].([]byte)...)
		r.altsETagCounter++
		cnt := r.altsETagCounter
		return scanFuncRow(func(dest ...any) error {
			*(dest[0].(*int)) = cnt
			return nil
		})
	}

	return scanFuncRow(func(dest ...any) error {
		return fmt.Errorf("unexpected QueryRow SQL: %s", sql)
	})
}

// ─── Shared Store Contract Suite ─────────────────────────────────────────────

func runStoreContractSuite(t *testing.T, store *journey.RedisPostgresStore, flushCache func()) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	origETA := now.Add(2 * time.Hour)
	prevETA := now.Add(130 * time.Minute)
	altETA := now.Add(100 * time.Minute)
	gain := 20

	base := &journey.Journey{
		ID:          journey.NewID(),
		InstallID:   "install-store-test",
		TrainNumber: "ICE 505",
		Destination: journey.StationRef{ID: "8011160", Name: "Berlin Hbf"},
		Filters:     journey.Filters{DBOnly: true, SafetyLevel: journey.SafetyLevelNormal},
		Summary: journey.Summary{
			FromStation:               "Frankfurt (Main) Hbf",
			FromTime:                  now,
			ToStation:                 "Berlin Hbf",
			ToTime:                    origETA,
			ETA:                       origETA,
			Status:                    journey.StatusOK,
			AlternativeAvailable:      true,
			DataConfidence:            journey.DataConfidenceHigh,
			DataFetchedAt:             now,
			LastUpdatedAt:             now,
			TimeGainVsOriginalMinutes: nil,
		},
		Legs: []journey.Leg{{
			LegID:                "leg-1",
			VehicleNumber:        "ICE 505",
			LineName:             "ICE 505",
			DepartureTimePlanned: now,
			ArrivalTimePlanned:   origETA,
			Status:               journey.LegStatusRunning,
			TripID:               "1|trip|505",
			Stops: []journey.Stop{
				{StationID: "8000105", StationName: "Frankfurt (Main) Hbf", ArrivalTimePlanned: now},
				{StationID: "8011160", StationName: "Berlin Hbf", ArrivalTimePlanned: origETA},
			},
		}},
		OriginalETA:      &origETA,
		PreviousRouteETA: &prevETA,
		ETagEpoch:        1700000000,
		ETagCounter:      1,
		CreatedAt:        now,
	}
	base.Stops = journey.CollectStopsFromLegs(base.Legs)

	initialAlts := []journey.Alternative{{
		JourneyID: journey.NewID(),
		Summary: journey.Summary{
			ETA:                       altETA,
			Status:                    journey.StatusOK,
			TimeGainVsOriginalMinutes: &gain,
			DataConfidence:            journey.DataConfidenceHigh,
			DataFetchedAt:             now,
			LastUpdatedAt:             now,
		},
		Legs: []journey.Leg{{
			LegID:                "alt-leg-1",
			VehicleNumber:        "ICE 707",
			LineName:             "ICE 707",
			DepartureTimePlanned: now.Add(10 * time.Minute),
			ArrivalTimePlanned:   altETA,
			Status:               journey.LegStatusRunning,
		}},
	}}

	// 1. Create & Redis cache-hit reads.
	if err := store.Create(ctx, base, initialAlts); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := store.Get(ctx, base.ID)
	if err != nil {
		t.Fatalf("Get (cache hit): %v", err)
	}
	if got.OriginalETA == nil || !got.OriginalETA.Equal(origETA) {
		t.Errorf("cache hit OriginalETA: got %v, want %v", got.OriginalETA, origETA)
	}
	if got.PreviousRouteETA == nil || !got.PreviousRouteETA.Equal(prevETA) {
		t.Errorf("cache hit PreviousRouteETA: got %v, want %v", got.PreviousRouteETA, prevETA)
	}

	alts, altsETag, err := store.GetAlternatives(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetAlternatives (cache hit): %v", err)
	}
	if len(alts) != 1 || alts[0].Legs[0].VehicleNumber != "ICE 707" {
		t.Fatalf("unexpected initial alternatives: %+v", alts)
	}
	if altsETag != base.ID+":alts:1" {
		t.Errorf("initial alts ETag: got %q, want %q", altsETag, base.ID+":alts:1")
	}

	// 2. Simulate full Valkey cache eviction/restart — Postgres must restore Journey, ETAs, AND Alternatives.
	flushCache()

	rehydrated, err := store.Get(ctx, base.ID)
	if err != nil {
		t.Fatalf("Get after Valkey eviction: %v", err)
	}
	if rehydrated.OriginalETA == nil || !rehydrated.OriginalETA.Equal(origETA) {
		t.Errorf("Postgres fallback lost OriginalETA: got %v, want %v", rehydrated.OriginalETA, origETA)
	}
	if rehydrated.PreviousRouteETA == nil || !rehydrated.PreviousRouteETA.Equal(prevETA) {
		t.Errorf("Postgres fallback lost PreviousRouteETA: got %v, want %v", rehydrated.PreviousRouteETA, prevETA)
	}
	if rehydrated.Legs[0].TripID != "1|trip|505" {
		t.Errorf("Postgres fallback lost Leg.TripID: got %q", rehydrated.Legs[0].TripID)
	}

	rehydratedAlts, rehydratedAltsETag, err := store.GetAlternatives(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetAlternatives after Valkey eviction: %v", err)
	}
	if len(rehydratedAlts) != 1 || rehydratedAlts[0].JourneyID != initialAlts[0].JourneyID {
		t.Fatalf("Postgres fallback lost alternatives: got %+v", rehydratedAlts)
	}
	if rehydratedAltsETag != base.ID+":alts:1" {
		t.Errorf("rehydrated alts ETag: got %q, want %q", rehydratedAltsETag, base.ID+":alts:1")
	}

	// 3. UpdateState (summary only + with legs), UpdateFilters, UpdateAlternatives.
	nextSummary := rehydrated.Summary
	nextSummary.Status = journey.StatusCritical
	if err := store.UpdateState(ctx, rehydrated, nextSummary, rehydrated.Legs, false); err != nil {
		t.Fatalf("UpdateState (summary only): %v", err)
	}
	updatedLegs := append([]journey.Leg(nil), rehydrated.Legs...)
	plat := "11"
	updatedLegs[0].PlatformActual = &plat
	if err := store.UpdateState(ctx, rehydrated, nextSummary, updatedLegs, true); err != nil {
		t.Fatalf("UpdateState (with legs): %v", err)
	}

	maxT := 1
	filtered, err := store.UpdateFilters(ctx, rehydrated, journey.Filters{
		DBOnly:       false,
		MaxTransfers: &maxT,
		SafetyLevel:  journey.SafetyLevelCautious,
	})
	if err != nil {
		t.Fatalf("UpdateFilters: %v", err)
	}
	if filtered.Filters.DBOnly || filtered.Filters.SafetyLevel != journey.SafetyLevelCautious {
		t.Errorf("filters not persisted: %+v", filtered.Filters)
	}

	if err := store.UpdateAlternatives(ctx, base.ID, []journey.Alternative{}); err != nil {
		t.Fatalf("UpdateAlternatives: %v", err)
	}
	flushCache()
	afterUpdateAlts, afterETag, err := store.GetAlternatives(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetAlternatives after UpdateAlternatives + flush: %v", err)
	}
	if len(afterUpdateAlts) != 0 || afterETag != base.ID+":alts:2" {
		t.Errorf("expected empty alts with counter 2, got (%d, %q)", len(afterUpdateAlts), afterETag)
	}

	// 4. CountActive & GetActive.
	cnt, err := store.CountActive(ctx)
	if err != nil || cnt < 1 {
		t.Fatalf("CountActive: count=%d err=%v", cnt, err)
	}
	active, err := store.GetActive(ctx, 6)
	if err != nil || len(active) < 1 {
		t.Fatalf("GetActive: len=%d err=%v", len(active), err)
	}

	// 5. Idempotency round-trip.
	idempEntry := journey.IdempotencyEntry{
		JourneyID:    base.ID,
		BodyHash:     "sha256-abc",
		StatusCode:   201,
		ResponseBody: []byte(`{"journeyId":"` + base.ID + `"}`),
	}
	if err := store.SetIdempotency(ctx, "inst:key-1", idempEntry); err != nil {
		t.Fatalf("SetIdempotency: %v", err)
	}
	gotIdemp, err := store.GetIdempotency(ctx, "inst:key-1")
	if err != nil || gotIdemp == nil || gotIdemp.BodyHash != "sha256-abc" {
		t.Fatalf("GetIdempotency hit: got=%+v err=%v", gotIdemp, err)
	}
	missIdemp, err := store.GetIdempotency(ctx, "inst:missing")
	if err != nil || missIdemp != nil {
		t.Fatalf("GetIdempotency miss: got=%+v err=%v", missIdemp, err)
	}

	// 6. Terminate evicts Redis and blocks subsequent Get / GetAlternatives / UpdateState / Terminate.
	if err := store.Terminate(ctx, base.ID); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	if err := store.Terminate(ctx, base.ID); !errors.Is(err, journey.ErrNotFound) {
		t.Errorf("second Terminate: got %v, want ErrNotFound", err)
	}
	if _, err := store.Get(ctx, base.ID); !errors.Is(err, journey.ErrNotFound) {
		t.Errorf("Get after Terminate: got %v, want ErrNotFound", err)
	}
	if _, _, err := store.GetAlternatives(ctx, base.ID); !errors.Is(err, journey.ErrNotFound) {
		t.Errorf("GetAlternatives after Terminate: got %v, want ErrNotFound", err)
	}
	if err := store.UpdateState(ctx, rehydrated, nextSummary, updatedLegs, false); !errors.Is(err, journey.ErrNotFound) {
		t.Errorf("UpdateState after Terminate: got %v, want ErrNotFound", err)
	}
	if err := store.UpdateAlternatives(ctx, base.ID, nil); !errors.Is(err, journey.ErrNotFound) {
		t.Errorf("UpdateAlternatives after Terminate: got %v, want ErrNotFound", err)
	}
}

func TestStore_InMemoryContract(t *testing.T) {
	mr := newMemRedis()
	rdb := mr.Client(t)
	db := newMemDBPool()
	store := journey.NewStore(db, rdb, 6, 3*time.Second, slog.Default())

	runStoreContractSuite(t, store, mr.FlushAll)
}

func TestStore_LivePostgresAndValkey(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	valkeyURL := os.Getenv("TEST_VALKEY_URL")
	if dbURL == "" || valkeyURL == "" {
		t.Skip("TEST_DATABASE_URL / TEST_VALKEY_URL not set; skipping live Postgres+Valkey test")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := migrate.Run(ctx, pool, "../../migrations"); err != nil {
		t.Fatalf("migrate.Run: %v", err)
	}

	opt, err := redis.ParseURL(valkeyURL)
	if err != nil {
		t.Fatalf("redis.ParseURL: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })

	store := journey.NewStore(pool, rdb, 6, 5*time.Second, slog.Default())
	runStoreContractSuite(t, store, func() {
		if err := rdb.FlushDB(ctx).Err(); err != nil {
			t.Fatalf("FlushDB: %v", err)
		}
	})
}

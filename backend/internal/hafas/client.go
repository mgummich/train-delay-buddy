package hafas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"github.com/redis/go-redis/v9"

	"github.com/verspaetungsbegleiter/backend/internal/config"
	"github.com/verspaetungsbegleiter/backend/internal/metrics"
	"github.com/verspaetungsbegleiter/backend/internal/reqid"
)

// ErrCircuitOpen is returned when the circuit breaker is in the open state.
var ErrCircuitOpen = errors.New("hafas: circuit breaker open — upstream likely unavailable")

// ErrUpstreamUnavailable is returned for 5xx responses from the HAFAS backend.
var ErrUpstreamUnavailable = errors.New("hafas: upstream returned server error")

// germanyHubs is the set of major German rail hubs queried in parallel when
// searching for a trip by line name. Covers virtually all ICE/IC routes.
var germanyHubs = []string{
	"8011160", // Berlin Hbf
	"8002549", // Hamburg Hbf
	"8000105", // Frankfurt(Main)Hbf
	"8000261", // München Hbf
	"8000207", // Köln Hbf
	"8000152", // Hannover Hbf
	"8000096", // Stuttgart Hbf
	"8000080", // Dortmund Hbf
	"8000284", // Nürnberg Hbf
	"8010205", // Leipzig Hbf
}

var germanyHubSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(germanyHubs))
	for _, id := range germanyHubs {
		m[id] = struct{}{}
	}
	return m
}()

// IsMajorHub reports whether stationID is one of the primary German intercity rail hubs.
func IsMajorHub(stationID string) bool {
	_, ok := germanyHubSet[stationID]
	return ok
}

type cbState int

const (
	cbClosed   cbState = 0
	cbHalfOpen cbState = 1
	cbOpen     cbState = 2
)

type circuitBreaker struct {
	mu            sync.Mutex
	failures      int
	threshold     int
	state         cbState
	lastFailure   time.Time
	probeInterval time.Duration
}

func (cb *circuitBreaker) allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	switch cb.state {
	case cbOpen:
		if time.Since(cb.lastFailure) >= cb.probeInterval {
			cb.state = cbHalfOpen
			return true
		}
		return false
	default:
		return true
	}
}

func (cb *circuitBreaker) recordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failures = 0
	cb.state = cbClosed
}

func (cb *circuitBreaker) recordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failures++
	cb.lastFailure = time.Now()
	if cb.failures >= cb.threshold || cb.state == cbHalfOpen {
		cb.state = cbOpen
	}
}

// maxConcurrentUpstream bounds parallel calls to the HAFAS proxy.
// Upstream DB Vendo throttles aggressive bursts (HTTP 429/500); keep low.
const maxConcurrentUpstream = 4

// maxHubWindows bounds the per-hub pagination depth in findTripByNameAtHubs.
// Smaller pages (results=100) cover ~20 min each at major hubs; allow up to
// 24 windows so a full 24h day remains reachable without blowing upstream heap.
const maxHubWindows = 24

// Client wraps the HAFAS REST backend with a circuit breaker, Redis cache,
// and per-request ID propagation.
type Client struct {
	baseURL string
	http    *http.Client
	cb      *circuitBreaker
	redis   *redis.Client // nil = no caching
	sf      singleflight.Group
	sem     chan struct{}
}

// NewClient creates a HAFAS client. rdb may be nil to disable Redis caching.
func NewClient(cfg config.Config, rdb *redis.Client) *Client {
	return &Client{
		baseURL: cfg.HAFASBaseURL,
		http:    &http.Client{Timeout: cfg.HAFASRequestTimeout},
		cb: &circuitBreaker{
			threshold:     cfg.HAFASCBThreshold,
			probeInterval: cfg.HAFASCBProbeInterval,
		},
		redis: rdb,
		sem:   make(chan struct{}, maxConcurrentUpstream),
	}
}

// CircuitState returns 0=closed, 1=half-open, 2=open.
func (c *Client) CircuitState() int {
	c.cb.mu.Lock()
	defer c.cb.mu.Unlock()
	return int(c.cb.state)
}

// SearchStations searches /locations for stops matching query.
func (c *Client) SearchStations(ctx context.Context, query string, limit int) ([]HAFASLocationResult, error) {
	params := url.Values{
		"query":     {query},
		"results":   {fmt.Sprintf("%d", limit)},
		"stops":     {"true"},
		"addresses": {"false"},
		"poi":       {"false"},
		"language":  {"de"},
	}
	var result []HAFASLocationResult
	return result, c.withCB(ctx, "/locations", params, &result)
}

// SearchTripByLineName finds a trip for the given line name (e.g. "ICE 123") and date
// (YYYY-MM-DD in Europe/Berlin). It queries departure boards at major German hubs in
// parallel, then fetches the full trip stopovers via /trips/{id}.
//
// Returns (nil, nil) when no departure is found at any hub.
// Results for found trips are cached in Redis until midnight Berlin time.
func (c *Client) SearchTripByLineName(ctx context.Context, lineName, date string) (*HAFASTrip, error) {
	normalized := NormalizeTrainNumber(lineName)
	cacheKey := "hafas:train:" + url.QueryEscape(normalized) + ":" + date

	if c.redis != nil {
		if b, err := c.redis.Get(ctx, cacheKey).Bytes(); err == nil {
			var trip HAFASTrip
			if json.Unmarshal(b, &trip) == nil {
				metrics.CacheRequestsTotal.WithLabelValues("hafas_train", "hit").Inc()
				return &trip, nil
			}
		}
		metrics.CacheRequestsTotal.WithLabelValues("hafas_train", "miss").Inc()
	}

	// Detach caller cancellation inside singleflight so one aborted client does not fail
	// coalesced sibling requests; bound total upstream hub scan lifetime to 60s.
	ch := c.sf.DoChan(cacheKey, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()
		return c.findTripByNameAtHubs(sfCtx, normalized, date)
	})
	var res singleflight.Result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-ch:
	}
	if res.Err != nil {
		return nil, res.Err
	}
	v := res.Val

	trip, _ := v.(*HAFASTrip)
	if trip != nil && c.redis != nil {
		if b, marshalErr := json.Marshal(trip); marshalErr == nil {
			cacheCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c.redis.Set(cacheCtx, cacheKey, b, ttlUntilMidnightBerlin(date)) //nolint:errcheck
		}
	}

	return trip, nil
}

// findTripByNameAtHubs races hub searches in parallel and returns on first match.
// All siblings are cancelled once a match is found.
//
// The upstream Vendo API caps departure-board responses at ~85 entries regardless
// of the requested results/duration — covering only ~1 hour at major hubs. Each
// hub goroutine paginates forward through the day until a match is found, the
// day is exhausted, or context is cancelled.
func (c *Client) findTripByNameAtHubs(ctx context.Context, normalizedLineName, date string) (*HAFASTrip, error) {
	startOfDay, err := time.ParseInLocation("2006-01-02", date, BerlinLoc)
	if err != nil {
		return nil, fmt.Errorf("invalid date %q: %w", date, err)
	}
	// AddDate advances one calendar day, so the window is correct across DST
	// transitions (23h/25h wall-clock days); Add(24h) would over/undershoot.
	endOfDay := startOfDay.AddDate(0, 0, 1)

	// When searching today's timetable, anchor 3 hours before current Berlin time
	// so afternoon/evening trains resolve in 1–2 pages instead of scanning from 00:00.
	// Wrap around to [startOfDay, anchor) only if the primary window yields no match.
	type timeRange struct{ from, to time.Time }
	ranges := []timeRange{{from: startOfDay, to: endOfDay}}
	nowBerlin := time.Now().In(BerlinLoc)
	if nowBerlin.Format("2006-01-02") == date {
		anchor := nowBerlin.Add(-3 * time.Hour)
		if anchor.After(startOfDay) && anchor.Before(endOfDay) {
			ranges = []timeRange{
				{from: anchor, to: endOfDay},
				{from: startOfDay, to: anchor},
			}
		}
	}

	searchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type hit struct {
		tripID string
	}
	hits := make(chan hit, 1)

	var (
		mu         sync.Mutex
		failedHubs = make(map[string]error)
		totalHubs  = len(germanyHubs)
	)

	g, gctx := errgroup.WithContext(searchCtx)
	g.SetLimit(3)
	for _, hubID := range germanyHubs {
		hubID := hubID
		g.Go(func() error {
			hubHadSuccess := false
			windows := 0
			for _, rng := range ranges {
				windowStart := rng.from
				for windowStart.Before(rng.to) && windows < maxHubWindows {
					windows++
					if gctx.Err() != nil {
						return nil
					}
					deps, fetchErr := c.fetchDepartures(gctx, hubID, windowStart, 120, 100)
					if fetchErr != nil {
						if errors.Is(fetchErr, context.Canceled) {
							return nil
						}
						if !hubHadSuccess {
							mu.Lock()
							failedHubs[hubID] = fetchErr
							mu.Unlock()
						}
						return nil
					}
					hubHadSuccess = true
					mu.Lock()
					delete(failedHubs, hubID)
					mu.Unlock()
					if len(deps) == 0 {
						break
					}

					for i := range deps {
						d := &deps[i]
						if d.Line != nil && TrainNumberMatches(d.Line.Name, normalizedLineName) {
							select {
							case hits <- hit{tripID: d.TripId}:
								cancel()
							default:
							}
							return nil
						}
					}

					var latest time.Time
					for _, d := range deps {
						t := d.PlannedWhen
						if t == nil {
							t = d.When
						}
						if t != nil && t.After(latest) {
							latest = *t
						}
					}
					if latest.IsZero() || !latest.After(windowStart) {
						break
					}
					windowStart = latest.Add(time.Minute)
				}
			}
			return nil
		})
	}

	_ = g.Wait()
	close(hits)

	first, ok := <-hits
	if !ok {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Only treat the search as an upstream failure when *every* hub failed;
		// a successful hub deletes itself from failedHubs, so len==totalHubs means
		// none succeeded. Partial failures fall through to a "not found" (nil,nil)
		// to avoid spurious 503s on transient single-hub errors.
		if len(failedHubs) == totalHubs {
			for _, e := range failedHubs {
				return nil, e
			}
		}
		return nil, nil
	}

	// Bypass CB: hub search is best-effort; an upstream 500 on /trips/{id} must not
	// trip the breaker and break unrelated endpoints.
	params := url.Values{"stopovers": {"true"}, "polyline": {"false"}}
	var resp struct {
		Trip HAFASTrip `json:"trip"`
	}
	if err := c.get(ctx, "/trips/"+url.PathEscape(first.tripID), params, &resp); err != nil {
		return nil, err
	}
	return &resp.Trip, nil
}

// fetchDepartures fetches the departure board at stopID without going through the
// circuit breaker — hub searches are best-effort and must not trip the CB.
func (c *Client) fetchDepartures(ctx context.Context, stopID string, when time.Time, durationMins, results int) ([]HAFASDeparture, error) {
	params := url.Values{
		"when":     {when.UTC().Format(time.RFC3339)},
		"duration": {fmt.Sprintf("%d", durationMins)},
		"results":  {fmt.Sprintf("%d", results)},
	}
	var resp HAFASDeparturesResponse
	return resp.Departures, c.get(ctx, "/stops/"+stopID+"/departures", params, &resp)
}

// SearchJourneys searches for connections from→to departing after departureAfter.
func (c *Client) SearchJourneys(ctx context.Context, fromID, toID string, departureAfter time.Time, results int) ([]HAFASJourney, error) {
	params := url.Values{
		"from":      {fromID},
		"to":        {toID},
		"departure": {departureAfter.UTC().Format(time.RFC3339)},
		"results":   {fmt.Sprintf("%d", results)},
		"stopovers": {"true"},
		"polyline":  {"false"},
	}
	var resp HAFASJourneysResponse
	return resp.Journeys, c.withCB(ctx, "/journeys", params, &resp)
}

// GetTrip fetches realtime data for a specific trip ID. Never cached.
func (c *Client) GetTrip(ctx context.Context, tripID string) (*HAFASTrip, error) {
	params := url.Values{
		"stopovers": {"true"},
		"polyline":  {"false"},
	}
	var resp struct {
		Trip HAFASTrip `json:"trip"`
	}
	if err := c.withCB(ctx, "/trips/"+url.PathEscape(tripID), params, &resp); err != nil {
		return nil, err
	}
	return &resp.Trip, nil
}

func classifyHAFASPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/locations"):
		return "/locations"
	case strings.HasPrefix(path, "/journeys"):
		return "/journeys"
	case strings.HasPrefix(path, "/trips/"):
		return "/trips"
	case strings.HasPrefix(path, "/stops/"):
		return "/stops/departures"
	default:
		return "other"
	}
}

func (c *Client) withCB(ctx context.Context, path string, params url.Values, out any) error {
	if !c.cb.allow() {
		metrics.HAFASRequestsTotal.WithLabelValues(classifyHAFASPath(path), "circuit_open").Inc()
		return ErrCircuitOpen
	}
	if err := c.get(ctx, path, params, out); err != nil {
		// Context cancellation is not an upstream failure.
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			c.cb.recordFailure()
		}
		return err
	}
	c.cb.recordSuccess()
	return nil
}

func (c *Client) get(ctx context.Context, path string, params url.Values, out any) error {
	ep := classifyHAFASPath(path)
	u := c.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}

	// Acquire concurrency slot. Bounded fan-out to prevent upstream rate-limiting.
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	start := time.Now()
	// Single retry on transient upstream 5xx — DB Vendo throttles aggressively.
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err := c.doOnce(ctx, u, out)
		if err == nil {
			metrics.HAFASRequestDurationSeconds.WithLabelValues(ep).Observe(time.Since(start).Seconds())
			metrics.HAFASRequestsTotal.WithLabelValues(ep, "success").Inc()
			return nil
		}
		lastErr = err
		if !errors.Is(err, ErrUpstreamUnavailable) {
			break
		}
	}
	metrics.HAFASRequestDurationSeconds.WithLabelValues(ep).Observe(time.Since(start).Seconds())
	metrics.HAFASRequestsTotal.WithLabelValues(ep, "error").Inc()
	return lastErr
}

func (c *Client) doOnce(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if id := reqid.Get(ctx); id != "" {
		req.Header.Set("X-Request-Id", id)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("hafas fetch: %w", err)
	}
	defer func() {
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()
	}()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("%w: HTTP %d", ErrUpstreamUnavailable, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("hafas error: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

// maxTripCacheTTL bounds how long a cached trip (which carries realtime fields
// like Cancelled and delays) may be served. Without it, a far-future date caches
// for days and masks realtime changes; even same-day entries cached at 00:01
// would otherwise live ~24h.
const maxTripCacheTTL = time.Hour

func ttlUntilMidnightBerlin(date string) time.Duration {
	t, err := time.ParseInLocation("2006-01-02", date, BerlinLoc)
	if err != nil {
		return time.Minute
	}
	ttl := time.Until(t.AddDate(0, 0, 1))
	if ttl < time.Minute {
		return time.Minute
	}
	if ttl > maxTripCacheTTL {
		return maxTripCacheTTL
	}
	return ttl
}

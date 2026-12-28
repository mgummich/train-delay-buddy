package middleware

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/verspaetungsbegleiter/backend/internal/problem"
)

// RateLimiter is a per-key token-bucket limiter backed by an in-memory map.
type RateLimiter struct {
	mu      sync.Mutex
	entries map[string]*rlEntry
	limit   rate.Limit
	burst   int
}

type rlEntry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// NewRateLimiter creates a RateLimiter allowing perMinute requests per minute per key.
func NewRateLimiter(perMinute int) *RateLimiter {
	return &RateLimiter{
		entries: make(map[string]*rlEntry),
		limit:   rate.Limit(perMinute) / 60.0,
		burst:   perMinute,
	}
}

// Allow reports whether the key is within its rate limit. Thread-safe.
func (rl *RateLimiter) Allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	e, ok := rl.entries[key]
	if !ok {
		e = &rlEntry{lim: rate.NewLimiter(rl.limit, rl.burst)}
		rl.entries[key] = e
	}
	e.lastSeen = time.Now()
	return e.lim.Allow()
}

// Remaining returns the approximate remaining token count for key.
// Returns burst capacity for keys not yet seen.
func (rl *RateLimiter) Remaining(key string) int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if e, ok := rl.entries[key]; ok {
		return int(e.lim.Tokens())
	}
	return rl.burst
}

// Cleanup removes entries not seen in the last olderThan duration.
func (rl *RateLimiter) Cleanup(olderThan time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := time.Now().Add(-olderThan)
	for k, e := range rl.entries {
		if e.lastSeen.Before(cutoff) {
			delete(rl.entries, k)
		}
	}
}

// RateLimit returns an HTTP middleware that enforces both per-IP and per-install-id limits.
// Checking the IP limiter first prevents rotating spoofed X-Install-Id headers to bypass
// abuse limits or exhaust in-memory limiter entries.
func RateLimit(installLimiter, ipLimiter Limiter, perInstallLimit, perIPLimit int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := realIP(r)
			ipAllowed, ipRemaining := ipLimiter.Allow(r.Context(), ip)

			allowed := ipAllowed
			limit := perIPLimit
			remaining := ipRemaining

			installID := r.Header.Get("X-Install-Id")
			if ipAllowed && installID != "" {
				instAllowed, instRemaining := installLimiter.Allow(r.Context(), installID)
				allowed = instAllowed
				limit = perInstallLimit
				remaining = instRemaining
			}

			reset := nextMinuteUnix()
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

			if !allowed {
				w.Header().Set("Retry-After", "30")
				w.Header().Set("X-RateLimit-Remaining", "0")
				problem.Write(w, r, problem.Problem{
					Type:   "urn:verspbegl:error:rate-limit-exceeded",
					Title:  "Rate Limit Exceeded",
					Status: http.StatusTooManyRequests,
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// realIP returns the client IP for rate-limit keying.
// Trusts X-Real-IP (set by nginx from $remote_addr, not forwarded from client).
// Never trusts X-Forwarded-For — it appends client-supplied values and is spoofable.
func realIP(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func nextMinuteUnix() int64 {
	now := time.Now()
	return now.Truncate(time.Minute).Add(time.Minute).Unix()
}

package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	ActiveJourneys = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "active_journeys_total",
			Help: "Currently active poller goroutines.",
		},
	)

	PollETag304Total = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "poll_etag_304_total",
			Help: "Frontend summary polls returning 304 Not Modified.",
		},
	)

	PollETag200Total = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "poll_etag_200_total",
			Help: "Frontend summary polls returning 200 OK.",
		},
	)

	HAFASCircuitState = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "hafas_circuit_state",
			Help: "HAFAS circuit breaker state: 0=closed, 1=half-open, 2=open.",
		},
	)

	WorkerPoolDroppedTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "worker_pool_dropped_total",
			Help: "Background tasks rejected because the HAFAS worker pool queue was full.",
		},
	)

	HTTPRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests processed, partitioned by method, Chi route template, and status code.",
		},
		[]string{"method", "route", "status"},
	)

	HTTPRequestDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency distribution in seconds by method and Chi route template.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "route"},
	)

	HAFASRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hafas_requests_total",
			Help: "Outbound HAFAS upstream requests by normalized endpoint and outcome (success, error, circuit_open).",
		},
		[]string{"endpoint", "outcome"},
	)

	HAFASRequestDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "hafas_request_duration_seconds",
			Help:    "Outbound HAFAS upstream latency in seconds by normalized endpoint.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
		},
		[]string{"endpoint"},
	)

	CacheRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "valkey_cache_requests_total",
			Help: "Valkey/Redis cache lookups partitioned by cache namespace and result (hit, miss).",
		},
		[]string{"cache", "result"},
	)

	PollerLeaseTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "poller_lease_operations_total",
			Help: "Distributed poller lease operations by outcome (acquired, contended, released, error).",
		},
		[]string{"outcome"},
	)

	PollerReconcileAdoptedTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "poller_reconcile_adopted_total",
			Help: "Active journeys adopted from Postgres by the periodic multi-replica reconciler.",
		},
	)
)

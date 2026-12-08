// Package metrics defines every Prometheus metric the app exposes.
//
// OBSERVABILITY, THE BIG PICTURE — three pillars:
//  1. METRICS  numerically aggregated over time   -> "IS something wrong?"
//  2. LOGS     event-by-event records              -> "WHY is it wrong?"
//  3. TRACES   one request's full journey          -> "WHERE is it slow?"
//
// This app implements 1 and 2 properly and exposes the extension point
// for 3 (see docs/04-observability.md).
//
// WHAT PROMETHEUS IS: it periodically SCRAPES an HTTP endpoint (/metrics)
// that returns plain text, stores the numbers in a time-series DB, and
// Grafana draws them. No agent, no SDK sidecar — just a text format.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// THE "RED" METHOD — the four questions every service dashboard answers:
//   Rate      → requests per second        (are we busy?)
//   Errors    → 5xx / total ratio          (are we broken?)
//   Duration  → latency percentiles        (are we slow?)
//   (+ Saturation: CPU/memory/queue depth  (are we about to break?))

var (
	// CounterVec: a counter that fans out by label. Counters only ever go
	// UP (monotonic) — reset on process restart, which Prometheus handles.
	RequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests by method, route and status class.",
		},
		// ROUTE, not URL PATH: labeling by raw path (/api/tasks/12345)
		// creates a new time series PER TASK ID → millions of series →
		// Prometheus melts. We label with the route template instead.
		[]string{"method", "route", "status"},
	)

	// HistogramVec: observations bucketed into cumulative buckets, so we
	// can compute quantiles (p95) without keeping every sample.
	// Cost: a handful of float64s per bucket — cheap to scrape.
	RequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "http_request_duration_seconds",
			Help: "HTTP request latency.",
			// Buckets tuned for a local web app: 1ms .. 10s.
			Buckets: []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		},
		[]string{"method", "route"},
	)

	// In-flight requests: a Gauge (up AND down) — instantly shows a spike
	// of concurrent work, useful for spotting saturation.
	InFlight = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "http_requests_in_flight",
			Help: "Requests currently being handled.",
		},
	)

	// APPLICATION-level metric (not infra): does the product get used?
	// Metrics aren't only about health — business metrics live here too.
	TasksCreated = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "app_tasks_created_total",
			Help: "Total tasks created across all users.",
		},
	)

	// DB latency: proves whether slowness is the app or the database.
	DBQueryDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "db_query_duration_seconds",
			Help:    "SQL query latency by operation.",
			Buckets: []float64{.001, .005, .01, .05, .1, .25, .5, 1},
		},
		[]string{"op"},
	)

	// Ready gauge: 1 = serving traffic, 0 = not ready (e.g. DB down).
	// Alert on this: "application_ready 0 for 2 minutes".
	Ready = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "app_ready",
			Help: "1 if the app can serve traffic (DB reachable), else 0.",
		},
	)
)

// Handler returns the /metrics endpoint (the default Prometheus registry).
// promhttp serves the standard text exposition format:
//
//	# HELP http_requests_total ...
//	# TYPE http_requests_total counter
//	http_requests_total{method="GET",route="/api/tasks",status="200"} 42
func Handler() http.Handler {
	// promhttp can wrap the registry with instrumentation itself, but we
	// record in our middleware to control labels (route templates).
	return promhttp.Handler()
}

// Observe records one completed request. Called by middleware.
func Observe(method, route string, status int, d time.Duration) {
	// Label values are bounded sets: method (9 verbs), route (our ~15
	// templates), status as a CLASS (2xx/4xx/5xx) to keep cardinality tiny.
	RequestsTotal.WithLabelValues(method, route, strconv.Itoa(status/100)+"xx").Inc()
	RequestDuration.WithLabelValues(method, route).Observe(d.Seconds())
}

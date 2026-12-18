package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics holds the process's Prometheus metrics. It uses its own registry so
// nothing is registered globally and tests can create many.
type Metrics struct {
	Registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	// rateLimited counts requests refused by the rate limiter, by class.
	rateLimited *prometheus.CounterVec
	// limiterErrors counts failures of the shared rate-limit store (Redis).
	limiterErrors prometheus.Counter
	// edgeLegacy counts reports authenticated by the old shared edge token.
	edgeLegacy prometheus.Counter
}

// NewMetrics registers the HTTP metrics plus the Go and process collectors.
func NewMetrics() *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cp_http_requests_total", Help: "HTTP requests by method, route pattern and status.",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "cp_http_request_duration_seconds", Help: "HTTP request duration by method and route pattern.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		}, []string{"method", "route"}),
		rateLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cp_rate_limited_total", Help: "Requests refused by the rate limiter, by class (anon, api, heavy, auth_fail).",
		}, []string{"class"}),
		edgeLegacy: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cp_edge_ingest_legacy_total", Help: "Request-count reports from routers still using the shared token instead of their own.",
		}),
		limiterErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cp_rate_limit_store_errors_total", Help: "Failures of the shared rate-limit store; requests were limited per process meanwhile.",
		}),
	}
	m.Registry.MustRegister(m.requests, m.duration, m.rateLimited, m.limiterErrors, m.edgeLegacy,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

// observe records one finished request. route is the matched pattern, never the
// raw path, so label cardinality stays bounded.
func (m *Metrics) observe(method, route string, status int, d time.Duration) {
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(method, route).Observe(d.Seconds())
}

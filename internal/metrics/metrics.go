package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	registry        *prometheus.Registry
	requests        *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec
	dependencyErrs  *prometheus.CounterVec
	redirects       *prometheus.CounterVec
	downloads       *prometheus.CounterVec
	rateLimited     *prometheus.CounterVec
	uploadBytes     prometheus.Counter
}

func New(version string) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "link_http_requests_total",
			Help: "HTTP requests by route pattern, method and status code.",
		}, []string{"route", "method", "code"}),
		requestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "link_http_request_duration_seconds",
			Help:    "HTTP request latency by route pattern.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route"}),
		dependencyErrs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "link_dependency_errors_total",
			Help: "Failed calls to an external dependency.",
		}, []string{"dependency"}),
		redirects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "link_redirects_total",
			Help: "Successful link resolutions by link kind.",
		}, []string{"kind"}),
		downloads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "link_downloads_total",
			Help: "Downloads handed out, by type.",
		}, []string{"type"}),
		rateLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "link_rate_limited_total",
			Help: "Requests refused by the per-client rate limit, by scope.",
		}, []string{"scope"}),
		uploadBytes: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "link_upload_bytes_total",
			Help: "Bytes of uploaded files that were stored and recorded.",
		}),
	}
	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "link_build_info",
		Help: "Build version of the running binary.",
	}, []string{"version"})
	buildInfo.WithLabelValues(version).Set(1)

	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		buildInfo,
		m.requests,
		m.requestDuration,
		m.dependencyErrs,
		m.redirects,
		m.rateLimited,
		m.downloads,
		m.uploadBytes,
	)
	return m
}

func (m *Metrics) ObserveRequest(route, method string, status int, elapsed time.Duration) {
	m.requests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	m.requestDuration.WithLabelValues(route).Observe(elapsed.Seconds())
}

func (m *Metrics) DependencyError(dependency string) {
	m.dependencyErrs.WithLabelValues(dependency).Inc()
}

func (m *Metrics) Redirect(kind string) {
	m.redirects.WithLabelValues(kind).Inc()
}

func (m *Metrics) Download(kind string) {
	m.downloads.WithLabelValues(kind).Inc()
}

func (m *Metrics) RateLimited(scope string) {
	m.rateLimited.WithLabelValues(scope).Inc()
}

func (m *Metrics) UploadBytes(n int64) {
	m.uploadBytes.Add(float64(n))
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{Registry: m.registry})
}

package handlers

import (
	"context"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics for /metrics (Prometheus text format) and the admin console's
// metrics card (/api/v1/admin/metrics/summary).
//
// Auth: /metrics is NOT public. It is mounted behind RequireAdmin in
// main.go, so scraping needs an admin credential: either a logged-in
// admin's JWT (7-day expiry) or, for Prometheus, a dedicated API token
// with only the "admin" scope (created by an admin in the Tokens page,
// never expires unless an expiry is set), sent as
// `Authorization: Bearer lum_...`. See the report for a scrape_config.
//
// HTTP request metrics come from MetricsMiddleware, wired as a global
// router middleware in main.go. It is deliberately thin — a counter and a
// histogram labelled by method, chi route pattern and status — and skips
// the health/ready/metrics endpoints themselves so scraping does not
// inflate the numbers it reports.

type metricsState struct {
	registry     *prometheus.Registry
	handler      http.Handler
	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
}

func (s *Server) initMetrics() {
	s.metricsOnce.Do(func() {
		st := &metricsState{
			registry: prometheus.NewRegistry(),
			httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
				Namespace: "lumina",
				Name:      "http_requests_total",
				Help:      "Total HTTP requests handled, by method, route pattern and status code.",
			}, []string{"method", "route", "status"}),
			httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
				Namespace: "lumina",
				Name:      "http_request_duration_seconds",
				Help:      "HTTP request latency in seconds, by method and route pattern.",
			}, []string{"method", "route"}),
		}
		st.registry.MustRegister(collectors.NewGoCollector())
		st.registry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
		st.registry.MustRegister(st.httpRequests, st.httpDuration)
		st.registry.MustRegister(&appCollector{pool: s.Pool})
		st.handler = promhttp.HandlerFor(st.registry, promhttp.HandlerOpts{})
		s.metrics = st
	})
}

// MetricsHandler serves the Prometheus scrape endpoint. Authentication and
// rate limiting are applied by the route middleware in main.go; the
// handler itself only renders.
func (s *Server) MetricsHandler(w http.ResponseWriter, r *http.Request) {
	s.initMetrics()
	s.metrics.handler.ServeHTTP(w, r)
}

// MetricsMiddleware counts requests and measures latency. Chi has already
// matched the route pattern by the time the handler runs, so the pattern
// is read after next.ServeHTTP returns.
func (s *Server) MetricsMiddleware(next http.Handler) http.Handler {
	s.initMetrics()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" || r.URL.Path == "/api/health" || r.URL.Path == "/api/ready" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		route := "unmatched"
		if rc := chi.RouteContext(r.Context()); rc != nil && rc.RoutePattern() != "" {
			route = rc.RoutePattern()
		}
		status := strconv.Itoa(rw.status)
		s.metrics.httpRequests.WithLabelValues(r.Method, route, status).Inc()
		s.metrics.httpDuration.WithLabelValues(r.Method, route).Observe(time.Since(start).Seconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (rw *statusRecorder) WriteHeader(status int) {
	rw.status = status
	rw.ResponseWriter.WriteHeader(status)
}

// Flush passes through so compressed/streamed responses keep working
// through the wrapper.
func (rw *statusRecorder) Flush() {
	if f, ok := rw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// appStats is the application-level snapshot shared by the Prometheus
// collector and the JSON summary endpoint.
type appStats struct {
	Users      int64 `json:"users"`
	Assets     int64 `json:"assets"`
	Objects    int64 `json:"objects"`
	PendingMod int64 `json:"pending_mod"`
	TotalViews int64 `json:"total_views"`
	LocalBytes int64 `json:"local_bytes"`
	R2Bytes    int64 `json:"r2_bytes"`
	SavedBytes int64 `json:"saved_bytes"`
}

func queryAppStats(ctx context.Context, pool *pgxpool.Pool) appStats {
	var st appStats
	if pool == nil {
		return st
	}
	var localBytes, r2Bytes, logicalBytes int64
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&st.Users)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(view_count),0) FROM user_assets WHERE deleted_at IS NULL`).Scan(&st.Assets, &st.TotalViews)
	_ = pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(size_bytes) FILTER (WHERE storage_engine = 'local'), 0),
		       COALESCE(SUM(size_bytes) FILTER (WHERE storage_engine <> 'local'), 0),
		       COALESCE(SUM(size_bytes * GREATEST(ref_count, 1)), 0),
		       COUNT(*) FILTER (WHERE moderation_status = 'pending')
		FROM storage_objects
		WHERE blob_deleted = FALSE
	`).Scan(&st.Objects, &localBytes, &r2Bytes, &logicalBytes, &st.PendingMod)
	st.LocalBytes = localBytes
	st.R2Bytes = r2Bytes
	st.SavedBytes = logicalBytes - (localBytes + r2Bytes)
	if st.SavedBytes < 0 {
		st.SavedBytes = 0
	}
	return st
}

// appCollector queries the application counts and the pgx connection pool
// once per scrape and emits them as gauges/counters. One query round per
// scrape (not one per metric) keeps scrape cost flat.
type appCollector struct {
	pool *pgxpool.Pool
}

var appMetricDescs = []*prometheus.Desc{
	prometheus.NewDesc("lumina_users_total", "Registered users.", nil, nil),
	prometheus.NewDesc("lumina_assets_total", "Active (non-deleted) image assets.", nil, nil),
	prometheus.NewDesc("lumina_objects_total", "Physical storage objects not marked deleted.", nil, nil),
	prometheus.NewDesc("lumina_pending_moderation_total", "Storage objects awaiting moderation.", nil, nil),
	prometheus.NewDesc("lumina_total_views_total", "Total views across active assets.", nil, nil),
	prometheus.NewDesc("lumina_storage_bytes", "Physical bytes stored, by engine (local or r2).", []string{"engine"}, nil),
	prometheus.NewDesc("lumina_storage_saved_bytes", "Bytes saved by CAS deduplication (logical minus physical).", nil, nil),
	prometheus.NewDesc("lumina_db_pool_conns", "Postgres pool connections by state (total, idle, acquired).", []string{"state"}, nil),
	prometheus.NewDesc("lumina_db_pool_max_conns", "Postgres pool maximum connections.", nil, nil),
	prometheus.NewDesc("lumina_db_pool_acquire_total", "Total pool connection acquisitions.", nil, nil),
	prometheus.NewDesc("lumina_db_pool_empty_acquire_total", "Pool acquisitions that had to wait for a free connection.", nil, nil),
}

func (c *appCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range appMetricDescs {
		ch <- d
	}
}

func (c *appCollector) Collect(ch chan<- prometheus.Metric) {
	if c.pool == nil {
		return
	}
	st := queryAppStats(context.Background(), c.pool)
	emit := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	emit(appMetricDescs[0], float64(st.Users))
	emit(appMetricDescs[1], float64(st.Assets))
	emit(appMetricDescs[2], float64(st.Objects))
	emit(appMetricDescs[3], float64(st.PendingMod))
	emit(appMetricDescs[4], float64(st.TotalViews))
	emit(appMetricDescs[5], float64(st.LocalBytes), "local")
	emit(appMetricDescs[5], float64(st.R2Bytes), "r2")
	emit(appMetricDescs[6], float64(st.SavedBytes))
	stat := c.pool.Stat()
	emit(appMetricDescs[7], float64(stat.TotalConns()), "total")
	emit(appMetricDescs[7], float64(stat.IdleConns()), "idle")
	emit(appMetricDescs[7], float64(stat.AcquiredConns()), "acquired")
	emit(appMetricDescs[8], float64(stat.MaxConns()))
	ch <- prometheus.MustNewConstMetric(appMetricDescs[9], prometheus.CounterValue, float64(stat.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(appMetricDescs[10], prometheus.CounterValue, float64(stat.EmptyAcquireCount()))
}

// AdminMetricsSummary returns the same runtime/app/pool numbers as JSON
// for the admin console's metrics card. It lives in the /admin group, so
// it reuses the same admin authentication as the rest of the console.
func (s *Server) AdminMetricsSummary(w http.ResponseWriter, r *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	pool := map[string]any{"total": 0, "idle": 0, "acquired": 0, "max": 0}
	if s.Pool != nil {
		st := s.Pool.Stat()
		pool = map[string]any{
			"total": st.TotalConns(), "idle": st.IdleConns(),
			"acquired": st.AcquiredConns(), "max": st.MaxConns(),
			"acquire_total": st.AcquireCount(), "empty_acquire_total": st.EmptyAcquireCount(),
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runtime": map[string]any{
			"goroutines":       runtime.NumGoroutine(),
			"heap_alloc_bytes": mem.HeapAlloc,
			"heap_sys_bytes":   mem.HeapSys,
			"gc_cycles":        mem.NumGC,
		},
		"db_pool": pool,
		"app":     queryAppStats(r.Context(), s.Pool),
	})
}

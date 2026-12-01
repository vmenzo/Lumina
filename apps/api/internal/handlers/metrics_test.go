package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func metricsBody(t *testing.T, s *Server) string {
	t.Helper()
	rr := httptest.NewRecorder()
	s.MetricsHandler(rr, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("metrics status %d: %s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("metrics content-type %q, want Prometheus text", ct)
	}
	return rr.Body.String()
}

func TestMetricsHandlerWithNilPool(t *testing.T) {
	// No database: the handler must still render runtime/process metrics
	// and the middleware must still count requests.
	s := &Server{}
	r := chi.NewRouter()
	r.Use(s.MetricsMiddleware)
	r.Get("/ping", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("ping: %d", rr.Code)
	}
	body := metricsBody(t, s)
	for _, want := range []string{
		"go_goroutines",
		`lumina_http_requests_total{method="GET",route="/ping",status="200"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "lumina_users_total") {
		t.Fatalf("app metrics must be absent without a pool:\n%s", body)
	}
}

func TestMetricsHandlerExposesRuntimeAppAndPoolMetrics(t *testing.T) {
	s, _ := securityServer(t)
	body := metricsBody(t, s)
	for _, want := range []string{
		"go_goroutines",
		"go_memstats_alloc_bytes",
		"go_memstats_sys_bytes",
		"process_resident_memory_bytes",
		"lumina_users_total",
		"lumina_assets_total",
		"lumina_objects_total",
		"lumina_storage_bytes",
		"lumina_db_pool_conns",
		"lumina_db_pool_max_conns",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %s:\n%s", want, body)
		}
	}
	// The test fixture creates one user, so the app gauge must read 1.
	if !strings.Contains(body, "lumina_users_total 1") {
		t.Fatalf("lumina_users_total should be 1:\n%s", body)
	}
}

func TestMetricsMiddlewareCountsRequestsByRouteAndStatus(t *testing.T) {
	s, _ := securityServer(t)
	r := chi.NewRouter()
	r.Use(s.MetricsMiddleware)
	r.Get("/ping", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	r.Post("/ping", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) })
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/ping", nil),
		httptest.NewRequest(http.MethodGet, "/ping", nil),
		httptest.NewRequest(http.MethodPost, "/ping", nil),
		httptest.NewRequest(http.MethodGet, "/no-such-route", nil),
	} {
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
	}
	body := metricsBody(t, s)
	for _, want := range []string{
		`lumina_http_requests_total{method="GET",route="/ping",status="200"} 2`,
		`lumina_http_requests_total{method="POST",route="/ping",status="201"} 1`,
		`lumina_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`lumina_http_request_duration_seconds_count{method="GET",route="/ping"} 2`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %s:\n%s", want, body)
		}
	}
	// The scrape itself must not be counted (the middleware skips /metrics).
	if strings.Contains(body, `route="/metrics"`) {
		t.Fatalf("scrape endpoint counted itself:\n%s", body)
	}
}

func TestAdminMetricsSummary(t *testing.T) {
	s, _ := securityServer(t)
	rr := httptest.NewRecorder()
	s.AdminMetricsSummary(rr, httptest.NewRequest(http.MethodGet, "/api/v1/admin/metrics/summary", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("summary status %d: %s", rr.Code, rr.Body.String())
	}
	var res struct {
		Runtime struct {
			Goroutines     int   `json:"goroutines"`
			HeapAllocBytes int64 `json:"heap_alloc_bytes"`
		} `json:"runtime"`
		DBPool struct {
			Total int32 `json:"total"`
			Max   int32 `json:"max"`
		} `json:"db_pool"`
		App struct {
			Users int64 `json:"users"`
		} `json:"app"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Runtime.Goroutines <= 0 || res.Runtime.HeapAllocBytes <= 0 {
		t.Fatalf("bad runtime section: %+v", res.Runtime)
	}
	if res.DBPool.Max <= 0 || res.DBPool.Total < 0 {
		t.Fatalf("bad pool section: %+v", res.DBPool)
	}
	if res.App.Users != 1 {
		t.Fatalf("app.users=%d, want 1 (fixture tester)", res.App.Users)
	}
}

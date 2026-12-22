package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/kgh852/link/internal/metrics"
	"github.com/kgh852/link/internal/server"
)

type fixture struct {
	router    chi.Router
	metrics   *metrics.Metrics
	readiness *server.Readiness
	logs      *strings.Builder
}

func newFixture(t *testing.T, hsts bool, checks ...server.Check) fixture {
	t.Helper()
	logs := &strings.Builder{}
	f := fixture{
		metrics:   metrics.New("test"),
		readiness: server.NewReadiness(checks...),
		logs:      logs,
	}
	f.router = server.NewRouter(server.Options{
		Logger:       slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Metrics:      f.metrics,
		Readiness:    f.readiness,
		Version:      "1.2.3",
		ImageOrigins: []string{"https://objects.example.com"},
		HSTS:         hsts,
	})
	return f
}

func (f fixture) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
	return rec
}

func (f fixture) scrape() string {
	rec := httptest.NewRecorder()
	f.metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	return string(body)
}

func TestHealthzReportsVersion(t *testing.T) {
	rec := newFixture(t, false).get("/healthz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct{ Status, Version string }
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "ok" || body.Version != "1.2.3" {
		t.Errorf("body = %+v", body)
	}
}

func TestReadyzPassesWhenChecksPass(t *testing.T) {
	ok := func(context.Context) error { return nil }

	if code := newFixture(t, false, ok, ok).get("/readyz").Code; code != http.StatusOK {
		t.Errorf("status = %d, want 200", code)
	}
}

func TestReadyzFailsWithoutLeakingTheReason(t *testing.T) {
	failing := func(context.Context) error { return errors.New("postgres: connection refused") }

	rec := newFixture(t, false, failing).get("/readyz")

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "postgres") {
		t.Errorf("body leaks check error: %q", rec.Body.String())
	}
}

func TestReadyzFailsWhileDraining(t *testing.T) {
	f := newFixture(t, false)
	f.readiness.Drain()

	if code := f.get("/readyz").Code; code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	header := newFixture(t, false).get("/healthz").Header()

	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"X-Frame-Options":        "DENY",
	}
	for name, value := range want {
		if got := header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	csp := header.Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'none'", "img-src 'self' https://objects.example.com", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP %q lacks %q", csp, directive)
		}
	}
	if header.Get("Strict-Transport-Security") != "" {
		t.Error("HSTS sent although disabled")
	}
}

func TestHSTSWhenEnabled(t *testing.T) {
	header := newFixture(t, true).get("/healthz").Header()

	if !strings.HasPrefix(header.Get("Strict-Transport-Security"), "max-age=") {
		t.Errorf("HSTS = %q", header.Get("Strict-Transport-Security"))
	}
}

func TestPanicBecomes500AndIsRecorded(t *testing.T) {
	f := newFixture(t, false)
	f.router.Get("/boom/{id}", func(http.ResponseWriter, *http.Request) { panic("boom") })

	rec := f.get("/boom/42")

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if !strings.Contains(f.scrape(), `link_http_requests_total{code="500",method="GET",route="/boom/{id}"} 1`) {
		t.Errorf("500 not recorded under route pattern:\n%s", f.scrape())
	}
	if !strings.Contains(f.logs.String(), `"panic":"boom"`) {
		t.Errorf("panic not logged:\n%s", f.logs.String())
	}
}

func TestUnmatchedRoutesShareOneLabel(t *testing.T) {
	f := newFixture(t, false)
	f.get("/a/b/c")
	f.get("/x/y/z")

	if !strings.Contains(f.scrape(), `link_http_requests_total{code="404",method="GET",route="unmatched"} 2`) {
		t.Errorf("unmatched requests not grouped:\n%s", f.scrape())
	}
}

func TestRequestLogCarriesRouteStatusAndRequestID(t *testing.T) {
	f := newFixture(t, false)
	f.router.Get("/items/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })

	f.get("/items/7")

	var entry map[string]any
	for line := range strings.Lines(f.logs.String()) {
		if strings.Contains(line, `"route":"/items/{id}"`) {
			_ = json.Unmarshal([]byte(line), &entry)
		}
	}
	if entry == nil {
		t.Fatalf("no request log for route:\n%s", f.logs.String())
	}
	if entry["status"] != float64(http.StatusTeapot) || entry["request_id"] == "" || entry["duration_ms"] == nil {
		t.Errorf("log entry = %v", entry)
	}
	if strings.Contains(f.logs.String(), "/items/7") {
		t.Errorf("raw path logged instead of pattern:\n%s", f.logs.String())
	}
}

func TestProbesStayOutOfInfoLogs(t *testing.T) {
	logs := &strings.Builder{}
	router := server.NewRouter(server.Options{
		Logger:    slog.New(slog.NewJSONHandler(logs, nil)),
		Metrics:   metrics.New("test"),
		Readiness: server.NewReadiness(),
	})

	for _, path := range []string{"/healthz", "/readyz"} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
	}

	if logs.Len() != 0 {
		t.Errorf("probe requests logged at info:\n%s", logs.String())
	}
}

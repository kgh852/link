package metrics_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/metrics"
)

func scrape(t *testing.T, m *metrics.Metrics) string {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	return string(body)
}

func TestBuildInfoCarriesVersion(t *testing.T) {
	out := scrape(t, metrics.New("1.2.3"))

	if !strings.Contains(out, `link_build_info{version="1.2.3"} 1`) {
		t.Errorf("build info missing:\n%s", out)
	}
}

func TestObserveRequestCountsByRouteMethodAndCode(t *testing.T) {
	m := metrics.New("test")

	m.ObserveRequest("/{code}", http.MethodGet, http.StatusFound, 5*time.Millisecond)
	m.ObserveRequest("/{code}", http.MethodGet, http.StatusFound, 5*time.Millisecond)

	out := scrape(t, m)
	want := `link_http_requests_total{code="302",method="GET",route="/{code}"} 2`
	if !strings.Contains(out, want) {
		t.Errorf("missing %s in:\n%s", want, out)
	}
	if !strings.Contains(out, `link_http_request_duration_seconds_count{route="/{code}"} 2`) {
		t.Errorf("duration histogram missing:\n%s", out)
	}
}

func TestGoRuntimeMetricsRegistered(t *testing.T) {
	out := scrape(t, metrics.New("test"))

	if !strings.Contains(out, "go_goroutines") {
		t.Errorf("go runtime metrics missing:\n%s", out)
	}
}

func TestDependencyErrorsCountedPerDependency(t *testing.T) {
	m := metrics.New("test")

	m.DependencyError("postgres")
	m.DependencyError("postgres")

	if !strings.Contains(scrape(t, m), `link_dependency_errors_total{dependency="postgres"} 2`) {
		t.Errorf("dependency errors missing:\n%s", scrape(t, m))
	}
}

func TestRedirectsCountedByKind(t *testing.T) {
	m := metrics.New("test")

	m.Redirect("url")

	if !strings.Contains(scrape(t, m), `link_redirects_total{kind="url"} 1`) {
		t.Errorf("redirect not counted:\n%s", scrape(t, m))
	}
}

func TestDownloadsCountedByType(t *testing.T) {
	m := metrics.New("test")

	m.Download("file")

	if !strings.Contains(scrape(t, m), `link_downloads_total{type="file"} 1`) {
		t.Errorf("download not counted:\n%s", scrape(t, m))
	}
}

func TestRateLimitedCountedByScope(t *testing.T) {
	m := metrics.New("test")

	m.RateLimited("unlock")

	if !strings.Contains(scrape(t, m), `link_rate_limited_total{scope="unlock"} 1`) {
		t.Errorf("refusal not counted:\n%s", scrape(t, m))
	}
}

func TestUploadBytesAddUp(t *testing.T) {
	m := metrics.New("test")

	m.UploadBytes(1000)
	m.UploadBytes(24)

	if !strings.Contains(scrape(t, m), "link_upload_bytes_total 1024") {
		t.Errorf("upload bytes not summed:\n%s", scrape(t, m))
	}
}

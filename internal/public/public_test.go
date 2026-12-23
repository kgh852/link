package public_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kgh852/link/internal/clientip"
	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/metrics"
	"github.com/kgh852/link/internal/public"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

type fakeResolver map[string]links.Link

func (f fakeResolver) Resolve(_ context.Context, code string) (links.Link, error) {
	if code == "broken" {
		return links.Link{}, errors.New("postgres: connection reset")
	}
	l, ok := f[code]
	if !ok {
		return links.Link{}, links.ErrNotFound
	}
	return l, nil
}

type fixture struct {
	router  chi.Router
	metrics *metrics.Metrics
	repo    *fakeShareRepo
	objects fakeObjects
	limiter *fakeLimiter
	clock   *time.Time
}

func newFixture(homeURL string) fixture {
	past := now.Add(-time.Hour)
	return newFixtureWith(homeURL, fakeResolver{
		"blog":   {Code: "blog", Kind: links.KindURL, TargetURL: "https://example.com/post?id=1"},
		"old":    {Code: "old", Kind: links.KindURL, TargetURL: "https://example.com", ExpiresAt: &past},
		"off":    {Code: "off", Kind: links.KindURL, TargetURL: "https://example.com", Disabled: true},
		"photos": {ID: 1, Code: "photos", Kind: links.KindBundle, Title: "<script>alert(1)</script>여행"},
		"secret": {ID: 2, Code: "secret", Kind: links.KindBundle, Title: "Secret", PasswordHash: secretHash},
		"other":  {ID: 3, Code: "other", Kind: links.KindBundle, Title: "Other", PasswordHash: secretHash},
		"used":   {ID: 4, Code: "used", Kind: links.KindBundle, Title: "Used", MaxDownloads: &one, DownloadCount: 1},
		"oldbun": {ID: 5, Code: "oldbun", Kind: links.KindBundle, ExpiresAt: &past},
	})
}

func newFixtureWith(homeURL string, resolver fakeResolver) fixture {
	clock := now
	f := fixture{
		router: chi.NewRouter(), metrics: metrics.New("test"), clock: &clock,
		repo: &fakeShareRepo{counted: map[int64]int{}}, objects: fakeObjects{"k": "jpeg bytes", "d": "pdf bytes"},
		limiter: newFakeLimiter(),
	}
	nowFn := func() time.Time { return *f.clock }
	public.Mount(f.router, public.Deps{
		Links: resolver,
		Sharing: links.NewSharing(links.SharingDeps{
			Links: resolver, Repo: f.repo, Presigner: fakePresigner{}, Objects: f.objects, Now: nowFn,
		}),
		Metrics:      f.metrics,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:          nowFn,
		HomeURL:      homeURL,
		UnlockSecret: []byte("0123456789abcdef0123456789abcdef"),
		Limiter:      f.limiter,
		ClientIP:     clientip.New([]netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}).From,
		PageRate:     public.Rate{Count: 60, Per: time.Minute},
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
	return rec.Body.String()
}

func TestURLLinkRedirects(t *testing.T) {
	f := newFixture("")

	rec := f.get("/blog")

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "https://example.com/post?id=1" {
		t.Errorf("Location = %q", loc)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if !strings.Contains(f.scrape(), `link_redirects_total{kind="url"} 1`) {
		t.Errorf("redirect not counted:\n%s", f.scrape())
	}
}

func TestUnavailableLinks(t *testing.T) {
	cases := map[string]int{
		"/missing": http.StatusNotFound,
		"/old":     http.StatusGone,
		"/off":     http.StatusGone,
		"/broken":  http.StatusInternalServerError,
	}
	for path, want := range cases {
		t.Run(path, func(t *testing.T) {
			f := newFixture("")
			rec := f.get(path)

			if rec.Code != want {
				t.Errorf("status = %d, want %d", rec.Code, want)
			}
			if rec.Header().Get("Location") != "" {
				t.Errorf("unexpected redirect to %q", rec.Header().Get("Location"))
			}
			if strings.Contains(rec.Body.String(), "postgres") {
				t.Errorf("internal error leaked: %q", rec.Body.String())
			}
			if strings.Contains(f.scrape(), "link_redirects_total{") {
				t.Error("failed request counted as redirect")
			}
		})
	}
}

func TestHomeRedirectsWhenConfigured(t *testing.T) {
	rec := newFixture("https://www.example.com").get("/")

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://www.example.com" {
		t.Errorf("status %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestHomeIsNotFoundWithoutHomeURL(t *testing.T) {
	if code := newFixture("").get("/").Code; code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", code)
	}
}

func TestRobotsDisallowEverything(t *testing.T) {
	rec := newFixture("").get("/robots.txt")

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Disallow: /") {
		t.Errorf("status %d body %q", rec.Code, rec.Body.String())
	}
}

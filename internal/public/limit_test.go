package public_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/ratelimit"
)

type fakeLimiter struct {
	counts map[string]int
	rules  map[string]ratelimit.Rule
	ips    []netip.Addr
}

func newFakeLimiter() *fakeLimiter {
	return &fakeLimiter{counts: map[string]int{}, rules: map[string]ratelimit.Rule{}}
}

func (l *fakeLimiter) Allow(_ context.Context, rule ratelimit.Rule, ip netip.Addr) (bool, time.Duration) {
	key := rule.Scope + "|" + ip.String()
	l.counts[key]++
	l.rules[rule.Scope] = rule
	l.ips = append(l.ips, ip)
	if l.counts[key] > rule.Count {
		return false, 1500 * time.Millisecond
	}
	return true, 0
}

func (f fixture) getFrom(path, peer string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	req.RemoteAddr = peer
	return f.do(req)
}

func TestPagesAreLimitedPerClient(t *testing.T) {
	f := newFixture("")
	for range 60 {
		f.getFrom("/photos", "203.0.113.9:1000")
	}

	rec := f.getFrom("/photos", "203.0.113.9:1000")

	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "2" {
		t.Fatalf("status %d Retry-After %q, want 429 and 2 (rounded up)", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "요청이 너무 많습니다") || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("page %q cache %q", rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(f.scrape(), `link_rate_limited_total{scope="page"} 1`) {
		t.Error("refusal not counted")
	}
	if other := f.getFrom("/photos", "198.51.100.1:1000"); other.Code != http.StatusOK {
		t.Errorf("another client got %d", other.Code)
	}
}

func TestEveryPublicRouteHasItsScope(t *testing.T) {
	cases := map[string]string{
		"GET /photos":                      "page",
		"GET /nope":                        "page",
		"GET /photos/f/" + fileID.String(): "page",
		"GET /photos/zip":                  "page",
		"GET /photos/t/" + fileID.String(): "thumbnail",
		"POST /secret/unlock":              "unlock",
	}
	for route, scope := range cases {
		f := newFixture("")
		method, path, _ := strings.Cut(route, " ")
		f.do(httptest.NewRequestWithContext(context.Background(), method, path, nil))
		if len(f.limiter.rules) != 1 || f.limiter.rules[scope].Scope != scope {
			t.Errorf("%s: scopes %v, want only %s", route, f.limiter.rules, scope)
		}
	}
}

func TestLimitsPerScope(t *testing.T) {
	f := newFixture("")
	f.get("/photos")
	f.get("/photos/t/" + fileID.String())
	f.unlock("secret", "x")

	want := map[string]ratelimit.Rule{
		"page":      {Scope: "page", Count: 60, Per: time.Minute},
		"thumbnail": {Scope: "thumbnail", Count: 600, Per: time.Minute},
		"unlock":    {Scope: "unlock", Count: 5, Per: time.Minute},
	}
	for scope, rule := range want {
		if f.limiter.rules[scope] != rule {
			t.Errorf("%s: %+v, want %+v", scope, f.limiter.rules[scope], rule)
		}
	}
}

func TestUnlockIsRefusedBeforeCheckingThePassword(t *testing.T) {
	f := newFixture("")
	for range 5 {
		f.unlock("secret", "wrong")
	}

	if rec := f.unlock("secret", "pw"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("6th attempt with the right password: %d, want 429", rec.Code)
	}
}

func TestStaticAndRobotsAreNotLimited(t *testing.T) {
	f := newFixture("")
	for range 100 {
		f.get("/static/site.css")
		f.get("/robots.txt")
		f.get("/")
	}
	if len(f.limiter.ips) != 0 {
		t.Errorf("%d limiter calls, want none", len(f.limiter.ips))
	}
}

func TestLimiterSeesTheResolvedClientIP(t *testing.T) {
	f := newFixture("")
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/photos", nil)
	req.RemoteAddr = "10.42.0.7:1000"
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.1")

	f.do(req)

	if len(f.limiter.ips) != 1 || f.limiter.ips[0] != netip.MustParseAddr("198.51.100.1") {
		t.Errorf("limiter saw %v", f.limiter.ips)
	}
}

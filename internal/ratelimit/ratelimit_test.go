package ratelimit_test

import (
	"crypto/rand"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/cache"
	"github.com/kgh852/link/internal/ratelimit"
)

var (
	start   = time.Date(2027, 1, 1, 12, 0, 10, 0, time.UTC)
	visitor = netip.MustParseAddr("203.0.113.9")
	other   = netip.MustParseAddr("198.51.100.1")
	perMin  = ratelimit.Rule{Scope: "page", Count: 3, Per: time.Minute}
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func redisClient(t *testing.T) *redis.Client {
	t.Helper()
	url := os.Getenv("LINK_TEST_REDIS_URL")
	if url == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	c := redis.NewClient(opts)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

type fixture struct {
	clock     *clock
	prefix    string
	redis     *redis.Client
	redisErrs int
}

func newFixture(t *testing.T, c *redis.Client) *fixture {
	return &fixture{clock: &clock{t: start}, prefix: "test:" + rand.Text()[:8] + ":", redis: c}
}

func (f *fixture) limiter() *ratelimit.Limiter {
	return ratelimit.New(ratelimit.Deps{
		Redis:        f.redis,
		Prefix:       f.prefix,
		Secret:       []byte("0123456789abcdef0123456789abcdef"),
		Now:          f.clock.now,
		OnRedisError: func(error) { f.redisErrs++ },
	})
}

func allowN(t *testing.T, l *ratelimit.Limiter, rule ratelimit.Rule, ip netip.Addr, n int) {
	t.Helper()
	for i := range n {
		if ok, _ := l.Allow(t.Context(), rule, ip); !ok {
			t.Fatalf("request %d refused, want allowed", i+1)
		}
	}
}

func TestAllowsUpToTheLimitThenTellsWhenToRetry(t *testing.T) {
	f := newFixture(t, redisClient(t))
	l := f.limiter()

	allowN(t, l, perMin, visitor, 3)
	ok, retry := l.Allow(t.Context(), perMin, visitor)

	if ok || retry != 50*time.Second {
		t.Errorf("4th request allowed=%v retry=%s, want refused with 50s left in the window", ok, retry)
	}
}

func TestNextWindowStartsAgain(t *testing.T) {
	f := newFixture(t, redisClient(t))
	l := f.limiter()
	allowN(t, l, perMin, visitor, 3)

	f.clock.t = start.Add(50 * time.Second)

	allowN(t, l, perMin, visitor, 3)
}

func TestScopesAndVisitorsAreCountedSeparately(t *testing.T) {
	f := newFixture(t, redisClient(t))
	l := f.limiter()
	allowN(t, l, perMin, visitor, 3)

	allowN(t, l, perMin, other, 3)
	allowN(t, l, ratelimit.Rule{Scope: "unlock", Count: 3, Per: time.Minute}, visitor, 3)
}

func TestPodsShareTheCount(t *testing.T) {
	f := newFixture(t, redisClient(t))
	podA, podB := f.limiter(), f.limiter()

	allowN(t, podA, perMin, visitor, 2)
	allowN(t, podB, perMin, visitor, 1)

	if ok, _ := podA.Allow(t.Context(), perMin, visitor); ok {
		t.Error("limit was per pod, want shared through Redis")
	}
}

func TestKeysNeverHoldTheRawIP(t *testing.T) {
	f := newFixture(t, redisClient(t))
	allowN(t, f.limiter(), perMin, visitor, 1)

	keys, err := f.redis.Keys(t.Context(), f.prefix+"*").Result()
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v err %v", keys, err)
	}
	if strings.Contains(keys[0], "203.0.113") {
		t.Errorf("key %q contains the client IP", keys[0])
	}
	if ttl := f.redis.TTL(t.Context(), keys[0]).Val(); ttl <= 0 || ttl > time.Minute {
		t.Errorf("ttl %s, want the key to expire with its window", ttl)
	}
}

func TestFallsBackToProcessMemoryWhenRedisIsDown(t *testing.T) {
	dead, err := cache.Open("redis://127.0.0.1:1/0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dead.Close() })
	f := newFixture(t, dead)
	l := f.limiter()

	allowN(t, l, perMin, visitor, 3)
	ok, retry := l.Allow(t.Context(), perMin, visitor)

	if ok || retry != 50*time.Second {
		t.Errorf("allowed=%v retry=%s, want the limit kept in memory", ok, retry)
	}
	if f.redisErrs != 4 {
		t.Errorf("redis errors reported %d, want 4", f.redisErrs)
	}
	f.clock.t = start.Add(time.Minute)
	allowN(t, l, perMin, visitor, 3)
}

func TestMemoryForgetsPastWindows(t *testing.T) {
	dead, _ := cache.Open("redis://127.0.0.1:1/0")
	t.Cleanup(func() { _ = dead.Close() })
	f := newFixture(t, dead)
	l := f.limiter()
	for i := range 100 {
		allowN(t, l, perMin, netip.AddrFrom4([4]byte{203, 0, 113, byte(i)}), 1)
	}

	f.clock.t = start.Add(2 * time.Minute)
	allowN(t, l, perMin, visitor, 1)

	if n := ratelimit.MemoryEntries(l); n != 1 {
		t.Errorf("%d entries kept, want only the current window", n)
	}
}

func TestLimitsInMemoryWhileRedisCircuitIsOpen(t *testing.T) {
	dead, _ := cache.Open("redis://127.0.0.1:1/0")
	t.Cleanup(func() { _ = dead.Close() })
	dead.AddHook(cache.NewBreaker(cache.BreakerOptions{Threshold: 1, Cooldown: time.Hour, Now: time.Now, OnChange: func(bool) {}}))
	_ = dead.Ping(t.Context()).Err()
	f := newFixture(t, dead)
	l := f.limiter()

	allowN(t, l, perMin, visitor, 3)
	ok, _ := l.Allow(t.Context(), perMin, visitor)

	if ok {
		t.Error("fourth request allowed while the circuit is open")
	}
}

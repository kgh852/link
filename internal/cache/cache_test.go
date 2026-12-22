package cache_test

import (
	"crypto/rand"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/cache"
	"github.com/kgh852/link/internal/links"
)

const ttl = time.Minute

func client(t *testing.T) *redis.Client {
	t.Helper()
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	c := redis.NewClient(opts)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestOpenUsesShortTimeoutsAndOneAttempt(t *testing.T) {
	c, err := cache.Open("redis://:pw@redis.example:6380/4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	o := c.Options()
	if o.Addr != "redis.example:6380" || o.DB != 4 || o.Password != "pw" {
		t.Errorf("address %s db %d password %q not taken from the URL", o.Addr, o.DB, o.Password)
	}
	limit := 250 * time.Millisecond
	if o.DialTimeout != limit || o.ReadTimeout != limit || o.WriteTimeout != limit {
		t.Errorf("timeouts dial %s read %s write %s, want %s", o.DialTimeout, o.ReadTimeout, o.WriteTimeout, limit)
	}
	if o.DialerRetries != 1 || o.MaxRetries != 1 {
		t.Errorf("DialerRetries %d MaxRetries %d, want 1 and 1", o.DialerRetries, o.MaxRetries)
	}
}

func newLinks(t *testing.T) (*cache.Links, *redis.Client, string) {
	t.Helper()
	c := client(t)
	prefix := "test:" + rand.Text()[:8] + ":"
	return cache.NewLinks(c, ttl, prefix), c, prefix
}

func TestSetThenGet(t *testing.T) {
	lc, _, _ := newLinks(t)
	expires := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	want := links.Link{ID: 7, Code: "blog", Kind: links.KindURL, TargetURL: "https://example.com", ExpiresAt: &expires}

	if err := lc.Set(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	got, hit, err := lc.Get(t.Context(), "blog")

	if err != nil || !hit {
		t.Fatalf("hit=%v err=%v", hit, err)
	}
	if got.ID != want.ID || got.TargetURL != want.TargetURL || got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestGetMiss(t *testing.T) {
	lc, _, _ := newLinks(t)

	_, hit, err := lc.Get(t.Context(), "absent")

	if err != nil || hit {
		t.Errorf("hit=%v err=%v, want miss without error", hit, err)
	}
}

func TestSetAppliesTTL(t *testing.T) {
	lc, c, prefix := newLinks(t)
	if err := lc.Set(t.Context(), links.Link{Code: "ttl"}); err != nil {
		t.Fatal(err)
	}

	remaining, err := c.TTL(t.Context(), prefix+"ttl").Result()

	if err != nil || remaining <= 0 || remaining > ttl {
		t.Errorf("TTL = %v, %v; want within (0, %v]", remaining, err, ttl)
	}
}

func TestDelete(t *testing.T) {
	lc, _, _ := newLinks(t)
	if err := lc.Set(t.Context(), links.Link{Code: "gone"}); err != nil {
		t.Fatal(err)
	}

	if err := lc.Delete(t.Context(), "gone"); err != nil {
		t.Fatal(err)
	}
	if _, hit, _ := lc.Get(t.Context(), "gone"); hit {
		t.Error("entry still cached after Delete")
	}
}

func TestUnreachableRedisFailsFast(t *testing.T) {
	c, err := cache.Open("redis://192.0.2.1:6379/0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	lc := cache.NewLinks(c, ttl, "x:")

	start := time.Now()
	_, _, err = lc.Get(t.Context(), "any")

	if err == nil {
		t.Fatal("expected error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Get took %v against unreachable Redis, want under 1s", elapsed)
	}
}

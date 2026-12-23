package auth_test

import (
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/auth"
	"github.com/kgh852/link/internal/cache"
)

func redisClient(t *testing.T) *redis.Client {
	t.Helper()
	u := os.Getenv("LINK_TEST_REDIS_URL")
	if u == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(u)
	if err != nil {
		t.Fatal(err)
	}
	c := redis.NewClient(opts)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func newSessions(t *testing.T, c *redis.Client) (*auth.Sessions, string) {
	prefix := "test:" + rand.Text()[:8] + ":"
	return auth.NewSessions(c, prefix, 12*time.Hour), prefix
}

func TestSessionRoundTrip(t *testing.T) {
	s, _ := newSessions(t, redisClient(t))

	id, created, err := s.Create(t.Context(), auth.Identity{Subject: "u-1", Username: "kgh"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context(), id)

	if err != nil || got.Subject != "u-1" || got.Username != "kgh" || got.CSRF != created.CSRF || len(created.CSRF) < 32 {
		t.Errorf("got %+v err %v, created %+v", got, err, created)
	}
	if len(id) < 40 {
		t.Errorf("session id %q too short", id)
	}
}

func TestSessionsAreUnique(t *testing.T) {
	s, _ := newSessions(t, redisClient(t))
	a, sa, _ := s.Create(t.Context(), auth.Identity{Subject: "u"})
	b, sb, _ := s.Create(t.Context(), auth.Identity{Subject: "u"})
	if a == b || sa.CSRF == sb.CSRF {
		t.Error("two logins share an id or csrf token")
	}
}

func TestUnknownAndDeletedSessions(t *testing.T) {
	s, _ := newSessions(t, redisClient(t))
	id, _, _ := s.Create(t.Context(), auth.Identity{Subject: "u"})

	if err := s.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	for _, probe := range []string{id, "nope", ""} {
		if _, err := s.Get(t.Context(), probe); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("%q: err = %v, want ErrNoSession", probe, err)
		}
	}
}

func TestRedisHoldsOnlyAHashOfTheIDAndExpires(t *testing.T) {
	c := redisClient(t)
	s, prefix := newSessions(t, c)
	id, _, _ := s.Create(t.Context(), auth.Identity{Subject: "u"})

	keys, _ := c.Keys(t.Context(), prefix+"*").Result()
	if len(keys) != 1 || strings.Contains(keys[0], id) || !strings.HasPrefix(keys[0], prefix+"session:") {
		t.Fatalf("keys %v", keys)
	}
	if ttl := c.TTL(t.Context(), keys[0]).Val(); ttl < 11*time.Hour || ttl > 12*time.Hour {
		t.Errorf("ttl %s, want 12h", ttl)
	}
}

func TestRedisFailureIsNotMistakenForNoSession(t *testing.T) {
	dead, _ := cache.Open("redis://127.0.0.1:1/0")
	t.Cleanup(func() { _ = dead.Close() })
	s := auth.NewSessions(dead, "x:", time.Hour)

	_, err := s.Get(t.Context(), "abc")

	if err == nil || errors.Is(err, auth.ErrNoSession) {
		t.Errorf("err = %v, want a storage error", err)
	}
}

package ratelimit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/netip"
	"time"

	"github.com/redis/go-redis/v9"
)

const hashBytes = 16

type Rule struct {
	Scope string
	Count int
	Per   time.Duration
}

type Deps struct {
	Redis        *redis.Client
	Prefix       string
	Secret       []byte
	Now          func() time.Time
	OnRedisError func(error)
}

type Limiter struct {
	deps   Deps
	memory *memory
}

func New(deps Deps) *Limiter {
	return &Limiter{deps: deps, memory: newMemory()}
}

func (l *Limiter) Allow(ctx context.Context, rule Rule, ip netip.Addr) (bool, time.Duration) {
	now := l.deps.Now()
	window := now.Truncate(rule.Per)
	end := window.Add(rule.Per)
	key := fmt.Sprintf("%srl:%s:%d:%s", l.deps.Prefix, rule.Scope, window.Unix(), l.visitor(ip))
	count, err := l.incr(ctx, key, end.Sub(now))
	if err != nil {
		l.deps.OnRedisError(fmt.Errorf("rate limit %s: %w", rule.Scope, err))
		count = l.memory.incr(key, end, now)
	}
	if count > int64(rule.Count) {
		return false, end.Sub(now)
	}
	return true, 0
}

func (l *Limiter) incr(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	var incr *redis.IntCmd
	_, err := l.deps.Redis.TxPipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.Incr(ctx, key)
		p.PExpire(ctx, key, ttl)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return incr.Val(), nil
}

func (l *Limiter) visitor(ip netip.Addr) string {
	mac := hmac.New(sha256.New, l.deps.Secret)
	_, _ = mac.Write([]byte("ratelimit\x00" + ip.String()))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:hashBytes])
}

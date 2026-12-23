package cache

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrCircuitOpen = errors.New("redis circuit open")

type probeKey struct{}

type BreakerOptions struct {
	Threshold int
	Cooldown  time.Duration
	Now       func() time.Time
	OnChange  func(open bool)
}

type Breaker struct {
	opts      BreakerOptions
	mu        sync.Mutex
	failures  int
	open      bool
	openUntil time.Time
	probing   bool
}

func NewBreaker(opts BreakerOptions) *Breaker {
	return &Breaker{opts: opts}
}

func (b *Breaker) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (b *Breaker) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if insideProbe(ctx) {
			return next(ctx, cmd)
		}
		ctx, ok := b.admit(ctx)
		if !ok {
			return ErrCircuitOpen
		}
		err := next(ctx, cmd)
		b.record(err)
		return err
	}
}

func (b *Breaker) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if insideProbe(ctx) {
			return next(ctx, cmds)
		}
		ctx, ok := b.admit(ctx)
		if !ok {
			for _, cmd := range cmds {
				cmd.SetErr(ErrCircuitOpen)
			}
			return ErrCircuitOpen
		}
		err := next(ctx, cmds)
		b.record(err)
		return err
	}
}

func (b *Breaker) admit(ctx context.Context) (context.Context, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.open {
		return ctx, true
	}
	if b.probing || b.opts.Now().Before(b.openUntil) {
		return ctx, false
	}
	b.probing = true
	return context.WithValue(ctx, probeKey{}, true), true
}

func insideProbe(ctx context.Context) bool {
	return ctx.Value(probeKey{}) != nil
}

func (b *Breaker) record(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probing = false
	if !unreachable(err) {
		b.failures = 0
		b.setOpen(false)
		return
	}
	b.failures++
	if b.failures >= b.opts.Threshold {
		b.openUntil = b.opts.Now().Add(b.opts.Cooldown)
		b.setOpen(true)
	}
}

func (b *Breaker) setOpen(open bool) {
	if b.open == open {
		return
	}
	b.open = open
	b.opts.OnChange(open)
}

func unreachable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var reply redis.Error
	return !errors.As(err, &reply)
}

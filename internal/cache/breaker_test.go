package cache_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/cache"
)

type breakerFixture struct {
	now      time.Time
	changes  []bool
	calls    int
	result   error
	breaker  *cache.Breaker
	process  redis.ProcessHook
	pipeline redis.ProcessPipelineHook
}

var errConn = &net.OpError{Op: "dial", Err: errors.New("connection refused")}

func newBreakerFixture() *breakerFixture {
	f := &breakerFixture{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	f.breaker = cache.NewBreaker(cache.BreakerOptions{
		Threshold: 3,
		Cooldown:  5 * time.Second,
		Now:       func() time.Time { return f.now },
		OnChange:  func(open bool) { f.changes = append(f.changes, open) },
	})
	f.process = f.breaker.ProcessHook(func(context.Context, redis.Cmder) error {
		f.calls++
		return f.result
	})
	f.pipeline = f.breaker.ProcessPipelineHook(func(context.Context, []redis.Cmder) error {
		f.calls++
		return f.result
	})
	return f
}

func (f *breakerFixture) do(t *testing.T) error {
	t.Helper()
	return f.process(t.Context(), redis.NewStringCmd(t.Context(), "get", "k"))
}

func (f *breakerFixture) fail(t *testing.T, n int) {
	t.Helper()
	f.result = errConn
	for range n {
		_ = f.do(t)
	}
}

func TestBreakerOpensAfterConsecutiveFailures(t *testing.T) {
	f := newBreakerFixture()
	f.fail(t, 2)
	if f.calls != 2 || len(f.changes) != 0 {
		t.Fatalf("opened early: calls %d changes %v", f.calls, f.changes)
	}

	f.fail(t, 1)
	err := f.do(t)

	if !errors.Is(err, cache.ErrCircuitOpen) || f.calls != 3 {
		t.Errorf("err %v calls %d, want the fourth call skipped", err, f.calls)
	}
	if len(f.changes) != 1 || !f.changes[0] {
		t.Errorf("changes %v, want one open", f.changes)
	}
}

func TestBreakerIgnoresAnswersFromRedis(t *testing.T) {
	f := newBreakerFixture()
	for _, answer := range []error{redis.Nil, proto("WRONGTYPE"), context.Canceled, nil} {
		f.result = answer
		for range 5 {
			_ = f.do(t)
		}
	}
	f.result = nil
	if err := f.do(t); err != nil || len(f.changes) != 0 {
		t.Errorf("err %v changes %v, want closed", err, f.changes)
	}
}

func TestBreakerSuccessResetsTheCount(t *testing.T) {
	f := newBreakerFixture()
	f.fail(t, 2)
	f.result = nil
	_ = f.do(t)
	f.fail(t, 2)

	f.result = nil
	if err := f.do(t); err != nil {
		t.Errorf("err %v, want closed after interleaved success", err)
	}
}

func TestBreakerProbesOnceAfterCooldown(t *testing.T) {
	f := newBreakerFixture()
	f.fail(t, 3)
	f.now = f.now.Add(4 * time.Second)
	if err := f.do(t); !errors.Is(err, cache.ErrCircuitOpen) {
		t.Fatalf("before cooldown: %v", err)
	}

	f.now = f.now.Add(time.Second)
	var during error
	f.process = f.breaker.ProcessHook(func(ctx context.Context, _ redis.Cmder) error {
		f.calls++
		other := t.Context()
		during = f.breaker.ProcessHook(func(context.Context, redis.Cmder) error { f.calls++; return nil })(other, redis.NewStringCmd(other, "get", "k"))
		return nil
	})
	callsBefore := f.calls
	err := f.do(t)

	if err != nil || f.calls != callsBefore+1 || !errors.Is(during, cache.ErrCircuitOpen) {
		t.Errorf("probe err %v, calls +%d, concurrent call %v: want one probe and the other skipped", err, f.calls-callsBefore, during)
	}
	if len(f.changes) != 2 || f.changes[1] {
		t.Errorf("changes %v, want open then closed", f.changes)
	}
}

func TestBreakerReopensWhenProbeFails(t *testing.T) {
	f := newBreakerFixture()
	f.fail(t, 3)
	f.now = f.now.Add(5 * time.Second)

	f.fail(t, 1)
	calls := f.calls
	err := f.do(t)

	if !errors.Is(err, cache.ErrCircuitOpen) || f.calls != calls {
		t.Errorf("err %v, want open again after a failed probe", err)
	}
	f.now = f.now.Add(5 * time.Second)
	f.result = nil
	if err := f.do(t); err != nil {
		t.Errorf("second probe: %v", err)
	}
	if len(f.changes) != 2 {
		t.Errorf("changes %v, want one open and one close", f.changes)
	}
}

func TestBreakerCoversPipelines(t *testing.T) {
	f := newBreakerFixture()
	f.result = errConn
	for range 3 {
		_ = f.pipeline(t.Context(), nil)
	}
	cmd := redis.NewIntCmd(t.Context(), "incr", "k")

	err := f.pipeline(t.Context(), []redis.Cmder{cmd})

	if !errors.Is(err, cache.ErrCircuitOpen) || !errors.Is(cmd.Err(), cache.ErrCircuitOpen) || f.calls != 3 {
		t.Errorf("err %v cmd %v calls %d", err, cmd.Err(), f.calls)
	}
}

func TestDeadRedisCostsNothingOnceOpen(t *testing.T) {
	client, err := cache.Open("redis://10.255.255.1:6379/0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	client.AddHook(cache.NewBreaker(cache.BreakerOptions{Threshold: 3, Cooldown: time.Minute, Now: time.Now, OnChange: func(bool) {}}))
	for range 3 {
		_ = client.Get(t.Context(), "k").Err()
	}

	start := time.Now()
	err = client.Get(t.Context(), "k").Err()

	if !errors.Is(err, cache.ErrCircuitOpen) || time.Since(start) > 10*time.Millisecond {
		t.Errorf("err %v after %v, want an immediate skip", err, time.Since(start))
	}
}

type proto string

func (p proto) Error() string { return string(p) }
func (proto) RedisError()     {}

func TestProbeLetsItsOwnConnectionSetupThrough(t *testing.T) {
	f := newBreakerFixture()
	f.fail(t, 3)
	f.now = f.now.Add(5 * time.Second)
	var setup error
	f.process = f.breaker.ProcessHook(func(ctx context.Context, _ redis.Cmder) error {
		setup = f.breaker.ProcessPipelineHook(func(context.Context, []redis.Cmder) error { return nil })(ctx, nil)
		return setup
	})

	err := f.do(t)

	if err != nil || setup != nil {
		t.Errorf("probe %v, setup inside the probe %v: want both through", err, setup)
	}
}

type toggledProxy struct {
	t      *testing.T
	addr   string
	target string
	mu     sync.Mutex
	ln     net.Listener
	conns  []net.Conn
}

func newToggledProxy(t *testing.T, target string) *toggledProxy {
	p := &toggledProxy{t: t, target: target}
	p.up()
	t.Cleanup(p.down)
	return p
}

func (p *toggledProxy) up() {
	addr := p.addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := (&net.ListenConfig{}).Listen(p.t.Context(), "tcp", addr)
	if err != nil {
		p.t.Fatal(err)
	}
	p.addr, p.ln = ln.Addr().String(), ln
	go p.serve(ln)
}

func (p *toggledProxy) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		upstream, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", p.target)
		if err != nil {
			_ = c.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, c, upstream)
		p.mu.Unlock()
		go func() { _, _ = io.Copy(upstream, c) }()
		go func() { _, _ = io.Copy(c, upstream) }()
	}
}

func (p *toggledProxy) down() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

func TestBreakerClosesWhenRedisComesBack(t *testing.T) {
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newToggledProxy(t, opts.Addr)
	client, _ := cache.Open("redis://" + proxy.addr + "/0")
	t.Cleanup(func() { _ = client.Close() })
	changes := make(chan bool, 4)
	client.AddHook(cache.NewBreaker(cache.BreakerOptions{Threshold: 3, Cooldown: 100 * time.Millisecond, Now: time.Now, OnChange: func(open bool) { changes <- open }}))
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}

	proxy.down()
	for range 3 {
		_ = client.Ping(t.Context()).Err()
	}
	proxy.up()
	deadline := time.Now().Add(3 * time.Second)
	for err = client.Ping(t.Context()).Err(); err != nil && time.Now().Before(deadline); err = client.Ping(t.Context()).Err() {
		time.Sleep(50 * time.Millisecond)
	}

	if err != nil {
		t.Errorf("still failing 3 s after redis came back: %v", err)
	}
	if len(changes) != 2 {
		t.Errorf("%d state changes, want open then closed", len(changes))
	}
}

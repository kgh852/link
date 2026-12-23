package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/store/storetest"
)

func envFrom(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func testDatabaseURL(t *testing.T) string {
	t.Helper()
	return storetest.New(t).URL
}

func validEnv(databaseURL, httpAddr string) map[string]string {
	return map[string]string{
		"LINK_BASE_URL":             "http://localhost:8080",
		"LINK_DATABASE_URL":         databaseURL,
		"LINK_REDIS_URL":            "redis://127.0.0.1:1/0",
		"LINK_S3_ENDPOINT":          "http://minio:9000",
		"LINK_S3_REGION":            "us-east-1",
		"LINK_S3_BUCKET":            "link",
		"LINK_S3_ACCESS_KEY":        "a",
		"LINK_S3_SECRET_KEY":        "b",
		"LINK_OIDC_ISSUER":          "http://auth.local",
		"LINK_OIDC_CLIENT_ID":       "link",
		"LINK_OIDC_CLIENT_SECRET":   "c",
		"LINK_SESSION_SECRET":       base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"LINK_HTTP_ADDR":            httpAddr,
		"LINK_METRICS_ADDR":         "127.0.0.1:0",
		"LINK_SHUTDOWN_DRAIN_DELAY": "0s",
	}
}

func TestRunExitsWithEveryMissingVariable(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := run(context.Background(), envFrom(nil), &stdout, &stderr)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	for _, key := range []string{"LINK_BASE_URL", "LINK_DATABASE_URL", "LINK_SESSION_SECRET"} {
		if !strings.Contains(stderr.String(), key) {
			t.Errorf("stderr does not mention %s:\n%s", key, stderr.String())
		}
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func get(ctx context.Context, url string) (int, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, ""
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func waitReady(t *testing.T, addr string) {
	t.Helper()
	waitFor(t, "readiness", func() bool {
		code, _ := get(t.Context(), "http://"+addr+"/readyz")
		return code == http.StatusOK
	})
}

func TestRunBecomesReadyThenStopsCleanly(t *testing.T) {
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	exit := make(chan int, 1)

	go func() { exit <- run(ctx, envFrom(validEnv(testDatabaseURL(t), addr)), &stdout, &stderr) }()
	waitReady(t, addr)
	cancel()

	if code := <-exit; code != 0 {
		t.Fatalf("exit code = %d, want 0\n%s%s", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{"migrations applied", "stopped"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestRunFailsWhenDatabaseIsUnreachable(t *testing.T) {
	var stdout, stderr bytes.Buffer
	env := validEnv("postgres://link:pw@127.0.0.1:1/link?connect_timeout=2", "127.0.0.1:0")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	code := run(ctx, envFrom(env), &stdout, &stderr)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "postgres") {
		t.Errorf("error does not name postgres:\n%s", stdout.String())
	}
}

func TestRunFailsWhenPortIsTaken(t *testing.T) {
	var lc net.ListenConfig
	taken, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })
	var stdout, stderr bytes.Buffer

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	code := run(ctx, envFrom(validEnv(testDatabaseURL(t), taken.Addr().String())), &stdout, &stderr)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestReadyzFailsAndCountsErrorsWhenDatabaseGoesAway(t *testing.T) {
	db := storetest.New(t)
	addr, metricsAddr := freeAddr(t), freeAddr(t)
	env := validEnv(db.URL, addr)
	env["LINK_METRICS_ADDR"] = metricsAddr
	ctx, cancel := context.WithCancel(context.Background())
	exit := make(chan int, 1)
	go func() { exit <- run(ctx, envFrom(env), io.Discard, io.Discard) }()
	t.Cleanup(func() { cancel(); <-exit })
	waitReady(t, addr)

	db.CutConnections(t)

	waitFor(t, "readyz 503", func() bool {
		code, _ := get(t.Context(), "http://"+addr+"/readyz")
		return code == http.StatusServiceUnavailable
	})
	_, metrics := get(t.Context(), "http://"+metricsAddr+"/metrics")
	if !strings.Contains(metrics, `link_dependency_errors_total{dependency="postgres"}`) {
		t.Errorf("postgres errors not counted:\n%s", metrics)
	}
}

func startApp(t *testing.T, env map[string]string) (addr, metricsAddr string) {
	t.Helper()
	addr, metricsAddr = freeAddr(t), freeAddr(t)
	env["LINK_HTTP_ADDR"] = addr
	env["LINK_METRICS_ADDR"] = metricsAddr
	ctx, cancel := context.WithCancel(context.Background())
	exit := make(chan int, 1)
	go func() { exit <- run(ctx, envFrom(env), io.Discard, io.Discard) }()
	t.Cleanup(func() { cancel(); <-exit })
	waitReady(t, addr)
	return addr, metricsAddr
}

func insertURLLink(t *testing.T, db storetest.Database, code, target string) {
	t.Helper()
	storetest.Exec(t, db.URL, "INSERT INTO links (code, kind, target_url) VALUES ($1, 'url', $2)", code, target)
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func location(t *testing.T, url string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	resp, err := (&http.Client{CheckRedirect: noRedirect}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

func TestStoredLinkRedirectsAndIsCached(t *testing.T) {
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	db := storetest.New(t)
	env := validEnv(db.URL, "")
	env["LINK_REDIS_URL"] = redisURL
	addr, metricsAddr := startApp(t, env)
	code := "cached" + rand.Text()[:8]
	insertURLLink(t, db, code, "https://example.com/target")

	for range 2 {
		status, loc := location(t, "http://"+addr+"/"+code)
		if status != http.StatusFound || loc != "https://example.com/target" {
			t.Fatalf("status %d Location %q", status, loc)
		}
	}
	storetest.Exec(t, db.URL, "DELETE FROM links WHERE code = $1", code)

	if status, _ := location(t, "http://"+addr+"/"+code); status != http.StatusFound {
		t.Errorf("status after DB delete = %d, want 302 served from cache", status)
	}
	_, metrics := get(t.Context(), "http://"+metricsAddr+"/metrics")
	if !strings.Contains(metrics, `link_redirects_total{kind="url"} 3`) {
		t.Errorf("redirects not counted:\n%s", metrics)
	}
}

func TestRedirectsKeepWorkingWithoutRedis(t *testing.T) {
	db := storetest.New(t)
	addr, metricsAddr := startApp(t, validEnv(db.URL, ""))
	insertURLLink(t, db, "noredis", "https://example.com/fallback")

	status, loc := location(t, "http://"+addr+"/noredis")

	if status != http.StatusFound || loc != "https://example.com/fallback" {
		t.Fatalf("status %d Location %q", status, loc)
	}
	_, metrics := get(t.Context(), "http://"+metricsAddr+"/metrics")
	if !strings.Contains(metrics, `link_dependency_errors_total{dependency="redis"}`) {
		t.Errorf("redis errors not counted:\n%s", metrics)
	}
}

func TestRateLimitIsSharedBetweenPods(t *testing.T) {
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	dbURL := storetest.New(t).URL
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	pod := func() string {
		env := validEnv(dbURL, "")
		env["LINK_REDIS_URL"], env["LINK_RATE_LIMIT"] = redisURL, "3/m"
		env["LINK_SESSION_SECRET"] = base64.StdEncoding.EncodeToString(secret)
		addr, _ := startApp(t, env)
		return "http://" + addr + "/nope"
	}
	podA, podB := pod(), pod()

	for i, u := range []string{podA, podB, podA} {
		if got := send(t, http.MethodGet, u, "", "").status; got != http.StatusNotFound {
			t.Fatalf("request %d: %d, want 404 within the limit", i+1, got)
		}
	}
	got := send(t, http.MethodGet, podB, "", "")
	if got.status != http.StatusTooManyRequests {
		t.Errorf("4th request across pods: %d, want 429", got.status)
	}
}

func TestClientsBehindTheTrustedProxyAreCountedSeparately(t *testing.T) {
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_RATE_LIMIT"], env["LINK_TRUSTED_PROXIES"] = "1/m", "127.0.0.0/8,::1/128"
	addr, _ := startApp(t, env)

	for _, client := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/nope", nil)
		req.Header.Set("X-Forwarded-For", client)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("client %s: %d, want its own limit", client, resp.StatusCode)
		}
	}
}

func TestUnreachableRedisStopsCostingTimeouts(t *testing.T) {
	db := storetest.New(t)
	env := validEnv(db.URL, "")
	env["LINK_REDIS_URL"] = "redis://10.255.255.1:6379/0"
	addr, _ := startApp(t, env)
	insertURLLink(t, db, "slowredis", "https://example.com/x")
	for range 3 {
		location(t, "http://"+addr+"/slowredis")
	}

	start := time.Now()
	status, _ := location(t, "http://"+addr+"/slowredis")
	elapsed := time.Since(start)

	if status != http.StatusFound || elapsed > 100*time.Millisecond {
		t.Errorf("status %d after %v, want a redirect without waiting for redis", status, elapsed)
	}
}

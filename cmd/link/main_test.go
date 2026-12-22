package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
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
		"LINK_REDIS_URL":            "redis://r:6379/1",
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

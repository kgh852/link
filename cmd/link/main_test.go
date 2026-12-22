package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"
)

func envFrom(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func validEnv(httpAddr string) map[string]string {
	return map[string]string{
		"LINK_BASE_URL":             "http://localhost:8080",
		"LINK_DATABASE_URL":         "postgres://link:pw@db/link",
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

func TestRunStopsCleanlyWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer

	code := run(ctx, envFrom(validEnv("127.0.0.1:0")), &stdout, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0\n%s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "stopped") {
		t.Errorf("no stop log:\n%s", stdout.String())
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

	code := run(context.Background(), envFrom(validEnv(taken.Addr().String())), &stdout, &stderr)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

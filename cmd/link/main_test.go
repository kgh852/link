package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunExitsWithEveryMissingVariable(t *testing.T) {
	var stdout, stderr bytes.Buffer
	noEnv := func(string) (string, bool) { return "", false }

	code := run(noEnv, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	for _, key := range []string{"LINK_BASE_URL", "LINK_DATABASE_URL", "LINK_SESSION_SECRET"} {
		if !strings.Contains(stderr.String(), key) {
			t.Errorf("stderr does not mention %s:\n%s", key, stderr.String())
		}
	}
}

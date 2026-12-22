package config_test

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/kgh852/link/internal/config"
)

var variableName = regexp.MustCompile(`LINK_[A-Z0-9_]+`)

func variablesRead() []string {
	var keys []string
	_, _ = config.Load(func(key string) (string, bool) {
		keys = append(keys, key)
		return "", false
	})
	slices.Sort(keys)
	return slices.Compact(keys)
}

func variablesIn(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, loc := range variableName.FindAllIndex(data, -1) {
		if loc[1] < len(data) && data[loc[1]] == '*' {
			continue
		}
		keys = append(keys, string(data[loc[0]:loc[1]]))
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func TestEveryVariableIsInEnvExampleAndDocs(t *testing.T) {
	read := variablesRead()
	if len(read) < 30 {
		t.Fatalf("only %d variables recorded; Load stopped reading early", len(read))
	}
	for _, path := range []string{"../../.env.example", "../../docs/config.md"} {
		listed := variablesIn(t, path)
		for _, key := range read {
			if !slices.Contains(listed, key) {
				t.Errorf("%s is read by config but missing from %s", key, path)
			}
		}
		for _, key := range listed {
			if !slices.Contains(read, key) {
				t.Errorf("%s is in %s but config never reads it", key, path)
			}
		}
	}
}

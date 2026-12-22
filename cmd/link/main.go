package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/kgh852/link/internal/config"
)

var version = "dev"

func main() {
	os.Exit(run(os.LookupEnv, os.Stdout, os.Stderr))
}

func run(lookupEnv func(string) (string, bool), stdout, stderr io.Writer) int {
	cfg, err := config.Load(lookupEnv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}

	logger := newLogger(stdout, cfg.LogFormat, cfg.LogLevel)
	logger.Info("configuration loaded", "version", version, "config", cfg)
	return 0
}

func newLogger(w io.Writer, format string, level slog.Level) *slog.Logger {
	options := &slog.HandlerOptions{Level: level}
	if format == "text" {
		return slog.New(slog.NewTextHandler(w, options))
	}
	return slog.New(slog.NewJSONHandler(w, options))
}

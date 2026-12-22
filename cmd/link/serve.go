package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/kgh852/link/internal/config"
	"github.com/kgh852/link/internal/metrics"
	"github.com/kgh852/link/internal/server"
)

const (
	shutdownTimeout   = 25 * time.Second
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
)

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	m := metrics.New(version)
	readiness := server.NewReadiness()
	router := server.NewRouter(server.Options{
		Logger:       logger,
		Metrics:      m,
		Readiness:    readiness,
		Version:      version,
		ImageOrigins: []string{cfg.S3.Origin()},
		HSTS:         strings.HasPrefix(cfg.BaseURL, "https://"),
	})

	endpoints, err := listen(ctx, logger, cfg.HTTPAddr, router, cfg.MetricsAddr, m.Handler())
	if err != nil {
		return err
	}
	return server.Serve(ctx, server.Shutdown{
		Readiness:  readiness,
		DrainDelay: cfg.ShutdownDrainDelay,
		Timeout:    shutdownTimeout,
		Logger:     logger,
	}, endpoints...)
}

func listen(ctx context.Context, logger *slog.Logger, appAddr string, app http.Handler, metricsAddr string, metricsHandler http.Handler) ([]server.Endpoint, error) {
	appEndpoint, err := endpoint(ctx, logger, appAddr, app)
	if err != nil {
		return nil, err
	}
	if metricsAddr == "" {
		return []server.Endpoint{appEndpoint}, nil
	}
	metricsEndpoint, err := endpoint(ctx, logger, metricsAddr, metricsHandler)
	if err != nil {
		return nil, errors.Join(err, appEndpoint.Listener.Close())
	}
	return []server.Endpoint{appEndpoint, metricsEndpoint}, nil
}

func endpoint(ctx context.Context, logger *slog.Logger, addr string, handler http.Handler) (server.Endpoint, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return server.Endpoint{}, err
	}
	logger.Info("listening", "addr", ln.Addr().String())
	return server.Endpoint{
		Listener: ln,
		Server: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: readHeaderTimeout,
			IdleTimeout:       idleTimeout,
			ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		},
	}, nil
}

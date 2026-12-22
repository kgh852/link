package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/cache"
	"github.com/kgh852/link/internal/config"
	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/metrics"
	"github.com/kgh852/link/internal/public"
	"github.com/kgh852/link/internal/server"
	"github.com/kgh852/link/internal/store"
)

const (
	cacheKeyPrefix    = "link:code:"
	startupTimeout    = 30 * time.Second
	shutdownTimeout   = 25 * time.Second
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
)

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	m := metrics.New(version)
	db, err := openStore(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer db.Close()

	redisClient, err := openRedis(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() { _ = redisClient.Close() }()

	readiness := server.NewReadiness(counted(m, "postgres", db.Ping))
	router := server.NewRouter(server.Options{
		Logger:       logger,
		Metrics:      m,
		Readiness:    readiness,
		Version:      version,
		ImageOrigins: []string{cfg.S3.Origin()},
		HSTS:         strings.HasPrefix(cfg.BaseURL, "https://"),
	})
	public.Mount(router, public.Deps{
		Links:   newLinkService(cfg, db, redisClient, m, logger),
		Metrics: m,
		Logger:  logger,
		Now:     time.Now,
		HomeURL: cfg.HomeURL,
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

func openStore(ctx context.Context, cfg config.Config, logger *slog.Logger) (*store.Store, error) {
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	if !cfg.MigrateOnStart {
		return db, nil
	}
	if err := db.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	logger.Info("migrations applied")
	return db, nil
}

func openRedis(ctx context.Context, cfg config.Config, logger *slog.Logger) (*redis.Client, error) {
	client, err := cache.Open(cfg.RedisURL)
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx).Err(); err != nil {
		logger.Warn("redis unavailable at startup, serving from postgres", "error", err)
	}
	return client, nil
}

func newLinkService(cfg config.Config, db *store.Store, redisClient *redis.Client, m *metrics.Metrics, logger *slog.Logger) *links.Service {
	return links.NewService(links.Deps{
		Repo:    db,
		Cache:   cache.NewLinks(redisClient, cfg.CacheTTL, cacheKeyPrefix),
		Now:     time.Now,
		NewCode: links.GenerateCode,
		OnCacheError: func(err error) {
			m.DependencyError("redis")
			logger.Debug("link cache", "error", err)
		},
	})
}

func counted(m *metrics.Metrics, dependency string, check server.Check) server.Check {
	return func(ctx context.Context) error {
		err := check(ctx)
		if err != nil {
			m.DependencyError(dependency)
		}
		return err
	}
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

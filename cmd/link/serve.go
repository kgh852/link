package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/admin"
	"github.com/kgh852/link/internal/auth"
	"github.com/kgh852/link/internal/cache"
	"github.com/kgh852/link/internal/clientip"
	"github.com/kgh852/link/internal/config"
	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/metrics"
	"github.com/kgh852/link/internal/objects"
	"github.com/kgh852/link/internal/public"
	"github.com/kgh852/link/internal/ratelimit"
	"github.com/kgh852/link/internal/server"
	"github.com/kgh852/link/internal/store"
	"github.com/kgh852/link/internal/thumbs"
)

const (
	cacheKeyPrefix        = "link:code:"
	limitKeyPrefix        = "link:"
	sessionKeyPrefix      = "link:"
	redisBreakerThreshold = 3
	redisBreakerCooldown  = 5 * time.Second
	multipartOverhead     = 1 << 20
	startupTimeout        = 30 * time.Second
	shutdownTimeout       = 25 * time.Second
	readHeaderTimeout     = 10 * time.Second
	idleTimeout           = 120 * time.Second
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
	linkService := newLinkService(cfg, db, redisClient, m, logger)
	bucket := objects.New(s3Client(cfg, cfg.S3.Endpoint), cfg.S3.Bucket,
		objects.Upload{PartSize: cfg.Upload.PartSize, Concurrency: cfg.Upload.Concurrency})
	presigner := objects.NewPresigner(s3Client(cfg, cfg.S3.PublicEndpoint), cfg.S3.Bucket, cfg.PresignTTL)
	publicDeps := public.Deps{
		Links: linkService,
		Sharing: links.NewSharing(links.SharingDeps{
			Links:     linkService,
			Repo:      db,
			Presigner: presigner,
			Objects:   bucket,
			Now:       time.Now,
		}),
		Metrics:      m,
		Logger:       logger,
		Now:          time.Now,
		HomeURL:      cfg.HomeURL,
		UnlockSecret: cfg.SessionSecret,
		Limiter:      newLimiter(cfg, redisClient, m, logger),
		ClientIP:     clientip.New(cfg.TrustedProxies).From,
		PageRate:     public.Rate{Count: cfg.RateLimit.Count, Per: cfg.RateLimit.Per},
	}
	guard := adminGuards(router, cfg, redisClient, public.PageLimit(publicDeps), m, logger)
	adminDeps := adminDeps(cfg, db, linkService, bucket, presigner, m, logger)
	router.Group(func(r chi.Router) {
		r.Use(guard.api)
		admin.Mount(r, adminDeps)
	})
	router.Group(func(r chi.Router) {
		r.Use(guard.page)
		admin.MountPages(r, adminDeps)
	})
	public.Mount(router, publicDeps)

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
	client.AddHook(cache.NewBreaker(cache.BreakerOptions{
		Threshold: redisBreakerThreshold,
		Cooldown:  redisBreakerCooldown,
		Now:       time.Now,
		OnChange: func(open bool) {
			if open {
				logger.Warn("redis circuit open, skipping redis", "cooldown", redisBreakerCooldown)
				return
			}
			logger.Info("redis circuit closed")
		},
	}))
	if err := client.Ping(ctx).Err(); err != nil {
		logger.Warn("redis unavailable at startup, serving from postgres", "error", err)
	}
	return client, nil
}

func newLimiter(cfg config.Config, redisClient *redis.Client, m *metrics.Metrics, logger *slog.Logger) *ratelimit.Limiter {
	return ratelimit.New(ratelimit.Deps{
		Redis:  redisClient,
		Prefix: limitKeyPrefix,
		Secret: cfg.SessionSecret,
		Now:    time.Now,
		OnRedisError: func(err error) {
			m.DependencyError("redis")
			logger.Debug("rate limit", "error", err)
		},
	})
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
		DefaultBundleExpiry: cfg.DefaultBundleExpiry,
		HashPassword:        links.HashPassword,
	})
}

type guards struct {
	api  func(http.Handler) http.Handler
	page func(http.Handler) http.Handler
}

func adminGuards(router chi.Router, cfg config.Config, redisClient *redis.Client, limit func(http.Handler) http.Handler, m *metrics.Metrics, logger *slog.Logger) guards {
	if cfg.DevAdminBypass {
		logger.Warn("admin API is open without login because LINK_DEV_ADMIN_BYPASS is set")
		router.With(auth.DevBypass).Get("/api/session", auth.SessionInfo)
		return guards{api: auth.DevBypass, page: auth.DevBypass}
	}
	a := auth.New(auth.Deps{
		Provider: auth.NewOIDC(auth.OIDCConfig{
			Issuer: cfg.OIDC.Issuer, ClientID: cfg.OIDC.ClientID, ClientSecret: cfg.OIDC.ClientSecret,
			RedirectURL: cfg.BaseURL + "/auth/callback",
		}),
		Sessions:          auth.NewSessions(redisClient, sessionKeyPrefix, auth.SessionTTL),
		Secret:            cfg.SessionSecret,
		AdminGroup:        cfg.AdminGroup,
		Now:               time.Now,
		Logger:            logger,
		OnDependencyError: m.DependencyError,
	})
	router.Group(func(r chi.Router) {
		r.Use(limit)
		a.Mount(r)
	})
	return guards{api: a.RequireAdmin, page: a.RequireAdminPage}
}

func adminDeps(cfg config.Config, db *store.Store, linkService *links.Service, bucket *objects.Bucket, presigner admin.Presigner, m *metrics.Metrics, logger *slog.Logger) admin.Deps {
	return admin.Deps{
		Bundles: linkService,
		Links:   linkService,
		Files: links.NewFiles(links.FilesDeps{
			Repo:        db,
			Objects:     bucket,
			NewID:       uuid.New,
			MaxFiles:    cfg.Upload.MaxBundleFiles,
			MaxFileSize: cfg.Upload.MaxFileSize,
			OnStorageError: func(err error) {
				m.DependencyError("s3")
				logger.Warn("object storage", "error", err)
			},
			OnStored:      m.UploadBytes,
			MakeThumbnail: thumbs.Make,
		}),
		Logger:         logger,
		BaseURL:        cfg.BaseURL,
		MaxUploadBytes: cfg.Upload.MaxFileSize + multipartOverhead,
		Presigner:      presigner,
		Now:            time.Now,
		Session: func(ctx context.Context) (string, string) {
			s := auth.SessionFrom(ctx)
			return s.Username, s.CSRF
		},
	}
}

func s3Client(cfg config.Config, endpoint string) *s3.Client {
	return objects.NewClient(objects.Options{
		Endpoint:  endpoint,
		Region:    cfg.S3.Region,
		Bucket:    cfg.S3.Bucket,
		AccessKey: cfg.S3.AccessKey,
		SecretKey: cfg.S3.SecretKey,
		PathStyle: cfg.S3.ForcePathStyle,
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

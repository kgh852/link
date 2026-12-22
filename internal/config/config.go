package config

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const minSessionSecretBytes = 32

const (
	minPartSize = 5 << 20
	maxPartSize = 5 << 30
)

type Config struct {
	BaseURL              string
	DatabaseURL          string
	RedisURL             string
	S3                   S3
	OIDC                 OIDC
	SessionSecret        []byte
	HTTPAddr             string
	MetricsAddr          string
	LogLevel             slog.Level
	LogFormat            string
	AdminGroup           string
	PresignTTL           time.Duration
	Upload               Upload
	DefaultBundleExpiry  time.Duration
	CleanupInterval      time.Duration
	RetentionAfterExpiry time.Duration
	CacheTTL             time.Duration
	ShutdownDrainDelay   time.Duration
	RateLimit            Rate
	TrustedProxies       []netip.Prefix
	CountryHeader        string
	HomeURL              string
	MigrateOnStart       bool
	DevAdminBypass       bool
}

type S3 struct {
	Endpoint       string
	PublicEndpoint string
	Region         string
	Bucket         string
	AccessKey      string
	SecretKey      string
	ForcePathStyle bool
}

type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

type Upload struct {
	PartSize       int64
	Concurrency    int
	MaxFileSize    int64
	MaxBundleFiles int
}

type Rate struct {
	Count int
	Per   time.Duration
}

func Load(lookupEnv func(string) (string, bool)) (Config, error) {
	r := &reader{lookupEnv: lookupEnv}
	cfg := Config{
		BaseURL:     strings.TrimSuffix(r.absoluteURL("LINK_BASE_URL"), "/"),
		DatabaseURL: r.required("LINK_DATABASE_URL"),
		RedisURL:    r.required("LINK_REDIS_URL"),
		S3: S3{
			Endpoint:       r.absoluteURL("LINK_S3_ENDPOINT"),
			PublicEndpoint: r.optionalURL("LINK_S3_PUBLIC_ENDPOINT"),
			Region:         r.required("LINK_S3_REGION"),
			Bucket:         r.required("LINK_S3_BUCKET"),
			AccessKey:      r.required("LINK_S3_ACCESS_KEY"),
			SecretKey:      r.required("LINK_S3_SECRET_KEY"),
			ForcePathStyle: r.boolean("LINK_S3_FORCE_PATH_STYLE", true),
		},
		OIDC: OIDC{
			Issuer:       r.absoluteURL("LINK_OIDC_ISSUER"),
			ClientID:     r.required("LINK_OIDC_CLIENT_ID"),
			ClientSecret: r.required("LINK_OIDC_CLIENT_SECRET"),
		},
		SessionSecret: r.secretBytes("LINK_SESSION_SECRET", minSessionSecretBytes),
		HTTPAddr:      r.optional("LINK_HTTP_ADDR", ":8080"),
		MetricsAddr:   r.optionalOrEmpty("LINK_METRICS_ADDR", ":9090"),
		LogLevel:      r.logLevel("LINK_LOG_LEVEL", slog.LevelInfo),
		LogFormat:     r.oneOf("LINK_LOG_FORMAT", "json", "json", "text"),
		AdminGroup:    r.optional("LINK_ADMIN_GROUP", "lab-admins"),
		PresignTTL:    r.positiveDuration("LINK_PRESIGN_TTL", 10*time.Minute),
		Upload: Upload{
			PartSize:       r.size("LINK_UPLOAD_PART_SIZE", 16<<20),
			Concurrency:    r.positiveInt("LINK_UPLOAD_CONCURRENCY", 2),
			MaxFileSize:    r.size("LINK_MAX_FILE_SIZE", 1<<30),
			MaxBundleFiles: r.positiveInt("LINK_MAX_BUNDLE_FILES", 50),
		},
		DefaultBundleExpiry:  r.duration("LINK_DEFAULT_BUNDLE_EXPIRY", 168*time.Hour),
		CleanupInterval:      r.positiveDuration("LINK_CLEANUP_INTERVAL", time.Hour),
		RetentionAfterExpiry: r.duration("LINK_RETENTION_AFTER_EXPIRY", 24*time.Hour),
		CacheTTL:             r.positiveDuration("LINK_CACHE_TTL", 10*time.Minute),
		ShutdownDrainDelay:   r.duration("LINK_SHUTDOWN_DRAIN_DELAY", 5*time.Second),
		RateLimit:            r.rate("LINK_RATE_LIMIT", Rate{Count: 60, Per: time.Minute}),
		TrustedProxies:       r.prefixes("LINK_TRUSTED_PROXIES", "10.42.0.0/16"),
		CountryHeader:        r.optional("LINK_COUNTRY_HEADER", ""),
		HomeURL:              r.optionalURL("LINK_HOME_URL"),
		MigrateOnStart:       r.boolean("LINK_MIGRATE_ON_START", true),
		DevAdminBypass:       r.boolean("LINK_DEV_ADMIN_BYPASS", false),
	}
	if cfg.S3.PublicEndpoint == "" {
		cfg.S3.PublicEndpoint = cfg.S3.Endpoint
	}
	r.check(cfg.allowsDevBypass(), "LINK_DEV_ADMIN_BYPASS", "only allowed when LINK_BASE_URL is http://localhost")
	r.check(cfg.allowsSessionSecret(), "LINK_SESSION_SECRET", "the .env.example value is only allowed when LINK_BASE_URL is http://localhost")
	r.check(cfg.Upload.PartSize >= minPartSize && cfg.Upload.PartSize <= maxPartSize, "LINK_UPLOAD_PART_SIZE", "S3 parts must be 5MiB to 5GiB")
	return cfg, errors.Join(r.errs...)
}

func (c Config) allowsDevBypass() bool {
	return !c.DevAdminBypass || c.isLocalhost()
}

func (c Config) allowsSessionSecret() bool {
	return base64.StdEncoding.EncodeToString(c.SessionSecret) != ExampleSessionSecret || c.isLocalhost()
}

func (c Config) isLocalhost() bool {
	u, err := url.Parse(c.BaseURL)
	return err == nil && u.Scheme == "http" && u.Hostname() == "localhost"
}

func (s S3) Origin() string {
	u, err := url.Parse(s.PublicEndpoint)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("base_url", c.BaseURL),
		slog.String("database_url", redactURL(c.DatabaseURL)),
		slog.String("redis_url", redactURL(c.RedisURL)),
		slog.String("s3_endpoint", c.S3.Endpoint),
		slog.String("s3_public_endpoint", c.S3.PublicEndpoint),
		slog.String("s3_bucket", c.S3.Bucket),
		slog.String("oidc_issuer", c.OIDC.Issuer),
		slog.String("http_addr", c.HTTPAddr),
		slog.String("metrics_addr", c.MetricsAddr),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("admin_group", c.AdminGroup),
		slog.String("default_bundle_expiry", c.DefaultBundleExpiry.String()),
		slog.Int64("max_file_size", c.Upload.MaxFileSize),
		slog.Bool("dev_admin_bypass", c.DevAdminBypass),
	)
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "***"
	}
	return u.Redacted()
}

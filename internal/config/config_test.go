package config_test

import (
	"encoding/base64"
	"log/slog"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/config"
)

var secret = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

func requiredEnv() map[string]string {
	return map[string]string{
		"LINK_BASE_URL":           "https://go.example.com",
		"LINK_DATABASE_URL":       "postgres://link:pw@db:5432/link",
		"LINK_REDIS_URL":          "redis://:pw@redis:6379/1",
		"LINK_S3_ENDPOINT":        "https://s3.example.com",
		"LINK_S3_REGION":          "ap-tokyo-1",
		"LINK_S3_BUCKET":          "link",
		"LINK_S3_ACCESS_KEY":      "access",
		"LINK_S3_SECRET_KEY":      "s3secret",
		"LINK_OIDC_ISSUER":        "https://auth.example.com/application/o/link/",
		"LINK_OIDC_CLIENT_ID":     "link",
		"LINK_OIDC_CLIENT_SECRET": "oidcsecret",
		"LINK_SESSION_SECRET":     secret,
	}
}

func load(env map[string]string) (config.Config, error) {
	return config.Load(func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	})
}

func with(overrides map[string]string) map[string]string {
	env := requiredEnv()
	for k, v := range overrides {
		env[k] = v
	}
	return env
}

func TestLoadReportsEveryMissingRequiredVariable(t *testing.T) {
	_, err := load(map[string]string{})
	if err == nil {
		t.Fatal("expected error")
	}
	for key := range requiredEnv() {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s:\n%v", key, err)
		}
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := load(requiredEnv())
	if err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		name      string
		got, want any
	}{
		{"HTTPAddr", cfg.HTTPAddr, ":8080"},
		{"MetricsAddr", cfg.MetricsAddr, ":9090"},
		{"LogLevel", cfg.LogLevel, slog.LevelInfo},
		{"LogFormat", cfg.LogFormat, "json"},
		{"AdminGroup", cfg.AdminGroup, "lab-admins"},
		{"S3.ForcePathStyle", cfg.S3.ForcePathStyle, true},
		{"PresignTTL", cfg.PresignTTL, 10 * time.Minute},
		{"Upload.PartSize", cfg.Upload.PartSize, int64(16 << 20)},
		{"Upload.Concurrency", cfg.Upload.Concurrency, 2},
		{"Upload.MaxFileSize", cfg.Upload.MaxFileSize, int64(1 << 30)},
		{"Upload.MaxBundleFiles", cfg.Upload.MaxBundleFiles, 50},
		{"DefaultBundleExpiry", cfg.DefaultBundleExpiry, 168 * time.Hour},
		{"CleanupInterval", cfg.CleanupInterval, time.Hour},
		{"RetentionAfterExpiry", cfg.RetentionAfterExpiry, 24 * time.Hour},
		{"CacheTTL", cfg.CacheTTL, 10 * time.Minute},
		{"ShutdownDrainDelay", cfg.ShutdownDrainDelay, 5 * time.Second},
		{"RateLimit", cfg.RateLimit, config.Rate{Count: 60, Per: time.Minute}},
		{"CountryHeader", cfg.CountryHeader, ""},
		{"HomeURL", cfg.HomeURL, ""},
		{"MigrateOnStart", cfg.MigrateOnStart, true},
		{"DevAdminBypass", cfg.DevAdminBypass, false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}

	wantProxies := []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}
	if len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0] != wantProxies[0] {
		t.Errorf("TrustedProxies = %v, want %v", cfg.TrustedProxies, wantProxies)
	}
}

func TestLoadParsesOverrides(t *testing.T) {
	cfg, err := load(with(map[string]string{
		"LINK_UPLOAD_PART_SIZE":      "8MiB",
		"LINK_MAX_FILE_SIZE":         "512KiB",
		"LINK_DEFAULT_BUNDLE_EXPIRY": "0",
		"LINK_RATE_LIMIT":            "10/s",
		"LINK_TRUSTED_PROXIES":       "10.0.0.0/8, 192.168.0.0/16",
		"LINK_LOG_LEVEL":             "debug",
		"LINK_METRICS_ADDR":          "",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Upload.PartSize != 8<<20 {
		t.Errorf("PartSize = %d", cfg.Upload.PartSize)
	}
	if cfg.Upload.MaxFileSize != 512<<10 {
		t.Errorf("MaxFileSize = %d", cfg.Upload.MaxFileSize)
	}
	if cfg.DefaultBundleExpiry != 0 {
		t.Errorf("DefaultBundleExpiry = %v", cfg.DefaultBundleExpiry)
	}
	if cfg.RateLimit != (config.Rate{Count: 10, Per: time.Second}) {
		t.Errorf("RateLimit = %v", cfg.RateLimit)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Errorf("TrustedProxies = %v", cfg.TrustedProxies)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v", cfg.LogLevel)
	}
	if cfg.MetricsAddr != "" {
		t.Errorf("MetricsAddr = %q, want empty", cfg.MetricsAddr)
	}
}

func TestLoadRejectsMalformedValues(t *testing.T) {
	cases := map[string]string{
		"LINK_BASE_URL":              "go.example.com",
		"LINK_S3_ENDPOINT":           "minio:9000",
		"LINK_HOME_URL":              "www.example.com",
		"LINK_OIDC_ISSUER":           "/application/o/link/",
		"LINK_SESSION_SECRET":        base64.StdEncoding.EncodeToString([]byte("short")),
		"LINK_PRESIGN_TTL":           "ten minutes",
		"LINK_UPLOAD_PART_SIZE":      "16MB",
		"LINK_MAX_FILE_SIZE":         "0MiB",
		"LINK_UPLOAD_CONCURRENCY":    "0",
		"LINK_MAX_BUNDLE_FILES":      "many",
		"LINK_RATE_LIMIT":            "60/day",
		"LINK_TRUSTED_PROXIES":       "10.42.0.0",
		"LINK_LOG_LEVEL":             "loud",
		"LINK_LOG_FORMAT":            "xml",
		"LINK_MIGRATE_ON_START":      "yes please",
		"LINK_CACHE_TTL":             "-1m",
		"LINK_SHUTDOWN_DRAIN_DELAY":  "-5s",
		"LINK_DEFAULT_BUNDLE_EXPIRY": "-1h",
	}
	for key, value := range cases {
		t.Run(key, func(t *testing.T) {
			_, err := load(with(map[string]string{key: value}))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("%s=%q: got %v, want error naming %s", key, value, err, key)
			}
		})
	}
}

func TestLoadCollectsMissingAndMalformedTogether(t *testing.T) {
	env := with(map[string]string{"LINK_LOG_LEVEL": "loud"})
	delete(env, "LINK_S3_BUCKET")

	_, err := load(env)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, key := range []string{"LINK_S3_BUCKET", "LINK_LOG_LEVEL"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s:\n%v", key, err)
		}
	}
}

func TestDevAdminBypassOnlyOnLocalhost(t *testing.T) {
	cases := []struct {
		baseURL string
		ok      bool
	}{
		{"http://localhost:8080", true},
		{"http://localhost", true},
		{"https://go.example.com", false},
		{"http://localhost.example.com", false},
		{"http://127.0.0.1:8080", false},
		{"https://localhost:8080", false},
	}
	for _, c := range cases {
		t.Run(c.baseURL, func(t *testing.T) {
			_, err := load(with(map[string]string{
				"LINK_BASE_URL":         c.baseURL,
				"LINK_DEV_ADMIN_BYPASS": "true",
			}))
			if (err == nil) != c.ok {
				t.Fatalf("got %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestLogValueHidesSecrets(t *testing.T) {
	cfg, err := load(requiredEnv())
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	slog.New(slog.NewTextHandler(&out, nil)).Info("config", "config", cfg)

	for _, leaked := range []string{"pw@", "s3secret", "oidcsecret", secret} {
		if strings.Contains(out.String(), leaked) {
			t.Errorf("log contains secret %q:\n%s", leaked, out.String())
		}
	}
	if !strings.Contains(out.String(), "https://go.example.com") {
		t.Errorf("log lost non-secret value:\n%s", out.String())
	}
}

func TestS3Origin(t *testing.T) {
	cfg, err := load(with(map[string]string{"LINK_S3_ENDPOINT": "https://ns.compat.objectstorage.ap-tokyo-1.oraclecloud.com/"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.S3.Origin(); got != "https://ns.compat.objectstorage.ap-tokyo-1.oraclecloud.com" {
		t.Errorf("Origin() = %q", got)
	}
}

func TestURLNormalization(t *testing.T) {
	cfg, err := load(with(map[string]string{"LINK_BASE_URL": "https://go.example.com/"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://go.example.com" {
		t.Errorf("BaseURL = %q, want trailing slash removed", cfg.BaseURL)
	}
	if cfg.OIDC.Issuer != "https://auth.example.com/application/o/link/" {
		t.Errorf("Issuer = %q, want it unchanged because OIDC compares issuers exactly", cfg.OIDC.Issuer)
	}
}

func TestHomeURL(t *testing.T) {
	cfg, err := load(with(map[string]string{"LINK_HOME_URL": "https://www.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HomeURL != "https://www.example.com" {
		t.Errorf("HomeURL = %q", cfg.HomeURL)
	}
}

func TestUploadPartSizeStaysWithinS3Limits(t *testing.T) {
	for value, ok := range map[string]bool{"4MiB": false, "5MiB": true, "5GiB": true, "6GiB": false} {
		_, err := load(with(map[string]string{"LINK_UPLOAD_PART_SIZE": value}))
		if ok && err != nil {
			t.Errorf("%s rejected: %v", value, err)
		}
		if !ok && (err == nil || !strings.Contains(err.Error(), "LINK_UPLOAD_PART_SIZE")) {
			t.Errorf("%s: got %v, want an error naming LINK_UPLOAD_PART_SIZE", value, err)
		}
	}
}

func TestExampleSessionSecretOnlyOnLocalhost(t *testing.T) {
	example := config.ExampleSessionSecret
	if _, err := load(with(map[string]string{"LINK_SESSION_SECRET": example, "LINK_BASE_URL": "http://localhost:8080"})); err != nil {
		t.Errorf("refused on localhost: %v", err)
	}
	_, err := load(with(map[string]string{"LINK_SESSION_SECRET": example, "LINK_BASE_URL": "https://go.example.com"}))
	if err == nil || !strings.Contains(err.Error(), "LINK_SESSION_SECRET") {
		t.Errorf("got %v, want the example secret refused outside localhost", err)
	}
}

func TestExampleSessionSecretMatchesEnvExample(t *testing.T) {
	data, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "LINK_SESSION_SECRET="+config.ExampleSessionSecret+"\n") {
		t.Error(".env.example does not use config.ExampleSessionSecret, so the guard would not catch it")
	}
}

func TestS3PublicEndpointDefaultsToEndpoint(t *testing.T) {
	cfg, err := load(with(map[string]string{"LINK_S3_ENDPOINT": "http://s3:8333"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.S3.PublicEndpoint != "http://s3:8333" {
		t.Errorf("PublicEndpoint = %q, want the endpoint when unset", cfg.S3.PublicEndpoint)
	}
}

func TestS3PublicEndpointDrivesTheBrowserOrigin(t *testing.T) {
	cfg, err := load(with(map[string]string{"LINK_S3_ENDPOINT": "http://s3:8333", "LINK_S3_PUBLIC_ENDPOINT": "http://localhost:8333"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.S3.PublicEndpoint != "http://localhost:8333" || cfg.S3.Origin() != "http://localhost:8333" {
		t.Errorf("PublicEndpoint %q Origin %q", cfg.S3.PublicEndpoint, cfg.S3.Origin())
	}
}

func TestS3PublicEndpointMustBeAbsolute(t *testing.T) {
	_, err := load(with(map[string]string{"LINK_S3_PUBLIC_ENDPOINT": "localhost:8333"}))
	if err == nil || !strings.Contains(err.Error(), "LINK_S3_PUBLIC_ENDPOINT") {
		t.Errorf("got %v", err)
	}
}

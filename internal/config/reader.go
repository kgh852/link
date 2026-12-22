package config

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type reader struct {
	lookupEnv func(string) (string, bool)
	errs      []error
}

func (r *reader) fail(key, format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf("%s: %s", key, fmt.Sprintf(format, args...)))
}

func (r *reader) check(ok bool, key, message string) {
	if !ok {
		r.fail(key, "%s", message)
	}
}

func (r *reader) lookup(key string) (string, bool) {
	value, _ := r.lookupEnv(key)
	value = strings.TrimSpace(value)
	return value, value != ""
}

func (r *reader) required(key string) string {
	value, ok := r.lookup(key)
	r.check(ok, key, "required")
	return value
}

func (r *reader) optional(key, fallback string) string {
	if value, ok := r.lookup(key); ok {
		return value
	}
	return fallback
}

func (r *reader) optionalOrEmpty(key, fallback string) string {
	value, set := r.lookupEnv(key)
	if !set {
		return fallback
	}
	return strings.TrimSpace(value)
}

func parseOptional[T any](r *reader, key string, fallback T, parse func(string) (T, error)) T {
	raw, ok := r.lookup(key)
	if !ok {
		return fallback
	}
	value, err := parse(raw)
	if err != nil {
		r.fail(key, "%q: %v", raw, err)
		return fallback
	}
	return value
}

func (r *reader) absoluteURL(key string) string {
	return r.checkURL(key, r.required(key))
}

func (r *reader) optionalURL(key string) string {
	return r.checkURL(key, r.optional(key, ""))
}

func (r *reader) checkURL(key, raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		r.fail(key, "%q: want an absolute http(s) URL", raw)
	}
	return raw
}

func (r *reader) secretBytes(key string, minLen int) []byte {
	raw := r.required(key)
	if raw == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		r.fail(key, "not valid base64")
		return nil
	}
	r.check(len(decoded) >= minLen, key, fmt.Sprintf("want at least %d bytes, got %d", minLen, len(decoded)))
	return decoded
}

func (r *reader) boolean(key string, fallback bool) bool {
	return parseOptional(r, key, fallback, strconv.ParseBool)
}

func (r *reader) positiveInt(key string, fallback int) int {
	return parseOptional(r, key, fallback, func(s string) (int, error) {
		n, err := strconv.Atoi(s)
		if err == nil && n <= 0 {
			err = fmt.Errorf("must be positive")
		}
		return n, err
	})
}

func (r *reader) duration(key string, fallback time.Duration) time.Duration {
	return parseOptional(r, key, fallback, func(s string) (time.Duration, error) {
		d, err := time.ParseDuration(s)
		if err == nil && d < 0 {
			err = fmt.Errorf("must not be negative")
		}
		return d, err
	})
}

func (r *reader) positiveDuration(key string, fallback time.Duration) time.Duration {
	return parseOptional(r, key, fallback, func(s string) (time.Duration, error) {
		d, err := time.ParseDuration(s)
		if err == nil && d <= 0 {
			err = fmt.Errorf("must be positive")
		}
		return d, err
	})
}

func (r *reader) size(key string, fallback int64) int64 {
	return parseOptional(r, key, fallback, parseSize)
}

func (r *reader) rate(key string, fallback Rate) Rate {
	return parseOptional(r, key, fallback, parseRate)
}

func (r *reader) logLevel(key string, fallback slog.Level) slog.Level {
	return parseOptional(r, key, fallback, func(s string) (slog.Level, error) {
		var level slog.Level
		err := level.UnmarshalText([]byte(s))
		return level, err
	})
}

func (r *reader) oneOf(key, fallback string, allowed ...string) string {
	value := r.optional(key, fallback)
	r.check(slices.Contains(allowed, value), key, fmt.Sprintf("%q: want one of %s", value, strings.Join(allowed, ", ")))
	return value
}

func (r *reader) prefixes(key, fallback string) []netip.Prefix {
	return parseOptional(r, key, mustPrefixes(fallback), parsePrefixes)
}

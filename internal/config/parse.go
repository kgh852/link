package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

var sizeUnits = []struct {
	suffix     string
	multiplier int64
}{
	{"GiB", 1 << 30},
	{"MiB", 1 << 20},
	{"KiB", 1 << 10},
}

var rateUnits = map[string]time.Duration{
	"s": time.Second,
	"m": time.Minute,
	"h": time.Hour,
}

func parseSize(s string) (int64, error) {
	number, multiplier := s, int64(1)
	for _, unit := range sizeUnits {
		if trimmed, ok := strings.CutSuffix(s, unit.suffix); ok {
			number, multiplier = trimmed, unit.multiplier
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(number), 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("want a positive size such as 512KiB, 16MiB or 1GiB")
	}
	return n * multiplier, nil
}

func parseRate(s string) (Rate, error) {
	count, unit, ok := strings.Cut(s, "/")
	per, known := rateUnits[unit]
	n, err := strconv.Atoi(count)
	if !ok || !known || err != nil || n <= 0 {
		return Rate{}, errors.New("want <count>/<s|m|h>, for example 60/m")
	}
	return Rate{Count: n, Per: per}, nil
}

func parsePrefixes(s string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("want comma-separated CIDRs: %w", err)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func mustPrefixes(s string) []netip.Prefix {
	prefixes, err := parsePrefixes(s)
	if err != nil {
		panic(err)
	}
	return prefixes
}

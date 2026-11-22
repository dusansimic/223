// Package config parses application configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings.
type Config struct {
	DatabaseURL    string
	ListenAddr     string
	MetricsAddr    string
	CookieSecure   bool
	PublicOrigin   string
	TrustedProxies []string
	MissedGrace    time.Duration
	SendGapMin     time.Duration
	SendGapMax     time.Duration
	MaxAttempts    int
	FakeSend       bool
}

// Load reads configuration using os.Getenv.
func Load() (Config, error) { return LoadFrom(os.Getenv) }

// LoadFrom reads configuration using the given lookup function.
func LoadFrom(get func(string) string) (Config, error) {
	c := Config{
		DatabaseURL:  get("DATABASE_URL"),
		ListenAddr:   str(get, "LISTEN_ADDR", ":8080"),
		MetricsAddr:  str(get, "METRICS_ADDR", ":9090"),
		PublicOrigin: get("PUBLIC_ORIGIN"),
	}
	for _, p := range strings.Split(get("TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.TrustedProxies = append(c.TrustedProxies, p)
		}
	}
	var err error
	if c.CookieSecure, err = boolean(get, "COOKIE_SECURE", true); err != nil {
		return c, err
	}
	if c.FakeSend, err = boolean(get, "WASCHED_FAKE_SEND", false); err != nil {
		return c, err
	}
	if c.MissedGrace, err = dur(get, "MISSED_GRACE", 30*time.Minute); err != nil {
		return c, err
	}
	if c.SendGapMin, err = dur(get, "SEND_GAP_MIN", 4*time.Second); err != nil {
		return c, err
	}
	if c.SendGapMax, err = dur(get, "SEND_GAP_MAX", 12*time.Second); err != nil {
		return c, err
	}
	if c.SendGapMax < c.SendGapMin {
		return c, fmt.Errorf("SEND_GAP_MAX (%s) < SEND_GAP_MIN (%s)", c.SendGapMax, c.SendGapMin)
	}
	c.MaxAttempts = 6
	if v := get("MAX_ATTEMPTS"); v != "" {
		if c.MaxAttempts, err = strconv.Atoi(v); err != nil || c.MaxAttempts < 1 {
			return c, fmt.Errorf("MAX_ATTEMPTS: invalid value %q", v)
		}
	}
	return c, nil
}

func str(get func(string) string, k, def string) string {
	if v := get(k); v != "" {
		return v
	}
	return def
}

func boolean(get func(string) string, k string, def bool) (bool, error) {
	v := get(k)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def, fmt.Errorf("%s: invalid bool %q", k, v)
	}
	return b, nil
}

func dur(get func(string) string, k string, def time.Duration) (time.Duration, error) {
	v := get(k)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def, fmt.Errorf("%s: invalid duration %q", k, v)
	}
	return d, nil
}

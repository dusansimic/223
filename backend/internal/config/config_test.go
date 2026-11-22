package config

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	c, err := LoadFrom(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || c.MetricsAddr != ":9090" || !c.CookieSecure || c.FakeSend {
		t.Fatalf("bad defaults: %+v", c)
	}
	if c.MissedGrace != 30*time.Minute || c.SendGapMin != 4*time.Second || c.SendGapMax != 12*time.Second || c.MaxAttempts != 6 {
		t.Fatalf("bad defaults: %+v", c)
	}
}

func TestOverrides(t *testing.T) {
	c, err := LoadFrom(env(map[string]string{
		"LISTEN_ADDR": ":1", "COOKIE_SECURE": "false", "TRUSTED_PROXIES": "10.0.0.0/8, 172.16.0.0/12",
		"MISSED_GRACE": "5m", "MAX_ATTEMPTS": "3", "WASCHED_FAKE_SEND": "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":1" || c.CookieSecure || !c.FakeSend || c.MaxAttempts != 3 || c.MissedGrace != 5*time.Minute {
		t.Fatalf("bad: %+v", c)
	}
	if len(c.TrustedProxies) != 2 || c.TrustedProxies[1] != "172.16.0.0/12" {
		t.Fatalf("proxies: %v", c.TrustedProxies)
	}
}

func TestInvalid(t *testing.T) {
	for _, m := range []map[string]string{
		{"COOKIE_SECURE": "maybe"},
		{"MISSED_GRACE": "x"},
		{"MAX_ATTEMPTS": "0"},
		{"SEND_GAP_MIN": "10s", "SEND_GAP_MAX": "1s"},
	} {
		if _, err := LoadFrom(env(m)); err == nil {
			t.Errorf("expected error for %v", m)
		}
	}
}

package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(envMap(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != 9191 {
		t.Errorf("Port = %d, want 9191", cfg.Port)
	}
	if cfg.Addr() != ":9191" {
		t.Errorf("Addr = %q, want :9191", cfg.Addr())
	}
	if cfg.DataDir != "/data" || cfg.DBPath != "/data/riskwatch.db" {
		t.Errorf("DataDir/DBPath = %q/%q", cfg.DataDir, cfg.DBPath)
	}
	if cfg.LogLevel != "info" || cfg.LogFormat != "text" {
		t.Errorf("log = %q/%q", cfg.LogLevel, cfg.LogFormat)
	}
	if cfg.ShutdownTimeout != 15*time.Second {
		t.Errorf("ShutdownTimeout = %v", cfg.ShutdownTimeout)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := Load(envMap(map[string]string{
		"RISKWATCH_HOST":                "127.0.0.1",
		"RISKWATCH_PORT":                "8080",
		"RISKWATCH_DATA_DIR":            "/srv/rw",
		"RISKWATCH_LOG_LEVEL":           "DEBUG",
		"RISKWATCH_LOG_FORMAT":          "json",
		"RISKWATCH_BASE_URL":            "https://tv.example.test/",
		"RISKWATCH_THESPORTSDB_API_KEY": " k123 ",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr() != "127.0.0.1:8080" {
		t.Errorf("Addr = %q", cfg.Addr())
	}
	if cfg.DBPath != "/srv/rw/riskwatch.db" {
		t.Errorf("DBPath = %q", cfg.DBPath)
	}
	if cfg.LogLevel != "debug" || cfg.LogFormat != "json" {
		t.Errorf("log = %q/%q", cfg.LogLevel, cfg.LogFormat)
	}
	if cfg.BaseURL != "https://tv.example.test" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.TheSportsDBKey != "k123" {
		t.Errorf("TheSportsDBKey = %q", cfg.TheSportsDBKey)
	}
}

func TestLoadInvalid(t *testing.T) {
	tests := []struct {
		name, key, value, wantErr string
	}{
		{"port not a number", "RISKWATCH_PORT", "abc", "PORT"},
		{"port out of range", "RISKWATCH_PORT", "70000", "PORT"},
		{"bad log level", "RISKWATCH_LOG_LEVEL", "loud", "LOG_LEVEL"},
		{"bad log format", "RISKWATCH_LOG_FORMAT", "xml", "LOG_FORMAT"},
		{"bad base url", "RISKWATCH_BASE_URL", "tv.example.test", "BASE_URL"},
		{"bad cast url", "RISKWATCH_CAST_URL", "192.168.1.20:9191", "CAST_URL"},
		{"bad shutdown timeout", "RISKWATCH_SHUTDOWN_TIMEOUT", "soon", "SHUTDOWN_TIMEOUT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(envMap(map[string]string{tt.key: tt.value}))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want mention of %s", err, tt.wantErr)
			}
		})
	}
}

func TestTrustedProxies(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == EnvPrefix+"TRUSTED_PROXIES" {
				return v
			}
			return ""
		}
	}
	cfg, err := Load(env(""))
	if err != nil || len(cfg.TrustedProxies) != 6 {
		t.Fatalf("default: %v %v", cfg.TrustedProxies, err)
	}
	cfg, err = Load(env("none"))
	if err != nil || len(cfg.TrustedProxies) != 0 {
		t.Fatalf("none: %v %v", cfg.TrustedProxies, err)
	}
	cfg, err = Load(env("203.0.113.7, 198.51.100.0/24"))
	if err != nil || len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0].Bits() != 32 {
		t.Fatalf("list: %v %v", cfg.TrustedProxies, err)
	}
	if _, err := Load(env("not-an-ip")); err == nil {
		t.Fatal("bad value accepted")
	}
}

func TestTrustedProxiesCloudflare(t *testing.T) {
	env := map[string]string{EnvPrefix + "TRUSTED_PROXIES": "127.0.0.1, cloudflare"}
	cfg, err := Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxies) != 1+len(cloudflareRanges) {
		t.Fatalf("proxies = %v", cfg.TrustedProxies)
	}
	edge := netip.MustParseAddr("104.16.1.1")
	found := false
	for _, p := range cfg.TrustedProxies {
		found = found || p.Contains(edge)
	}
	if !found {
		t.Fatal("a Cloudflare edge address isn't trusted")
	}
}

func TestEmbedOrigins(t *testing.T) {
	load := func(v string) (Config, error) {
		return Load(func(k string) string {
			if k == EnvPrefix+"EMBED_ORIGINS" {
				return v
			}
			return ""
		})
	}
	cfg, err := load("")
	if err != nil || len(cfg.EmbedOrigins) != 0 {
		t.Fatalf("default: %v %v", cfg.EmbedOrigins, err)
	}
	cfg, err = load("https://Colony.example.com/, http://192.168.1.20:8080 https://a.example:443,http://[fd00::1]:80")
	want := []string{"https://colony.example.com", "http://192.168.1.20:8080", "https://a.example", "http://[fd00::1]"}
	if err != nil || !slices.Equal(cfg.EmbedOrigins, want) {
		t.Fatalf("list: %v %v", cfg.EmbedOrigins, err)
	}
	for _, bad := range []string{"*", "https://*", "https://*.example.com", "colony.example.com", "https://a.example/board", "ftp://a.example", "https://a.example;script-src"} {
		if cfg, err := load(bad); err == nil {
			t.Errorf("%q accepted: %v", bad, cfg.EmbedOrigins)
		}
	}
}

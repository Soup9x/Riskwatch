// Package config loads Riskwatch settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// EnvPrefix is the prefix of every Riskwatch environment variable.
const EnvPrefix = "RISKWATCH_"

// Config holds runtime settings. Every field has a sane default.
type Config struct {
	// Host is the interface to listen on. Empty means all interfaces.
	Host string
	// Port is the single HTTP port for the UI, API, outputs and streams.
	Port int
	// DataDir holds the database and any other persistent state.
	DataDir string
	// DBPath is the SQLite database file. Defaults to DataDir/riskwatch.db.
	DBPath string
	// LogLevel is one of debug, info, warn, error.
	LogLevel string
	// LogFormat is json or text.
	LogFormat string
	// BaseURL is the public URL used in generated output links, e.g.
	// https://tv.example.com. Empty means derive it from each request.
	BaseURL string
	// CastURL is how TVs on the local network reach this server when a
	// game is cast to them, e.g. http://192.168.1.20:9191. Empty means the
	// same address as BaseURL, else the one the browser used.
	CastURL string
	// EmbedOrigins are the sites that may show the player pages (/embed/...)
	// in a frame, e.g. https://colony.example.com. Empty allows none.
	EmbedOrigins []string
	// SecretKey encrypts provider credentials at rest. Required once
	// providers are added (M1); optional in M0.
	SecretKey string
	// ShutdownTimeout bounds graceful shutdown.
	ShutdownTimeout time.Duration
	// TrustedProxies are the networks whose X-Forwarded-For, CF-Connecting-IP
	// and X-Forwarded-Proto headers are believed (for client IPs in rate
	// limits and the dashboard, and for secure cookies).
	TrustedProxies []netip.Prefix
	// FFmpeg is the FFmpeg command or path for transcoding presets. "off"
	// disables them. Missing FFmpeg just leaves presets unavailable.
	FFmpeg string
	// TheSportsDBKey is the TheSportsDB API key for sports schedules. Empty
	// uses the free test key, which returns few events per call.
	TheSportsDBKey string
	// UpdateDir is where the host updater's inbox/ and state/ folders are
	// mounted (deploy/install.sh sets it up). Empty disables updating from
	// the web UI.
	UpdateDir string
	// UpdateRepo ("owner/name" on GitHub) and UpdateBranch are what the
	// Updates page compares the running build with. "off" stops Riskwatch
	// from asking GitHub. The host updater's own repo and branch win.
	UpdateRepo   string
	UpdateBranch string
	// GitHubToken is optional: for a private repository or higher rate limits.
	GitHubToken string
}

// DefaultTrustedProxies covers loopback and private networks, where a reverse
// proxy or tunnel (cloudflared, Caddy, Traefik) usually runs next to
// Riskwatch.
const DefaultTrustedProxies = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7"

// Addr returns the listen address.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// Load reads configuration using getenv (normally os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(EnvPrefix + key)); v != "" {
			return v
		}
		return def
	}

	cfg := Config{
		Host:           get("HOST", ""),
		DataDir:        get("DATA_DIR", "/data"),
		LogLevel:       strings.ToLower(get("LOG_LEVEL", "info")),
		LogFormat:      strings.ToLower(get("LOG_FORMAT", "text")),
		BaseURL:        strings.TrimRight(get("BASE_URL", ""), "/"),
		CastURL:        strings.TrimRight(get("CAST_URL", ""), "/"),
		SecretKey:      getenv(EnvPrefix + "SECRET_KEY"),
		TheSportsDBKey: strings.TrimSpace(getenv(EnvPrefix + "THESPORTSDB_API_KEY")),
		FFmpeg:         get("FFMPEG_PATH", "ffmpeg"),
		UpdateDir:      get("UPDATE_DIR", ""),
		UpdateRepo:     get("UPDATE_REPO", "Soup9x/Riskwatch"),
		UpdateBranch:   get("UPDATE_BRANCH", "main"),
		GitHubToken:    strings.TrimSpace(getenv(EnvPrefix + "GITHUB_TOKEN")),
	}
	cfg.DBPath = get("DB_PATH", filepath.Join(cfg.DataDir, "riskwatch.db"))

	var errs []error

	port, err := strconv.Atoi(get("PORT", "9191"))
	if err != nil || port < 1 || port > 65535 {
		errs = append(errs, fmt.Errorf("%sPORT must be 1-65535", EnvPrefix))
	}
	cfg.Port = port

	cfg.ShutdownTimeout, err = time.ParseDuration(get("SHUTDOWN_TIMEOUT", "15s"))
	if err != nil || cfg.ShutdownTimeout <= 0 {
		errs = append(errs, fmt.Errorf("%sSHUTDOWN_TIMEOUT must be a positive duration like 15s", EnvPrefix))
	}

	for _, part := range strings.Split(get("TRUSTED_PROXIES", DefaultTrustedProxies), ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.EqualFold(part, "none") {
			continue
		}
		if strings.EqualFold(part, "cloudflare") {
			// Cloudflare's published edge ranges (cloudflare.com/ips), for a
			// server Cloudflare proxies to directly rather than through a
			// tunnel (cloudflared on a private address is trusted anyway).
			cfg.TrustedProxies = append(cfg.TrustedProxies, CloudflareRanges()...)
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			a, aerr := netip.ParseAddr(part)
			if aerr != nil {
				errs = append(errs, fmt.Errorf("%sTRUSTED_PROXIES: %q is not an IP or CIDR", EnvPrefix, part))
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, p.Masked())
	}

	for _, part := range strings.FieldsFunc(get("EMBED_ORIGINS", ""), func(r rune) bool { return r == ',' || r == ' ' }) {
		o, err := origin(part)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sEMBED_ORIGINS: %q must be an address like https://colony.example.com", EnvPrefix, part))
			continue
		}
		cfg.EmbedOrigins = append(cfg.EmbedOrigins, o)
	}

	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("%sLOG_LEVEL must be debug, info, warn or error", EnvPrefix))
	}
	switch cfg.LogFormat {
	case "json", "text":
	default:
		errs = append(errs, fmt.Errorf("%sLOG_FORMAT must be json or text", EnvPrefix))
	}
	if cfg.BaseURL != "" && !strings.HasPrefix(cfg.BaseURL, "http://") && !strings.HasPrefix(cfg.BaseURL, "https://") {
		errs = append(errs, fmt.Errorf("%sBASE_URL must start with http:// or https://", EnvPrefix))
	}
	if cfg.CastURL != "" && !strings.HasPrefix(cfg.CastURL, "http://") && !strings.HasPrefix(cfg.CastURL, "https://") {
		errs = append(errs, fmt.Errorf("%sCAST_URL must start with http:// or https://", EnvPrefix))
	}

	return cfg, errors.Join(errs...)
}

// origin checks that raw is one site's address and returns it as browsers
// write it (scheme, host and port). The result goes into a response header, so
// nothing but a plain host name or IP address gets through: no wildcards.
func origin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("not an origin")
	}
	host := strings.ToLower(u.Hostname())
	if _, err := netip.ParseAddr(host); err != nil {
		if host == "" || strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789.-_") != "" {
			return "", errors.New("not a host")
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	defaultPort := map[string]string{"http": "80", "https": "443"}[u.Scheme]
	if p := u.Port(); p != "" && p != defaultPort {
		host += ":" + p
	}
	return u.Scheme + "://" + host, nil
}

// cloudflareRanges are the ranges listed at https://www.cloudflare.com/ips
// (checked December 2026). Cloudflare announces changes there well ahead.
var cloudflareRanges = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

// CloudflareRanges returns Cloudflare's edge networks, the value of
// "cloudflare" in RISKWATCH_TRUSTED_PROXIES.
func CloudflareRanges() []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cloudflareRanges))
	for _, r := range cloudflareRanges {
		out = append(out, netip.MustParsePrefix(r))
	}
	return out
}

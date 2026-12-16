// Package logos fetches channel, guide and team images on behalf of
// clients and keeps them in a small in-memory cache. Clients load images
// from Riskwatch instead of the original host, so a device watching from
// another network never contacts a provider's image server itself.
package logos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
)

// Limits.
const (
	maxURL       = 4096
	maxImage     = 2 << 20 // bytes per image
	fetchTimeout = 15 * time.Second
)

var (
	// ErrInvalidURL is returned for anything but an absolute http(s) URL.
	ErrInvalidURL = errors.New("not an http(s) image URL")
	// ErrNotImage is returned when the host answers with something else.
	ErrNotImage = errors.New("not an image")
	// ErrTooLarge is returned for images over 2 MiB.
	ErrTooLarge = errors.New("image too large")
	// ErrBlocked is returned when a restricted fetch would reach a local or
	// private address.
	ErrBlocked = errors.New("image host is on a private network")
)

// Image is a cached image.
type Image struct {
	Type string
	Data []byte
	ETag string
}

// Options configures a Cache. Zero values pick the defaults.
type Options struct {
	// MaxBytes bounds the cache (default 32 MiB).
	MaxBytes int64
	// TTL is how long a fetched image is kept (default 24 h). Failures are
	// remembered for FailTTL (default 10 min) so a dead host isn't hammered.
	TTL, FailTTL time.Duration
	Now          func() time.Time
	// Open and Restricted are the HTTP clients for unrestricted and
	// restricted fetches (default NewClient(false) and NewClient(true)).
	Open, Restricted *http.Client
}

type entry struct {
	img     Image
	err     error
	expires time.Time
	used    time.Time
}

type call struct {
	done chan struct{}
	img  Image
	err  error
}

// Cache fetches and caches images. It is safe for concurrent use.
type Cache struct {
	opt      Options
	mu       sync.Mutex
	entries  map[string]*entry
	size     int64
	inflight map[string]*call
}

// New returns a Cache.
func New(opt Options) *Cache {
	if opt.MaxBytes <= 0 {
		opt.MaxBytes = 32 << 20
	}
	if opt.TTL <= 0 {
		opt.TTL = 24 * time.Hour
	}
	if opt.FailTTL <= 0 {
		opt.FailTTL = 10 * time.Minute
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Open == nil {
		opt.Open = NewClient(false)
	}
	if opt.Restricted == nil {
		opt.Restricted = NewClient(true)
	}
	return &Cache{opt: opt, entries: map[string]*entry{}, inflight: map[string]*call{}}
}

// Valid reports whether raw is a URL the cache would fetch.
func Valid(raw string) bool {
	_, err := parse(raw)
	return err == nil
}

func parse(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maxURL {
		return nil, ErrInvalidURL
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, ErrInvalidURL
	}
	return u, nil
}

// Get returns the image at raw, from the cache when it's fresh. A
// restricted fetch refuses loopback, private and link-local addresses (an
// image already cached is served either way). Errors never contain the URL.
func (c *Cache) Get(ctx context.Context, raw string, restricted bool) (Image, error) {
	u, err := parse(raw)
	if err != nil {
		return Image{}, err
	}
	key := u.String()
	now := c.opt.Now()
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && now.Before(e.expires) {
		e.used = now
		c.mu.Unlock()
		return e.img, e.err
	}
	// Restricted and open fetches of one URL may differ, so only an open
	// fetch is shared by both kinds of caller.
	flightKey := key
	if restricted {
		flightKey = "r " + key
	}
	if cl, ok := c.inflight[flightKey]; ok {
		c.mu.Unlock()
		select {
		case <-cl.done:
			return cl.img, cl.err
		case <-ctx.Done():
			return Image{}, ctx.Err()
		}
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[flightKey] = cl
	c.mu.Unlock()

	client := c.opt.Open
	if restricted {
		client = c.opt.Restricted
	}
	// The fetch outlives a caller that gives up: others may be waiting.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
	cl.img, cl.err = fetchImage(fctx, client, key)
	cancel()

	c.mu.Lock()
	delete(c.inflight, flightKey)
	// A blocked restricted fetch says nothing about the image itself.
	if !errors.Is(cl.err, ErrBlocked) {
		c.store(key, cl.img, cl.err, now)
	}
	c.mu.Unlock()
	close(cl.done)
	return cl.img, cl.err
}

// store adds an entry and evicts the least recently used ones over the
// size limit. Called with mu held.
func (c *Cache) store(key string, img Image, err error, now time.Time) {
	if old, ok := c.entries[key]; ok {
		c.size -= int64(len(old.img.Data))
	}
	ttl := c.opt.TTL
	if err != nil {
		ttl = c.opt.FailTTL
	}
	c.entries[key] = &entry{img: img, err: err, expires: now.Add(ttl), used: now}
	c.size += int64(len(img.Data))
	for c.size > c.opt.MaxBytes || len(c.entries) > 10000 {
		var oldest string
		var at time.Time
		for k, e := range c.entries {
			if oldest == "" || e.used.Before(at) {
				oldest, at = k, e.used
			}
		}
		c.size -= int64(len(c.entries[oldest].img.Data))
		delete(c.entries, oldest)
	}
}

func fetchImage(ctx context.Context, client *http.Client, raw string) (Image, error) {
	body, err := fetch.Get(ctx, client, raw, "")
	if err != nil {
		if errors.Is(err, ErrBlocked) {
			return Image{}, ErrBlocked
		}
		return Image{}, err
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, maxImage+1))
	if err != nil {
		return Image{}, fetch.Redact(err)
	}
	if len(data) > maxImage {
		return Image{}, ErrTooLarge
	}
	typ := imageType(data)
	if typ == "" {
		return Image{}, ErrNotImage
	}
	sum := sha256.Sum256(data)
	return Image{Type: typ, Data: data, ETag: `"` + hex.EncodeToString(sum[:12]) + `"`}, nil
}

// imageType sniffs the image format rather than trusting the host's
// Content-Type (logo hosts often send application/octet-stream).
func imageType(data []byte) string {
	if t := http.DetectContentType(data); strings.HasPrefix(t, "image/") {
		return t
	}
	head := strings.ToLower(string(data[:min(len(data), 512)]))
	if strings.Contains(head, "<svg") {
		return "image/svg+xml"
	}
	return ""
}

// NewClient returns the client for image fetches. A restricted client
// refuses to connect to loopback, private, link-local and other local
// addresses, including after redirects or DNS changes. Through an
// environment proxy (which may itself be on a private address) the image
// host's name is resolved and checked before each request instead.
func NewClient(restricted bool) *http.Client {
	newTransport := func(control func(string, string, syscall.RawConn) error) *http.Transport {
		return &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second,
				Control: control}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       60 * time.Second,
		}
	}
	c := &http.Client{
		Transport: newTransport(nil),
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	if restricted {
		direct := newTransport(func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !public(ap.Addr()) {
				return ErrBlocked
			}
			return nil
		})
		direct.Proxy = nil
		c.Transport = &guard{proxied: c.Transport.(*http.Transport), direct: direct}
	}
	return c
}

// guard sends a request directly (the dialer checks the address) or, when
// the environment names a proxy for it, through the proxy after checking
// every address the host name resolves to.
type guard struct {
	proxied, direct *http.Transport
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := g.proxied.Proxy(req)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return g.direct.RoundTrip(req)
	}
	host := req.URL.Hostname()
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = net.DefaultResolver.LookupNetIP(req.Context(), "ip", host); err != nil {
		return nil, errors.New("image host not found")
	}
	for _, ip := range ips {
		if !public(ip) {
			return nil, ErrBlocked
		}
	}
	return g.proxied.RoundTrip(req)
}

// public reports whether ip is a global address.
func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() &&
		!cgnat.Contains(ip)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

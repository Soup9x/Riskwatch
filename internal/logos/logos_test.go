package logos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var png = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)

func imageServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/a.png", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/octet-stream") // sniffed instead
		_, _ = w.Write(png)
	})
	mux.HandleFunc("/logo.svg", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("<html><body>not an image</body></html>"))
	})
	mux.HandleFunc("/big.png", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(append(png, make([]byte, maxImage)...))
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/a.png", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestGet(t *testing.T) {
	srv, hits := imageServer(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	c := New(Options{Now: func() time.Time { return now }, Open: srv.Client()})
	ctx := context.Background()

	img, err := c.Get(ctx, srv.URL+"/a.png", false)
	if err != nil || img.Type != "image/png" || len(img.Data) != len(png) || img.ETag == "" {
		t.Fatalf("Get = %+v, %v", img, err)
	}
	if _, err := c.Get(ctx, srv.URL+"/a.png", false); err != nil || hits.Load() != 1 {
		t.Fatalf("cached Get: %v, hits %d", err, hits.Load())
	}
	now = now.Add(25 * time.Hour)
	if _, err := c.Get(ctx, srv.URL+"/a.png", false); err != nil || hits.Load() != 2 {
		t.Fatalf("expired Get: %v, hits %d", err, hits.Load())
	}
	if img, err := c.Get(ctx, srv.URL+"/moved", false); err != nil || img.Type != "image/png" {
		t.Fatalf("redirect = %+v, %v", img, err)
	}
	if img, err := c.Get(ctx, srv.URL+"/logo.svg", false); err != nil || img.Type != "image/svg+xml" {
		t.Fatalf("svg = %+v, %v", img, err)
	}

	// Failures are remembered for a while.
	if _, err := c.Get(ctx, srv.URL+"/page", false); !errors.Is(err, ErrNotImage) {
		t.Fatalf("page err = %v", err)
	}
	before := hits.Load()
	if _, err := c.Get(ctx, srv.URL+"/page", false); !errors.Is(err, ErrNotImage) || hits.Load() != before {
		t.Fatalf("cached failure: %v, hits %d -> %d", err, before, hits.Load())
	}
	if _, err := c.Get(ctx, srv.URL+"/big.png", false); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big err = %v", err)
	}
	_, err = c.Get(ctx, srv.URL+"/missing.png", false)
	if err == nil || strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing err = %v (must not contain the URL)", err)
	}
	for _, bad := range []string{"", "ftp://h.test/a.png", "/a.png", "javascript:alert(1)", "http://user:pw@h.test/a.png", "http:///a.png"} {
		if _, err := c.Get(ctx, bad, false); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("Get(%q) err = %v", bad, err)
		}
	}
}

func TestRestrictedRefusesLocalAddresses(t *testing.T) {
	srv, hits := imageServer(t)
	c := New(Options{})
	ctx := context.Background()
	host := strings.TrimPrefix(srv.URL, "http://127.0.0.1")
	for _, u := range []string{srv.URL + "/a.png", "http://localhost" + host + "/a.png"} {
		if _, err := c.Get(ctx, u, true); !errors.Is(err, ErrBlocked) {
			t.Errorf("restricted %s err = %v", u, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("a restricted fetch reached the server")
	}
	// A blocked fetch isn't cached as a failure: an admin can still load it,
	// and then everyone gets the cached copy.
	if _, err := c.Get(ctx, srv.URL+"/a.png", false); err != nil {
		t.Fatalf("open fetch: %v", err)
	}
	if _, err := c.Get(ctx, srv.URL+"/a.png", true); err != nil {
		t.Fatalf("cached image for restricted caller: %v", err)
	}
}

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "127.0.0.1": false, "10.1.2.3": false, "192.168.1.5": false,
		"172.16.0.1": false, "169.254.169.254": false, "100.100.1.1": false, "0.0.0.0": false, "::1": false,
		"fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "224.0.0.1": false,
	} {
		if got := public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("public(%s) = %v", addr, got)
		}
	}
}

func TestEviction(t *testing.T) {
	srv, _ := imageServer(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	tick := func() time.Time { now = now.Add(time.Second); return now }
	c := New(Options{MaxBytes: int64(len(png)) * 2, Open: srv.Client(), Now: tick})
	ctx := context.Background()
	for _, p := range []string{"/a.png?1", "/a.png?2", "/a.png?3"} {
		if _, err := c.Get(ctx, srv.URL+p, false); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) != 2 || c.size != int64(len(png))*2 {
		t.Fatalf("entries %d, size %d", len(c.entries), c.size)
	}
	if _, ok := c.entries[srv.URL+"/a.png?1"]; ok {
		t.Fatal("least recently used entry kept")
	}
}

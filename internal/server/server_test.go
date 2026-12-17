package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v3"

	"github.com/Soup9x/Riskwatch/internal/db"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newTestServer(t *testing.T, ui fstest.MapFS) http.Handler {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, quietLogger()); err != nil {
		t.Fatal(err)
	}
	var uiFS = ui
	if uiFS == nil {
		uiFS = fstest.MapFS{}
	}
	return New(Options{Logger: quietLogger(), DB: conn, UI: uiFS})
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestLiveness(t *testing.T) {
	h := newTestServer(t, nil)
	rec := do(t, h, http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("missing security header, got %q", got)
	}
}

func TestHealth(t *testing.T) {
	h := newTestServer(t, nil)
	rec := do(t, h, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "ok" || body.Checks["database"] != "ok" {
		t.Errorf("body = %+v", body)
	}
}

func TestHealthDatabaseDown(t *testing.T) {
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	h := New(Options{Logger: quietLogger(), DB: conn})
	rec := do(t, h, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestSystemInfo(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := start
	env := newEnvWith(t, "", func(o *Options) { o.Now = func() time.Time { return now } })
	now = start.Add(90 * time.Second)
	var body map[string]any
	call(t, env.asAdmin(), "GET", "/api/v1/system/info", "", 200, &body)
	if body["uptime_seconds"] != float64(90) {
		t.Errorf("uptime_seconds = %v", body["uptime_seconds"])
	}
	for _, k := range []string{"version", "commit", "build_date", "go_version", "started_at"} {
		if _, ok := body[k]; !ok {
			t.Errorf("missing %q", k)
		}
	}
	// Without credentials it is refused.
	if rec := do(t, env.h, http.MethodGet, "/api/v1/system/info"); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous system info = %d", rec.Code)
	}
}

func TestAPINotFoundIsJSON(t *testing.T) {
	h := newTestServer(t, nil)
	rec := do(t, h, http.MethodGet, "/api/v1/does-not-exist")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	var body apiError
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %s", rec.Body)
	}
	if body.Error.Code != "not_found" {
		t.Errorf("code = %q", body.Error.Code)
	}
	rec = do(t, h, http.MethodPost, "/api/v1/health")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST health = %d, want 405", rec.Code)
	}
}

func TestSPA(t *testing.T) {
	ui := fstest.MapFS{
		"index.html":           {Data: []byte("<html>app</html>")},
		"assets/app-abc.js":    {Data: []byte("console.log(1)")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"sw.js":                {Data: []byte("self.addEventListener('push', () => {})")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Riskwatch"}`)},
	}
	h := newTestServer(t, ui)

	tests := []struct {
		name, method, path string
		wantStatus         int
		wantBody           string
		wantCache          string
	}{
		{"root", http.MethodGet, "/", 200, "app", "no-cache"},
		{"client route", http.MethodGet, "/events/live", 200, "app", "no-cache"},
		{"hashed asset", http.MethodGet, "/assets/app-abc.js", 200, "console.log", "public, max-age=31536000, immutable"},
		{"static file", http.MethodGet, "/favicon.svg", 200, "<svg/>", "no-cache"},
		{"service worker", http.MethodGet, "/sw.js", 200, "push", "no-cache"},
		{"manifest", http.MethodGet, "/manifest.webmanifest", 200, "Riskwatch", "no-cache"},
		{"missing asset", http.MethodGet, "/assets/gone.js", 404, "", ""},
		{"post rejected", http.MethodPost, "/anything", 405, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, h, tt.method, tt.path)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %q", rec.Body)
			}
			if tt.wantCache != "" && rec.Header().Get("Cache-Control") != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), tt.wantCache)
			}
		})
	}
}

func TestSPAManifestType(t *testing.T) {
	h := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("x")}, "manifest.webmanifest": {Data: []byte("{}")}})
	if ct := do(t, h, http.MethodGet, "/manifest.webmanifest").Header().Get("Content-Type"); ct != "application/manifest+json" {
		t.Fatalf("Content-Type = %q", ct)
	}
}

func TestSPANotBuilt(t *testing.T) {
	h := newTestServer(t, nil)
	rec := do(t, h, http.MethodGet, "/")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make web") {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body)
	}
}

func TestRedactPath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/live/alice/s3cret/42.ts", "/live/REDACTED/REDACTED/42.ts"},
		{"/movie/a/b/1.mkv", "/movie/REDACTED/REDACTED/1.mkv"},
		{"/live/alice", "/live/alice"},
		{"/api/v1/health", "/api/v1/health"},
		{"/livestream/x/y/z", "/livestream/x/y/z"},
		{"/o/abc123/playlist.m3u", "/o/REDACTED/playlist.m3u"},
		{"/o/abc123", "/o/REDACTED"},
		{"/cast/0123abcd/live.m3u8", "/cast/REDACTED/live.m3u8"},
		{"/cast/0123abcd", "/cast/REDACTED"},
	}
	for _, tt := range tests {
		if got := redactPath(tt.in); got != tt.want {
			t.Errorf("redactPath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestOpenAPIMatchesRoutes keeps api/openapi.yaml and the router in sync:
// every documented operation must be routed and every /api/v1 route documented.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var documented []string
	for p, ops := range spec.Paths {
		for method := range ops {
			switch method {
			case "get", "put", "post", "patch", "delete":
				documented = append(documented, strings.ToUpper(method)+" "+p)
			}
		}
	}

	r := chi.NewRouter()
	(&server{log: quietLogger(), now: time.Now}).routesV1(r)
	var routed []string
	err = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routed = append(routed, method+" "+chiToOpenAPI(route))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(documented)
	slices.Sort(routed)
	if !slices.Equal(documented, routed) {
		t.Errorf("OpenAPI spec and router differ\n documented: %v\n routed:     %v", documented, routed)
	}
}

// chiToOpenAPI turns /x/{id:[0-9]+} into /x/{id}.
func chiToOpenAPI(route string) string {
	var b strings.Builder
	skip := false
	for _, c := range route {
		switch {
		case c == ':' && !skip:
			skip = true
		case c == '}':
			skip = false
			b.WriteRune(c)
		case !skip:
			b.WriteRune(c)
		}
	}
	return b.String()
}

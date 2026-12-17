package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

func TestWatchInBrowser(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(endlessTS))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()
	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1,A\n%s/a.ts\n#EXTINF:-1,B\n%s/b.ts\n", upstream.URL, upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":0}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A","stream_ids":[1]}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"B","stream_ids":[2]}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"Empty"}`, 201, nil)

	name, pass, role, limit := "kid", "viewer-pass", auth.RoleViewer, 1
	u, err := env.auth.CreateUser(context.Background(), auth.UserInput{Username: &name, Password: &pass, Role: &role, MaxStreams: &limit})
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := env.auth.CreateAPIKey(context.Background(), u.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string, headers map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	asKid := map[string]string{"Authorization": "Bearer " + key, "Sec-Fetch-Site": "same-origin"}
	errCode := func(resp *http.Response) string {
		t.Helper()
		defer func() { _ = resp.Body.Close() }()
		var e apiError
		if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
			t.Fatalf("status %d: decode: %v", resp.StatusCode, err)
		}
		return e.Error.Code
	}

	if resp := get("/api/v1/channels/1/watch", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", resp.StatusCode)
	}
	resp := get("/api/v1/channels/1/watch", map[string]string{"Authorization": "Bearer " + key, "Sec-Fetch-Site": "cross-site"})
	if resp.StatusCode != http.StatusForbidden || errCode(resp) != "cross_origin" {
		t.Fatalf("cross-site = %d", resp.StatusCode)
	}

	// A viewer can watch; it shows on the dashboard as the browser output.
	resp = get("/api/v1/channels/1/watch", asKid)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("watch = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if _, err := io.ReadFull(resp.Body, make([]byte, 64*1024)); err != nil {
		t.Fatal(err)
	}
	var d Dashboard
	call(t, admin, "GET", "/api/v1/dashboard", "", 200, &d)
	if len(d.Streams) != 1 || len(d.Streams[0].Viewers) != 1 ||
		d.Streams[0].Viewers[0].Output != "browser" || d.Streams[0].Viewers[0].Username != "kid" {
		t.Fatalf("dashboard = %+v", d)
	}
	// It is in the streaming log too, as playing (written in the background).
	var sessions []activity.Session
	for range 100 {
		call(t, admin, "GET", fmt.Sprintf("/api/v1/security/streams?user_id=%d", u.ID), "", 200, &sessions)
		if len(sessions) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(sessions) != 1 || !sessions[0].Live || sessions[0].Output != "browser" || sessions[0].Channel != "A" {
		t.Fatalf("streaming log = %+v", sessions)
	}

	// The per-user stream limit applies to the browser player too.
	if r := get("/api/v1/channels/2/watch", asKid); r.StatusCode != http.StatusTooManyRequests || errCode(r) != "user_limit" {
		t.Fatalf("second stream = %d", r.StatusCode)
	}
	_ = resp.Body.Close()

	for _, tc := range []struct {
		path string
		code int
		api  string
	}{
		{"/api/v1/channels/3/watch", 404, "no_streams"},
		{"/api/v1/channels/99/watch", 404, "not_found"},
		{"/api/v1/channels/x/watch", 400, "bad_request"},
	} {
		r := get(tc.path, map[string]string{"Authorization": "Bearer " + env.adminKey})
		if r.StatusCode != tc.code {
			t.Errorf("%s = %d, want %d", tc.path, r.StatusCode, tc.code)
		}
		if c := errCode(r); c != tc.api {
			t.Errorf("%s code = %q, want %q", tc.path, c, tc.api)
		}
	}
}

func TestWatchPlan(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(endlessTS))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	defer env.streams.Close()
	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1,A\n%s/a.ts\n#EXTINF:-1,B\n%s/b.ts\n#EXTINF:-1,C\n%s/c.ts\n", upstream.URL, upstream.URL, upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":2}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	for i, n := range []string{"A", "B", "C"} {
		call(t, admin, "POST", "/api/v1/channels", fmt.Sprintf(`{"name":%q,"stream_ids":[%d]}`, n, i+1), 201, nil)
	}

	var p stream.Plan
	call(t, admin, "POST", "/api/v1/watch/plan", `{"tiles":[{"kind":"channel","id":1},{"kind":"channel","id":2}]}`, 200, &p)
	if !p.Fits || len(p.Tiles) != 2 || p.Tiles[1].Status != stream.TileNew || p.Tiles[1].Name != "B" ||
		len(p.Providers) != 1 || p.Providers[0].InUse != 2 || p.Providers[0].Limit != 2 {
		t.Fatalf("two tiles = %+v", p)
	}
	call(t, admin, "POST", "/api/v1/watch/plan", `{"tiles":[{"kind":"channel","id":1},{"kind":"channel","id":2},{"kind":"channel","id":3}]}`, 200, &p)
	if p.Fits || p.Tiles[2].Status != stream.TileBlocked || p.Tiles[2].ProviderName != "Up" {
		t.Fatalf("three tiles = %+v", p)
	}
	call(t, admin, "POST", "/api/v1/watch/plan", `{"tiles":[{"kind":"channel","id":99}]}`, 200, &p)
	if p.Fits || p.Tiles[0].Status != stream.TileUnavailable {
		t.Fatalf("missing channel = %+v", p)
	}
	call(t, admin, "POST", "/api/v1/watch/plan", `{"tiles":[{"kind":"radio","id":1}]}`, 400, nil)
	call(t, admin, "POST", "/api/v1/watch/plan", `{"tiles":[{"kind":"channel","id":0}]}`, 400, nil)
}

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/secrets"
)

func newCatalogServer(t *testing.T, key string) http.Handler {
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
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	chans := channels.NewStore(conn, nil)
	provs := providers.NewService(providers.Options{DB: conn, Box: box, Logger: quietLogger()})
	provs.OnChanged = func(ctx context.Context, _ int64) error { _, err := chans.ApplyRules(ctx); return err }
	t.Cleanup(provs.Close)
	guide := epg.NewService(epg.NewStore(conn, box, nil), quietLogger(), nil)
	t.Cleanup(guide.Close)
	return New(Options{Logger: quietLogger(), DB: conn, Providers: provs, Channels: chans, EPG: guide})
}

// call sends a request and decodes a JSON response into out (if non-nil).
func call(t *testing.T, h http.Handler, method, target, body string, wantStatus int, out any) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" && !strings.HasSuffix(target, "/upload") {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s = %d, want %d; body %s", method, target, rec.Code, wantStatus, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: decode: %v; body %s", method, target, err, rec.Body)
		}
	}
}

const testPlaylist = `#EXTM3U
#EXTINF:-1 tvg-id="espn.us" group-title="US Sports",US: ESPN HD
http://provider.example.test/live/u/p/1.ts
#EXTINF:-1 group-title="NBA Events",NBA 01: Raptors vs Hornets 7:00 PM ET
http://provider.example.test/live/u/p/2.ts
#EXTINF:-1 group-title="NBA Events",NBA 02: Celtics vs Knicks 7:30 PM ET
http://provider.example.test/live/u/p/3.ts
#EXTINF:-1 group-title="UK General",UK: BBC One
http://provider.example.test/live/u/p/4.ts
`

func TestCatalogAPIFlow(t *testing.T) {
	h := newCatalogServer(t, "test-key")

	var p providers.Provider
	call(t, h, "POST", "/api/v1/providers", `{"name":"Upload","kind":"m3u_upload"}`, 201, &p)

	var rec providers.Refresh
	call(t, h, "POST", "/api/v1/providers/1/upload", testPlaylist, 200, &rec)
	if rec.Status != "ok" || rec.Added != 4 {
		t.Fatalf("upload = %+v", rec)
	}
	call(t, h, "GET", "/api/v1/providers/1", "", 200, &p)
	if p.StreamCount != 4 || p.GroupCount != 3 {
		t.Errorf("provider = %+v", p)
	}
	var groups []providers.Group
	call(t, h, "GET", "/api/v1/providers/1/groups", "", 200, &groups)
	if len(groups) != 3 {
		t.Errorf("groups = %+v", groups)
	}

	// Forgiving search over raw provider names.
	var sr searchResponse
	call(t, h, "GET", "/api/v1/search?q=hornets+raptors", "", 200, &sr)
	if sr.StreamsTotal != 1 || sr.Streams[0].Name != "NBA 01: Raptors vs Hornets 7:00 PM ET" {
		t.Errorf("search = %+v", sr)
	}

	// Preview, then save a rule; saving applies it.
	var prev channels.Preview
	call(t, h, "POST", "/api/v1/sync-rules/preview", `{"group_include":"nba"}`, 200, &prev)
	if prev.MatchedStreams != 2 || prev.ChannelCount != 2 {
		t.Errorf("preview = %+v", prev)
	}
	var rule channels.Rule
	call(t, h, "POST", "/api/v1/sync-rules", `{"name":"NBA","group_include":"nba","group_mode":"source","number_start":500}`, 201, &rule)
	if rule.ChannelCount != 2 {
		t.Errorf("rule = %+v", rule)
	}

	var cp page[channels.Channel]
	call(t, h, "GET", "/api/v1/channels?q=celtics", "", 200, &cp)
	if cp.Total != 1 || *cp.Items[0].Number != 501 || cp.Items[0].GroupName != "NBA Events" {
		t.Fatalf("channels = %+v", cp)
	}

	// Manual channel with two streams, reorder, rename.
	var c channels.Channel
	call(t, h, "POST", "/api/v1/channels", `{"name":"ESPN","stream_ids":[1,4]}`, 201, &c)
	call(t, h, "PUT", "/api/v1/channels/3/streams", `{"stream_ids":[4,1]}`, 200, &c)
	if len(c.Streams) != 2 || c.Streams[0].ID != 4 {
		t.Errorf("streams = %+v", c.Streams)
	}
	call(t, h, "PATCH", "/api/v1/channels/3", `{"number":501}`, 409, nil)

	var g channels.Group
	call(t, h, "POST", "/api/v1/channel-groups", `{"name":"Favourites"}`, 201, &g)
	var bulk channels.BulkResult
	call(t, h, "POST", "/api/v1/channels/bulk", `{"ids":[1,3],"action":"update","set":{"group_id":2}}`, 200, &bulk)
	if bulk.Affected != 2 {
		t.Errorf("bulk = %+v", bulk)
	}

	var hist []providers.Refresh
	call(t, h, "GET", "/api/v1/providers/1/refreshes", "", 200, &hist)
	if len(hist) != 1 {
		t.Errorf("history = %+v", hist)
	}

	// Errors.
	call(t, h, "POST", "/api/v1/providers", `{"name":"x","kind":"m3u_url","url":"http://x.test","bogus":1}`, 400, nil)
	call(t, h, "GET", "/api/v1/channels/999", "", 404, nil)
	call(t, h, "GET", "/api/v1/channels/abc", "", 400, nil)
	call(t, h, "POST", "/api/v1/providers/1/refresh", "", 400, nil) // uploads can't refresh
	call(t, h, "POST", "/api/v1/sync-rules", `{"name":"bad","name_include":"("}`, 400, nil)
	call(t, h, "DELETE", "/api/v1/providers/1", "", 204, nil)
	call(t, h, "GET", "/api/v1/streams", "", 200, &cp)
}

func TestProviderNeedsSecretKey(t *testing.T) {
	h := newCatalogServer(t, "")
	var e apiError
	call(t, h, "POST", "/api/v1/providers", `{"name":"x","kind":"m3u_upload"}`, 409, &e)
	if e.Error.Code != "secret_key_missing" {
		t.Errorf("code = %q", e.Error.Code)
	}
}

func TestCatalogNotConfigured(t *testing.T) {
	h := newTestServer(t, nil)
	rec := do(t, h, http.MethodGet, "/api/v1/channels")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d", rec.Code)
	}
}

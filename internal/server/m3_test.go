package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/auto"
	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/notify"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/quality"
	"github.com/Soup9x/Riskwatch/internal/redzone"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/slate"
	"github.com/Soup9x/Riskwatch/internal/sports"
	"github.com/Soup9x/Riskwatch/internal/stream"
	"github.com/Soup9x/Riskwatch/internal/transcode"
	"github.com/Soup9x/Riskwatch/internal/verify"
)

// testEnv is a fully wired server with an admin and their API key.
type testEnv struct {
	db       *sql.DB
	h        http.Handler
	auth     *auth.Store
	streams  *stream.Manager
	health   *health.Store
	bus      *events.Bus
	sports   *sports.Service
	activity *activity.Store
	pictures *quality.Store
	slates   *slate.Store
	admin    auth.User
	adminKey string
}

func newEnv(t *testing.T, key string) *testEnv { return newEnvWith(t, key, nil) }

func newBareEnv(t *testing.T) *testEnv {
	t.Helper()
	return buildEnv(t, "", nil, false)
}

func newEnvWith(t *testing.T, key string, mod func(*Options)) *testEnv {
	t.Helper()
	return buildEnv(t, key, mod, true)
}

func buildEnv(t *testing.T, key string, mod func(*Options), withAdmin bool) *testEnv {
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
	users := auth.NewStore(conn, nil)
	users.Iterations = 1000
	users.Box = box
	bus := events.New(100, nil)
	streamLog := activity.New(activity.Options{DB: conn, Events: bus, Auth: users})
	t.Cleanup(streamLog.Close)
	hs := health.NewStore(conn, nil, nil)
	chans.Health = hs
	pics := quality.NewStore(conn, nil, nil)
	t.Cleanup(pics.Close)
	hs.Pictures, chans.Pictures = pics, pics
	slates, err := slate.NewStore(ctx, conn, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(slates.Close)
	rz := redzone.New(redzone.Options{DB: conn, Store: redzone.NewStore(conn, chans, nil)})
	mgr := stream.NewManager(stream.Options{Resolver: StreamResolver(provs.Store, hs), Events: bus, Linger: 20 * time.Millisecond,
		StartTimeout: 3 * time.Second, Health: hs, Sessions: streamLog, Director: rz, Pictures: pics, Slates: slates})
	t.Cleanup(mgr.Close)
	alerts := notify.New(notify.Options{DB: conn, Box: box, Logger: quietLogger(), RetryDelay: time.Millisecond})
	t.Cleanup(alerts.Close)
	t.Cleanup(alerts.Start(bus))
	tc, err := transcode.NewStore(ctx, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Schedule APIs point at a server that knows nothing, so tests never
	// reach the network.
	dead := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(dead.Close)
	sportsSvc := sports.NewService(sports.Options{DB: conn, Logger: quietLogger(), HTTP: dead.Client(),
		ESPNBaseURL: dead.URL, TheSportsDBBaseURL: dead.URL})
	t.Cleanup(sportsSvc.Close)
	autoSvc := auto.NewService(auto.Options{DB: conn, Events: bus, Guide: guide.Store})
	chans.SkipStreams = autoSvc.ClaimedStreams
	checks, err := verify.NewStore(ctx, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	chans.Checks = checks
	checker := verify.New(verify.Options{DB: conn, Store: checks, Prober: mgr, Rosters: sportsSvc, Events: bus})
	t.Cleanup(checker.Close)
	opts := Options{Logger: quietLogger(), DB: conn, Providers: provs, Channels: chans, EPG: guide, Auth: users,
		Streams: mgr, Health: hs, Checks: checks, Checker: checker, RedZone: rz, Pictures: pics, Slates: slates, Activity: streamLog, Events: bus, Notify: alerts, Transcode: tc, Sports: sportsSvc, Auto: autoSvc}
	if mod != nil {
		mod(&opts)
	}
	env := &testEnv{db: conn, h: New(opts), auth: users, streams: mgr, health: hs, bus: bus, sports: sportsSvc, activity: streamLog, pictures: pics, slates: slates}
	if withAdmin {
		name, pass, role := "admin", "correct horse", auth.RoleAdmin
		env.admin, err = users.CreateUser(ctx, auth.UserInput{Username: &name, Password: &pass, Role: &role})
		if err != nil {
			t.Fatal(err)
		}
		env.adminKey, _, err = users.CreateAPIKey(ctx, env.admin.ID, "tests")
		if err != nil {
			t.Fatal(err)
		}
	}
	return env
}

// withKey sends requests with an API key unless they carry credentials.
func withKey(h http.Handler, key string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" && r.Header.Get("Cookie") == "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		h.ServeHTTP(w, r)
	})
}

func (e *testEnv) asAdmin() http.Handler { return withKey(e.h, e.adminKey) }

// viewer creates a viewer and returns a handler acting as them.
func (e *testEnv) viewer(t *testing.T, name string, maxStreams int) (auth.User, http.Handler) {
	t.Helper()
	pass, role := "viewer-pass", auth.RoleViewer
	u, err := e.auth.CreateUser(context.Background(), auth.UserInput{Username: &name, Password: &pass, Role: &role, MaxStreams: &maxStreams})
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := e.auth.CreateAPIKey(context.Background(), u.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	return u, withKey(e.h, key)
}

// send performs a request with optional headers and returns the recorder.
func send(h http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("cookie flags: %+v", c)
			}
			return SessionCookie + "=" + c.Value
		}
	}
	t.Fatalf("no session cookie in %v", rec.Header())
	return ""
}

func TestSetupLoginLogout(t *testing.T) {
	env := newBareEnv(t)
	h := env.h

	var st authStatus
	call(t, h, "GET", "/api/v1/auth/status", "", 200, &st)
	if !st.SetupRequired || st.User != nil {
		t.Fatalf("status = %+v", st)
	}
	if rec := send(h, "GET", "/api/v1/channels", "", nil); rec.Code != 401 {
		t.Fatalf("anonymous channels = %d", rec.Code)
	}
	call(t, h, "POST", "/api/v1/auth/setup", `{"username":"x","password":"short"}`, 400, nil)

	rec := send(h, "POST", "/api/v1/auth/setup", `{"username":"Nolan","password":"a long password"}`, nil)
	if rec.Code != 200 {
		t.Fatalf("setup = %d %s", rec.Code, rec.Body)
	}
	cookie := sessionCookie(t, rec)
	var me auth.User
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if me.Username != "nolan" || me.Role != auth.RoleAdmin {
		t.Fatalf("me = %+v", me)
	}
	if rec := send(h, "POST", "/api/v1/auth/setup", `{"username":"evil","password":"a long password"}`, nil); rec.Code != 409 {
		t.Fatalf("second setup = %d", rec.Code)
	}

	withCookie := map[string]string{"Cookie": cookie}
	call(t, withKey(h, "unused"), "GET", "/api/v1/auth/status", "", 200, &st)
	if rec := send(h, "GET", "/api/v1/me", "", withCookie); rec.Code != 200 {
		t.Fatalf("me with cookie = %d", rec.Code)
	}
	// Cross-site writes with the cookie are refused.
	cross := map[string]string{"Cookie": cookie, "Origin": "https://evil.example"}
	if rec := send(h, "POST", "/api/v1/channels", `{"name":"X"}`, cross); rec.Code != 403 {
		t.Fatalf("cross-origin write = %d", rec.Code)
	}
	same := map[string]string{"Cookie": cookie, "Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"}
	if rec := send(h, "POST", "/api/v1/channels", `{"name":"X"}`, same); rec.Code != 201 {
		t.Fatalf("same-origin write = %d %s", rec.Code, rec.Body)
	}

	if rec := send(h, "POST", "/api/v1/auth/logout", "", same); rec.Code != 204 {
		t.Fatalf("logout = %d", rec.Code)
	}
	if rec := send(h, "GET", "/api/v1/me", "", withCookie); rec.Code != 401 {
		t.Fatalf("me after logout = %d", rec.Code)
	}

	if rec := send(h, "POST", "/api/v1/auth/login", `{"username":"nolan","password":"wrong password"}`, nil); rec.Code != 401 {
		t.Fatalf("bad login = %d", rec.Code)
	}
	rec = send(h, "POST", "/api/v1/auth/login", `{"username":"NOLAN","password":"a long password"}`, nil)
	if rec.Code != 200 {
		t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
	sessionCookie(t, rec)
	if got := env.bus.Recent(0); len(got) == 0 || got[0].Type != events.LoginFailed && got[1].Type != events.LoginFailed {
		t.Errorf("no login_failed event: %+v", got)
	}
}

func TestLoginRateLimit(t *testing.T) {
	env := newEnv(t, "")
	for i := 0; i < 10; i++ {
		if rec := send(env.h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"nope nope"}`, nil); rec.Code != 401 {
			t.Fatalf("attempt %d = %d", i, rec.Code)
		}
	}
	rec := send(env.h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"correct horse"}`, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("after 10 failures = %d", rec.Code)
	}
}

func TestRolesAndAdminGuards(t *testing.T) {
	env := newEnv(t, "k")
	admin := env.asAdmin()
	viewer, vh := env.viewer(t, "kid", 0)

	tests := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/api/v1/channels", "", 200},
		{"GET", "/api/v1/guide", "", 200},
		{"GET", "/api/v1/search?q=x", "", 200},
		{"GET", "/api/v1/me/outputs", "", 200},
		{"POST", "/api/v1/channels", `{"name":"x"}`, 403},
		{"GET", "/api/v1/providers", "", 403},
		{"GET", "/api/v1/streams", "", 403},
		{"GET", "/api/v1/guide/sources", "", 403},
		{"GET", "/api/v1/users", "", 403},
		{"GET", "/api/v1/dashboard", "", 403},
	}
	for _, tt := range tests {
		if rec := send(vh, tt.method, tt.path, tt.body, nil); rec.Code != tt.want {
			t.Errorf("viewer %s %s = %d, want %d", tt.method, tt.path, rec.Code, tt.want)
		}
	}

	// The only admin can't demote, disable or delete themselves.
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/users/%d", env.admin.ID), `{"role":"viewer"}`, 400, nil)
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/users/%d", env.admin.ID), `{"enabled":false}`, 400, nil)
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/users/%d", env.admin.ID), "", 400, nil)
	call(t, admin, "POST", "/api/v1/users", `{"username":"kid","password":"whatever123"}`, 409, nil)

	// Disabling a viewer locks them out at once.
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/users/%d", viewer.ID), `{"enabled":false}`, 200, nil)
	if rec := send(vh, "GET", "/api/v1/channels", "", nil); rec.Code != 401 {
		t.Errorf("disabled viewer = %d", rec.Code)
	}
	var list []auth.User
	call(t, admin, "GET", "/api/v1/users", "", 200, &list)
	if len(list) != 2 {
		t.Errorf("users = %+v", list)
	}
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/users/%d", viewer.ID), "", 204, nil)
}

func TestAPIKeysAndPassword(t *testing.T) {
	env := newEnv(t, "")
	admin := env.asAdmin()
	var k createdAPIKey
	call(t, admin, "POST", "/api/v1/me/api-keys", `{"name":"script"}`, 201, &k)
	if !strings.HasPrefix(k.Key, auth.APIKeyPrefix) || k.Prefix == "" {
		t.Fatalf("key = %+v", k)
	}
	h := withKey(env.h, k.Key)
	call(t, h, "GET", "/api/v1/me", "", 200, nil)
	var keys []auth.APIKey
	call(t, h, "GET", "/api/v1/me/api-keys", "", 200, &keys)
	if len(keys) != 2 {
		t.Fatalf("keys = %+v", keys)
	}
	if rec := send(env.h, "GET", "/api/v1/me", "", map[string]string{"X-Api-Key": k.Key}); rec.Code != 200 {
		t.Errorf("X-Api-Key = %d", rec.Code)
	}
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/me/api-keys/%d", k.ID), "", 204, nil)
	if rec := send(h, "GET", "/api/v1/me", "", nil); rec.Code != 401 {
		t.Errorf("revoked key = %d", rec.Code)
	}

	call(t, admin, "PUT", "/api/v1/me/password", `{"current_password":"nope","new_password":"brand new pass"}`, 400, nil)
	call(t, admin, "PUT", "/api/v1/me/password", `{"current_password":"correct horse","new_password":"brand new pass"}`, 204, nil)
	if rec := send(env.h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"brand new pass"}`, nil); rec.Code != 200 {
		t.Errorf("login with new password = %d", rec.Code)
	}
}

// endlessTS serves an endless MPEG-TS-like byte stream.
func endlessTS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "video/mp2t")
	chunk := bytes.Repeat([]byte{0x47}, 4096)
	rc := http.NewResponseController(w)
	for {
		if _, err := w.Write(chunk); err != nil {
			return
		}
		_ = rc.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestOutputsAndProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(endlessTS))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()

	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1 tvg-logo=\"http://logo.test/a.png\" group-title=\"Sports\",US: Sports One\n%s/u/p/1.ts\n", upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":2}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channel-groups", `{"name":"Sports"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"Sports One","number":7,"group_id":1,"stream_ids":[1]}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"Empty"}`, 201, nil)

	var out Outputs
	call(t, admin, "GET", "/api/v1/me/outputs", "", 200, &out)
	if out.Token == "" || !strings.HasSuffix(out.M3UURL, "/o/"+out.Token+"/playlist.m3u") || out.Xtream.Username != "admin" {
		t.Fatalf("outputs = %+v", out)
	}
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + path) //nolint:noctx // test
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	o := "/o/" + out.Token

	code, body := get(o + "/playlist.m3u")
	if code != 200 || !strings.Contains(body, `tvg-id="riskwatch.1"`) || !strings.Contains(body, `tvg-chno="7"`) ||
		!strings.Contains(body, o+"/stream/1.ts") || strings.Contains(body, "Empty") || strings.Contains(body, upstream.URL) {
		t.Fatalf("m3u %d:\n%s", code, body)
	}
	// Logos are served by Riskwatch, never by their original host.
	logo := o + "/logo?url=http%3A%2F%2Flogo.test%2Fa.png"
	if !strings.Contains(body, `tvg-logo="`+srv.URL+logo+`"`) || strings.Contains(body, `"http://logo.test`) {
		t.Fatalf("m3u logo:\n%s", body)
	}
	code, body = get(o + "/guide.xml")
	if code != 200 || !strings.Contains(body, `<channel id="riskwatch.1">`) || !strings.Contains(body, "</tv>") ||
		!strings.Contains(body, `<icon src="`+srv.URL+strings.ReplaceAll(logo, "&", "&amp;")+`">`) || strings.Contains(body, `"http://logo.test`) {
		t.Fatalf("xmltv %d:\n%s", code, body)
	}
	code, body = get(o + "/hdhr/discover.json")
	if code != 200 || !strings.Contains(body, `"TunerCount":2`) || !strings.Contains(body, o+"/hdhr/lineup.json") {
		t.Fatalf("discover %d: %s", code, body)
	}
	code, body = get(o + "/hdhr/lineup.json")
	if code != 200 || !strings.Contains(body, `"GuideNumber":"7"`) || !strings.Contains(body, o+"/hdhr/auto/v7") {
		t.Fatalf("lineup %d: %s", code, body)
	}

	q := "username=admin&password=" + out.Token
	code, body = get("/player_api.php?" + q)
	if code != 200 || !strings.Contains(body, `"auth":1`) {
		t.Fatalf("player_api %d: %s", code, body)
	}
	code, body = get("/player_api.php?" + q + "&action=get_live_streams")
	if code != 200 || !strings.Contains(body, `"stream_id":1`) || !strings.Contains(body, `"epg_channel_id":"riskwatch.1"`) ||
		!strings.Contains(body, `"stream_icon":"`+srv.URL+o+`/logo?url=http%3A%2F%2Flogo.test%2Fa.png"`) {
		t.Fatalf("live streams %d: %s", code, body)
	}
	code, body = get("/player_api.php?" + q + "&action=get_live_categories")
	if code != 200 || !strings.Contains(body, `"category_name":"Sports"`) {
		t.Fatalf("categories %d: %s", code, body)
	}
	code, body = get("/get.php?" + q + "&type=m3u_plus")
	if code != 200 || !strings.Contains(body, "/live/admin/"+out.Token+"/1.ts") || !strings.Contains(body, srv.URL+logo) {
		t.Fatalf("get.php %d: %s", code, body)
	}
	if code, _ = get("/player_api.php?username=admin&password=wrong"); code != 401 {
		t.Fatalf("bad xtream password = %d", code)
	}

	// Two clients share one upstream connection.
	open := func(path string) io.Closer {
		t.Helper()
		resp, err := http.Get(srv.URL + path) //nolint:noctx // test
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp2t" {
			t.Fatalf("%s = %d", path, resp.StatusCode)
		}
		if _, err := io.ReadFull(resp.Body, make([]byte, 64*1024)); err != nil {
			t.Fatal(err)
		}
		return resp.Body
	}
	a := open(o + "/stream/1.ts")
	b := open("/live/admin/" + out.Token + "/1.ts")
	var d Dashboard
	call(t, admin, "GET", "/api/v1/dashboard", "", 200, &d)
	if len(d.Streams) != 1 || len(d.Streams[0].Viewers) != 2 || d.Providers[0].InUse != 1 || d.Counts.Viewers != 2 {
		t.Errorf("dashboard = %+v", d)
	}
	if d.Providers[0].Streams == 0 || d.Providers[0].LastSuccessAt == nil || d.Guides == nil {
		t.Errorf("dashboard provider details = %+v, guides = %v", d.Providers[0], d.Guides)
	}
	if strings.Contains(fmt.Sprint(d), upstream.URL) {
		t.Error("dashboard leaks the upstream URL")
	}
	// An admin can disconnect a viewer.
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/dashboard/viewers/%d", d.Streams[0].Viewers[0].ID), "", 204, nil)
	_ = a.Close()
	_ = b.Close()
	_ = open(o + "/hdhr/auto/v7").Close()
	if code, _ = get(o + "/stream/2.ts"); code != 404 {
		t.Errorf("channel without streams = %d", code)
	}

	// Rotating the token revokes every URL.
	var rotated Outputs
	call(t, admin, "POST", "/api/v1/me/outputs/rotate", "", 200, &rotated)
	if rotated.Token == out.Token {
		t.Fatal("token not rotated")
	}
	if code, _ = get(o + "/playlist.m3u"); code != 401 {
		t.Errorf("old token = %d", code)
	}
	if code, _ = get("/o/" + rotated.Token + "/playlist.m3u"); code != 200 {
		t.Errorf("new token = %d", code)
	}
	var started int
	for _, e := range env.bus.Recent(0) {
		if e.Type == events.StreamStarted {
			started++
		}
	}
	if started < 2 {
		t.Errorf("stream.started events = %d", started)
	}
}

func TestUserStreamLimit(t *testing.T) {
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
	_, vh := env.viewer(t, "kid", 1)
	var out Outputs
	call(t, vh, "GET", "/api/v1/me/outputs", "", 200, &out)

	resp, err := http.Get(srv.URL + "/o/" + out.Token + "/stream/1.ts") //nolint:noctx // test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first stream = %d", resp.StatusCode)
	}
	resp2, err := http.Get(srv.URL + "/o/" + out.Token + "/stream/2.ts") //nolint:noctx // test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second stream = %d, want 429", resp2.StatusCode)
	}
}

func TestBadTokensAreLimited(t *testing.T) {
	env := newEnv(t, "")
	var last int
	for i := 0; i < 61; i++ {
		last = send(env.h, "GET", "/o/0000000000000000000000000000000000000000/playlist.m3u", "", nil).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("after 61 bad tokens = %d", last)
	}
}

func TestClientIP(t *testing.T) {
	s := &server{}
	s.trustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	tests := []struct {
		remote string
		hdr    map[string]string
		want   string
	}{
		{"203.0.113.5:1234", map[string]string{"X-Forwarded-For": "1.2.3.4"}, "203.0.113.5"},
		{"10.0.0.2:1234", map[string]string{"X-Forwarded-For": "1.2.3.4, 10.0.0.9"}, "1.2.3.4"},
		{"10.0.0.2:1234", map[string]string{"CF-Connecting-IP": "198.51.100.7", "X-Forwarded-For": "1.2.3.4"}, "198.51.100.7"},
		{"10.0.0.2:1234", nil, "10.0.0.2"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tt.remote
		for k, v := range tt.hdr {
			r.Header.Set(k, v)
		}
		if got := s.clientIP(r); got != tt.want {
			t.Errorf("clientIP(%s, %v) = %s, want %s", tt.remote, tt.hdr, got, tt.want)
		}
	}
}

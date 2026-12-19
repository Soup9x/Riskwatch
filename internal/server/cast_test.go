package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/cast"
	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
)

// liveTS sends a synthetic H.264 stream with timestamps that keep going,
// like a live channel.
func liveTS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "video/mp2t")
	rc := http.NewResponseController(w)
	var start int64
	for {
		data := casttest.Stream(25, 25, 25, start) // one second
		start += 90000
		for len(data) > 0 {
			n := min(8*188, len(data))
			if _, err := w.Write(data[:n]); err != nil {
				return
			}
			data = data[n:]
		}
		_ = rc.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestCastToTV(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(liveTS))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	defer env.streams.Close()
	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1,A\n%s/a.ts\n#EXTINF:-1,B\n%s/b.ts\n", upstream.URL, upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":1}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A","stream_ids":[1]}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"B","stream_ids":[2]}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"Empty"}`, 201, nil)

	for _, c := range []struct {
		body string
		code int
	}{
		{`{"kind":"radio","id":1}`, 400},
		{`{"kind":"channel","id":0}`, 400},
		{`{"kind":"channel","id":3}`, 404},
		{`{"kind":"stream","id":1}`, 404}, // not a feed of an event
		{`{"kind":"channel","id":1,"preset":"nope"}`, 400},
	} {
		call(t, admin, "POST", "/api/v1/cast", c.body, c.code, nil)
	}

	var cs CastSession
	call(t, admin, "POST", "/api/v1/cast", `{"kind":"channel","id":1}`, 201, &cs)
	if !strings.HasPrefix(cs.URL, "http://example.com/cast/") || !strings.HasSuffix(cs.URL, "/live.m3u8") || cs.Local {
		t.Fatalf("cast = %+v", cs)
	}
	path := strings.TrimPrefix(cs.URL, "http://example.com")

	// The TV fetches without any credentials.
	rec := send(env.h, "GET", path, "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/vnd.apple.mpegurl" ||
		rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("playlist = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, "#EXTM3U") || strings.Count(body, "#EXTINF") < 2 {
		t.Fatalf("playlist:\n%s", body)
	}
	var seg string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasSuffix(l, ".ts") {
			seg = l
		}
	}
	rec = send(env.h, "GET", strings.TrimSuffix(path, "live.m3u8")+seg, "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "video/mp2t" || rec.Body.Len() == 0 || rec.Body.Bytes()[0] != 0x47 {
		t.Fatalf("segment = %d %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := send(env.h, "GET", strings.TrimSuffix(path, "live.m3u8")+"999999.ts", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing segment = %d", rec.Code)
	}
	active, _ := env.streams.Snapshot()
	if len(active) != 1 || len(active[0].Viewers) != 1 || active[0].Viewers[0].Output != "cast" {
		t.Fatalf("active = %+v", active)
	}

	// The provider allows one connection and A holds it: B can't be cast.
	call(t, admin, "POST", "/api/v1/cast", `{"kind":"channel","id":2}`, 503, nil)
	// A second cast of A shares the connection.
	var again CastSession
	call(t, admin, "POST", "/api/v1/cast", `{"kind":"channel","id":1,"held":true}`, 201, &again)

	// Someone else can't stop it; the owner can, and the URL stops working.
	_, kid := env.viewer(t, "kid", 0)
	call(t, kid, "DELETE", fmt.Sprintf("/api/v1/cast/%d", cs.ID), "", 404, nil)
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/cast/%d", cs.ID), "", 204, nil)
	if rec := send(env.h, "GET", path, "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("stopped cast = %d", rec.Code)
	}

	// Rotating the output URLs ends every cast too.
	call(t, admin, "POST", "/api/v1/me/outputs/rotate", "", 200, nil)
	if rec := send(env.h, "GET", strings.TrimPrefix(again.URL, "http://example.com"), "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("cast after rotate = %d", rec.Code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		active, _ = env.streams.Snapshot()
		n := 0
		for _, a := range active {
			n += len(a.Viewers)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cast viewers left: %+v", active)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCastURL(t *testing.T) {
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	upstream := httptest.NewServer(http.HandlerFunc(liveTS))
	defer upstream.Close()
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", "#EXTM3U\n#EXTINF:-1,A\n"+upstream.URL+"/a.ts\n", 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A","stream_ids":[1]}`, 201, nil)

	req := httptest.NewRequestWithContext(context.Background(), "POST", "/api/v1/cast", strings.NewReader(`{"kind":"channel","id":1}`))
	req.Host = "localhost:9191"
	rec := httptest.NewRecorder()
	admin.ServeHTTP(rec, req)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"local":true`) {
		t.Fatalf("localhost cast = %d %s", rec.Code, rec.Body)
	}

	// RISKWATCH_CAST_URL: TestCastURLAwayFromHome.
}

func TestIsLocalURL(t *testing.T) {
	for in, want := range map[string]bool{
		"http://localhost:9191/x":    true,
		"http://127.0.0.1/x":         true,
		"http://[::1]:9191/x":        true,
		"http://tv.localhost/x":      true,
		"http://0.0.0.0:9191/x":      true,
		"http://192.168.1.20:9191/x": false,
		"https://tv.example.com/x":   false,
	} {
		if got := isLocalURL(in); got != want {
			t.Errorf("isLocalURL(%q) = %v", in, got)
		}
	}
}

// The server casts to a TV itself: admins save TVs by address, anyone
// signed in casts to a saved one, and stopping the cast stops the TV.
func TestCastToDevice(t *testing.T) {
	tv := &casttest.FakeTV{}
	env := newEnvWith(t, "test-key", func(o *Options) {
		o.CastDevices = &cast.Directory{DB: o.DB, CC: &cast.Chromecast{Dial: tv.Dial, Timeout: 5 * time.Second}}
	})
	admin := env.asAdmin()
	defer env.streams.Close()
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":1}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", "#EXTM3U\n#EXTINF:-1,A\nhttp://127.0.0.1:1/a.ts\n", 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A","stream_ids":[1]}`, 201, nil)
	_, viewer := env.viewer(t, "sam", 0)

	var list struct{ Items []cast.Device }
	call(t, viewer, "GET", "/api/v1/cast/devices", "", 200, &list)
	if len(list.Items) != 0 {
		t.Fatalf("devices = %+v", list)
	}
	call(t, viewer, "POST", "/api/v1/cast/devices", `{"host":"192.168.1.40"}`, 403, nil)
	call(t, admin, "POST", "/api/v1/cast/devices", `{"host":"tv.local"}`, 400, nil)
	var dev cast.Device
	call(t, admin, "POST", "/api/v1/cast/devices", `{"host":"192.168.1.40","name":"Living room"}`, 201, &dev)
	if dev.ID != "192.168.1.40:8009" || dev.Name != "Living room" || !dev.Saved {
		t.Fatalf("device = %+v", dev)
	}
	call(t, viewer, "GET", "/api/v1/cast/devices", "", 200, &list)
	if len(list.Items) != 1 || list.Items[0].ID != dev.ID {
		t.Fatalf("devices = %+v", list)
	}

	// Only TVs the server knows.
	call(t, viewer, "POST", "/api/v1/cast", `{"kind":"channel","id":1,"device":"10.0.0.9:8009"}`, 404, nil)

	var cs CastSession
	call(t, viewer, "POST", "/api/v1/cast", `{"kind":"channel","id":1,"device":"192.168.1.40:8009","title":"Reds @ Blues"}`, 201, &cs)
	if cs.Device != "Living room" || !strings.HasPrefix(cs.URL, "http://example.com/cast/") || tv.Playing() != cs.URL || tv.Title() != "Reds @ Blues" {
		t.Fatalf("cast = %+v, TV plays %q (%q)", cs, tv.Playing(), tv.Title())
	}
	var st CastStatus
	call(t, viewer, "GET", fmt.Sprintf("/api/v1/cast/%d", cs.ID), "", 200, &st)
	if st.State != "pending" || st.Device != "Living room" {
		t.Fatalf("status = %+v", st)
	}
	call(t, admin, "GET", fmt.Sprintf("/api/v1/cast/%d", cs.ID), "", 404, nil) // someone else's
	call(t, viewer, "DELETE", fmt.Sprintf("/api/v1/cast/%d", cs.ID), "", 204, nil)
	deadline := time.Now().Add(3 * time.Second)
	for tv.Stopped() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if tv.Stopped() != 1 || tv.Playing() != "" {
		t.Fatalf("TV not stopped: %d %q", tv.Stopped(), tv.Playing())
	}
	call(t, viewer, "GET", fmt.Sprintf("/api/v1/cast/%d", cs.ID), "", 404, nil)

	// The TV refuses the stream: no cast is left behind.
	tv.FailLoad = true
	call(t, viewer, "POST", "/api/v1/cast", `{"kind":"channel","id":1,"device":"192.168.1.40:8009"}`, 502, nil)
	call(t, viewer, "GET", fmt.Sprintf("/api/v1/cast/%d", cs.ID+1), "", 404, nil)

	call(t, viewer, "DELETE", "/api/v1/cast/devices/192.168.1.40%3A8009", "", 403, nil)
	call(t, admin, "DELETE", "/api/v1/cast/devices/192.168.1.40%3A8009", "", 204, nil)
	call(t, admin, "DELETE", "/api/v1/cast/devices/192.168.1.40%3A8009", "", 404, nil)
}

func TestLANBase(t *testing.T) {
	if got := lanBase(context.Background(), "http://localhost:9191", "127.0.0.1:8009"); got != "http://127.0.0.1:9191" {
		t.Fatalf("lanBase = %q", got)
	}
	if got := lanBase(context.Background(), "http://localhost", "127.0.0.1:8009"); got != "http://127.0.0.1" {
		t.Fatalf("lanBase without port = %q", got)
	}
}

// RISKWATCH_CAST_URL (the home address) is for callers on the home
// network; a caller away from home gets the public address, which a TV on
// their network can reach.
func TestCastURLAwayFromHome(t *testing.T) {
	env := newEnvWith(t, "test-key", func(o *Options) { o.CastURL = "http://192.168.1.20:9191" })
	admin := env.asAdmin()
	defer env.streams.Close()
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":2}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", "#EXTM3U\n#EXTINF:-1,A\nhttp://127.0.0.1:1/a.ts\n", 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A","stream_ids":[1]}`, 201, nil)
	for _, c := range []struct{ remote, want string }{
		{"192.168.1.30:5000", "http://192.168.1.20:9191/cast/"},
		{"203.0.113.9:5000", "http://example.com/cast/"},
	} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/cast", strings.NewReader(`{"kind":"channel","id":1}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = c.remote
		rec := httptest.NewRecorder()
		admin.ServeHTTP(rec, req)
		if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"url":"`+c.want) {
			t.Errorf("from %s: %d %s", c.remote, rec.Code, rec.Body)
		}
	}
}

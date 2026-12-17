package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPairTV(t *testing.T) {
	env := newEnv(t, "test-key")
	viewer, asViewer := env.viewer(t, "sam", 0)

	var start PairStart
	call(t, env.h, "POST", "/api/v1/tv/pair", `{"name":"Living room Roku"}`, 201, &start)
	if len(start.Code) != 9 || start.Code[4] != '-' || start.DeviceToken == "" || start.Interval != 3 ||
		start.PairURL != "http://example.com/pair?code="+strings.ReplaceAll(start.Code, "-", "") {
		t.Fatalf("start = %+v", start)
	}
	poll := `{"device_token":"` + start.DeviceToken + `"}`
	var p PairPoll
	call(t, env.h, "POST", "/api/v1/tv/pair/poll", poll, 202, &p)
	if p.Status != "pending" || p.APIKey != "" {
		t.Fatalf("pending = %+v", p)
	}
	call(t, env.h, "POST", "/api/v1/tv/pair/poll", `{"device_token":"nope"}`, 404, nil)

	// Approving needs a signed-in user and the right code.
	call(t, env.h, "POST", "/api/v1/me/tv/pair", `{"code":"`+start.Code+`"}`, 401, nil)
	call(t, asViewer, "POST", "/api/v1/me/tv/pair", `{"code":"BBBB-BBBB"}`, 404, nil)
	var ok PairApproved
	call(t, asViewer, "POST", "/api/v1/me/tv/pair", `{"code":"`+strings.ToLower(start.Code)+`"}`, 200, &ok)
	if ok.DeviceName != "Living room Roku" {
		t.Fatalf("approved = %+v", ok)
	}

	call(t, env.h, "POST", "/api/v1/tv/pair/poll", poll, 200, &p)
	if p.Status != "approved" || !strings.HasPrefix(p.APIKey, "rwk_") || p.User == nil || p.User.ID != viewer.ID {
		t.Fatalf("approved poll = %+v", p)
	}
	call(t, env.h, "POST", "/api/v1/tv/pair/poll", poll, 404, nil) // handed out once

	// The key works, and shows up (revocable) among the viewer's keys.
	rec := send(env.h, "GET", "/api/v1/me", "", map[string]string{"Authorization": "Bearer " + p.APIKey})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sam"`) {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
	var keys []struct{ Name string }
	call(t, asViewer, "GET", "/api/v1/me/api-keys", "", 200, &keys)
	found := false
	for _, k := range keys {
		found = found || k.Name == "TV: Living room Roku"
	}
	if !found {
		t.Fatalf("keys = %+v", keys)
	}
}

func TestPairTVLimits(t *testing.T) {
	env := newEnv(t, "test-key")
	_, asViewer := env.viewer(t, "sam", 0)
	for range 9 {
		call(t, asViewer, "POST", "/api/v1/me/tv/pair", `{"code":"BBBB-BBBB"}`, 404, nil)
	}
	call(t, asViewer, "POST", "/api/v1/me/tv/pair", `{"code":"BBBB-BBBB"}`, 429, nil) // the 10th wrong code

	for range 30 {
		call(t, env.h, "POST", "/api/v1/tv/pair", `{}`, 201, nil)
	}
	call(t, env.h, "POST", "/api/v1/tv/pair", `{}`, 429, nil)
}

// A TV app gets cast URLs on the address it called, not RISKWATCH_BASE_URL
// (which may sit behind a sign-in page the TV can't pass).
func TestCastForTVApp(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(liveTS))
	defer upstream.Close()
	env := newEnvWith(t, "test-key", func(o *Options) { o.BaseURL = "https://rw.example.org" })
	admin := env.asAdmin()
	defer env.streams.Close()
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", "#EXTM3U\n#EXTINF:-1,A\n"+upstream.URL+"/a.ts\n", 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A","stream_ids":[1]}`, 201, nil)

	var browser, tv CastSession
	call(t, admin, "POST", "/api/v1/cast", `{"kind":"channel","id":1}`, 201, &browser)
	call(t, admin, "POST", "/api/v1/cast", `{"kind":"channel","id":1,"client":"tv"}`, 201, &tv)
	if !strings.HasPrefix(browser.URL, "https://rw.example.org/cast/") || !strings.HasPrefix(tv.URL, "http://example.com/cast/") {
		t.Fatalf("browser %s, tv %s", browser.URL, tv.URL)
	}
}

func TestRokuPackage(t *testing.T) {
	env := newEnv(t, "test-key")
	_, asViewer := env.viewer(t, "sam", 0)
	rec := send(asViewer, "GET", "/api/v1/tv/roku.zip?server=http://192.168.1.20:9191/", "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("zip = %d %v", rec.Code, rec.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		if f.Name == "config.json" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			if string(b) != `{"server":"http://192.168.1.20:9191"}` {
				t.Fatalf("config = %s", b)
			}
		}
	}
	if !names["manifest"] || !names["source/main.brs"] || !names["components/MainScene.xml"] || !names["config.json"] {
		t.Fatalf("files = %v", names)
	}
	call(t, asViewer, "GET", "/api/v1/tv/roku.zip?server=ftp://x", "", 400, nil)

	// Installing reaches into the LAN: admins only, and the address is checked.
	call(t, asViewer, "POST", "/api/v1/tv/roku/install", `{"host":"192.168.1.50","password":"x"}`, 403, nil)
	call(t, env.asAdmin(), "POST", "/api/v1/tv/roku/install", `{"host":"http://192.168.1.50/x","password":"x"}`, 400, nil)
}

func TestAndroidAPK(t *testing.T) {
	env := newEnv(t, "test-key")
	rec := send(env.h, "GET", "/tv/android.apk", "", nil) // no sign-in: the Downloader app can't
	want := "https://github.com/Soup9x/Riskwatch/releases/download/tv-android/riskwatch-tv.apk"
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Fatalf("apk = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

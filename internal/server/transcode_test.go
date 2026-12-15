package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranscodeSettingsAndPresetURLs(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(endlessTS))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	_, viewer := env.viewer(t, "vic", 0)
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()

	type status struct {
		FFmpeg struct {
			Available bool   `json:"available"`
			Problem   string `json:"problem"`
		} `json:"ffmpeg"`
		Presets []struct {
			Name      string `json:"name"`
			Available bool   `json:"available"`
		} `json:"presets"`
		DefaultPreset string `json:"default_preset"`
		MaxSessions   int    `json:"max_sessions"`
	}
	var st status
	call(t, viewer, "GET", "/api/v1/transcode", "", 200, &st)
	if st.FFmpeg.Available || len(st.Presets) < 4 || st.Presets[0].Available || st.MaxSessions != 2 || st.DefaultPreset != "" {
		t.Fatalf("status = %+v", st)
	}
	call(t, viewer, "PATCH", "/api/v1/transcode", `{"max_sessions":4}`, 403, nil)
	call(t, admin, "PATCH", "/api/v1/transcode", `{"default_preset":"nope"}`, 400, nil)
	call(t, admin, "PATCH", "/api/v1/transcode", `{"max_sessions":-1}`, 400, nil)
	call(t, admin, "PATCH", "/api/v1/transcode", `{"default_preset":"audio-aac","max_sessions":4}`, 200, &st)
	if st.DefaultPreset != "audio-aac" || st.MaxSessions != 4 {
		t.Fatalf("updated = %+v", st)
	}

	playlist := "#EXTM3U\n#EXTINF:-1,Sports One\n" + upstream.URL + "/u/p/1.ts\n"
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"Sports One","number":7,"stream_ids":[1]}`, 201, nil)
	var out Outputs
	call(t, admin, "GET", "/api/v1/me/outputs", "", 200, &out)
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + path) //nolint:noctx // test
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, string(b)
	}
	o := "/o/" + out.Token

	// Playlists pass ?preset= on to their stream URLs.
	if code, body := get(o + "/playlist.m3u?preset=h264-720p"); code != 200 || !strings.Contains(body, o+"/stream/1.ts?preset=h264-720p") {
		t.Fatalf("m3u %d: %s", code, body)
	}
	if code, body := get("/get.php?username=admin&password=" + out.Token + "&preset=browser"); code != 200 || !strings.Contains(body, "1.ts?preset=browser") {
		t.Fatalf("get.php %d: %s", code, body)
	}
	if code, _ := get(o + "/playlist.m3u?preset=bogus"); code != 400 {
		t.Fatalf("bogus preset playlist = %d", code)
	}

	// Without FFmpeg a preset is refused clearly, including the default one
	// for apps; ?preset=original still plays.
	if code, body := get(o + "/stream/1.ts"); code != 501 || !strings.Contains(body, "transcoding is not available") {
		t.Fatalf("default preset stream = %d %s", code, body)
	}
	resp, err := http.Get(srv.URL + o + "/stream/1.ts?preset=original") //nolint:noctx // test
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("original = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	var apiErr apiError
	call(t, admin, "GET", "/api/v1/channels/1/watch?preset=browser", "", 501, &apiErr)
	if apiErr.Error.Code != "transcode_unavailable" {
		t.Fatalf("watch err = %+v", apiErr)
	}
	call(t, admin, "GET", "/api/v1/channels/1/watch?preset=bogus", "", 400, &apiErr)
	if apiErr.Error.Code != "unknown_preset" {
		t.Fatalf("watch err = %+v", apiErr)
	}
}

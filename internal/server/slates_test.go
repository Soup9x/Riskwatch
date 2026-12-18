package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/slate"
)

// loopTS serves a TS fixture over and over.
func loopTS(t *testing.T, name string) http.HandlerFunc {
	data, err := os.ReadFile("../quality/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		rc := http.NewResponseController(w)
		for {
			for off := 0; off < len(data); off += 188 * 40 {
				if _, err := w.Write(data[off:min(off+188*40, len(data))]); err != nil {
					return
				}
				_ = rc.Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(2 * time.Millisecond):
				}
			}
		}
	}
}

func TestWaitingScreens(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("/slate.ts", loopTS(t, "still_slate.ts"))
	mux.Handle("/game.ts", loopTS(t, "motion_game.ts"))
	upstream := httptest.NewServer(mux)
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()

	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1,Football Event 29: A vs B\n%s/slate.ts\n#EXTINF:-1,P+ 13: A vs B\n%s/game.ts\n",
		upstream.URL, upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":2}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A vs B","stream_ids":[1,2]}`, 201, nil)

	// Nothing plays yet.
	call(t, admin, "POST", "/api/v1/waiting-screens/mark", `{"channel_id":1,"waiting":true}`, 409, nil)
	_, viewer := env.viewer(t, "kid", 0)
	call(t, viewer, "GET", "/api/v1/waiting-screens", "", 403, nil)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/api/v1/channels/1/watch", nil)
	req.Header.Set("Authorization", "Bearer "+env.adminKey)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	go func() { _, _ = io.Copy(io.Discard, resp.Body) }()
	playing := func() int64 {
		snap, _ := env.streams.Snapshot()
		for _, a := range snap {
			if a.ChannelID == 1 {
				return a.StreamID
			}
		}
		return 0
	}
	eventually(t, func() bool { return playing() == 1 })
	// The fixture arrives far faster than real time: after "30 s" of the
	// same still picture the relay gives up on it and plays stream 2.
	eventually(t, func() bool { return playing() == 2 })

	// The admin marks it from the player, so it is known at once next time.
	var res struct {
		StreamID int64 `json:"stream_id"`
		Pictures int   `json:"pictures"`
	}
	call(t, admin, "POST", "/api/v1/waiting-screens/mark", `{"stream_id":1,"waiting":true}`, 200, &res)
	if res.StreamID != 1 || res.Pictures == 0 {
		t.Fatalf("mark %+v", res)
	}
	var res2 struct {
		Others int `json:"others"`
	}
	call(t, admin, "POST", "/api/v1/waiting-screens/mark", `{"channel_id":1,"waiting":false}`, 200, &res2) // stream 2: nothing to dismiss
	if res2.Others != 1 {
		t.Fatalf("others %+v", res2)
	}
	var ch channels.Channel
	call(t, admin, "GET", "/api/v1/channels/1", "", 200, &ch)
	if len(ch.Streams) != 2 || !ch.Streams[0].Waiting || ch.Streams[0].FailoverRank != 2 || ch.Streams[1].Waiting || ch.Streams[1].FailoverRank != 1 {
		t.Fatalf("streams %+v", ch.Streams)
	}
	var page waitingScreensPage
	call(t, admin, "GET", "/api/v1/waiting-screens", "", 200, &page)
	if len(page.Items) != res.Pictures || page.Items[0].Origin != slate.OriginManual || page.Items[0].Example != "Football Event 29: A vs B" {
		t.Fatalf("list %+v", page.Items)
	}

	// "Not a waiting screen" undoes it.
	call(t, admin, "POST", "/api/v1/waiting-screens/mark", `{"stream_id":1,"waiting":false}`, 200, &res)
	if res.Pictures == 0 {
		t.Fatalf("dismissed %+v", res)
	}
	call(t, admin, "GET", "/api/v1/waiting-screens", "", 200, &page)
	for _, p := range page.Items {
		if !p.Ignored {
			t.Fatalf("not dismissed: %+v", p)
		}
	}
	id := page.Items[0].ID
	call(t, admin, "PUT", fmt.Sprintf("/api/v1/waiting-screens/%d/ignored", id), `{"ignored":false}`, 204, nil)
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/waiting-screens/%d", id), "", 204, nil)
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/waiting-screens/%d", id), "", 404, nil)
}

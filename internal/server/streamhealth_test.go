package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/health"
)

func TestStreamHealthRanksFailover(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad.ts" {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		endlessTS(w, r)
	}))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()

	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1,Bad Feed\n%[1]s/bad.ts\n#EXTINF:-1,Good Feed\n%[1]s/good.ts\n#EXTINF:-1,Spare Feed\n%[1]s/spare.ts\n",
		upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"Game","stream_ids":[1,2,3]}`, 201, nil)

	var ch channels.Channel
	call(t, admin, "GET", "/api/v1/channels/1", "", 200, &ch)
	if ch.StreamOrder != health.OrderHealth || ch.Streams[0].FailoverRank != 1 || ch.Streams[0].Health == nil || ch.Streams[0].Health.Rated {
		t.Fatalf("new channel = %+v", ch)
	}

	// Watching fails over from the bad stream, which is recorded at once.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/api/v1/channels/1/watch", nil)
	req.Header.Set("Authorization", "Bearer "+env.adminKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("watch: %v %v", err, resp)
	}
	_, _ = io.ReadFull(resp.Body, make([]byte, 20_000))
	_ = resp.Body.Close()

	call(t, admin, "GET", "/api/v1/channels/1", "", 200, &ch)
	bad := ch.Streams[0]
	if bad.Health.LastProblem != "failed" || bad.FailoverRank != 3 || ch.Streams[1].FailoverRank != 1 {
		t.Fatalf("after a failure: bad=%+v health=%+v good rank=%d", bad.Stream, bad.Health, ch.Streams[1].FailoverRank)
	}

	// A pin puts it first again without changing the listed order.
	call(t, admin, "PATCH", "/api/v1/channels/1", `{"pinned_stream_ids":[1]}`, 200, &ch)
	if !ch.Streams[0].Pinned || ch.Streams[0].FailoverRank != 1 || ch.Streams[0].Priority != 0 {
		t.Fatalf("pinned = %+v", ch.Streams[0])
	}
	call(t, admin, "PATCH", "/api/v1/channels/1", `{"pinned_stream_ids":[99]}`, 400, nil)
	call(t, admin, "PATCH", "/api/v1/channels/1", `{"stream_order":"sideways"}`, 400, nil)
	call(t, admin, "PATCH", "/api/v1/channels/1", `{"stream_order":"manual","pinned_stream_ids":[]}`, 200, &ch)
	if ch.StreamOrder != health.OrderManual || ch.Streams[0].FailoverRank != 1 || ch.Streams[0].Pinned {
		t.Fatalf("manual = %+v", ch)
	}
	// Removing a stream drops its pin.
	call(t, admin, "PATCH", "/api/v1/channels/1", `{"pinned_stream_ids":[3]}`, 200, nil)
	call(t, admin, "PUT", "/api/v1/channels/1/streams", `{"stream_ids":[1,2]}`, 200, nil)
	call(t, admin, "PUT", "/api/v1/channels/1/streams", `{"stream_ids":[1,2,3]}`, 200, &ch)
	if ch.Streams[2].Pinned {
		t.Errorf("pin survived removing the stream")
	}

	var list struct {
		Items []health.StreamHealth `json:"items"`
		Total int                   `json:"total"`
	}
	call(t, admin, "GET", "/api/v1/stream-health", "", 200, &list)
	if list.Total < 1 || list.Items[0].StreamID != 1 || list.Items[0].StreamName != "Bad Feed" {
		t.Fatalf("health list = %+v", list)
	}
	call(t, admin, "GET", "/api/v1/stream-health?sort=sideways", "", 400, nil)
	call(t, admin, "DELETE", "/api/v1/stream-health/1", "", 204, nil)
	call(t, admin, "GET", "/api/v1/stream-health?sort=best", "", 200, &list)
	for _, it := range list.Items {
		if it.StreamID == 1 {
			t.Errorf("reset stream still listed")
		}
	}
	_, viewer := env.viewer(t, "viewer1", 0)
	call(t, viewer, "GET", "/api/v1/stream-health", "", 403, nil)
}

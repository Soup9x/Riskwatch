package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Soup9x/Riskwatch/internal/providers"
)

// avGap is the median of each audio PES timestamp minus the video
// timestamp before it, in 90 kHz ticks (synthetic fixture PIDs 0x100/0x101).
func avGap(b []byte) int64 {
	var gaps []int64
	video := int64(-1)
	for i := 0; i+188 <= len(b); i += 188 {
		p := b[i : i+188]
		if p[0] != 0x47 {
			for i++; i < len(b) && b[i] != 0x47; i++ {
			}
			i -= 188
			continue
		}
		pid := int(p[1]&0x1f)<<8 | int(p[2])
		if p[1]&0x40 == 0 || (pid != 0x100 && pid != 0x101) {
			continue
		}
		start := 4
		if p[3]&0x20 != 0 {
			start = 5 + int(p[4])
		}
		if start+14 > 188 {
			continue
		}
		pl := p[start:]
		if pl[0] != 0 || pl[1] != 0 || pl[2] != 1 || pl[7]&0x80 == 0 {
			continue
		}
		pts := int64(pl[9]>>1&7)<<30 | int64(pl[10])<<22 | int64(pl[11]>>1)<<15 | int64(pl[12])<<7 | int64(pl[13]>>1)
		if pid == 0x100 {
			video = pts
		} else if video >= 0 {
			gaps = append(gaps, pts-video)
		}
	}
	if len(gaps) == 0 {
		return 0
	}
	slices.Sort(gaps)
	return gaps[len(gaps)/2]
}

func TestAVSync(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("/game.ts", loopTS(t, "motion_game.ts"))
	upstream := httptest.NewServer(mux)
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()

	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1 group-title=\"AHL\",AHL 01: A vs B\n%s/game.ts\n"+
		"#EXTINF:-1 group-title=\"AHL\",AHL 02: C vs D\n%s/game.ts?2\n#EXTINF:-1 group-title=\"NHL\",NHL 01: E vs F\n%s/game.ts?3\n",
		upstream.URL, upstream.URL, upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":2}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"A vs B","stream_ids":[1]}`, 201, nil)

	call(t, admin, "GET", "/api/v1/av-sync?channel_id=1", "", 409, nil) // nothing plays
	_, viewer := env.viewer(t, "kid", 0)
	call(t, viewer, "GET", "/api/v1/av-sync?stream_id=1", "", 403, nil)
	call(t, admin, "GET", "/api/v1/av-sync?stream_id=99", "", 404, nil)
	call(t, admin, "PUT", "/api/v1/av-sync", `{"stream_id":1,"offset_ms":20000}`, 400, nil)

	watch := func() []byte {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/channels/1/watch", nil)
		req.Header.Set("Authorization", "Bearer "+env.adminKey)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b := make([]byte, 6<<20)
		n, _ := io.ReadFull(resp.Body, b)
		return b[n/2 : n] // past the burst that may predate a change
	}
	// The fixture: audio stamped just before the video around it.
	before := avGap(watch())
	if before > 0 || before < -60000 {
		t.Fatalf("gap before %d", before)
	}

	// Keep it playing while the offset changes.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/channels/1/watch", nil)
	req.Header.Set("Authorization", "Bearer "+env.adminKey)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	go func() { _, _ = io.Copy(io.Discard, resp.Body) }()
	eventually(t, func() bool {
		snap, _ := env.streams.Snapshot()
		return len(snap) == 1 && snap[0].StreamID == 1
	})

	var a providers.AVSync
	call(t, admin, "GET", "/api/v1/av-sync?channel_id=1", "", 200, &a)
	if a.StreamID != 1 || a.OffsetMs != 0 || a.Group != "AHL" || a.GroupStreams != 2 || a.GroupSame != 2 {
		t.Fatalf("before %+v", a)
	}
	call(t, admin, "PUT", "/api/v1/av-sync", `{"channel_id":1,"offset_ms":3000,"group":true}`, 200, &a)
	if a.OffsetMs != 3000 || a.GroupSame != 2 {
		t.Fatalf("after %+v", a)
	}
	var other providers.AVSync
	call(t, admin, "GET", "/api/v1/av-sync?stream_id=3", "", 200, &other)
	if other.OffsetMs != 0 {
		t.Fatalf("other group changed: %+v", other)
	}
	// The open connection now sends the sound 3 s later.
	if g := avGap(watch()) - before; g < 260000 || g > 280000 {
		t.Fatalf("gap moved by %d, want 270000", g)
	}
	call(t, admin, "PUT", "/api/v1/av-sync", `{"stream_id":1,"offset_ms":0}`, 200, &a)
	if a.OffsetMs != 0 || a.GroupSame != 1 {
		t.Fatalf("cleared %+v", a)
	}
}

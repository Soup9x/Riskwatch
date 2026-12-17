package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/outputs"
	"github.com/Soup9x/Riskwatch/internal/redzone"
)

// eventually polls cond for up to 5 seconds.
func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRedZoneChannel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(liveTS))
	defer upstream.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	srv := httptest.NewServer(env.h)
	defer srv.Close()
	defer env.streams.Close()

	playlist := fmt.Sprintf("#EXTM3U\n#EXTINF:-1,NFL 01: Bears at Lions\n%s/a.ts\n#EXTINF:-1,NFL 02: Jets at Bills\n%s/b.ts\n",
		upstream.URL, upstream.URL)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload","max_connections":2}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"NFL: Bears @ Lions","stream_ids":[1]}`, 201, nil)
	call(t, admin, "POST", "/api/v1/channels", `{"name":"NFL: Jets @ Bills","stream_ids":[2]}`, 201, nil)

	now := time.Now().UTC()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := env.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sports_leagues (id, source, source_key, name, abbreviation, sport, kind, created_at, updated_at)
		VALUES (1, 'espn', 'football/nfl', 'NFL', 'NFL', 'football', 'team', ?, ?)`, now, now)
	exec(`INSERT INTO sports_leagues (id, source, source_key, name, abbreviation, sport, kind, created_at, updated_at)
		VALUES (2, 'espn', 'hockey/nhl', 'NHL', 'NHL', 'hockey', 'team', ?, ?)`, now, now)
	// A close game and a blowout, both live; an NHL game the channel skips.
	for _, e := range []struct {
		id, league int
		name       string
		home, away string
	}{{10, 1, "Chicago Bears at Detroit Lions", "17", "14"}, {11, 1, "New York Jets at Buffalo Bills", "38", "3"},
		{12, 2, "Boston Bruins at Toronto Maple Leafs", "2", "2"}} {
		exec(`INSERT INTO sports_events (id, league_id, ext_id, name, start_at, status, home_score, away_score, first_seen_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'live', ?, ?, ?, ?)`, e.id, e.league, e.id, e.name, now.Add(-150*time.Minute), e.home, e.away, now, now)
	}
	exec(`INSERT INTO channel_auto (channel_id, kind, auto_key, event_id, updated_at) VALUES (1, 'event', 'e:10', 10, ?), (2, 'event', 'e:11', 11, ?)`, now, now)

	// Validation.
	call(t, admin, "POST", "/api/v1/redzone", `{"name":"x","league_ids":[99]}`, 400, nil)
	call(t, admin, "POST", "/api/v1/redzone", `{"name":"x","min_dwell_seconds":5}`, 400, nil)
	_, viewer := env.viewer(t, "kid", 0)
	call(t, viewer, "POST", "/api/v1/redzone", `{"name":"x"}`, 403, nil)

	var rz redzone.Status
	call(t, admin, "POST", "/api/v1/redzone", `{"name":"NFL RedZone","number":500,"league_ids":[1]}`, 201, &rz)
	if rz.ChannelID == 0 || rz.Number == nil || *rz.Number != 500 || len(rz.Games) != 2 {
		t.Fatalf("created %+v", rz)
	}
	if rz.Games[0].EventID != 10 || rz.Games[0].ChannelID != 1 || rz.Games[0].Score <= rz.Games[1].Score {
		t.Fatalf("games %+v", rz.Games)
	}
	var list redzonePage
	call(t, viewer, "GET", "/api/v1/redzone", "", 200, &list)
	if len(list.Items) != 1 || list.Items[0].Name != "NFL RedZone" {
		t.Fatalf("list %+v", list)
	}

	// It is a channel in every output, with its own guide.
	lineup, err := outputs.Lineup(context.Background(), env.db, now)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range lineup {
		found = found || (c.ID == rz.ChannelID && c.Number == 500)
	}
	if !found {
		t.Fatalf("lineup %+v", lineup)
	}
	var out Outputs
	call(t, admin, "GET", "/api/v1/me/outputs", "", 200, &out)
	resp, err := http.Get(srv.URL + "/o/" + out.Token + "/guide.xml") //nolint:noctx // test
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), "Live look-ins") || !strings.Contains(string(body), "Chicago Bears at Detroit Lions") {
		t.Fatalf("guide:\n%s", body)
	}

	// Watching plays the close game through the splicer.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		fmt.Sprintf("%s/api/v1/channels/%d/watch", srv.URL, rz.ChannelID), nil)
	req.Header.Set("Authorization", "Bearer "+env.adminKey)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	wresp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if wresp.StatusCode != http.StatusOK {
		t.Fatalf("watch = %d", wresp.StatusCode)
	}
	buf := make([]byte, 188*50)
	if _, err := io.ReadFull(wresp.Body, buf); err != nil {
		t.Fatal(err)
	}
	pids := map[int]bool{}
	for i := 0; i+188 <= len(buf); i += 188 {
		if buf[i] != 0x47 {
			t.Fatalf("lost sync at %d", i)
		}
		pids[int(buf[i+1]&0x1f)<<8|int(buf[i+2])] = true
	}
	if !pids[0] || !pids[0x1000] || !pids[0x100] {
		t.Fatalf("pids %v", pids)
	}
	eventually(t, func() bool {
		var st redzone.Status
		call(t, admin, "GET", fmt.Sprintf("/api/v1/redzone/%d", rz.ChannelID), "", 200, &st)
		return st.Playing && st.OnAirEventID == 10 && st.OnAirChannelID == 1
	})
	// Locking to the blowout cuts to it.
	call(t, admin, "PUT", fmt.Sprintf("/api/v1/redzone/%d/lock", rz.ChannelID), `{"event_id":11}`, 200, &rz)
	if rz.LockedEventID != 11 {
		t.Fatalf("lock %+v", rz)
	}
	eventually(t, func() bool {
		var st redzone.Status
		call(t, admin, "GET", fmt.Sprintf("/api/v1/redzone/%d", rz.ChannelID), "", 200, &st)
		return st.OnAirChannelID == 2 && st.Cuts == 1
	})
	_ = wresp.Body.Close()
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/redzone/%d/lock", rz.ChannelID), "", 200, nil)

	// Channels show it as a RedZone channel.
	var ch struct {
		RedZone bool `json:"redzone"`
	}
	call(t, admin, "GET", fmt.Sprintf("/api/v1/channels/%d", rz.ChannelID), "", 200, &ch)
	if !ch.RedZone {
		t.Fatal("channel not flagged as RedZone")
	}
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/redzone/%d", rz.ChannelID), `{"name":"Football RedZone","min_dwell_seconds":60}`, 200, &rz)
	if rz.Name != "Football RedZone" || rz.MinDwellSeconds != 60 {
		t.Fatalf("patched %+v", rz)
	}
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/redzone/%d", rz.ChannelID), "", 204, nil)
	call(t, admin, "GET", fmt.Sprintf("/api/v1/channels/%d", rz.ChannelID), "", 404, nil)
}

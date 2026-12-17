package sports

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestESPNScores(t *testing.T) {
	var ev espnEvent
	raw := `{"id": "1", "date": "2026-12-16T00:00Z", "name": "A at B",
	  "status": {"type": {"state": "post", "completed": true, "shortDetail": "Final/OT"}},
	  "competitions": [{"competitors": [
	    {"homeAway": "home", "score": "101", "team": {"id": "1", "displayName": "B"}},
	    {"homeAway": "away", "score": {"value": 99, "displayValue": "99"}, "team": {"id": "2", "displayName": "A"}}]}]}`
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatal(err)
	}
	d := espnEventData(KindTeam, ev)[0]
	if d.HomeScore != "101" || d.AwayScore != "99" || d.Status != StatusFinal {
		t.Errorf("final = %+v", d)
	}
	// Before kick-off ESPN sends "0": not a score.
	ev.Status.Type.State, ev.Status.Type.Completed = "pre", false
	if d := espnEventData(KindTeam, ev)[0]; d.HomeScore != "" || d.AwayScore != "" {
		t.Errorf("scheduled scores = %q %q", d.HomeScore, d.AwayScore)
	}
}

func TestQuery(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Lions vs Bears tonight", "lions bears"},
		{"f1 fp2", "f1 practice2"},
		{"Abu Dhabi GP quali", "abu dhabi prix qualifying"},
		{"vs", "vs"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Query(tt.in); got != tt.want {
			t.Errorf("Query(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestEventMatcher(t *testing.T) {
	game := Event{Kind: KindTeam, Home: &TeamRef{Name: "Detroit Lions", ShortName: "Lions"},
		Away: &TeamRef{Name: "Chicago Bears", ShortName: "Bears"}}
	race := Event{Kind: KindMotorsport, LeagueName: "Formula 1", LeagueAbbreviation: "F1", Session: SessionQualifying,
		Name: "Abu Dhabi Grand Prix - Qualifying"}
	golf := Event{Kind: KindOther, Name: "The Masters Tournament", ShortName: "The Masters"}
	tests := []struct {
		e     Event
		title string
		want  bool
	}{
		{game, "NFL Football: Bears at Lions", true},
		{game, "Detroit Lions vs. Chicago Bears", true},
		{game, "Lions Postgame", false},
		{game, "Bears Lionsgate special", false},
		{race, "Formula 1: Abu Dhabi Qualifying", true},
		{race, "F1 Live: Abu Dhabi Grand Prix", true},
		{race, "Formula 1: Abu Dhabi Practice 3", false},
		{race, "MotoGP Qualifying", false},
		{golf, "The Masters: Final Round", true},
		{golf, "Masterchef", false},
	}
	for _, tt := range tests {
		if got := newEventMatcher(tt.e).matches(tt.title); got != tt.want {
			t.Errorf("%s / %q = %v, want %v", tt.e.Name, tt.title, got, tt.want)
		}
	}
}

func TestWriteICal(t *testing.T) {
	end := t0.Add(3 * time.Hour)
	num := 9001
	events := []Event{
		{ID: 7, LeagueName: "Sample League", LeagueAbbreviation: "SL", Sport: "basketball", Name: "A at B",
			StartAt: t0, EstimatedEnd: end, Status: StatusFinal, Home: &TeamRef{Name: "Owls"},
			Away: &TeamRef{Name: "Hawks"}, HomeScore: "101", AwayScore: "99", Venue: "Arena, Main; Hall",
			Channels: []WatchChannel{{Name: "Hawks at Owls", Number: &num}}},
		{ID: 8, LeagueName: "Formula 1", Name: strings.Repeat("Long name ", 12), StartAt: t0, EstimatedEnd: end,
			TimeTBD: true, Status: StatusCanceled},
	}
	var buf bytes.Buffer
	if err := WriteICal(&buf, events, ICalOptions{Name: "My teams", SpoilerFree: true, Now: t0}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"BEGIN:VCALENDAR\r\n", "X-WR-CALNAME:My teams\r\n",
		"UID:riskwatch-event-7@riskwatch\r\n", "DTSTART:20261215T120000Z\r\n", "DTEND:20261215T150000Z\r\n",
		"SUMMARY:Hawks at Owls\r\n", `LOCATION:Arena\, Main\; Hall`, `Watch on: 9001 Hawks at Owls`,
		"DTSTART;VALUE=DATE:20261215\r\n", "DTEND;VALUE=DATE:20261216\r\n", "STATUS:CANCELLED\r\n",
		"END:VCALENDAR\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "101") {
		t.Error("spoiler-free feed shows the score")
	}
	for _, l := range strings.Split(out, "\r\n") {
		if len(l) > 75 {
			t.Errorf("line not folded: %q", l)
		}
	}
	buf.Reset()
	_ = WriteICal(&buf, events, ICalOptions{Now: t0})
	if !strings.Contains(buf.String(), `Final: Hawks 99\, Owls 101`) {
		t.Errorf("score missing:\n%s", buf.String())
	}
}

// TestFollowsAndWhereToWatch follows a team, then finds its game on an
// automatic event channel and on a channel whose guide shows it.
func TestFollowsAndWhereToWatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.route("/espn/basketball/nba/scoreboard?dates=", "")
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_20261215.json")
	f.route("/espn/basketball/nba/teams", "espn_teams.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("basketball/nba"), DaysBack: ptr(1), DaysAhead: ptr(2)})
	if _, err := f.svc.RefreshNow(ctx, l.ID, false); err != nil {
		t.Fatal(err)
	}
	game := f.events(t, l.ID, false)[1]
	if game.Away.ShortName != "Hawks" || !game.EstimatedEnd.Equal(game.StartAt.Add(165*time.Minute)) {
		t.Fatalf("game = %+v", game)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (id, username, password_hash, role, output_token, created_at, updated_at)
		VALUES (1, 'fan', 'x', 'viewer', 'tok', ?, ?)`, t0, t0)

	follows, err := f.svc.Store.GetFollows(ctx, 1)
	if err != nil || !follows.SpoilerFree || len(follows.Teams) != 0 {
		t.Fatalf("default follows = %+v, %v", follows, err)
	}
	follows, err = f.svc.Store.UpdateFollows(ctx, 1, FollowsInput{SpoilerFree: ptr(false),
		TeamIDs: &[]int64{game.Home.ID, game.Home.ID}})
	if err != nil || follows.SpoilerFree || len(follows.Teams) != 1 || follows.Teams[0].Name != "Home Owls" {
		t.Fatalf("follows = %+v, %v", follows, err)
	}
	if _, err := f.svc.Store.UpdateFollows(ctx, 1, FollowsInput{LeagueIDs: &[]int64{999}}); err == nil {
		t.Error("following a missing league worked")
	}
	list, _, err := f.svc.Store.ListEvents(ctx, EventFilter{From: t0.AddDate(0, 0, -2), To: t0.AddDate(0, 0, 2),
		FollowedBy: 1})
	if err != nil || len(list) != 1 || list[0].ID != game.ID {
		t.Fatalf("followed events = %+v, %v", list, err)
	}
	if users, _ := f.svc.Store.FollowersOf(ctx, game); len(users) != 1 {
		t.Errorf("followers = %v", users)
	}

	// Channels: 10 is an automatic event channel, 11 shows the game in its
	// guide, 12 shows something else, 13 has no stream.
	exec(`INSERT INTO providers (id, name, kind, created_at, updated_at) VALUES (1, 'P', 'm3u_upload', ?, ?)`, t0, t0)
	exec(`INSERT INTO streams (id, provider_id, stream_key, name, fingerprint, first_seen_at, last_seen_at)
		VALUES (1, 1, 'a', 'x', 'f', ?, ?)`, t0, t0)
	for _, c := range []struct {
		id   int
		name string
	}{{10, "Hawks at Owls"}, {11, "Sample Sports"}, {12, "Sample News"}, {13, "Dead Channel"}} {
		exec(`INSERT INTO channels (id, name, number, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, c.id, c.name, c.id, t0, t0)
		if c.id != 13 {
			exec(`INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (?, 1, 0)`, c.id)
		}
	}
	exec(`INSERT INTO channel_auto (channel_id, kind, auto_key, event_id, updated_at) VALUES (10, 'event', 'e:1', ?, ?)`,
		game.ID, t0)
	exec(`INSERT INTO epg_sources (id, name, kind, generation, created_at, updated_at) VALUES (1, 'G', 'xmltv_upload', 3, ?, ?)`, t0, t0)
	for i, id := range []int{11, 12, 13} {
		exec(`INSERT INTO epg_channels (id, source_id, xmltv_id, name, first_seen_at) VALUES (?, 1, ?, 'x', ?)`, i+1,
			"x"+string(rune('a'+i)), t0)
		exec(`INSERT INTO channel_epg (channel_id, mode, epg_channel_id, updated_at) VALUES (?, 'auto', ?, ?)`, id, i+1, t0)
	}
	prog := func(ch int, title string, start time.Time, gen int) {
		exec(`INSERT INTO epg_programmes (source_id, generation, epg_channel_id, start_at, stop_at, title)
			VALUES (1, ?, ?, ?, ?, ?)`, gen, ch, start, start.Add(3*time.Hour), title)
	}
	prog(1, "NBA Basketball: Hawks at Owls", game.StartAt.Add(-30*time.Minute), 3)
	prog(1, "Owls vs Hawks (old import)", game.StartAt, 2)
	prog(2, "Sample News at Night", game.StartAt, 3)
	prog(3, "NBA: Away Hawks at Home Owls", game.StartAt, 3)

	list = []Event{game}
	if err := f.svc.Store.WhereToWatch(ctx, list, false); err != nil {
		t.Fatal(err)
	}
	if len(list[0].Channels) != 1 || list[0].Channels[0].Kind != WatchEvent || *list[0].Channels[0].Number != 10 {
		t.Fatalf("event channels = %+v", list[0].Channels)
	}
	if list[0].Channels[0].Waiting {
		t.Fatal("waiting without any waiting stream")
	}
	// Its only stream shows the provider's waiting screen.
	exec(`INSERT INTO stream_slate (stream_id, waiting, reason, since, checked_at, waiting_until) VALUES (1, 1, 'picture', ?, ?, ?)`,
		t0, t0, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC))
	if err := f.svc.Store.WhereToWatch(ctx, list, false); err != nil {
		t.Fatal(err)
	}
	if !list[0].Channels[0].Waiting {
		t.Fatalf("not waiting: %+v", list[0].Channels)
	}
	exec(`DELETE FROM stream_slate`)
	if err := f.svc.Store.WhereToWatch(ctx, list, true); err != nil {
		t.Fatal(err)
	}
	got := list[0].Channels
	if len(got) != 2 || got[1].ChannelID != 11 || got[1].Kind != WatchGuide ||
		got[1].Programme != "NBA Basketball: Hawks at Owls" {
		t.Fatalf("where to watch = %+v", got)
	}
	// The other event has no channels.
	other := f.events(t, l.ID, false)[0]
	list = []Event{other}
	_ = f.svc.Store.WhereToWatch(ctx, list, true)
	if len(list[0].Channels) != 0 {
		t.Errorf("unrelated event channels = %+v", list[0].Channels)
	}
}

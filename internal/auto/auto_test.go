package auto

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/outputs"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

// All names below are synthetic, shaped like real provider listings.
var (
	raceStart = time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC) // 08:00 US Eastern
	gameStart = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)  // 19:00 US Eastern on Dec 6
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	db    *sql.DB
	now   time.Time
	svc   *Service
	chans *channels.Store
	bus   *events.Bus
	guide *epg.Store
	provA int64
	provB int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, db: conn, now: raceStart.Add(-30 * time.Minute)}
	clock := func() time.Time { return f.now }
	box, err := secrets.New("")
	if err != nil {
		t.Fatal(err)
	}
	f.guide = epg.NewStore(conn, box, clock)
	f.bus = events.New(100, clock)
	f.svc = NewService(Options{DB: conn, Events: f.bus, Guide: f.guide, Now: clock})
	f.chans = channels.NewStore(conn, clock)
	f.provA = f.exec(`INSERT INTO providers (name, kind, created_at, updated_at) VALUES ('Provider A', 'm3u_upload', ?, ?)`, f.now, f.now)
	f.provB = f.exec(`INSERT INTO providers (name, kind, created_at, updated_at) VALUES ('Provider B', 'm3u_upload', ?, ?)`, f.now, f.now)
	return f
}

func (f *fixture) exec(q string, args ...any) int64 {
	f.t.Helper()
	res, err := f.db.ExecContext(f.ctx, q, args...)
	if err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (f *fixture) stream(prov int64, group, name string) int64 {
	f.t.Helper()
	return f.exec(`INSERT INTO streams (provider_id, stream_key, name, group_title, fingerprint, first_seen_at, last_seen_at)
		VALUES (?, ?, ?, ?, 'x', ?, ?)`, prov, "k:"+name, name, group, f.now, f.now)
}

func (f *fixture) league(source, abbr, name, sport, kind string) int64 {
	return f.exec(`INSERT INTO sports_leagues (source, source_key, name, abbreviation, sport, kind, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, source, abbr, name, abbr, sport, kind, f.now, f.now)
}

func (f *fixture) team(league int64, name, short, abbr, location string) int64 {
	return f.exec(`INSERT INTO sports_teams (league_id, ext_id, name, short_name, abbreviation, location, first_seen_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, league, abbr, name, short, abbr, location, f.now, f.now)
}

func (f *fixture) event(league int64, ext, name string, start time.Time, meeting string, session sports.Session, home, away any) int64 {
	return f.exec(`INSERT INTO sports_events (league_id, ext_id, name, start_at, status, meeting, session, home_team_id,
		away_team_id, first_seen_at, updated_at) VALUES (?, ?, ?, ?, 'scheduled', ?, ?, ?, ?, ?, ?)`,
		league, ext, name, start, meeting, session, home, away, f.now, f.now)
}

func (f *fixture) source(in SourceInput) Source {
	f.t.Helper()
	s, err := f.svc.Store.CreateSource(f.ctx, in)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) run() Result {
	f.t.Helper()
	res, err := f.svc.Run(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

type chanRow struct {
	id      int64
	name    string
	kind    string
	number  int
	group   string
	streams []string
}

// channelsByKey returns automatic channels with their stream names.
func (f *fixture) channelsByKey() map[string]chanRow {
	f.t.Helper()
	rows, err := f.db.QueryContext(f.ctx, `SELECT ca.auto_key, c.id, c.name, ca.kind, c.number, COALESCE(g.name, '')
		FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id LEFT JOIN channel_groups g ON g.id = c.group_id`)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]chanRow{}
	for rows.Next() {
		var (
			k string
			c chanRow
		)
		if err := rows.Scan(&k, &c.id, &c.name, &c.kind, &c.number, &c.group); err != nil {
			f.t.Fatal(err)
		}
		out[k] = c
	}
	_ = rows.Close()
	for k, c := range out {
		srows, err := f.db.QueryContext(f.ctx, `SELECT s.name FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
			WHERE cs.channel_id = ? ORDER BY cs.priority`, c.id)
		if err != nil {
			f.t.Fatal(err)
		}
		for srows.Next() {
			var n string
			_ = srows.Scan(&n)
			c.streams = append(c.streams, n)
		}
		_ = srows.Close()
		out[k] = c
	}
	return out
}

func (f *fixture) findByName(name string) (string, chanRow) {
	for k, c := range f.channelsByKey() {
		if c.name == name {
			return k, c
		}
	}
	f.t.Fatalf("no automatic channel named %q; have %v", name, f.channelsByKey())
	return "", chanRow{}
}

func TestClassify(t *testing.T) {
	loc, _ := time.LoadLocation(DefaultTimeZone)
	now := raceStart.Add(-time.Hour)
	tests := []struct {
		name string
		want Kind
	}{
		{"(F1TV 13) | 0001 Sample GP F1 Race (2026 12 06 08:00:00)", KindEvent},
		{"(Apple) (F1) 001 | Formula 1: Sample: Race [Main Broadcast] (2026 12 06 08:00:00)", KindEvent},
		{"(Apple) (F1) 002 | Formula 1: Sample: Race [Driver Tracker] (2026 12 06 08:00:00)", KindAlternate},
		{"(Apple) (F1) 003 | Formula 1: Sample: Race [Driver One] (2026 12 06 08:00:00)", KindAlternate},
		{"(F1TV 47) | (2098 12 31 08:00:33)", KindPlaceholder},
		{"F1 01:", KindPlaceholder},
		{"(Apple F1 CAM) Team Red Driver One", KindCamera},
		{"(F1 TV CAM) Onboard Driver Two", KindCamera},
		{"(ES) (DZ) DAZN F1 (FHD)", KindRegular},
		{"US: Sports Network 2 HD", KindRegular},
		{"NBA 01: Raptors vs Hornets 7:00 PM ET", KindEvent},
		{"NBA 02:", KindPlaceholder},
		{"USA | NBA 15ⓧ: No Scheduled Event", KindPlaceholder},
		{"NBA 5: No Games Scheduled", KindPlaceholder},
		{"NFL 03: Nothing Scheduled", KindPlaceholder},
		{"USA | NBA 01ⓧ: Sample Wizards at Other Celtics | Sun 6th Dec 7:00PM ET", KindEvent},
		{"NBA 2: Sample Wizards Other Celtics", KindEvent},
		{"Sample Sports 1: Golf", KindRegular},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := sports.ParseName(tc.name, loc, now)
			if got := classify(tc.name, p); got != tc.want {
				t.Fatalf("classify = %s, want %s (parsed %+v)", got, tc.want, p)
			}
		})
	}
}

func TestTeamScore(t *testing.T) {
	tm := newTeam("Toronto Raptors", "Raptors", "TOR", "Toronto", "")
	tests := []struct {
		in  string
		min float64
		max float64
	}{
		{"Toronto Raptors", 1, 1},
		{"Raptors", 1, 1},
		{"TOR", 1, 1},
		{"Toronto", 0.9, 0.9},
		{"Toronto Raptors (TOR)", 0.85, 0.85},
		{"Charlotte Hornets", 0, 0},
		{"Tor R", 0, 0}, // no whole word
	}
	for _, tc := range tests {
		if got := tm.score(tc.in); got < tc.min || got > tc.max {
			t.Errorf("score(%q) = %v, want %v-%v", tc.in, got, tc.min, tc.max)
		}
	}
	// One typo in a long word, through fit only.
	for in, want := range map[string]float64{"Raptor": 0.7, "Raptoors": 0.7, "Rapters": 0.7, "Raptors": 1, "Rap": 0, "Captors": 0.7, "Raps": 0} {
		if got := tm.fit(in); got != want {
			t.Errorf("fit(%q) = %v, want %v", in, got, want)
		}
	}
	kings := newTeam("Sample Kings", "Kings", "SKI", "Sample", "")
	if got := kings.fit("Wings"); got != 0 {
		t.Errorf("fit(Wings) = %v, want 0 (short words aren't guessed)", got)
	}
	// Shortened college names: every word starts a word of the team's names.
	college := newTeam("Marlow Southern Buccaneers", "Marlow Southern", "MSB", "Marlow Southern", "")
	for in, want := range map[string]float64{
		"MARLOW SO":   0.8,
		"Marlow S":    0, // single letters must be whole
		"MARLOW":      0.9,
		"SO MARLOW":   0.8,
		"MARLOW SO X": 0,
		"MAR SO":      0,
		"Southern St": 0,
	} {
		if got := college.score(in); got != want {
			t.Errorf("college score(%q) = %v, want %v", in, got, want)
		}
	}
	// Listings from Nolan's Fix page (synthetic names of the same shape).
	cases := []struct {
		team *team
		in   string
		want float64
	}{
		// "&" in the schedule, "and" in the listing.
		{newTeam("Marlow & Hove Rovers", "Marlow", "MHR", "Marlow & Hove Rovers", ""), "Marlow and Hove Rovers", 1},
		{newTeam("Marlow and Hove Rovers", "Marlow", "MHR", "Marlow", ""), "Marlow & Hove Rovers FC", 1},
		// A leading initial (Koninklijke) the schedule leaves out.
		{newTeam("Sint-Marlow", "Sint-Marlow", "STM", "Sint-Marlow", ""), "K. Sint Marlow", 0.95},
		{newTeam("FC Hollin", "Hollin", "HOL", "FC Hollin", ""), "FC Hollin", 1},
		// College initials: "SF" = Stephen F., "S" = South with two longer words.
		{newTeam("Stephen F. Hollin Lumberjacks", "Stephen F. Hollin", "SFH", "Stephen F. Hollin", ""), "SF HOLLIN", 0.8},
		{newTeam("South Marlow State Jackrabbits", "South Marlow St", "SMST", "South Marlow State", ""), "S MARLOW ST", 0.8},
		{newTeam("South Marlow Coyotes", "South Marlow", "SM", "South Marlow", ""), "S MARLOW ST", 0},
		{newTeam("South Marlow State Jackrabbits", "South Marlow St", "SMST", "South Marlow State", ""), "S MARLOW", 0},
		{newTeam("Toronto Raptors", "Raptors", "TOR", "Toronto", ""), "XY Toronto", 0.4}, // as before: no initials of the team
	}
	for _, tc := range cases {
		if got := tc.team.score(tc.in); got != tc.want {
			t.Errorf("%s: score(%q) = %v, want %v", tc.team.Name, tc.in, got, tc.want)
		}
	}
}

func TestF1ProviderAutoChannels(t *testing.T) {
	f := newFixture(t)
	f1 := f.league("thesportsdb", "F1", "Formula 1", "motorsport", "motorsport")
	race := f.event(f1, "r", "Sample Grand Prix - Race", raceStart, "Sample Grand Prix", sports.SessionRace, nil, nil)
	sprint := f.event(f1, "s", "Sample Grand Prix - Sprint", raceStart.Add(4*time.Hour), "Sample Grand Prix",
		sports.SessionSprint, nil, nil)

	f.stream(f.provA, "F1", "(F1TV 13) | 0001 Sample GP F1 Race (2026 12 06 08:00:00)")
	f.stream(f.provA, "F1", "(Apple) (F1) 001 | Formula 1: Sample: Race [Main Broadcast] (2026 12 06 08:00:00)")
	tracker := f.stream(f.provA, "F1", "(Apple) (F1) 002 | Formula 1: Sample: Race [Driver Tracker] (2026 12 06 08:00:00)")
	f.stream(f.provA, "F1", "(F1TV 47) | (2098 12 31 08:00:33)")
	f.stream(f.provA, "F1", "F1 01:")
	cam := f.stream(f.provA, "F1", "(Apple F1 CAM) Team Red Driver One")
	f.stream(f.provA, "F1", "(ES) (DZ) DAZN F1 (FHD)")
	mystery := f.stream(f.provA, "F1", "(F1TV 14) | 0002 Mystery GP F1 Race (2026 12 06 10:00:00)")
	f.stream(f.provB, "Spain", "ES: DAZN F1 HD")
	f.stream(f.provB, "Spain", "ES: Movies 1") // not claimed: group excluded below

	f.source(SourceInput{Name: ptr("F1"), GroupInclude: ptr("^F1$|^Spain$"), NameExclude: ptr("movies")})
	res := f.run()

	if res.Placeholders != 2 || res.EventFeeds != 3 || res.AlternateFeeds != 2 || res.Regular != 2 {
		t.Fatalf("counts = %+v", res)
	}
	got := f.channelsByKey()
	ev, ok := got["e:"+itoa(race)]
	if !ok || ev.name != "F1: Sample Grand Prix - Race" || len(ev.streams) != 2 || ev.kind != "event" {
		t.Fatalf("race channel = %+v (all %v)", ev, got)
	}
	if ev.number != DefaultSettings.EventNumberStart || ev.group != "F1 events" {
		t.Errorf("race channel number/group = %d %q", ev.number, ev.group)
	}
	reg, ok := got["n:daznf1"]
	if !ok || reg.name != "DAZN F1" || len(reg.streams) != 2 || reg.streams[0] != "(ES) (DZ) DAZN F1 (FHD)" || reg.group != "F1" {
		t.Fatalf("regular channel = %+v (all %v)", reg, got)
	}
	// The unscheduled race gets a channel named from the stream, plus an
	// issue and one alert, because F1 has a schedule that should know it.
	if _, c := f.findByName("F1: Mystery Grand Prix - Race"); len(c.streams) != 1 {
		t.Fatalf("mystery channel = %+v", c)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 automatic channels, got %v", got)
	}
	issues, sum, err := f.svc.Store.ListIssues(f.ctx, "", false)
	if err != nil || sum.Unmatched != 1 || len(issues) != 1 || *issues[0].StreamID != mystery {
		t.Fatalf("issues = %+v %+v %v", issues, sum, err)
	}
	alerts := 0
	for _, e := range f.bus.Recent(0) {
		if e.Type == EventUnresolved {
			alerts++
			if !strings.Contains(e.Message, "Mystery") {
				t.Errorf("alert message %q", e.Message)
			}
		}
	}
	if alerts != 1 {
		t.Fatalf("alerts = %d", alerts)
	}

	// The tracker and the driver cam are linked to the race, not channels.
	var n int
	_ = f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM event_stream_links WHERE event_id = ? AND alternate = ?
		AND stream_id IN (?, ?)`, race, true, tracker, cam).Scan(&n)
	if n != 2 {
		t.Fatalf("alternate feeds linked = %d", n)
	}
	sst := sports.NewStore(f.db, func() time.Time { return f.now })
	if e, err := sst.GetEvent(f.ctx, race); err != nil || len(e.Streams) != 4 {
		t.Fatalf("event streams = %+v %v", e.Streams, err)
	}

	// Event channels are in outputs only around the race.
	inLineup := func(at time.Time, name string) bool {
		l, err := outputs.Lineup(f.ctx, f.db, at)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range l {
			if c.Name == name {
				return true
			}
		}
		return false
	}
	if !inLineup(f.now, ev.name) || inLineup(raceStart.Add(-4*time.Hour), ev.name) || inLineup(raceStart.Add(5*time.Hour), ev.name) {
		t.Fatal("race channel window is wrong")
	}
	if !inLineup(raceStart.Add(48*time.Hour), "DAZN F1") {
		t.Fatal("regular channels are always listed")
	}

	// A second run changes nothing.
	if res := f.run(); res.ChannelsCreated != 0 || res.ChannelsUpdated != 0 || res.ChannelsRemoved != 0 {
		t.Fatalf("second run = %+v", res)
	}

	// The user renames the race channel: the name is theirs from now on.
	if _, err := f.chans.Update(f.ctx, ev.id, channels.Input{Name: ptr("Race day")}); err != nil {
		t.Fatal(err)
	}
	f.run()
	if c := f.channelsByKey()["e:"+itoa(race)]; c.name != "Race day" {
		t.Fatalf("locked name overwritten: %q", c.name)
	}
	// Deleting an automatic channel keeps it deleted.
	if err := f.chans.Delete(f.ctx, reg.id); err != nil {
		t.Fatal(err)
	}
	f.run()
	if _, ok := f.channelsByKey()["n:daznf1"]; ok {
		t.Fatal("deleted channel came back")
	}
	if l, _ := f.svc.Store.ListIgnored(f.ctx); len(l) != 1 || l[0].Name != "DAZN F1" {
		t.Fatalf("ignored = %+v", l)
	}

	// Fix: the mystery stream is really the sprint.
	if err := f.svc.Store.SetLink(f.ctx, mystery, LinkInput{Mode: "manual", EventID: &sprint}); err != nil {
		t.Fatal(err)
	}
	f.run()
	got = f.channelsByKey()
	if q := got["e:"+itoa(sprint)]; q.name != "F1: Sample Grand Prix - Sprint" || len(q.streams) != 1 {
		t.Fatalf("sprint channel = %+v", q)
	}
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Fatalf("issue not resolved: %+v", sum)
	}

	// Sync rules leave claimed streams alone.
	claimed, err := f.svc.ClaimedStreams(f.ctx)
	if err != nil || len(claimed) != 9 {
		t.Fatalf("claimed = %d %v", len(claimed), err)
	}

	// After the race (and the keep period) its channel is removed.
	f.now = raceStart.Add(30 * time.Hour)
	if res := f.run(); res.ChannelsRemoved < 1 {
		t.Fatalf("ended race channel kept: %+v", res)
	}
	if _, ok := f.channelsByKey()["e:"+itoa(race)]; ok {
		t.Fatal("race channel still there")
	}
}

func TestTeamGamesAndGuide(t *testing.T) {
	f := newFixture(t)
	f.now = gameStart.Add(-time.Hour)
	nba := f.league("espn", "NBA", "NBA", "basketball", "team")
	tor := f.team(nba, "Toronto Raptors", "Raptors", "TOR", "Toronto")
	cha := f.team(nba, "Charlotte Hornets", "Hornets", "CHA", "Charlotte")
	game := f.event(nba, "g1", "Toronto Raptors at Charlotte Hornets", gameStart, "", sports.SessionNone, cha, tor)

	// A guide with a sports channel.
	src := f.exec(`INSERT INTO epg_sources (name, kind, generation, created_at, updated_at) VALUES ('Guide', 'xmltv_upload', 1, ?, ?)`, f.now, f.now)
	f.exec(`INSERT INTO epg_channels (source_id, xmltv_id, name, icon_url, seen_generation, first_seen_at)
		VALUES (?, 'SportsNet.us', 'Sports Net', 'https://example.test/sn.png', 1, ?)`, src, f.now)

	f.stream(f.provA, "NBA", "NBA 01: Raptors vs Hornets 7:00 PM ET")
	stale := f.stream(f.provA, "NBA", "NBA 02: Celtics vs Knicks 7:00 PM ET")
	f.stream(f.provA, "NBA", "US: Sports Net HD")
	f.stream(f.provB, "USA", "Sports Net FHD")
	f.stream(f.provA, "NBA", "US: Unknown Channel")
	f.source(SourceInput{Name: ptr("NBA"), GroupInclude: ptr("NBA|USA")})
	f.run()

	got := f.channelsByKey()
	if _, ok := got["n:unknownchannel"]; !ok || got["n:unknownchannel"].name != "Unknown Channel" {
		t.Fatalf("country prefix kept: %v", got)
	}
	if g := got["e:"+itoa(game)]; g.name != "NBA: Toronto Raptors @ Charlotte Hornets" || len(g.streams) != 1 {
		t.Fatalf("game channel = %+v (all %v)", g, got)
	}
	sn, ok := got["g:sportsnet.us"]
	if !ok || sn.name != "Sports Net" || len(sn.streams) != 2 || sn.streams[0] != "Sports Net FHD" {
		t.Fatalf("guided channel = %+v (all %v)", sn, got)
	}
	var tvg, logo string
	_ = f.db.QueryRowContext(f.ctx, `SELECT tvg_id, logo_url FROM channels WHERE id = ?`, sn.id).Scan(&tvg, &logo)
	if tvg != "SportsNet.us" || logo != "https://example.test/sn.png" {
		t.Fatalf("guided channel tvg/logo = %q %q", tvg, logo)
	}
	issues, sum, err := f.svc.Store.ListIssues(f.ctx, "", false)
	if err != nil || sum.Unmatched != 1 || sum.NoGuide != 1 {
		t.Fatalf("issues = %+v %+v %v", issues, sum, err)
	}
	for _, is := range issues {
		if is.Kind == IssueUnmatched && *is.StreamID != stale {
			t.Fatalf("wrong unmatched stream: %+v", is)
		}
	}
	// The guide's event view for the game channel.
	m, err := f.guide.GetMapping(f.ctx, got["e:"+itoa(game)].id)
	if err != nil || m.Effective != epg.EffectiveEvent || m.Event == nil || m.Event.Category != "Basketball" {
		t.Fatalf("mapping = %+v %v", m, err)
	}
	g, err := f.guide.Guide(f.ctx, epg.GuideFilter{Start: gameStart.Add(-2 * time.Hour), Hours: 6})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range g.Channels {
		if row.ChannelID == got["e:"+itoa(game)].id {
			if len(row.Programmes) != 3 || row.Programmes[1].Title != "NBA: Toronto Raptors @ Charlotte Hornets" {
				t.Fatalf("event guide = %+v", row.Programmes)
			}
		}
	}

	// Preview shows what each stream became.
	p, err := f.svc.Preview(f.ctx, 1, "", 0)
	if err != nil || p.Counts[KindEvent] != 2 || p.Counts[KindRegular] != 3 || p.Channels != 4 {
		t.Fatalf("preview = %+v %v", p, err)
	}

	// Stale name fixed from the guide: the stream's guide says the game.
	f.exec(`UPDATE streams SET tvg_id = 'NBA02.us' WHERE id = ?`, stale)
	gch := f.exec(`INSERT INTO epg_channels (source_id, xmltv_id, name, seen_generation, first_seen_at)
		VALUES (?, 'NBA02.us', 'NBA 02', 1, ?)`, src, f.now)
	f.exec(`INSERT INTO epg_programmes (source_id, generation, epg_channel_id, start_at, stop_at, title)
		VALUES (?, 1, ?, ?, ?, 'NBA: Raptors @ Hornets')`, src, gch, gameStart, gameStart.Add(3*time.Hour))
	f.run()
	if g := f.channelsByKey()["e:"+itoa(game)]; len(g.streams) != 2 {
		t.Fatalf("stale stream not moved to the game: %+v", g)
	}
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, IssueUnmatched, false); sum.Unmatched != 0 {
		t.Fatalf("stale issue not resolved: %+v", sum)
	}
}

func TestSourceValidation(t *testing.T) {
	f := newFixture(t)
	bad := []SourceInput{
		{},
		{Name: ptr("x"), GroupInclude: ptr("(")},
		{Name: ptr("x"), TimeZone: ptr("Mars/Base")},
		{Name: ptr("x"), GroupMode: ptr("fixed")},
		{Name: ptr("x"), ProviderID: ptr(int64(99))},
	}
	for i, in := range bad {
		if _, err := f.svc.Store.CreateSource(f.ctx, in); err == nil {
			t.Errorf("case %d: want error", i)
		}
	}
	if _, err := f.svc.Store.UpdateSettings(f.ctx, SettingsInput{MatchThreshold: ptr(0.2)}); err == nil {
		t.Error("threshold 0.2 accepted")
	}
	set, err := f.svc.Store.UpdateSettings(f.ctx, SettingsInput{EventLeadMinutes: ptr(60)})
	if err != nil || set.EventLeadMinutes != 60 || set.EventLagMinutes != DefaultSettings.EventLagMinutes {
		t.Fatalf("settings = %+v %v", set, err)
	}
}

func ptr[T any](v T) *T { return &v }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

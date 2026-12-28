package sports

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
)

func ptr[T any](v T) *T { return &v }

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type fixture struct {
	db  *sql.DB
	svc *Service
	mu  sync.Mutex
	now time.Time
	// routes maps "path?query" prefixes to testdata files; "" serves an
	// empty schedule.
	routes map[string]string
	hits   []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := db.Migrate(ctx, conn, log); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: conn, now: t0, routes: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		key := r.URL.Path + "?" + r.URL.RawQuery
		f.hits = append(f.hits, key)
		best := ""
		file, found := "", false
		for prefix, fname := range f.routes {
			if strings.HasPrefix(key, prefix) && len(prefix) >= len(best) {
				best, file, found = prefix, fname, true
			}
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		if file == "" {
			_, _ = io.WriteString(w, `{"events": []}`)
			return
		}
		b, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	f.svc = NewService(Options{DB: conn, Logger: log, HTTP: srv.Client(), Now: f.clock,
		ESPNBaseURL: srv.URL + "/espn", TheSportsDBBaseURL: srv.URL + "/tsdb", TheSportsDBKey: "testkey"})
	t.Cleanup(f.svc.Close)
	return f
}

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fixture) route(prefix, file string) {
	f.mu.Lock()
	f.routes[prefix] = file
	f.mu.Unlock()
}

func (f *fixture) league(t *testing.T, in LeagueInput) League {
	t.Helper()
	l, err := f.svc.Store.CreateLeague(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (f *fixture) events(t *testing.T, leagueID int64, removed bool) []Event {
	t.Helper()
	list, _, err := f.svc.Store.ListEvents(context.Background(), EventFilter{From: t0.AddDate(0, -1, 0),
		To: t0.AddDate(0, 1, 0), LeagueID: leagueID, IncludeRemoved: removed})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestESPNTeamLeague(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.route("/espn/basketball/nba/scoreboard?dates=", "")
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_20261215.json")
	f.route("/espn/basketball/nba/teams", "espn_teams.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("Basketball/NBA"), DaysBack: ptr(1), DaysAhead: ptr(2)})
	if l.Name != "NBA" || l.Kind != KindTeam || l.SourceKey != "basketball/nba" {
		t.Fatalf("catalog defaults not applied: %+v", l)
	}

	rec, err := f.svc.RefreshNow(ctx, l.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusOK || rec.Added != 2 || rec.Teams != 5 {
		t.Fatalf("refresh = %+v", rec)
	}
	// Days are requested in US Eastern: Dec 14 to Dec 17 for this window.
	var days []string
	for _, h := range f.hits {
		if i := strings.Index(h, "dates="); i >= 0 {
			days = append(days, h[i+6:i+14])
		}
	}
	if strings.Join(days, ",") != "20261214,20261215,20261216,20261217" {
		t.Errorf("days fetched = %v", days)
	}

	list := f.events(t, l.ID, false)
	if len(list) != 2 {
		t.Fatalf("events = %+v", list)
	}
	pp, game := list[0], list[1]
	if pp.Status != StatusPostponed || pp.StatusDetail != "Postponed" {
		t.Errorf("postponed event = %+v", pp)
	}
	if game.Name != "Away Hawks at Home Owls" || game.Home == nil || game.Home.Name != "Home Owls" ||
		game.Away.Abbreviation != "AWH" || game.Venue != "Sample Arena" || game.City != "Sampleton" ||
		game.Season != "2027" || !game.StartAt.Equal(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("game = %+v", game)
	}
	teams, err := f.svc.Store.ListTeams(ctx, l.ID, "owls", 0)
	if err != nil || len(teams) != 1 || teams[0].Color != "112233" || teams[0].LogoURL != "https://example.test/owls-full.png" {
		t.Errorf("teams = %+v, %v", teams, err)
	}
	if list, _, _ := f.svc.Store.ListEvents(ctx, EventFilter{From: t0.AddDate(0, 0, -2), To: t0.AddDate(0, 0, 2),
		Query: "hawks owls"}); len(list) != 1 {
		t.Errorf("search found %d events", len(list))
	}
	if list, _, _ := f.svc.Store.ListEvents(ctx, EventFilter{From: t0.AddDate(0, 0, -2), To: t0.AddDate(0, 0, 2),
		TeamID: game.Away.ID}); len(list) != 1 {
		t.Errorf("team filter found %d events", len(list))
	}

	// Unchanged refresh: nothing added or changed.
	rec, _ = f.svc.RefreshNow(ctx, l.ID, false)
	if rec.Added != 0 || rec.Changed != 0 || rec.Removed != 0 {
		t.Errorf("second refresh = %+v", rec)
	}

	// An empty schedule keeps the last good one unless forced.
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "")
	rec, err = f.svc.RefreshNow(ctx, l.ID, false)
	if rec.Status != StatusKept || err == nil {
		t.Fatalf("empty refresh = %+v, %v", rec, err)
	}
	if n := len(f.events(t, l.ID, false)); n != 2 {
		t.Errorf("events after kept refresh = %d", n)
	}
	rec, _ = f.svc.RefreshNow(ctx, l.ID, true)
	if rec.Status != StatusOK || rec.Removed != 2 {
		t.Errorf("forced refresh = %+v", rec)
	}
	if n := len(f.events(t, l.ID, false)); n != 0 {
		t.Errorf("events after forced refresh = %d", n)
	}
	// They come back if the source lists them again.
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_20261215.json")
	rec, _ = f.svc.RefreshNow(ctx, l.ID, false)
	if rec.Added != 2 || len(f.events(t, l.ID, false)) != 2 {
		t.Errorf("revive refresh = %+v", rec)
	}

	// A source error is recorded and keeps everything.
	f.route("/espn/basketball/nba/scoreboard?dates=20261216", "missing.json")
	rec, _ = f.svc.RefreshNow(ctx, l.ID, false)
	if rec.Status != StatusFailed || strings.Contains(rec.Message, "http") {
		t.Errorf("failed refresh = %+v", rec)
	}
	got, _ := f.svc.Store.GetLeague(ctx, l.ID)
	if got.LastError == "" || got.EventCount != 2 || got.TeamCount != 5 {
		t.Errorf("league after failure = %+v", got)
	}
}

func TestESPNMotorsport(t *testing.T) {
	f := newFixture(t)
	f.route("/espn/racing/f1/scoreboard?dates=2026", "espn_f1_2026.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("racing/f1"), DaysBack: ptr(7), DaysAhead: ptr(7)})
	if l.Kind != KindMotorsport {
		t.Fatalf("kind = %s", l.Kind)
	}
	rec, err := f.svc.RefreshNow(context.Background(), l.ID, false)
	if err != nil || rec.Added != 5 {
		t.Fatalf("refresh = %+v, %v", rec, err)
	}
	list := f.events(t, l.ID, false)
	want := []Session{SessionPractice1, SessionPractice2, SessionPractice3, SessionQualifying, SessionRace}
	for i, e := range list {
		if e.Session != want[i] || e.Meeting != "Sample Bay Grand Prix" || e.Venue != "Sample Bay Circuit" ||
			e.Country != "Sampleland" {
			t.Errorf("session %d = %+v", i, e)
		}
	}
	race := list[4]
	if race.Name != "Sample Bay Grand Prix - Race" || !race.TimeTBD || race.SessionLabel != "Race" {
		t.Errorf("race = %+v", race)
	}
}

func TestTheSportsDB(t *testing.T) {
	f := newFixture(t)
	f.route("/tsdb/testkey/lookupleague.php?id=4486", "tsdb_lookupleague.json")
	f.route("/tsdb/testkey/eventsseason.php?id=4486&s=2026", "tsdb_season.json")
	f.route("/tsdb/testkey/eventsnextleague.php?id=4486", "tsdb_next.json")
	f.route("/tsdb/testkey/eventspastleague.php?id=4486", "tsdb_past.json")
	f.route("/tsdb/testkey/eventsround.php", "")
	l := f.league(t, LeagueInput{Source: ptr(SourceTheSportsDB), SourceKey: ptr("4486"), DaysBack: ptr(7)})
	rec, err := f.svc.RefreshNow(context.Background(), l.ID, false)
	if err != nil || rec.Added != 3 {
		t.Fatalf("refresh = %+v, %v", rec, err)
	}
	list := f.events(t, l.ID, false)
	if len(list) != 3 {
		t.Fatalf("events = %+v", list)
	}
	q, sprint, race := list[0], list[1], list[2]
	if q.Session != SessionQualifying || !q.TimeTBD || q.Name != "Sample Bay - Qualifying" {
		t.Errorf("qualifying = %+v", q)
	}
	if sprint.Session != SessionSprint || sprint.TimeTBD || sprint.Round != "14" || sprint.Meeting != "Sample Bay" {
		t.Errorf("sprint = %+v", sprint)
	}
	if race.Session != SessionRace || !race.StartAt.Equal(time.Date(2026, 12, 13, 9, 15, 0, 0, time.UTC)) {
		t.Errorf("race = %+v", race)
	}
	got, _ := f.svc.Store.GetLeague(context.Background(), l.ID)
	if got.Name != "Formula 2" || got.LogoURL != "https://example.test/f2.png" {
		t.Errorf("league = %+v", got)
	}
}

// WRC: the league's "current season" lags a year and the free key cuts
// season lists short, so the rally on now comes from its round's list: one
// event per special stage, and the rally's own event is dropped.
func TestTheSportsDBRally(t *testing.T) {
	f := newFixture(t)
	f.route("/tsdb/testkey/lookupleague.php?id=4409", "tsdb_wrc_league.json")
	f.route("/tsdb/testkey/eventsseason.php?id=4409&s=2025", "tsdb_wrc_season.json")
	f.route("/tsdb/testkey/eventsnextleague.php?id=4409", "tsdb_wrc_next.json")
	f.route("/tsdb/testkey/eventspastleague.php?id=4409", "")
	f.route("/tsdb/testkey/eventsround.php?id=4409&r=14&s=2026", "tsdb_wrc_round.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceTheSportsDB), SourceKey: ptr("4409"), DaysBack: ptr(1), DaysAhead: ptr(7)})
	rec, err := f.svc.RefreshNow(context.Background(), l.ID, false)
	if err != nil || rec.Status == StatusFailed {
		t.Fatalf("refresh = %+v, %v", rec, err)
	}
	list := f.events(t, l.ID, false)
	if len(list) != 3 {
		t.Fatalf("events = %+v", list)
	}
	for i, e := range list {
		want := StageSession(i + 1)
		if e.Session != want || e.Meeting != "Rally Sample Bay" || e.Name != "Rally Sample Bay - "+want.Label() ||
			e.TimeTBD || e.SessionLabel != "SS"+strconv.Itoa(i+1) {
			t.Errorf("stage %d = %+v", i+1, e)
		}
	}
	if !list[2].StartAt.Equal(time.Date(2026, 12, 20, 9, 11, 0, 0, time.UTC)) ||
		!list[2].EstimatedEnd.Equal(list[2].StartAt.Add(time.Hour)) {
		t.Errorf("SS3 = %+v", list[2])
	}
}

// Team leagues on the free key: the next and past lists hold a game each
// and the season list stops in October, so the rounds around them are read
// whole (Nolan's AHL had 3 of the day's 11 games before). Rounds follow UTC
// dates: on Dec 27 both lists pointed at round 14 (that evening's West
// Coast games) while the day's eastern games were in round 13, so the round
// before is read too. Here the lists point at round 13 only.
func TestTheSportsDBTeamRounds(t *testing.T) {
	f := newFixture(t)
	f.route("/tsdb/testkey/lookupleague.php?id=7001", "tsdb_hockey_league.json")
	f.route("/tsdb/testkey/eventsseason.php?id=7001&s=2026-2027", "tsdb_hockey_season.json")
	f.route("/tsdb/testkey/eventsnextleague.php?id=7001", "tsdb_hockey_next.json")
	f.route("/tsdb/testkey/eventspastleague.php?id=7001", "")
	f.route("/tsdb/testkey/eventsround.php?id=7001&r=12&s=2026-2027", "tsdb_hockey_round12.json")
	f.route("/tsdb/testkey/eventsround.php?id=7001&r=13&s=2026-2027", "tsdb_hockey_round13.json")
	f.route("/tsdb/testkey/eventsround.php?id=7001&r=14&s=2026-2027", "")
	l := f.league(t, LeagueInput{Source: ptr(SourceTheSportsDB), SourceKey: ptr("7001"), DaysBack: ptr(1), DaysAhead: ptr(7)})
	if l.Kind != KindTeam {
		t.Fatalf("kind = %s", l.Kind)
	}
	rec, err := f.svc.RefreshNow(context.Background(), l.ID, false)
	if err != nil || rec.Status == StatusFailed {
		t.Fatalf("refresh = %+v, %v", rec, err)
	}
	var names []string
	for _, e := range f.events(t, l.ID, false) {
		names = append(names, e.Name)
	}
	sort.Strings(names) // two games share a start
	want := []string{"Hamilton Hammers vs Rochester Americans", "Iowa Wild vs Lehigh Valley Phantoms",
		"Milwaukee Admirals vs Grand Rapids Griffins", "Utica Comets vs Belleville Senators"}
	if strings.Join(names, ", ") != strings.Join(want, ", ") {
		t.Errorf("events = %v, want %v", names, want)
	}
	// Round 1 (October) is outside the window, so it is never read.
	for _, h := range f.hits {
		if strings.Contains(h, "eventsround.php") && strings.Contains(h, "r=1&") {
			t.Errorf("read %s", h)
		}
	}

	// A round that can't be read fails the refresh and keeps the schedule,
	// rather than soft-removing that round's games.
	f.route("/tsdb/testkey/eventsround.php?id=7001&r=12&s=2026-2027", "missing.json")
	rec, _ = f.svc.RefreshNow(context.Background(), l.ID, false)
	if rec.Status != StatusFailed || strings.Contains(rec.Message, "http") {
		t.Errorf("refresh with a missing round = %+v", rec)
	}
	if got := f.events(t, l.ID, false); len(got) != len(want) {
		t.Errorf("events after a failed round = %d, want %d", len(got), len(want))
	}
}

func TestTheSportsDBNameFromSource(t *testing.T) {
	f := newFixture(t)
	f.route("/tsdb/testkey/lookupleague.php?id=9999", "tsdb_lookupleague.json")
	f.route("/tsdb/testkey/events", "")
	l := f.league(t, LeagueInput{Source: ptr(SourceTheSportsDB), SourceKey: ptr("9999")})
	if _, err := f.svc.RefreshNow(context.Background(), l.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _ := f.svc.Store.GetLeague(context.Background(), l.ID)
	if got.Name != "Sample Formula 2" || got.Sport != "Motorsport" {
		t.Errorf("league = %+v", got)
	}
}

func TestDerivedFromProviderStreams(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	res, err := f.db.ExecContext(ctx, `INSERT INTO providers (name, kind, created_at, updated_at) VALUES ('P', 'm3u_url', ?, ?)`, t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	provID, _ := res.LastInsertId()
	addStream := func(name, group string) int64 {
		res, err := f.db.ExecContext(ctx, `INSERT INTO streams (provider_id, stream_key, name, group_title, fingerprint,
			first_seen_at, last_seen_at) VALUES (?, ?, ?, ?, 'x', ?, ?)`, provID, "k:"+name, name, group, t0, t0)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	main := addStream("(Brand) (F1) 001 | Formula 1: Sample Bay: Practice 3 [Main Broadcast] (2026 12 19 05:05:00)", "F1 EVENTS")
	tracker := addStream("(Brand) (F1) 002 | Formula 1: Sample Bay: Practice 3 [Driver Tracker] (2026 12 19 05:30:00)", "F1 EVENTS")
	race := addStream("(F1TV 13) | 0009 Sample Bay GP F1 Race (2026 12 20 08:00:00)", "F1 EVENTS")
	addStream("(F1TV 47) | (2098 12 31 08:00:33)", "F1 EVENTS")
	addStream("(Brand F1 CAM) Team Red Driver", "F1 EVENTS")
	addStream("NBA 01: Hawks vs Owls 7:00 PM ET", "NBA EVENTS")
	// Left up from a race weeks ago: outside the league's window.
	addStream("(F1TV 12) | 0008 Old Bay GP F1 Race (2026 11 01 08:00:00)", "F1 EVENTS")

	l := f.league(t, LeagueInput{Source: ptr(SourceProvider), Name: ptr("F1 from my provider"), GroupFilter: ptr("^F1")})
	if l.TimeZone != DefaultTimeZone {
		t.Fatalf("time zone = %q", l.TimeZone)
	}
	rec, err := f.svc.RefreshNow(ctx, l.ID, false)
	if err != nil || rec.Added != 2 || !strings.Contains(rec.Message, "3 entries skipped") {
		t.Fatalf("refresh = %+v, %v", rec, err)
	}
	list := f.events(t, l.ID, false)
	if len(list) != 2 {
		t.Fatalf("events = %+v", list)
	}
	fp3 := list[0]
	if fp3.Name != "Sample Bay Grand Prix - Practice 3" || fp3.Session != SessionPractice3 ||
		!fp3.StartAt.Equal(time.Date(2026, 12, 19, 10, 5, 0, 0, time.UTC)) || len(fp3.Streams) != 2 {
		t.Fatalf("fp3 = %+v", fp3)
	}
	feeds := map[int64]string{}
	for _, s := range fp3.Streams {
		feeds[s.StreamID] = s.Feed
	}
	if feeds[main] != "Main Broadcast" || feeds[tracker] != "Driver Tracker" || fp3.Streams[0].ProviderName != "P" {
		t.Errorf("fp3 streams = %+v", fp3.Streams)
	}
	if list[1].Session != SessionRace || list[1].Streams[0].StreamID != race {
		t.Errorf("race = %+v", list[1])
	}

	// A provider refresh that drops the race stream removes the event on
	// the next tick, even before the league's interval is up.
	if _, err := f.db.ExecContext(ctx, `UPDATE streams SET removed_at = ? WHERE id = ?`, t0, race); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(f.events(t, l.ID, false)); n != 2 {
		t.Fatalf("tick without stream change refreshed the league: %d events", n)
	}
	f.svc.StreamsChanged()
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if list := f.events(t, l.ID, false); len(list) != 1 || list[0].ID != fp3.ID {
		t.Fatalf("events after stream removal = %+v", list)
	}
}

func TestLeagueValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("hockey/nhl")})
	cases := []struct {
		name string
		in   LeagueInput
		want error // nil means any validation error
	}{
		{"duplicate", LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("hockey/nhl")}, ErrConflict},
		{"bad espn slug", LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("nhl")}, nil},
		{"bad tsdb id", LeagueInput{Source: ptr(SourceTheSportsDB), SourceKey: ptr("f1")}, nil},
		{"no source", LeagueInput{}, nil},
		{"provider without filter", LeagueInput{Source: ptr(SourceProvider), Name: ptr("x")}, nil},
		{"provider bad regex", LeagueInput{Source: ptr(SourceProvider), Name: ptr("x"), NameFilter: ptr("(")}, nil},
		{"provider bad zone", LeagueInput{Source: ptr(SourceProvider), Name: ptr("x"), NameFilter: ptr("F1"),
			TimeZone: ptr("Mars/Base")}, nil},
		{"espn with filter", LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("baseball/mlb"), NameFilter: ptr("x")}, nil},
		{"days ahead", LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("baseball/mlb"), DaysAhead: ptr(99)}, nil},
		{"unknown provider", LeagueInput{Source: ptr(SourceProvider), Name: ptr("x"), NameFilter: ptr("F1"),
			ProviderID: ptr(int64(42))}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.svc.Store.CreateLeague(ctx, tc.in)
			var ve *ValidationError
			if tc.want == nil {
				if !errors.As(err, &ve) {
					t.Errorf("err = %v, want a validation error", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	// Custom ESPN slugs outside the catalog get a guessed sport and kind.
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("golf/lpga"), Name: ptr("LPGA")})
	if l.Kind != KindOther || l.Sport != "Golf" {
		t.Errorf("custom league = %+v", l)
	}
	if _, err := f.svc.Store.UpdateLeague(ctx, l.ID, LeagueInput{SourceKey: ptr("golf/pga")}); err == nil {
		t.Error("changing the source key was accepted")
	}
	if got, err := f.svc.Store.UpdateLeague(ctx, l.ID, LeagueInput{Enabled: ptr(false), DaysAhead: ptr(14)}); err != nil ||
		got.Enabled || got.DaysAhead != 14 {
		t.Errorf("update = %+v, %v", got, err)
	}
	if err := f.svc.Store.DeleteLeague(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Store.GetLeague(ctx, l.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("get after delete = %v", err)
	}
}

func TestTheSportsDBTeamList(t *testing.T) {
	f := newFixture(t)
	f.route("/tsdb/testkey/lookupleague.php?id=7001", "tsdb_hockey_league.json")
	f.route("/tsdb/testkey/events", "")
	f.route("/tsdb/testkey/lookup_all_teams.php?id=7001", "tsdb_teams_lookup.json")
	f.route("/tsdb/testkey/search_all_teams.php?l=Sample+Hockey+League", "tsdb_teams_search.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceTheSportsDB), SourceKey: ptr("7001")})
	if _, err := f.svc.RefreshNow(context.Background(), l.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _ := f.svc.Store.GetLeague(context.Background(), l.ID)
	if got.TeamCount != 3 {
		t.Fatalf("teams = %d, want 3 (both lists merged, every team even without games)", got.TeamCount)
	}
	// The team list failing doesn't fail the refresh.
	f.route("/tsdb/testkey/lookup_all_teams.php?id=7001", "missing.json")
	f.route("/tsdb/testkey/search_all_teams.php?l=Sample+Hockey+League", "missing.json")
	if rec, err := f.svc.RefreshNow(context.Background(), l.ID, false); err != nil || rec.Status != StatusOK {
		t.Fatalf("refresh without team list = %+v, %v", rec, err)
	}
}

func TestSearchTheSportsDBLeagues(t *testing.T) {
	f := newFixture(t)
	f.route("/tsdb/testkey/all_leagues.php", "tsdb_all_leagues.json")
	ctx := context.Background()
	got := f.svc.SearchTheSportsDBLeagues(ctx, "hockey")
	keys := []string{}
	for _, c := range got.Items {
		keys = append(keys, c.SourceKey)
	}
	// Catalog hockey leagues first (AHL once, from the catalog), then the list's.
	if !slices.Contains(keys, "4738") || !slices.Contains(keys, "9101") || keys[len(keys)-1] != "9101" || !got.Limited {
		t.Fatalf("hockey = %v (limited %v)", keys, got.Limited)
	}
	// Catalog rallies (WRC, World RX) first, then the list's.
	if r := f.svc.SearchTheSportsDBLeagues(ctx, "rally"); len(r.Items) != 3 || r.Items[0].SourceKey != "4409" ||
		r.Items[2].SourceKey != "9102" || r.Items[2].Kind != KindMotorsport {
		t.Errorf("rally = %+v", r.Items)
	}
	if r := f.svc.SearchTheSportsDBLeagues(ctx, "defunct"); len(r.Items) != 0 {
		t.Errorf("defunct = %+v", r.Items)
	}
	if r := f.svc.SearchTheSportsDBLeagues(ctx, "shl"); len(r.Items) != 1 || r.Items[0].SourceKey != "9101" {
		t.Errorf("alternate name = %+v", r.Items)
	}
	// TheSportsDB unreachable: catalog matches still come back.
	f2 := newFixture(t)
	if r := f2.svc.SearchTheSportsDBLeagues(ctx, "darts"); len(r.Items) != 1 || r.Items[0].SourceKey != "4554" {
		t.Errorf("offline = %+v", r.Items)
	}
}

func TestESPNCollegeGroups(t *testing.T) {
	f := newFixture(t)
	f.route("/espn/basketball/mens-college-basketball/scoreboard", "")
	f.route("/espn/basketball/mens-college-basketball/teams", "")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("basketball/mens-college-basketball"), DaysBack: ptr(0), DaysAhead: ptr(1)})
	if _, err := f.svc.RefreshNow(context.Background(), l.ID, false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, h := range f.hits {
		if strings.Contains(h, "/scoreboard?") {
			n++
			if !strings.Contains(h, "groups=50") {
				t.Errorf("scoreboard call without the Division I group: %s", h)
			}
		}
	}
	if n == 0 {
		t.Fatal("no scoreboard calls")
	}
}

// College football has no Division I group: FBS (80) and FCS (81) are both
// fetched for every day, so FCS playoff games are on the schedule.
func TestESPNCollegeFootballGroups(t *testing.T) {
	f := newFixture(t)
	f.route("/espn/football/college-football/scoreboard", "")
	f.route("/espn/football/college-football/teams", "")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("football/college-football"), DaysBack: ptr(0), DaysAhead: ptr(1)})
	if _, err := f.svc.RefreshNow(context.Background(), l.ID, false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	days := map[string]map[string]bool{}
	for _, h := range f.hits {
		if !strings.Contains(h, "/scoreboard?") {
			continue
		}
		i := strings.Index(h, "dates=")
		day := h[i+6 : i+14]
		if days[day] == nil {
			days[day] = map[string]bool{}
		}
		for _, g := range []string{"groups=80", "groups=81"} {
			if strings.Contains(h, g) {
				days[day][g] = true
			}
		}
	}
	if len(days) == 0 {
		t.Fatal("no scoreboard calls")
	}
	for d, g := range days {
		if !g["groups=80"] || !g["groups=81"] {
			t.Errorf("%s: groups fetched = %v, want FBS and FCS", d, g)
		}
	}
}

// A game in progress turns final within minutes of ESPN saying so, without
// waiting for the league's full refresh.
func TestLiveStatusCheck(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.route("/espn/basketball/nba/scoreboard?dates=", "")
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_20261215.json")
	f.route("/espn/basketball/nba/teams", "espn_teams.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("basketball/nba"), DaysBack: ptr(1), DaysAhead: ptr(2),
		RefreshIntervalMinutes: ptr(0)})
	if _, err := f.svc.RefreshNow(ctx, l.ID, false); err != nil {
		t.Fatal(err)
	}
	status := func() (string, string) {
		for _, e := range f.events(t, l.ID, false) {
			if e.Name == "Away Hawks at Home Owls" {
				return e.Status, e.HomeScore + "-" + e.AwayScore
			}
		}
		t.Fatal("event 9001 missing")
		return "", ""
	}

	// Before the start nothing is checked.
	f.hits = nil
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.hits) != 0 {
		t.Errorf("hits before start = %v", f.hits)
	}

	// Three hours after the start ESPN says final: one scoreboard call.
	f.mu.Lock()
	f.now = time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	f.hits = nil
	f.mu.Unlock()
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_live.json")
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if st, sc := status(); st != StatusFinal || sc != "101-99" {
		t.Errorf("after live check: %s %s", st, sc)
	}
	if len(f.hits) != 1 || !strings.Contains(f.hits[0], "scoreboard?dates=20261215") {
		t.Errorf("hits = %v", f.hits)
	}
	// Final games aren't checked again.
	f.mu.Lock()
	f.now = f.now.Add(5 * time.Minute)
	f.hits = nil
	f.mu.Unlock()
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.hits) != 0 {
		t.Errorf("hits after final = %v", f.hits)
	}
}

// Feeds of one game whose names add or drop club words (FC, AFC) share an
// event key, so they make one name-only channel, not one per spelling.
func TestDeriveEventIgnoresClubWords(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 16, 21, 0, 0, 0, time.UTC)
	key := func(name string) string {
		p := ParseName(name, loc, now)
		if p.Start == nil {
			t.Fatalf("%q: no start", name)
		}
		_, k := DeriveEvent(p, loc)
		return k
	}
	a := key("Redport AFC @ Harbour City 3:00 PM ET")
	b := key("Redport @ Harbour City FC 3:00 PM ET")
	if a != b {
		t.Errorf("keys differ: %q vs %q", a, b)
	}
	if got := TeamKey("AFC"); got != "afc" {
		t.Errorf("TeamKey(AFC) = %q, want afc (nothing else left)", got)
	}
}

// Every catalog league must be addable: ESPN slugs such as
// soccer/eng.league_cup have underscores.
func TestCatalogKeysValid(t *testing.T) {
	for _, c := range Catalog {
		re := tsdbKeyRe
		if c.Source == SourceESPN {
			re = espnKeyRe
		}
		if !re.MatchString(c.SourceKey) {
			t.Errorf("%s %q is rejected by the key check", c.Source, c.SourceKey)
		}
	}
	f := newFixture(t)
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("soccer/eng.league_cup")})
	if l.Name != "Carabao Cup" {
		t.Errorf("name = %q", l.Name)
	}
}

package sports

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

func TestReminders(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.route("/espn/basketball/nba/scoreboard?dates=", "")
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_20261215.json")
	f.route("/espn/basketball/nba/teams", "espn_teams.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("basketball/nba"), DaysBack: ptr(1), DaysAhead: ptr(2)})
	if _, err := f.svc.RefreshNow(ctx, l.ID, false); err != nil {
		t.Fatal(err)
	}
	game := f.events(t, l.ID, false)[1] // Hawks at Owls, 2026-12-16 00:00 UTC
	if _, err := f.db.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, output_token, created_at,
		updated_at) VALUES (1, 'fan', 'x', 'viewer', 'tok', ?, ?)`, t0, t0); err != nil {
		t.Fatal(err)
	}
	bus := events.New(10, nil)
	var got []events.Event
	bus.Subscribe(func(e events.Event) { got = append(got, e) })
	now := game.StartAt.Add(-10 * time.Minute)
	rm := &Reminder{Store: f.svc.Store, Bus: bus, BaseURL: "https://rw.example.test", Now: func() time.Time { return now }}
	tick := func(t *testing.T, want int) {
		t.Helper()
		got = nil
		if err := rm.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if len(got) != want {
			t.Fatalf("got %d reminders, want %d: %+v", len(got), want, got)
		}
	}
	update := func(in FollowsInput) {
		t.Helper()
		if _, err := f.svc.Store.UpdateFollows(ctx, 1, in); err != nil {
			t.Fatal(err)
		}
	}

	update(FollowsInput{TeamIDs: &[]int64{game.Away.ID}})
	tick(t, 0) // reminders are off by default
	fl, err := f.svc.Store.GetFollows(ctx, 1)
	if err != nil || fl.Reminders.Enabled || fl.Reminders.LeadMinutes != 15 || !fl.Reminders.Teams || !fl.SpoilerFree {
		t.Fatalf("defaults = %+v %v", fl.Reminders, err)
	}

	// Leagues only: a followed team's game is not covered.
	update(FollowsInput{Reminders: &ReminderInput{Enabled: ptr(true), Teams: ptr(false), TimeZone: ptr("America/New_York"),
		Destinations: &[]int64{7}}})
	tick(t, 0)
	if fl, _ := f.svc.Store.GetFollows(ctx, 1); !fl.SpoilerFree {
		t.Error("saving reminders turned spoiler-free off")
	}

	update(FollowsInput{Reminders: &ReminderInput{Teams: ptr(true)}})
	tick(t, 1)
	e := got[0]
	if e.Type != EventReminder || !e.Personal || e.Data["user_id"] != int64(1) || e.Data["notify_title"] != "Hawks tip off in 10 minutes" ||
		!strings.Contains(e.Message, "Away Hawks at Home Owls (NBA) at 7:00 PM EST. No channel carries it yet.") {
		t.Fatalf("reminder = %+v", e)
	}
	if d, _ := e.Data["destinations"].([]int64); len(d) != 1 || d[0] != 7 {
		t.Errorf("destinations = %v", e.Data["destinations"])
	}
	if _, ok := e.Data["url"]; ok {
		t.Error("link without an event channel")
	}
	// Once: next minute, after a restart, after a small time change.
	now = now.Add(time.Minute)
	tick(t, 0)
	rm = &Reminder{Store: f.svc.Store, Bus: bus, Now: func() time.Time { return now }}
	tick(t, 0)
	moveTo := func(start time.Time) {
		t.Helper()
		if _, err := f.db.ExecContext(ctx, `UPDATE sports_events SET start_at = ? WHERE id = ?`, start.UTC(), game.ID); err != nil {
			t.Fatal(err)
		}
	}
	moveTo(game.StartAt.Add(30 * time.Minute))
	now = game.StartAt.Add(25 * time.Minute)
	tick(t, 0)
	// Postponed by hours: reminded again.
	moveTo(game.StartAt.Add(5 * time.Hour))
	now = game.StartAt.Add(5*time.Hour - 15*time.Minute)
	tick(t, 1)

	// Quiet hours silence it.
	moveTo(game.StartAt.Add(10 * time.Hour))
	now = game.StartAt.Add(10*time.Hour - 5*time.Minute) // 04:55 EST
	update(FollowsInput{Reminders: &ReminderInput{QuietStart: ptr("23:00"), QuietEnd: ptr("07:00")}})
	tick(t, 0)
	update(FollowsInput{Reminders: &ReminderInput{QuietStart: ptr(""), QuietEnd: ptr("")}})
	tick(t, 1)
}

func TestReminderSettingsValidation(t *testing.T) {
	cases := []struct {
		in  ReminderInput
		err string
	}{
		{ReminderInput{LeadMinutes: ptr(0)}, "lead_minutes"},
		{ReminderInput{LeadMinutes: ptr(181)}, "lead_minutes"},
		{ReminderInput{QuietStart: ptr("23:00")}, "both"},
		{ReminderInput{QuietStart: ptr("25:00"), QuietEnd: ptr("07:00")}, "HH:MM"},
		{ReminderInput{TimeZone: ptr("Mars/Olympus")}, "time_zone"},
		{ReminderInput{LinkBase: ptr("ftp://x")}, "link_base"},
		{ReminderInput{LeadMinutes: ptr(30), QuietStart: ptr("22:30"), QuietEnd: ptr("06:00"), TimeZone: ptr("Europe/London"),
			LinkBase: ptr("https://rw.example.test/some/page?q=1"), Destinations: &[]int64{3, 3, 0, 4}}, ""},
	}
	for _, tc := range cases {
		r := defaultReminders()
		err := r.apply(tc.in)
		if tc.err == "" {
			if err != nil || r.LinkBase != "https://rw.example.test" || len(r.Destinations) != 2 {
				t.Errorf("%+v: %v %+v", tc.in, err, r)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%+v: err = %v, want %q", tc.in, err, tc.err)
		}
	}
}

func TestQuietHours(t *testing.T) {
	r := ReminderSettings{QuietStart: "23:00", QuietEnd: "07:00", TimeZone: "America/New_York"}
	at := func(h, m int) time.Time {
		loc, _ := time.LoadLocation("America/New_York")
		return time.Date(2026, 12, 16, h, m, 0, 0, loc).UTC()
	}
	for _, tc := range []struct {
		h, m  int
		quiet bool
	}{{22, 59, false}, {23, 0, true}, {2, 0, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}} {
		if got := r.quiet(at(tc.h, tc.m)); got != tc.quiet {
			t.Errorf("%02d:%02d quiet = %v", tc.h, tc.m, got)
		}
	}
	day := ReminderSettings{QuietStart: "09:00", QuietEnd: "17:00"}
	if !day.quiet(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)) || day.quiet(time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)) {
		t.Error("daytime quiet hours")
	}
}

func TestReminderText(t *testing.T) {
	now := time.Date(2026, 12, 20, 17, 45, 0, 0, time.UTC)
	lions := &TeamRef{ID: 1, Name: "Detroit Lions", ShortName: "Lions"}
	bears := &TeamRef{ID: 2, Name: "Chicago Bears", ShortName: "Bears"}
	nfl := Event{ID: 5, LeagueName: "NFL", LeagueAbbreviation: "NFL", Sport: "American Football", Kind: KindTeam,
		Source: SourceESPN, StartAt: now.Add(15 * time.Minute), Home: lions, Away: bears}
	f1 := Event{ID: 6, LeagueName: "Formula 1", LeagueAbbreviation: "F1", Sport: "Motorsport", Kind: KindMotorsport,
		Meeting: "Abu Dhabi Grand Prix", SessionLabel: "Qualifying", Session: "qualifying", StartAt: now.Add(time.Minute)}
	for _, tc := range []struct {
		e     Event
		teams map[int64]bool
		want  string
	}{
		{nfl, map[int64]bool{1: true}, "Lions kick off in 15 minutes"},
		{nfl, map[int64]bool{2: true}, "Bears kick off in 15 minutes"},
		{nfl, map[int64]bool{1: true, 2: true}, "Bears at Lions kicks off in 15 minutes"},
		{nfl, nil, "Bears at Lions kicks off in 15 minutes"},
		{f1, nil, "F1: Abu Dhabi Grand Prix - Qualifying starts in 1 minute"},
	} {
		if got := reminderHeadline(tc.e, tc.teams, now); got != tc.want {
			t.Errorf("headline = %q, want %q", got, tc.want)
		}
	}

	// The link goes to the event channel's main feed; guide channels are
	// named but not linked. No scores, even when the source has them.
	num := 9001
	e := nfl
	e.HomeScore, e.AwayScore = "7", "3"
	e.Channels = []WatchChannel{
		{ChannelID: 40, Name: "ESPN", Kind: WatchGuide},
		{ChannelID: 41, Name: "Bears at Lions", Number: &num, Kind: WatchEvent, Feed: "Away"},
		{ChannelID: 42, Name: "Bears at Lions", Number: &num, Kind: WatchEvent},
	}
	u := reminderUser{id: 3, ReminderSettings: ReminderSettings{TimeZone: "America/Detroit"}}
	ev := reminderEvent(e, u, map[int64]bool{1: true}, "https://rw.example.test", now)
	if ev.Data["url"] != "https://rw.example.test/watch/42" ||
		ev.Message != "Chicago Bears at Detroit Lions (NFL) at 1:00 PM EST. Watch on ESPN, 9001 Bears at Lions, 9001 Bears at Lions." {
		t.Errorf("event = %+v", ev)
	}
	if strings.ContainsAny(ev.Message, "37") {
		t.Error("score in reminder")
	}
	e.Channels = e.Channels[:1]
	if ev := reminderEvent(e, u, nil, "https://rw.example.test", now); ev.Data["url"] != nil {
		t.Errorf("guide-only link = %v", ev.Data["url"])
	}
}

func TestFindSentAcrossSources(t *testing.T) {
	start := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	espn := Event{ID: 1, LeagueName: "NFL", LeagueAbbreviation: "NFL", Source: SourceESPN, StartAt: start,
		Home: &TeamRef{Name: "Detroit Lions", ShortName: "Lions"}, Away: &TeamRef{Name: "Chicago Bears", ShortName: "Bears"}}
	tsdb := espn
	tsdb.ID, tsdb.Source = 2, SourceTheSportsDB
	tsdb.Home = &TeamRef{Name: "Detroit Lions"}
	tsdb.Away = &TeamRef{Name: "Chicago Bears"}
	tsdb.StartAt = start.Add(5 * time.Minute)
	sent := []sentReminder{reminderOf(espn)}
	if findSent(sent, reminderOf(tsdb)) == nil {
		t.Error("same game from a second source not found")
	}
	other := tsdb
	other.ID, other.StartAt = 3, start.Add(7*24*time.Hour)
	if findSent(sent, reminderOf(other)) != nil {
		t.Error("next week's rematch treated as sent")
	}
	nba := tsdb
	nba.ID, nba.LeagueName, nba.LeagueAbbreviation = 4, "NBA", "NBA"
	if findSent(sent, reminderOf(nba)) != nil {
		t.Error("another league treated as sent")
	}
}

package sports

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

func TestAlerter(t *testing.T) {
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
	bus := events.New(10, nil)
	var got []events.Event
	bus.Subscribe(func(e events.Event) { got = append(got, e) })
	now := game.StartAt.Add(-10 * time.Minute)
	a := &Alerter{Store: f.svc.Store, Bus: bus, Now: func() time.Time { return now }}

	// Nobody follows it: no alert.
	if err := a.Tick(ctx); err != nil || len(got) != 0 {
		t.Fatalf("unfollowed: %v %+v", err, got)
	}
	if _, err := f.db.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, output_token, created_at,
		updated_at) VALUES (1, 'fan', 'x', 'viewer', 'tok', ?, ?)`, t0, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Store.UpdateFollows(ctx, 1, FollowsInput{TeamIDs: &[]int64{game.Away.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Type != EventNoStream || got[0].Level != events.Warn ||
		!strings.Contains(got[0].Message, "Away Hawks at Home Owls (NBA) starts in 10 min, but no channel") ||
		got[0].Data["event_id"] != game.ID {
		t.Fatalf("alert = %+v", got)
	}
	// Once only.
	_ = a.Tick(ctx)
	if len(got) != 1 {
		t.Errorf("repeated: %+v", got)
	}

	num := 9001
	e := game
	e.Channels = []WatchChannel{{Name: "Hawks at Owls", Number: &num}}
	ev := startingEvent(e, now)
	if ev.Type != EventStarting || ev.Message != "Away Hawks at Home Owls (NBA) starts in 10 min. Watch on 9001 Hawks at Owls" {
		t.Errorf("starting = %+v", ev)
	}
}

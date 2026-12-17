package sports

import (
	"context"
	"strings"
	"testing"
	"time"
)

// testdata/espn_states.json is a synthetic scoreboard: a football game in
// the red zone, a baseball game with runners on and a game at halftime.
func TestGameStates(t *testing.T) {
	f := newFixture(t)
	f.route("/espn/football/nfl/scoreboard", "espn_states.json")
	now := t0
	ctx := context.Background()
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("football/nfl"), Name: ptr("NFL"), Sport: ptr("football"),
		Kind: ptr(KindTeam)})
	for _, id := range []string{"401", "402", "403"} {
		if _, err := f.db.Exec(`INSERT INTO sports_events (league_id, ext_id, name, start_at, status, first_seen_at, updated_at)
			VALUES (?, ?, 'g', ?, 'scheduled', ?, ?)`, l.ID, id, now.Add(-2*time.Hour), now, now); err != nil {
			t.Fatal(err)
		}
	}
	hits := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, h := range f.hits {
			if strings.Contains(h, "scoreboard") {
				n++
			}
		}
		return n
	}
	states, err := f.svc.GameStates(ctx, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	fb := states["401"]
	if !fb.RedZone || fb.Possession != "away" || fb.Down != 2 || fb.Period != 4 || fb.Clock != 95 || fb.HomeScore != 20 ||
		fb.AwayScore != 17 || fb.Status != StatusLive {
		t.Errorf("football %+v", fb)
	}
	bb := states["402"]
	if bb.OnFirst || !bb.OnSecond || !bb.OnThird || !bb.RunnersInScoringPosition() || bb.Outs != 1 || bb.Detail != "Bot 8th" {
		t.Errorf("baseball %+v", bb)
	}
	if ht := states["403"]; !ht.Break {
		t.Errorf("halftime %+v", ht)
	}
	// Status and scores are written too.
	var status, home string
	if err := f.db.QueryRow(`SELECT status, home_score FROM sports_events WHERE ext_id = '401'`).Scan(&status, &home); err != nil ||
		status != StatusLive || home != "20" {
		t.Errorf("stored %s %s %v", status, home, err)
	}
	// Within 20 seconds the states are shared, then fetched again.
	n := hits()
	f.mu.Lock()
	f.now = now.Add(10 * time.Second)
	f.mu.Unlock()
	if _, err := f.svc.GameStates(ctx, l.ID); err != nil || hits() != n {
		t.Errorf("fetched again within the window")
	}
	f.mu.Lock()
	f.now = now.Add(30 * time.Second)
	f.mu.Unlock()
	if _, err := f.svc.GameStates(ctx, l.ID); err != nil || hits() == n {
		t.Errorf("not fetched again after the window")
	}
}

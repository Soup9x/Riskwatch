package sports

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestRosters(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.route("/espn/basketball/nba/scoreboard?dates=", "")
	f.route("/espn/basketball/nba/scoreboard?dates=20261215", "espn_nba_20261215.json")
	f.route("/espn/basketball/nba/teams?", "espn_teams.json")
	f.route("/espn/basketball/nba/teams/1/roster", "espn_roster_flat.json")
	f.route("/espn/basketball/nba/teams/2/roster", "espn_roster_grouped.json")
	l := f.league(t, LeagueInput{Source: ptr(SourceESPN), SourceKey: ptr("basketball/nba"), DaysBack: ptr(1), DaysAhead: ptr(2)})
	if _, err := f.svc.RefreshNow(ctx, l.ID, false); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	rows, err := f.db.QueryContext(ctx, `SELECT id, ext_id FROM sports_teams WHERE league_id = ?`, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var ext string
		_ = rows.Scan(&id, &ext)
		ids[ext] = id
	}
	_ = rows.Close()
	teams := []int64{ids["1"], ids["2"], ids["5"]}

	f.svc.RefreshRosters(ctx, teams)
	got, err := f.svc.Store.Players(ctx, teams)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got[ids["1"]], ",") != "Marcus Okafor,Theo Brandvold" ||
		strings.Join(got[ids["2"]], ",") != "Ana Kowalczyk,Dylan Price,Jalen Whitcombe" || len(got[ids["5"]]) != 0 {
		t.Fatalf("players = %v", got)
	}

	// Fresh rosters (and the failed team 5, retried a day later) are not
	// fetched again.
	f.mu.Lock()
	f.hits = nil
	f.mu.Unlock()
	f.svc.RefreshRosters(ctx, teams)
	if slices.ContainsFunc(f.hits, func(h string) bool { return strings.Contains(h, "roster") }) {
		t.Fatalf("refetched: %v", f.hits)
	}
}

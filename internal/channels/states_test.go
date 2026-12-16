package channels

import (
	"context"
	"testing"
	"time"
)

// Channels filter by state (live, upcoming, ended event channels, regular)
// and event channels name their league.
func TestStatesAndLeague(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)
	f.st.now = func() time.Time { return now }
	exec := func(q string, args ...any) int64 {
		t.Helper()
		res, err := f.db.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	league := exec(`INSERT INTO sports_leagues (source, source_key, name, abbreviation, sport, kind, created_at, updated_at)
		VALUES ('espn', 'nfl', 'National Football League', 'NFL', 'football', 'team', ?, ?)`, now, now)
	ev := exec(`INSERT INTO sports_events (league_id, ext_id, name, start_at, status, first_seen_at, updated_at)
		VALUES (?, 'g1', 'A at B', ?, 'scheduled', ?, ?)`, league, now, now, now)

	mk := func(name, kind string, event any, from, until time.Time) int64 {
		t.Helper()
		c, err := f.st.Create(ctx, Input{Name: ptr(name)})
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO channel_auto (channel_id, kind, auto_key, event_id, active_from, active_until, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, c.ID, kind, "k:"+name, event, from, until, now)
		return c.ID
	}
	h := time.Hour
	mk("NFL: A @ B", "event", ev, now.Add(-h), now.Add(3*h))
	mk("F1: Sample Grand Prix - Race", "event", nil, now.Add(5*h), now.Add(9*h))
	mk("NFL: Old game", "event", nil, now.Add(-9*h), now.Add(-h))
	// Listed from 3 h before its start (the lead time), but the game starts
	// in 2 h: upcoming, not live.
	soon := mk("FLO HOCKEY: C @ D", "event", nil, now.Add(-h), now.Add(6*h))
	exec(`UPDATE channel_auto SET starts_at = ? WHERE channel_id = ?`, now.Add(2*h), soon)
	mk("Sample TV", "regular", nil, time.Time{}, time.Time{})
	if _, err := f.st.Create(ctx, Input{Name: ptr("Manual")}); err != nil {
		t.Fatal(err)
	}
	// Regular channels have no window.
	exec(`UPDATE channel_auto SET active_from = NULL, active_until = NULL WHERE kind = 'regular'`)

	names := func(states ...string) []string {
		t.Helper()
		list, total, err := f.st.List(ctx, Filter{States: states})
		if err != nil {
			t.Fatal(err)
		}
		if total != len(list) {
			t.Fatalf("total %d != %d", total, len(list))
		}
		var out []string
		for _, c := range list {
			out = append(out, c.Name)
		}
		return out
	}
	for _, tc := range []struct {
		states []string
		want   int
	}{
		{nil, 6},
		{[]string{StateLive}, 1},
		{[]string{StateUpcoming}, 2},
		{[]string{StateEnded}, 1},
		{[]string{StateRegular}, 2},
		{[]string{StateLive, StateUpcoming, StateRegular}, 5},
	} {
		if got := names(tc.states...); len(got) != tc.want {
			t.Errorf("states %v = %v, want %d", tc.states, got, tc.want)
		}
	}
	if _, _, err := f.st.List(ctx, Filter{States: []string{"bogus"}}); err == nil {
		t.Error("bad state accepted")
	}
	c, err := f.st.CountStates(ctx, Filter{})
	if err != nil || c != (StateCounts{Live: 1, Upcoming: 2, Ended: 1, Regular: 2}) {
		t.Fatalf("counts = %+v %v", c, err)
	}
	c, _ = f.st.CountStates(ctx, Filter{Query: "nfl"})
	if c != (StateCounts{Live: 1, Ended: 1}) {
		t.Fatalf("counts nfl = %+v", c)
	}

	leagues := map[string]string{}
	list, _, _ := f.st.List(ctx, Filter{})
	for _, ch := range list {
		if ch.Auto != nil {
			leagues[ch.Name] = ch.Auto.League
		}
	}
	want := map[string]string{"NFL: A @ B": "NFL", "F1: Sample Grand Prix - Race": "F1", "NFL: Old game": "NFL", "Sample TV": ""}
	for k, v := range want {
		if leagues[k] != v {
			t.Errorf("league of %q = %q, want %q", k, leagues[k], v)
		}
	}
}

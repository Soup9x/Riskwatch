package redzone

import (
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

func nfl(period int, clock float64, home, away int, mod func(*sports.GameState)) Game {
	st := &sports.GameState{Status: sports.StatusLive, Period: period, Clock: clock, HomeScore: home, AwayScore: away}
	if mod != nil {
		mod(st)
	}
	return Game{Sport: "football", SourceKey: "football/nfl", State: st, HomeScore: -1, AwayScore: -1, Status: sports.StatusLive}
}

func TestRateOrdersGames(t *testing.T) {
	now := time.Date(2026, 12, 20, 20, 0, 0, 0, time.UTC)
	score := func(g Game) float64 { return Rate(g, now).Score }

	tests := []struct {
		name          string
		better, worse Game
	}{
		{"close beats blowout late", nfl(4, 300, 20, 17, nil), nfl(4, 300, 35, 3, nil)},
		{"late beats early when both close", nfl(4, 120, 14, 14, nil), nfl(1, 600, 0, 0, nil)},
		{"red zone beats no red zone", nfl(3, 400, 10, 7, func(s *sports.GameState) { s.RedZone = true; s.Possession = "away" }),
			nfl(3, 400, 10, 7, nil)},
		{"overtime beats regulation", nfl(5, 400, 20, 20, nil), nfl(4, 600, 20, 17, nil)},
		{"halftime gives way", nfl(2, 300, 7, 7, nil), nfl(2, 0, 7, 7, func(s *sports.GameState) { s.Break = true; s.Detail = "Halftime" })},
		{"hockey one-goal third beats two-goal first",
			Game{Sport: "hockey", State: &sports.GameState{Period: 3, Clock: 200, HomeScore: 2, AwayScore: 1}},
			Game{Sport: "hockey", State: &sports.GameState{Period: 1, Clock: 600, HomeScore: 2, AwayScore: 0}}},
		{"power play counts",
			Game{Sport: "hockey", State: &sports.GameState{Period: 2, Clock: 600, HomeScore: 1, AwayScore: 1, PowerPlay: true}},
			Game{Sport: "hockey", State: &sports.GameState{Period: 2, Clock: 600, HomeScore: 1, AwayScore: 1}}},
		{"bases loaded late",
			Game{Sport: "baseball", State: &sports.GameState{Period: 8, Detail: "Bot 8th", HomeScore: 3, AwayScore: 4, OnSecond: true, OnThird: true}},
			Game{Sport: "baseball", State: &sports.GameState{Period: 8, Detail: "Bot 8th", HomeScore: 3, AwayScore: 4}}},
		{"basketball clutch",
			Game{Sport: "basketball", SourceKey: "basketball/nba", State: &sports.GameState{Period: 4, Clock: 90, HomeScore: 101, AwayScore: 99}},
			Game{Sport: "basketball", SourceKey: "basketball/nba", State: &sports.GameState{Period: 4, Clock: 90, HomeScore: 120, AwayScore: 99}}},
		{"no state: the later close game wins",
			Game{Sport: "soccer", Start: now.Add(-100 * time.Minute), Typical: 2 * time.Hour, HomeScore: 1, AwayScore: 1},
			Game{Sport: "soccer", Start: now.Add(-10 * time.Minute), Typical: 2 * time.Hour, HomeScore: 0, AwayScore: 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if b, w := score(tc.better), score(tc.worse); b <= w {
				t.Errorf("score %v <= %v", b, w)
			}
		})
	}
}

func TestRateLeagueSportNames(t *testing.T) {
	// The catalog calls the NFL's sport "American Football" and the NHL's
	// "Ice Hockey": the football and hockey rules must still apply.
	now := time.Date(2026, 12, 20, 19, 27, 0, 0, time.UTC)
	browns := nfl(2, 16, 0, 10, nil) // Browns lead the Giants 10-0, 0:16 left in the 2nd
	packers := nfl(2, 0, 14, 7, func(s *sports.GameState) { s.Break = true; s.Detail = "Halftime" })
	for _, g := range []*Game{&browns, &packers} {
		g.Sport = "American Football"
		g.Start, g.Typical = now.Add(-90*time.Minute), 3*time.Hour
	}
	b, p := Rate(browns, now), Rate(packers, now)
	if b.Score < 30 || b.Score <= p.Score {
		t.Errorf("Browns-Giants %v, halftime Packers %v", b.Score, p.Score)
	}
	for _, r := range p.Reasons {
		if r.Text == "Two-minute drill" {
			t.Error("no two-minute drill at halftime")
		}
	}
	pp := Rate(Game{Sport: "Ice Hockey", State: &sports.GameState{Period: 2, Clock: 600, HomeScore: 1, AwayScore: 1, PowerPlay: true}}, now)
	if !pp.Moment {
		t.Errorf("an Ice Hockey power play is a moment: %+v", pp)
	}
}

func TestRateReasons(t *testing.T) {
	r := Rate(nfl(4, 100, 21, 17, func(s *sports.GameState) { s.RedZone = true; s.Possession = "away" }), time.Now())
	if !r.Moment {
		t.Error("red zone is a moment")
	}
	var spoilers, plain int
	for _, x := range r.Reasons {
		if x.Spoiler {
			spoilers++
		} else {
			plain++
		}
	}
	if spoilers == 0 || plain == 0 {
		t.Errorf("reasons %+v", r.Reasons)
	}
	if b := Rate(nfl(2, 0, 7, 7, func(s *sports.GameState) { s.Break = true; s.Detail = "Halftime" }), time.Now()); !b.Break {
		t.Error("halftime is a break")
	}
}

func TestDecide(t *testing.T) {
	now := time.Date(2026, 12, 20, 20, 0, 0, 0, time.UTC)
	g := func(id int64, score float64, mod func(*Rated)) Rated {
		r := Rated{Game: Game{EventID: id}, Score: score}
		if mod != nil {
			mod(&r)
		}
		return r
	}
	dwell := 2 * time.Minute
	tests := []struct {
		name   string
		rated  []Rated
		cur    choice
		locked int64
		want   int64
	}{
		{"nothing", nil, choice{}, 0, 0},
		{"first pick is the best", []Rated{g(1, 50, nil), g(2, 40, nil)}, choice{}, 0, 1},
		{"current gone", []Rated{g(2, 40, nil)}, choice{EventID: 1, Since: now}, 0, 2},
		{"stays before dwell", []Rated{g(2, 70, nil), g(1, 50, nil)}, choice{EventID: 1, Since: now.Add(-time.Minute)}, 0, 1},
		{"switches after dwell", []Rated{g(2, 70, nil), g(1, 50, nil)}, choice{EventID: 1, Since: now.Add(-3 * time.Minute)}, 0, 2},
		{"small margin holds", []Rated{g(2, 58, nil), g(1, 50, nil)}, choice{EventID: 1, Since: now.Add(-time.Hour)}, 0, 1},
		{"big moment cuts early", []Rated{g(2, 90, nil), g(1, 50, nil)}, choice{EventID: 1, Since: now.Add(-40 * time.Second)}, 0, 2},
		{"big moment waits 30s", []Rated{g(2, 90, nil), g(1, 50, nil)}, choice{EventID: 1, Since: now.Add(-10 * time.Second)}, 0, 1},
		{"break gives way", []Rated{g(2, 30, nil), g(1, 20, func(r *Rated) { r.Break = true })}, choice{EventID: 1, Since: now}, 0, 2},
		{"moment holds", []Rated{g(2, 90, nil), g(1, 50, func(r *Rated) { r.Moment = true })}, choice{EventID: 1, Since: now.Add(-time.Hour)}, 0, 1},
		{"moment vs moment", []Rated{g(2, 90, func(r *Rated) { r.Moment = true }), g(1, 50, func(r *Rated) { r.Moment = true })},
			choice{EventID: 1, Since: now.Add(-time.Hour)}, 0, 2},
		{"lock wins", []Rated{g(2, 90, nil), g(1, 10, nil)}, choice{EventID: 2, Since: now}, 1, 1},
		{"ended lock ignored", []Rated{g(2, 90, nil)}, choice{}, 1, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := decide(tc.rated, tc.cur, tc.locked, dwell, now); got != tc.want {
				t.Errorf("decide = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestParseIDs(t *testing.T) {
	if got := joinIDs(parseIDs("3, x,4,,0")); got != "3,4" {
		t.Errorf("got %q", got)
	}
}

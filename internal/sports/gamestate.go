package sports

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GameState is the moment-to-moment state of a game in progress, as
// ESPN's scoreboard shows it: period, clock, score and the situation on the
// field (down and distance, red zone, runners on base). It is kept in
// memory only, for Auto-RedZone.
type GameState struct {
	LeagueID int64  `json:"league_id"`
	ExtID    string `json:"ext_id"`
	Status   string `json:"status"`
	// Break: halftime, between periods or innings, an intermission.
	Break bool `json:"break"`
	// Period is the quarter, half, period or inning (0 when unknown).
	Period int `json:"period"`
	// Clock is what is left of the period in seconds (count-down sports),
	// -1 when unknown.
	Clock        float64 `json:"clock"`
	DisplayClock string  `json:"display_clock"`
	Detail       string  `json:"detail"`
	// HomeScore and AwayScore are -1 when unknown.
	HomeScore int `json:"home_score"`
	AwayScore int `json:"away_score"`
	// Football.
	RedZone    bool   `json:"red_zone"`
	Down       int    `json:"down"`
	Distance   int    `json:"distance"`
	Possession string `json:"possession"` // home, away or ""
	// Baseball.
	Outs                       int  `json:"outs"`
	OnFirst, OnSecond, OnThird bool `json:"-"`
	// Hockey, when the feed says so.
	PowerPlay bool      `json:"power_play"`
	At        time.Time `json:"at"`
}

// RunnersInScoringPosition reports a runner on second or third.
func (g GameState) RunnersInScoringPosition() bool { return g.OnSecond || g.OnThird }

// StateProvider is a ScheduleProvider that can report the live state of a
// league's games (ESPN).
type StateProvider interface {
	States(ctx context.Context, l League, days []time.Time) ([]GameState, []EventData, error)
}

// flag is a scoreboard field that may be a boolean or an object (a runner
// on base can be either, depending on the endpoint).
type flag bool

func (f *flag) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	*f = flag(s != "false" && s != "null" && s != "" && s != "0")
	return nil
}

type espnSituation struct {
	Down       int    `json:"down"`
	Distance   int    `json:"distance"`
	IsRedZone  flag   `json:"isRedZone"`
	Possession string `json:"possession"`
	Outs       int    `json:"outs"`
	OnFirst    flag   `json:"onFirst"`
	OnSecond   flag   `json:"onSecond"`
	OnThird    flag   `json:"onThird"`
	PowerPlay  flag   `json:"isPowerPlay"`
}

// espnLive is the part of a scoreboard event read for game states.
type espnLive struct {
	ID     string `json:"id"`
	Status struct {
		Clock        float64 `json:"clock"`
		DisplayClock string  `json:"displayClock"`
		Period       int     `json:"period"`
		Type         struct {
			Name        string `json:"name"`
			State       string `json:"state"`
			ShortDetail string `json:"shortDetail"`
			Detail      string `json:"detail"`
		} `json:"type"`
	} `json:"status"`
	Competitions []struct {
		Situation   *espnSituation `json:"situation"`
		Competitors []struct {
			HomeAway string `json:"homeAway"`
			Team     struct {
				ID string `json:"id"`
			} `json:"team"`
		} `json:"competitors"`
	} `json:"competitions"`
}

// gameState reads one scoreboard event (both decodings of the same JSON).
func gameState(leagueID int64, ev espnEvent, lv espnLive, at time.Time) GameState {
	g := GameState{LeagueID: leagueID, ExtID: ev.ID, Clock: -1, HomeScore: -1, AwayScore: -1, At: at,
		Period: lv.Status.Period, DisplayClock: lv.Status.DisplayClock}
	g.Status, g.Detail = ev.Status.status()
	if lv.Status.DisplayClock != "" || lv.Status.Clock > 0 {
		g.Clock = lv.Status.Clock
	}
	switch lv.Status.Type.Name {
	case "STATUS_HALFTIME", "STATUS_END_PERIOD", "STATUS_END_OF_PERIOD", "STATUS_INTERMISSION", "STATUS_RAIN_DELAY",
		"STATUS_DELAYED", "STATUS_END_OF_HALF", "STATUS_END_OF_EXTRATIME":
		g.Break = true
	}
	if len(ev.Competitions) > 0 {
		for _, cp := range ev.Competitions[0].Competitors {
			n, err := strconv.Atoi(strings.TrimSpace(string(cp.Score)))
			if err != nil {
				n = -1
			}
			if g.Status != StatusLive && g.Status != StatusFinal {
				n = -1
			}
			switch cp.HomeAway {
			case "home":
				g.HomeScore = n
			case "away":
				g.AwayScore = n
			}
		}
	}
	if len(lv.Competitions) > 0 && lv.Competitions[0].Situation != nil {
		s := lv.Competitions[0].Situation
		g.RedZone, g.Down, g.Distance, g.Outs = bool(s.IsRedZone), s.Down, s.Distance, s.Outs
		g.OnFirst, g.OnSecond, g.OnThird, g.PowerPlay = bool(s.OnFirst), bool(s.OnSecond), bool(s.OnThird), bool(s.PowerPlay)
		if s.Possession != "" {
			for _, cp := range lv.Competitions[0].Competitors {
				if cp.Team.ID == s.Possession {
					g.Possession = cp.HomeAway
				}
			}
		}
	}
	return g
}

// States implements StateProvider: the scoreboards of the given US-Eastern
// days, with each game's state and its EventData (for status and score
// updates).
func (e *ESPN) States(ctx context.Context, l League, days []time.Time) ([]GameState, []EventData, error) {
	if l.Kind != KindTeam {
		return nil, nil, nil
	}
	base := strings.TrimRight(e.BaseURL, "/") + "/" + l.SourceKey
	var (
		states []GameState
		data   []EventData
	)
	now := time.Now().UTC()
	seen := map[string]bool{}
	for _, day := range days {
		for _, u := range espnDayURLs(base, l.SourceKey, day) {
			var raw struct {
				Events []json.RawMessage `json:"events"`
			}
			if err := getJSON(ctx, e.HTTP, u, &raw); err != nil {
				return states, data, fmt.Errorf("ESPN %s: %w", l.SourceKey, err)
			}
			for _, r := range raw.Events {
				var (
					ev espnEvent
					lv espnLive
				)
				if json.Unmarshal(r, &ev) != nil || json.Unmarshal(r, &lv) != nil || ev.ID == "" || seen[ev.ID] {
					continue
				}
				seen[ev.ID] = true
				data = append(data, espnEventData(l.Kind, ev)...)
				states = append(states, gameState(l.ID, ev, lv, now))
			}
		}
	}
	return states, data, nil
}

// stateEvery is how often a league's game states are fetched at most.
const stateEvery = 20 * time.Second

type stateCache struct {
	mu     sync.Mutex
	at     map[int64]time.Time            // league -> last fetch
	states map[int64]map[string]GameState // league -> ext id -> state
	locks  map[int64]*sync.Mutex          // one fetch per league at a time
}

// GameStates returns the live state of a league's games in progress by
// ESPN event id, fetched at most every 20 seconds (callers share the
// result). It also writes status and scores like the live check does. A
// league whose provider can't report states returns nil.
func (s *Service) GameStates(ctx context.Context, leagueID int64) (map[string]GameState, error) {
	l, err := s.Store.GetLeague(ctx, leagueID)
	if err != nil {
		return nil, err
	}
	sp, ok := s.Providers[l.Source].(StateProvider)
	if !ok || !l.Enabled || l.Kind != KindTeam {
		return nil, nil
	}
	c := &s.states
	c.mu.Lock()
	if c.locks == nil {
		c.at, c.states, c.locks = map[int64]time.Time{}, map[int64]map[string]GameState{}, map[int64]*sync.Mutex{}
	}
	lk := c.locks[leagueID]
	if lk == nil {
		lk = &sync.Mutex{}
		c.locks[leagueID] = lk
	}
	c.mu.Unlock()
	lk.Lock()
	defer lk.Unlock()

	now := s.now()
	c.mu.Lock()
	last, cached := c.at[leagueID], c.states[leagueID]
	c.mu.Unlock()
	if !last.IsZero() && now.Sub(last) < stateEvery {
		return cached, nil
	}
	days, err := s.liveDays(ctx, leagueID, now)
	if err != nil {
		return cached, err
	}
	out := map[string]GameState{}
	if len(days) > 0 {
		states, data, err := sp.States(ctx, l, days)
		if err != nil {
			c.mu.Lock()
			c.at[leagueID] = now // don't hammer a failing API
			c.mu.Unlock()
			return cached, err
		}
		for _, g := range states {
			g.At = now.UTC()
			out[g.ExtID] = g
		}
		if err := s.Store.updateLive(ctx, leagueID, data); err != nil {
			return out, err
		}
		s.mu.Lock()
		s.lastLive[leagueID] = now
		s.mu.Unlock()
	}
	c.mu.Lock()
	c.at[leagueID], c.states[leagueID] = now, out
	c.mu.Unlock()
	return out, nil
}

// liveDays lists the US-Eastern days of a league's games in progress
// (started within liveBack, not final).
func (s *Service) liveDays(ctx context.Context, leagueID int64, now time.Time) ([]time.Time, error) {
	rows, err := s.Store.db.QueryContext(ctx, `SELECT start_at FROM sports_events WHERE league_id = ? AND removed_at IS NULL
		AND status IN (?, ?) AND start_at <= ? AND start_at >= ?`, leagueID, StatusScheduled, StatusLive, now.UTC(), now.Add(-liveBack).UTC())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	var days []time.Time
	for rows.Next() {
		var start time.Time
		if err := rows.Scan(&start); err != nil {
			return nil, err
		}
		d := start.In(espnZone)
		d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, espnZone)
		if k := d.Format("20060102"); !seen[k] {
			seen[k] = true
			days = append(days, d)
		}
	}
	return days, rows.Err()
}

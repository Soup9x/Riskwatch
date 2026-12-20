package redzone

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

// Game is a candidate game with what is known about its state.
type Game struct {
	EventID   int64
	LeagueID  int64
	League    string // abbreviation, else name
	SourceKey string // the league's ESPN slug ("football/nfl"), for period lengths
	Sport     string
	Name      string
	Start     time.Time
	// Typical is the sport's typical length (the fallback clock).
	Typical  time.Duration
	Followed bool
	// State is ESPN's live state; nil when the league's source has none
	// (TheSportsDB): scores and elapsed time are used instead.
	State *sports.GameState
	// HomeScore and AwayScore from the schedule (-1 when unknown).
	HomeScore, AwayScore int
	Status               string
	// Channels that carry the game, best first.
	Channels []int64
}

// Reason is one thing that makes a game worth watching. Spoiler reasons
// give the score away (close game, tied) and are hidden in spoiler-free
// mode.
type Reason struct {
	Text    string `json:"text"`
	Spoiler bool   `json:"spoiler"`
	// Moment marks a play-by-play moment (red zone, power play, runners in
	// scoring position): a cut away waits until it is over.
	Moment bool `json:"moment"`
}

// Rated is a game with its excitement score (0-100+).
type Rated struct {
	Game
	Score   float64  `json:"score"`
	Reasons []Reason `json:"reasons"`
	// Clock is "4th 2:31", "Bot 8th", "67'": where the game is.
	Clock  string `json:"clock"`
	Break  bool   `json:"break"`
	Moment bool   `json:"moment"`
}

// rules are a sport's shape: regulation periods, period length, and how
// scoring works for the closeness score.
type rules struct {
	periods    int
	periodLen  float64 // seconds; 0: the clock isn't a count-down
	countUp    bool    // soccer's clock counts the minutes played
	unit       float64 // points in one score ("one-score game")
	perMinute  float64 // scoring chances a trailing team gets per minute
	periodWord string
}

func rulesFor(sport, slug string) rules {
	switch sports.SportFamily(sport) {
	case "football":
		return rules{periods: 4, periodLen: 900, unit: 8, perMinute: 1.0 / 4, periodWord: "Q"}
	case "basketball":
		switch {
		case strings.Contains(slug, "mens-college-basketball") && !strings.Contains(slug, "womens"):
			return rules{periods: 2, periodLen: 1200, unit: 3, perMinute: 1, periodWord: "H"}
		case strings.Contains(slug, "womens-college-basketball"), strings.Contains(slug, "wnba"):
			return rules{periods: 4, periodLen: 600, unit: 3, perMinute: 1, periodWord: "Q"}
		}
		return rules{periods: 4, periodLen: 720, unit: 3, perMinute: 1, periodWord: "Q"}
	case "hockey":
		return rules{periods: 3, periodLen: 1200, unit: 1, perMinute: 1.0 / 20, periodWord: "P"}
	case "soccer":
		return rules{periods: 2, periodLen: 2700, countUp: true, unit: 1, perMinute: 1.0 / 30, periodWord: "H"}
	case "baseball", "softball":
		return rules{periods: 9, unit: 1, periodWord: "inning"}
	}
	return rules{periods: 1, unit: 1, perMinute: 1.0 / 30}
}

// moments are what a cut waits for: red zone, power play, runners in
// scoring position.
const (
	bonusRedZone   = 15.0
	bonusTrailing  = 5.0
	bonusPowerPlay = 10.0
	bonusRISP      = 8.0
	bonusOvertime  = 10.0
	bonusClutch    = 5.0
	bonusFollowed  = 5.0
	breakFactor    = 0.25
)

// Rate scores how exciting a game is right now. now is used for games
// without a live state.
func Rate(g Game, now time.Time) Rated {
	// One word per sport ("American Football" is "football"), so the rules
	// and the words below apply whatever the league calls its sport.
	g.Sport = sports.SportFamily(g.Sport)
	r := rulesFor(g.Sport, g.SourceKey)
	out := Rated{Game: g}
	home, away := g.HomeScore, g.AwayScore
	st := g.State
	if st != nil && st.HomeScore >= 0 && st.AwayScore >= 0 {
		home, away = st.HomeScore, st.AwayScore
	}

	// How far into the game we are (0..1), how many minutes are left in
	// regulation, and whether it is in overtime.
	var (
		late, remMin float64
		overtime     bool
	)
	switch {
	case st != nil && strings.EqualFold(g.Sport, "baseball") && st.Period > 0:
		inning := float64(st.Period)
		half := 0.0
		d := strings.ToLower(st.Detail)
		if strings.HasPrefix(d, "bot") || strings.HasPrefix(d, "end") {
			half = 0.5
		}
		done := inning - 1 + half
		late = math.Min(done/9, 1)
		overtime = st.Period > 9
		remMin = math.Max(9-done, 0.5) * 20 // about 20 minutes an inning
		out.Clock = st.Detail
	case st != nil && st.Period > 0 && (r.periodLen > 0):
		clock := st.Clock
		if clock < 0 {
			clock = r.periodLen / 2
		}
		var remSec float64
		if r.countUp {
			played := clock
			remSec = math.Max(float64(r.periods)*r.periodLen-played, 0)
			overtime = st.Period > r.periods
		} else {
			overtime = st.Period > r.periods
			if overtime {
				remSec = clock
			} else {
				remSec = float64(r.periods-st.Period)*r.periodLen + clock
			}
		}
		total := float64(r.periods) * r.periodLen
		late = 1 - remSec/total
		remMin = remSec / 60
		if overtime {
			late, remMin = 1, math.Max(remSec/60, 1)
		}
		out.Clock = clockText(r, st)
	default:
		// No live state: estimate from the time since the start.
		total := g.Typical
		if total <= 0 {
			total = 3 * time.Hour
		}
		el := now.Sub(g.Start)
		late = math.Min(math.Max(float64(el)/float64(total), 0), 1)
		remMin = math.Max(float64(total-el)/float64(time.Minute), 1) * 0.6 // stoppages: less playing time than clock time
		if st != nil {
			out.Clock = st.Detail
		}
	}

	closeness := 0.5 // unknown score: middling
	margin := -1
	if home >= 0 && away >= 0 {
		margin = home - away
		if margin < 0 {
			margin = -margin
		}
		closeness = closenessOf(r, g.Sport, float64(margin), remMin)
	}
	score := 100 * closeness * (0.3 + 0.7*math.Pow(late, 1.5))

	add := func(text string, spoiler, moment bool) {
		out.Reasons = append(out.Reasons, Reason{Text: text, Spoiler: spoiler, Moment: moment})
		out.Moment = out.Moment || moment
	}
	if margin == 0 {
		add("Tied", true, false)
	} else if margin > 0 && closeness >= 0.8 {
		add(closeText(g.Sport, margin), true, false)
	}
	if overtime {
		score += bonusOvertime
		add(overtimeWord(g.Sport), false, false)
	} else if late >= 0.85 {
		add(lateWord(g.Sport), false, false)
	}
	meaningful := closeness >= 0.4
	if st != nil && meaningful {
		switch strings.ToLower(g.Sport) {
		case "football":
			if st.RedZone {
				score += bonusRedZone
				add("Red zone", false, true)
				trailing := (st.Possession == "home" && home <= away) || (st.Possession == "away" && away <= home)
				if trailing && margin >= 0 && margin <= 8 {
					score += bonusTrailing
				}
			}
			if !overtime && !st.Break && (st.Period == 2 || st.Period == r.periods) && st.Clock >= 0 && st.Clock <= 120 {
				score += bonusClutch
				add("Two-minute drill", false, false)
			}
		case "basketball":
			if (st.Period >= r.periods) && st.Clock >= 0 && st.Clock <= 120 && margin >= 0 && margin <= 5 {
				score += bonusClutch
				add("Clutch time", true, false)
			}
		case "hockey":
			if st.PowerPlay {
				score += bonusPowerPlay
				add("Power play", false, true)
			}
		case "baseball", "softball":
			if st.RunnersInScoringPosition() {
				score += bonusRISP
				if st.Period >= 7 {
					score += bonusRISP / 2
				}
				add("Runners in scoring position", false, true)
			}
		}
	}
	if g.Followed {
		score += bonusFollowed
		add("A team you follow", false, false)
	}
	if st != nil && st.Break {
		out.Break = true
		score *= breakFactor
		out.Moment = false
		add(breakWord(g.Sport, st), false, false)
	}
	out.Score = math.Round(score*10) / 10
	return out
}

// closenessOf is 1 for a tie, a little less for a game one score can
// level, falling to 0 when the trailing team can't catch up in the time
// left.
func closenessOf(r rules, sport string, margin, remMin float64) float64 {
	if margin == 0 {
		return 1
	}
	need := math.Ceil(margin / r.unit)
	if need <= 1 {
		return 1 - 0.15*margin/r.unit
	}
	chances := 0.5 + remMin*r.perMinute
	if strings.EqualFold(sport, "baseball") || strings.EqualFold(sport, "softball") {
		chances = 0.5 + remMin/20*0.6 // about 0.6 runs an inning
	}
	c := (chances - need + 1) / chances * 0.85
	return math.Min(math.Max(c, 0), 1)
}

func clockText(r rules, st *sports.GameState) string {
	if st.Detail != "" {
		return st.Detail
	}
	return fmt.Sprintf("%s%d %s", r.periodWord, st.Period, st.DisplayClock)
}

func closeText(sport string, margin int) string {
	switch strings.ToLower(sport) {
	case "football":
		return "One-score game"
	case "basketball":
		if margin <= 3 {
			return "One-possession game"
		}
		return "Close game"
	case "hockey", "soccer", "baseball", "softball":
		if margin == 1 {
			return "One-goal game"
		}
	}
	return "Close game"
}

func overtimeWord(sport string) string {
	switch strings.ToLower(sport) {
	case "baseball", "softball":
		return "Extra innings"
	case "soccer":
		return "Extra time"
	}
	return "Overtime"
}

func lateWord(sport string) string {
	switch strings.ToLower(sport) {
	case "football", "basketball":
		return "Fourth quarter"
	case "hockey":
		return "Third period"
	case "baseball", "softball":
		return "Late innings"
	case "soccer":
		return "Final minutes"
	}
	return "Late in the game"
}

func breakWord(sport string, st *sports.GameState) string {
	d := strings.ToLower(st.Detail)
	switch {
	case strings.Contains(d, "half"):
		return "Halftime"
	case strings.EqualFold(sport, "hockey"):
		return "Intermission"
	}
	return "Break in play"
}

// Decision rules: how long a game stays on before a calmer switch, and how
// much more exciting another game must be.
const (
	switchMargin = 12.0
	bigMargin    = 30.0
	minBigDwell  = 30 * time.Second
)

// choice is a channel's current pick.
type choice struct {
	EventID int64
	Since   time.Time
}

// decide picks the game to show from rated candidates (best first), given
// the current pick. Cutting away needs the current game to have been on for
// minDwell and another to be clearly better (switchMargin), or much better
// (bigMargin) after a short dwell. A game in a break gives way to anything
// better; a game in a moment (red zone) holds unless the other is one too.
// locked, when it is a candidate, always wins.
func decide(rated []Rated, cur choice, locked int64, minDwell time.Duration, now time.Time) int64 {
	if len(rated) == 0 {
		return 0
	}
	byID := map[int64]Rated{}
	for _, r := range rated {
		byID[r.EventID] = r
	}
	if locked != 0 {
		if _, ok := byID[locked]; ok {
			return locked
		}
	}
	best := rated[0]
	c, ok := byID[cur.EventID]
	if !ok || cur.EventID == 0 {
		return best.EventID
	}
	if best.EventID == c.EventID {
		return c.EventID
	}
	dwell := now.Sub(cur.Since)
	switch {
	case c.Break:
		if best.Score > c.Score {
			return best.EventID
		}
	case c.Moment && !best.Moment:
		return c.EventID
	case dwell >= minDwell && best.Score >= c.Score+switchMargin:
		return best.EventID
	case dwell >= minBigDwell && best.Score >= c.Score+bigMargin:
		return best.EventID
	}
	return c.EventID
}

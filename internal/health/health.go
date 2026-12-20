// Package health keeps a rolling reliability score for every upstream
// stream and orders a channel's streams for failover by it.
//
// The stream proxy reports each upstream attempt (Record): how long the
// first byte took, how long it played and how it ended. Attempts are summed
// in memory and written once a minute (Flush), so a busy server does one
// small transaction a minute however many viewers it has. Counters decay
// with a half-life, so old problems fade and a fixed stream climbs back.
package health

import (
	"math"
	"sort"
	"time"
)

// HalfLife is how long it takes a recorded problem to count half as much.
const HalfLife = 3 * 24 * time.Hour

// Ending is how an upstream attempt ended.
type Ending int

// Endings of an attempt.
const (
	// Stopped: Riskwatch closed it (the last viewer left, a kick, shutdown).
	Stopped Ending = iota
	// Failed: no data arrived (connection error, HTTP error, start timeout).
	Failed
	// Stall: data stopped arriving for the stall timeout.
	Stall
	// Drop: the upstream closed or errored after sending data.
	Drop
)

// Attempt is one upstream connection of the proxy.
type Attempt struct {
	StreamID int64
	// Startup is the time to the first byte (zero if none arrived).
	Startup time.Duration
	// Played is the time from the first byte to the end.
	Played time.Duration
	End    Ending
	// Reconnect is set when the proxy reopened the same stream afterwards
	// (it had played well before dropping).
	Reconnect bool
	At        time.Time
}

// Counters are decayed sums of attempts.
type Counters struct {
	Attempts       float64
	Failures       float64
	Stalls         float64
	Drops          float64
	Reconnects     float64
	PlaySeconds    float64
	StartupSeconds float64
	Startups       float64
}

func (c *Counters) add(o Counters) {
	c.Attempts += o.Attempts
	c.Failures += o.Failures
	c.Stalls += o.Stalls
	c.Drops += o.Drops
	c.Reconnects += o.Reconnects
	c.PlaySeconds += o.PlaySeconds
	c.StartupSeconds += o.StartupSeconds
	c.Startups += o.Startups
}

func (c *Counters) scale(f float64) {
	c.Attempts *= f
	c.Failures *= f
	c.Stalls *= f
	c.Drops *= f
	c.Reconnects *= f
	c.PlaySeconds *= f
	c.StartupSeconds *= f
	c.Startups *= f
}

// decay is the factor that ages counters by d.
func decay(d time.Duration) float64 {
	if d <= 0 {
		return 1
	}
	return math.Pow(0.5, float64(d)/float64(HalfLife))
}

func (a Attempt) counters() Counters {
	c := Counters{Attempts: 1, PlaySeconds: a.Played.Seconds()}
	if a.Startup > 0 {
		c.StartupSeconds, c.Startups = a.Startup.Seconds(), 1
	}
	switch a.End {
	case Failed:
		c.Failures = 1
	case Stall:
		c.Stalls = 1
	case Drop:
		c.Drops = 1
	}
	if a.Reconnect {
		c.Reconnects = 1
	}
	return c
}

// Problem names an attempt's ending for last_problem ("" when it was fine).
func (e Ending) Problem() string {
	switch e {
	case Failed:
		return "failed"
	case Stall:
		return "stall"
	case Drop:
		return "drop"
	}
	return ""
}

// Unrated is the score of a stream with no history: below a proven stream,
// above one that keeps failing.
const Unrated = 75.0

// Score rates counters from 0 to 100.
//
//   - Starts: the share of attempts that delivered data, with a prior of 3
//     good starts in 4, so one failure doesn't sink a new stream.
//   - Smoothness: interruptions (a stall weighs 1.5, a drop 1) per hour of
//     play, with half an hour of clean play as the prior; 1 an hour costs a
//     third, 2 an hour half.
//   - Startup: an average first byte slower than 2 s costs up to a quarter.
//
// With no history every factor is at its prior and the score is Unrated.
func (c Counters) Score() float64 {
	starts := (c.Attempts - c.Failures + 3) / (c.Attempts + 4)
	rate := (1.5*c.Stalls + c.Drops) / (c.PlaySeconds/3600 + 0.5)
	smooth := 1 / (1 + rate/2)
	slow := 0.0
	if c.Startups >= 0.5 {
		slow = min(max((c.StartupSeconds/c.Startups-2)/30, 0), 0.25)
	}
	s := 100 * starts * smooth * (1 - slow)
	return math.Round(min(max(s, 0), 100)*10) / 10
}

// Summary is a stream's health as served by the API. Counts are decayed
// (recent attempts count fully, a week-old one about a fifth).
type Summary struct {
	Score float64 `json:"score"`
	// Rated is false while a stream has no history (Score is then Unrated).
	Rated             bool       `json:"rated"`
	Attempts          float64    `json:"attempts"`
	Failures          float64    `json:"failures"`
	Stalls            float64    `json:"stalls"`
	Drops             float64    `json:"drops"`
	Reconnects        float64    `json:"reconnects"`
	PlayHours         float64    `json:"play_hours"`
	AvgStartupSeconds *float64   `json:"avg_startup_seconds"`
	LastProblem       string     `json:"last_problem"`
	LastProblemAt     *time.Time `json:"last_problem_at"`
	LastPlayedAt      *time.Time `json:"last_played_at"`
}

// stats is a stored or pending row.
type stats struct {
	Counters
	LastProblem   string
	LastProblemAt *time.Time
	LastPlayedAt  *time.Time
	UpdatedAt     time.Time
}

// at ages s to now.
func (s stats) at(now time.Time) stats {
	if now.Before(s.UpdatedAt) {
		return s
	}
	s.scale(decay(now.Sub(s.UpdatedAt)))
	s.UpdatedAt = now
	return s
}

// merge adds pending attempts (already aged) to s.
func (s *stats) merge(p stats) {
	s.add(p.Counters)
	if p.LastProblemAt != nil && (s.LastProblemAt == nil || p.LastProblemAt.After(*s.LastProblemAt)) {
		s.LastProblem, s.LastProblemAt = p.LastProblem, p.LastProblemAt
	}
	if p.LastPlayedAt != nil && (s.LastPlayedAt == nil || p.LastPlayedAt.After(*s.LastPlayedAt)) {
		s.LastPlayedAt = p.LastPlayedAt
	}
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func (s stats) summary() Summary {
	out := Summary{Score: s.Score(), Rated: s.Attempts >= 0.05, Attempts: round(s.Attempts, 1), Failures: round(s.Failures, 1),
		Stalls: round(s.Stalls, 1), Drops: round(s.Drops, 1), Reconnects: round(s.Reconnects, 1),
		PlayHours: round(s.PlaySeconds/3600, 1), LastProblem: s.LastProblem, LastProblemAt: s.LastProblemAt, LastPlayedAt: s.LastPlayedAt}
	if !out.Rated {
		out.Score = Unrated
	}
	if s.Startups >= 0.05 {
		v := round(s.StartupSeconds/s.Startups, 1)
		out.AvgStartupSeconds = &v
	}
	return out
}

// Stream order modes of a channel.
const (
	OrderHealth = "health"
	OrderManual = "manual"
)

// Band is the score step within which two streams count as equally
// reliable, so the listed order (the user's, or automatic channels' main
// feeds before backups) stands until one is clearly better.
const Band = 10.0

// Item is one of a channel's streams, in listed (priority) order.
type Item struct {
	Pinned bool
	// Wrong: a caption check found it playing another game.
	Wrong bool
	// Waiting: it shows the provider's waiting screen now.
	Waiting bool
	// Backup: an automatic channel's stand-in (a team's channel or local
	// station, channel_streams.backup). It may carry another game, so in
	// health mode it stays after the channel's own feeds.
	Backup bool
	Score  float64
	// Picture ranks the stream's measured picture (package quality, higher
	// is better); equal for all when unknown.
	Picture int
}

// Order returns the failover order of items as indices: pinned streams
// first, then streams not known to play the wrong game, then streams not
// showing a waiting screen, then in health
// mode the channel's own feeds before backups, by score band (best first)
// and, within a band, by picture (1080p60 before 720p30), else as listed.
// Ties keep the listed order. A better picture never lifts a backup over
// the channel's own feeds: a local station carries its market's game,
// which needn't be this one.
func Order(mode string, items []Item) []int {
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := items[idx[a]], items[idx[b]]
		if x.Pinned != y.Pinned {
			return x.Pinned
		}
		if x.Wrong != y.Wrong {
			return y.Wrong
		}
		if x.Waiting != y.Waiting {
			return y.Waiting
		}
		if mode == OrderManual {
			return false
		}
		if x.Backup != y.Backup {
			return y.Backup
		}
		if bx, by := math.Floor(x.Score/Band), math.Floor(y.Score/Band); bx != by {
			return bx > by
		}
		return x.Picture > y.Picture
	})
	return idx
}

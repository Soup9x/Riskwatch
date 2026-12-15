package auto

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

// candidate is a scheduled event the matcher can link streams to.
type candidate struct {
	ID         int64
	LeagueID   int64
	Source     sports.Source
	Kind       sports.Kind
	Series     string
	Sport      string
	LeagueName string
	LeagueAbbr string
	LeagueLogo string
	Name       string
	Start      time.Time
	End        *time.Time
	Status     string
	Meeting    string
	meetingKey string
	meetingW   map[string]bool
	Session    sports.Session
	Venue      string
	City       string
	Home, Away *team
}

type team struct {
	Name, Short, Abbr string
	Logo              string
	keys              []string
	words             map[string]bool
	nick              map[string]bool
}

func newTeam(name, short, abbr, location, logo string) *team {
	t := &team{Name: name, Short: short, Abbr: abbr, Logo: logo}
	for _, k := range []string{name, short, abbr} {
		if n := sports.Normalize(k); n != "" {
			t.keys = append(t.keys, n)
		}
	}
	t.words = wordSet(name + " " + short)
	nick := wordSet(name)
	for w := range wordSet(location) {
		delete(nick, w)
	}
	t.nick = nick
	return t
}

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(sports.Normalize(s)) {
		m[w] = true
	}
	return m
}

func subset(a, b map[string]bool) bool {
	if len(a) == 0 {
		return false
	}
	for w := range a {
		if !b[w] {
			return false
		}
	}
	return true
}

func dice(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return 2 * float64(n) / float64(len(a)+len(b))
}

// score says how well a team name from a stream fits a scheduled team.
func (t *team) score(name string) float64 {
	n := sports.Normalize(name)
	if t == nil || n == "" {
		return 0
	}
	for _, k := range t.keys {
		if n == k {
			return 1
		}
	}
	w := wordSet(name)
	switch {
	case len(n) >= 3 && subset(w, t.words): // "Raptors" in "Toronto Raptors"
		return 0.9
	case subset(t.nick, w): // "Toronto Raptors (TOR)" contains "Raptors"
		return 0.85
	}
	if d := dice(w, t.words); d >= 0.5 {
		return 0.8 * d
	}
	return 0
}

// Match is the matcher's verdict for one stream.
type Match struct {
	EventID    int64     `json:"event_id"`
	EventName  string    `json:"event_name"`
	LeagueName string    `json:"league_name"`
	StartAt    time.Time `json:"start_at"`
	Confidence float64   `json:"confidence"`
	Reason     string    `json:"reason"`
	cand       *candidate
}

// matcher indexes scheduled events near now.
type matcher struct {
	now       time.Time
	bySeries  map[string][]*candidate
	all       []*candidate
	byID      map[int64]*candidate
	scheduled map[string]bool // series with a schedule from ESPN/TheSportsDB
}

// Matching window: events from 2 days ago to 14 days ahead.
const (
	matchBack  = 48 * time.Hour
	matchAhead = 14 * 24 * time.Hour
)

func loadMatcher(ctx context.Context, db *sql.DB, now time.Time) (*matcher, error) {
	m := &matcher{now: now, bySeries: map[string][]*candidate{}, byID: map[int64]*candidate{}, scheduled: map[string]bool{}}
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.league_id, l.source, l.kind, l.sport, l.name, l.abbreviation,
		l.logo_url, e.name, e.short_name, e.start_at, e.end_at, e.status, e.meeting, e.session, e.venue, e.city,
		h.id, COALESCE(h.name, ''), COALESCE(h.short_name, ''), COALESCE(h.abbreviation, ''), COALESCE(h.location, ''),
		COALESCE(h.logo_url, ''),
		a.id, COALESCE(a.name, ''), COALESCE(a.short_name, ''), COALESCE(a.abbreviation, ''), COALESCE(a.location, ''),
		COALESCE(a.logo_url, '')
		FROM sports_events e JOIN sports_leagues l ON l.id = e.league_id
		LEFT JOIN sports_teams h ON h.id = e.home_team_id LEFT JOIN sports_teams a ON a.id = e.away_team_id
		WHERE l.enabled = ? AND e.removed_at IS NULL AND e.status NOT IN ('postponed', 'canceled')
		AND e.start_at >= ? AND e.start_at < ? ORDER BY e.start_at, e.id`,
		true, now.Add(-matchBack).UTC(), now.Add(matchAhead).UTC())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			c                     candidate
			end                   sql.NullTime
			short                 string
			hID, aID              sql.NullInt64
			hn, hs, ha, hl, hlogo string
			an, as, aa, al, alogo string
		)
		if err := rows.Scan(&c.ID, &c.LeagueID, &c.Source, &c.Kind, &c.Sport, &c.LeagueName, &c.LeagueAbbr, &c.LeagueLogo,
			&c.Name, &short, &c.Start, &end, &c.Status, &c.Meeting, &c.Session, &c.Venue, &c.City,
			&hID, &hn, &hs, &ha, &hl, &hlogo, &aID, &an, &as, &aa, &al, &alogo); err != nil {
			return nil, err
		}
		c.Start = c.Start.UTC()
		if end.Valid {
			t := end.Time.UTC()
			c.End = &t
		}
		c.Series = sports.SeriesOf(c.LeagueAbbr + " " + c.LeagueName)
		if c.Series == "" {
			c.Series = sports.SeriesOf(short)
		}
		if c.Series == "" {
			c.Series = strings.ToUpper(strings.TrimSpace(c.LeagueAbbr))
		}
		if c.Meeting != "" {
			c.meetingKey = sports.MeetingKey(c.Meeting)
			c.meetingW = wordSet(c.meetingKey)
		}
		if hID.Valid {
			c.Home = newTeam(hn, hs, ha, hl, hlogo)
		}
		if aID.Valid {
			c.Away = newTeam(an, as, aa, al, alogo)
		}
		cp := &c
		m.all = append(m.all, cp)
		m.byID[c.ID] = cp
		m.bySeries[c.Series] = append(m.bySeries[c.Series], cp)
		if c.Source != sports.SourceProvider && c.Series != "" {
			m.scheduled[c.Series] = true
		}
	}
	return m, rows.Err()
}

// typical lengths when a schedule has no end time.
func duration(c *candidate) time.Duration {
	if c.End != nil && c.End.After(c.Start) {
		return c.End.Sub(c.Start)
	}
	return typicalLength(c.Kind, c.Sport, c.Session)
}

func typicalLength(kind sports.Kind, sport string, session sports.Session) time.Duration {
	if kind == sports.KindMotorsport || session != sports.SessionNone {
		switch session {
		case sports.SessionRace:
			return 150 * time.Minute
		case sports.SessionSprint, sports.SessionSprintQualifying, sports.SessionPreRace, sports.SessionPostRace:
			return time.Hour
		case sports.SessionNone:
			return 2 * time.Hour
		}
		return 75 * time.Minute
	}
	switch strings.ToLower(sport) {
	case "basketball", "hockey":
		return 165 * time.Minute
	case "football":
		return 210 * time.Minute
	case "baseball":
		return 195 * time.Minute
	case "soccer":
		return 2 * time.Hour
	}
	return 3 * time.Hour
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func sessionsAgree(a, b sports.Session) (float64, bool) {
	switch {
	case a == b:
		return 1, true
	case a == sports.SessionNone || b == sports.SessionNone:
		return 0.8, true
	case strings.HasPrefix(string(a), "practice") && strings.HasPrefix(string(b), "practice") &&
		(a == sports.SessionPractice || b == sports.SessionPractice):
		return 0.9, true
	}
	return 0, false
}

// candidates scores events for a parsed stream name, best first.
func (m *matcher) candidates(p sports.ParsedName, limit int) []Match {
	if m == nil || p.Title == "" {
		return nil
	}
	var pool []*candidate
	if p.Series != "" {
		pool = m.bySeries[p.Series]
	} else {
		pool = m.all
	}
	var out []Match
	for _, c := range pool {
		conf, reason := m.score(p, c)
		if conf <= 0 {
			continue
		}
		if c.Source == sports.SourceProvider {
			conf *= 0.95 // a real schedule wins ties over names
		}
		out = append(out, Match{EventID: c.ID, EventName: c.Name, LeagueName: c.LeagueName, StartAt: c.Start,
			Confidence: math.Round(math.Min(conf, 0.99)*100) / 100, Reason: reason, cand: c})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return absDur(out[i].StartAt.Sub(m.now)) < absDur(out[j].StartAt.Sub(m.now))
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// timeFit scores how close a stream's time is to an event's.
func (m *matcher) timeFit(p sports.ParsedName, c *candidate, within time.Duration, noTimeAhead time.Duration) (float64, string, bool) {
	if p.Start == nil {
		// No time in the name: only events on now or coming up soon.
		if c.Start.Before(m.now.Add(-duration(c)-time.Hour)) || c.Start.After(m.now.Add(noTimeAhead)) {
			return 0, "", false
		}
		return 0.85, "no time in the name, nearest scheduled", true
	}
	d := absDur(p.Start.Sub(c.Start))
	switch {
	case d > within:
		return 0, "", false
	case d <= time.Hour:
		return 1, "same start time", true
	case d <= 3*time.Hour:
		return 0.95, fmt.Sprintf("start differs by %s", d.Round(time.Minute)), true
	}
	return 0.88, fmt.Sprintf("start differs by %s", d.Round(time.Minute)), true
}

func (m *matcher) score(p sports.ParsedName, c *candidate) (float64, string) {
	if p.Series != "" && c.Series != "" && p.Series != c.Series {
		return 0, ""
	}
	switch {
	case p.Home != "" && p.Away != "" && c.Home != nil && c.Away != nil:
		hs, as := c.Home.score(p.Home), c.Away.score(p.Away)
		swapped := false
		if h2, a2 := c.Home.score(p.Away), c.Away.score(p.Home); math.Min(h2, a2) > math.Min(hs, as) {
			hs, as, swapped = h2, a2, true
		}
		if hs < 0.6 || as < 0.6 {
			return 0, ""
		}
		tf, treason, ok := m.timeFit(p, c, 18*time.Hour, 3*24*time.Hour)
		if !ok {
			return 0, ""
		}
		reason := "both teams match"
		if swapped {
			reason += " (home and away swapped)"
		}
		return (hs + as) / 2 * tf, reason + ", " + treason
	case p.Motorsport && c.Kind == sports.KindMotorsport:
		sf, ok := sessionsAgree(p.Session, c.Session)
		if !ok {
			return 0, ""
		}
		mf, mreason := 0.0, ""
		switch {
		case p.Meeting != "" && sports.MeetingKey(p.Meeting) == c.meetingKey:
			mf, mreason = 1, "same race weekend"
		case p.Meeting != "":
			if d := dice(wordSet(sports.MeetingKey(p.Meeting)), c.meetingW); d >= 0.5 {
				mf, mreason = 0.9*d, "similar race weekend"
			}
		case p.Start != nil:
			mf, mreason = 0.75, "no race weekend in the name"
		}
		if mf == 0 {
			return 0, ""
		}
		tf, treason, ok := m.timeFit(p, c, 12*time.Hour, 7*24*time.Hour)
		if !ok {
			return 0, ""
		}
		sreason := "same session"
		if sf < 1 {
			sreason = "session close enough"
		}
		return mf * sf * tf, mreason + ", " + sreason + ", " + treason
	case c.Kind != sports.KindTeam && !p.Motorsport && p.Start != nil:
		d := dice(wordSet(p.Title), wordSet(c.Name+" "+c.Meeting))
		if d < 0.5 {
			return 0, ""
		}
		tf, treason, ok := m.timeFit(p, c, 12*time.Hour, 0)
		if !ok {
			return 0, ""
		}
		return 0.9 * d * tf, "similar name, " + treason
	}
	return 0, ""
}

// liveFor returns the event of series that is on (or about to start) now,
// for camera feeds that carry no event details.
func (m *matcher) liveFor(series string, lead time.Duration) *candidate {
	if m == nil || series == "" {
		return nil
	}
	var best *candidate
	for _, c := range m.bySeries[series] {
		if m.now.Before(c.Start.Add(-lead)) || m.now.After(c.Start.Add(duration(c))) {
			continue
		}
		if best == nil || (best.Source == sports.SourceProvider && c.Source != sports.SourceProvider) ||
			(best.Source == c.Source && c.Start.After(best.Start) && !m.now.Before(c.Start)) {
			best = c
		}
	}
	return best
}

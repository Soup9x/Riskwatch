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
	HomeID     int64
	AwayID     int64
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
	// all lists the words of every name the team goes by (full, short,
	// location), for abbreviated listings ("CHARLESTON SO", "MOREHEAD ST").
	all []string
	// seqs are those names' words in order, for initials ("SF" = Stephen F.).
	seqs [][]string
}

func newTeam(name, short, abbr, location, logo string) *team {
	t := &team{Name: name, Short: short, Abbr: abbr, Logo: logo}
	for _, k := range []string{name, short, abbr} {
		if n := sports.Normalize(k); n != "" {
			t.keys = append(t.keys, n)
			if c := stripClub(n); c != n {
				t.keys = append(t.keys, c)
			}
		}
	}
	t.words = wordSet(stripClub(sports.Normalize(name + " " + short)))
	for w := range wordSet(name + " " + short + " " + location) {
		t.all = append(t.all, w)
	}
	for _, k := range []string{name, short, location} {
		if f := strings.Fields(sports.Normalize(k)); len(f) > 1 {
			t.seqs = append(t.seqs, f)
		}
	}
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

// stripClub drops football club markers (FC, AFC, CF) from a normalized
// name, unless nothing is left.
func stripClub(n string) string { return sports.TeamKey(n) }

// score says how well a team name from a stream fits a scheduled team.
func (t *team) score(name string) float64 {
	if t == nil {
		return 0
	}
	n := sports.Normalize(name)
	if n == "" {
		return 0
	}
	for _, k := range t.keys {
		if n == k {
			return 1
		}
	}
	if c := stripClub(n); c != n {
		for _, k := range t.keys {
			if c == k {
				return 1
			}
		}
		n = c
	}
	if k := dropInitials(n); k != n {
		for _, tk := range t.keys {
			if k == tk { // "K. Sint-Truidense" = "Sint-Truidense"
				return 0.95
			}
		}
	}
	w := wordSet(n)
	switch {
	case len(n) >= 3 && subset(w, t.words): // "Raptors" in "Toronto Raptors"
		return 0.9
	case subset(t.nick, w): // "Toronto Raptors (TOR)" contains "Raptors"
		return 0.85
	}
	if t.prefixes(n) {
		return 0.8
	}
	if d := dice(w, t.words); d >= 0.5 {
		return 0.8 * d
	}
	return 0
}

// dropInitials removes one-letter words ("K." of "K. Sint-Truidense",
// Koninklijke) when at least two longer words are left; else n unchanged.
func dropInitials(n string) string {
	words := strings.Fields(n)
	out := words[:0:0]
	for _, w := range words {
		if len(w) > 1 {
			out = append(out, w)
		}
	}
	if len(out) == len(words) || len(out) < 2 {
		return n
	}
	return strings.Join(out, " ")
}

// prefixes reports whether every word of a normalized stream name starts a
// different word of the team's names: shortened college listings
// ("CHARLESTON SO" = Charleston Southern, "MOREHEAD ST" = Morehead State,
// "S DAKOTA ST" = South Dakota State). A one-word name must be at least 4
// letters, at least one word must be whole, and a single letter may only
// start a word when two longer words come with it, so stray initials don't
// match. A short word that starts none of the team's words may be the
// initials of consecutive words of one of its names ("SF AUSTIN" =
// Stephen F. Austin).
func (t *team) prefixes(n string) bool {
	words := strings.Fields(n)
	if len(words) == 0 || (len(words) == 1 && len(words[0]) < 4) {
		return false
	}
	long := 0
	for _, w := range words {
		if len(w) > 1 {
			long++
		}
	}
	used := make([]bool, len(t.all))
	take := func(w string, exact bool) int {
		found := -1
		for i, tw := range t.all {
			if used[i] || !strings.HasPrefix(tw, w) || (exact && tw != w) || (len(w) < 2 && tw != w && long < 2) {
				continue
			}
			if tw == w {
				return i
			}
			if found < 0 {
				found = i
			}
		}
		return found
	}
	whole := false
	for _, w := range words {
		if i := take(w, false); i >= 0 {
			used[i] = true
			whole = whole || t.all[i] == w
			continue
		}
		run := t.initials(w)
		if run == nil {
			return false
		}
		for _, rw := range run {
			i := take(rw, true)
			if i < 0 {
				return false
			}
			used[i] = true
		}
	}
	return whole
}

// initials returns the run of consecutive words of one of the team's names
// whose first letters spell w (2-3 letters), or nil.
func (t *team) initials(w string) []string {
	if len(w) < 2 || len(w) > 3 {
		return nil
	}
	for _, seq := range t.seqs {
		for i := 0; i+len(w) <= len(seq); i++ {
			ok := true
			for j := 0; j < len(w); j++ {
				if seq[i+j][0] != w[j] {
					ok = false
					break
				}
			}
			if ok {
				return seq[i : i+len(w)]
			}
		}
	}
	return nil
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
	now time.Time
	// teams maps a team's normalized full name to its ids (one per league),
	// for streams that are a team's own channel ("US NFL Sample Hawks").
	teams     map[string][]int64
	nicks     map[string][]int64 // normalized nickname ("hawks") -> team ids
	bySeries  map[string][]*candidate
	all       []*candidate
	past      []*candidate // team games from pastBack to matchBack ago, for pastGame only
	byID      map[int64]*candidate
	scheduled map[string]bool // series with a schedule from ESPN/TheSportsDB
	// Logos for channels made from stream names alone.
	teamLogos   map[int64]string
	seriesLogos map[string]string
}

// derivedLogo picks a logo for an event known only from a stream name:
// the home (else away) team's, if the name is one team's, else the logo of
// a league of the same series.
func (m *matcher) derivedLogo(p sports.ParsedName) string {
	if m == nil {
		return ""
	}
	for _, side := range []string{p.Home, p.Away} {
		n := sports.Normalize(side)
		ids := m.teams[n]
		if len(ids) == 0 {
			ids = m.nicks[n]
		}
		if len(ids) == 1 && m.teamLogos[ids[0]] != "" {
			return m.teamLogos[ids[0]]
		}
	}
	if p.Series == "" {
		return ""
	}
	return m.seriesLogos[p.Series]
}

// pastGame finds a game the schedule had between these teams that has
// already started more than the time-only match window ago, at the same
// time of day: a listing like "A @ B | 8:00 PM ET" left up after the game,
// the morning after or a week later (a group still holding last week's
// cup games). The sibling series counts too (mislabelled college games).
// A listing that names no series (a channel brand, "UEFA Championship")
// or another competition's series (a cup game under a league's group) is
// compared with every scheduled team game, but both teams must agree more
// closely.
func (m *matcher) pastGame(p sports.ParsedName) *candidate {
	if m == nil || !p.TimeOnly || p.Start == nil || p.Home == "" || p.Away == "" {
		return nil
	}
	series := map[string]bool{p.Series: true}
	for _, sr := range siblingSeries[p.Series] {
		series[sr] = true
	}
	var loose *candidate
	for _, list := range [][]*candidate{m.past, m.all} {
		for _, c := range list {
			// Only real schedules, and games outside the time-only match
			// window (a game on now would have matched the listing).
			if c.Home == nil || c.Away == nil || c.Source == sports.SourceProvider ||
				!c.Start.Before(m.now.Add(-timeOnlyBack)) {
				continue
			}
			d := absDur(p.Start.Sub(c.Start)) % (24 * time.Hour)
			if min(d, 24*time.Hour-d) > time.Hour {
				continue
			}
			hs, as := c.Home.score(p.Home), c.Away.score(p.Away)
			if h2, a2 := c.Home.score(p.Away), c.Away.score(p.Home); math.Min(h2, a2) > math.Min(hs, as) {
				hs, as = h2, a2
			}
			switch {
			case series[c.Series] && hs >= 0.6 && as >= 0.6:
				return c
			case loose == nil && hs >= 0.8 && as >= 0.8:
				loose = c
			}
		}
	}
	return loose
}

// scheduledNear says whether the schedule (ESPN/TheSportsDB, not provider
// names) has an event of series within d of t.
func (m *matcher) scheduledNear(series string, t time.Time, d time.Duration) bool {
	for _, c := range m.bySeries[series] {
		if c.Source != sports.SourceProvider && absDur(c.Start.Sub(t)) <= d {
			return true
		}
	}
	return false
}

// Matching window: events from 2 days ago to 14 days ahead. Games from
// further back, to pastBack, are only used to recognise stale listings.
const (
	matchBack  = 48 * time.Hour
	matchAhead = 14 * 24 * time.Hour
	pastBack   = 10 * 24 * time.Hour
	// timeOnlyBack: a time-only listing matches games that started up to
	// this long ago (an 8 PM game seen after midnight).
	timeOnlyBack = 12 * time.Hour
)

func loadMatcher(ctx context.Context, db *sql.DB, now time.Time) (*matcher, error) {
	m := &matcher{now: now, bySeries: map[string][]*candidate{}, byID: map[int64]*candidate{}, scheduled: map[string]bool{},
		teams: map[string][]int64{}, nicks: map[string][]int64{}, teamLogos: map[int64]string{},
		seriesLogos: map[string]string{}}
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
		true, now.Add(-pastBack).UTC(), now.Add(matchAhead).UTC())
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
			c.HomeID = hID.Int64
		}
		if aID.Valid {
			c.Away = newTeam(an, as, aa, al, alogo)
			c.AwayID = aID.Int64
		}
		cp := &c
		if c.Start.Before(now.Add(-matchBack)) {
			if c.Home != nil && c.Away != nil {
				m.past = append(m.past, cp)
			}
			continue
		}
		m.all = append(m.all, cp)
		m.byID[c.ID] = cp
		m.bySeries[c.Series] = append(m.bySeries[c.Series], cp)
		if c.Source != sports.SourceProvider && c.Series != "" {
			m.scheduled[c.Series] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lrows, err := db.QueryContext(ctx, `SELECT abbreviation, name, logo_url, source FROM sports_leagues
		WHERE enabled = ? AND logo_url <> '' ORDER BY id`, true)
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var abbr, name, logo string
		var src sports.Source
		if err := lrows.Scan(&abbr, &name, &logo, &src); err != nil {
			_ = lrows.Close()
			return nil, err
		}
		s := sports.SeriesOf(abbr + " " + name)
		if s == "" {
			s = strings.ToUpper(strings.TrimSpace(abbr))
		}
		if s == "" {
			continue // no series: its logo would land on unrelated events
		}
		// A real schedule's logo wins over a provider league's.
		if _, ok := m.seriesLogos[s]; !ok || src != sports.SourceProvider {
			m.seriesLogos[s] = logo
		}
	}
	if err := lrows.Close(); err != nil {
		return nil, err
	}
	trows, err := db.QueryContext(ctx, `SELECT t.id, t.name, t.location, t.short_name, t.logo_url FROM sports_teams t
		JOIN sports_leagues l ON l.id = t.league_id WHERE l.enabled = ? AND l.kind = 'team'`, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = trows.Close() }()
	for trows.Next() {
		var (
			id                          int64
			name, location, short, logo string
		)
		if err := trows.Scan(&id, &name, &location, &short, &logo); err != nil {
			return nil, err
		}
		if logo != "" {
			m.teamLogos[id] = logo
		}
		if n := sports.Normalize(short); n != "" {
			m.nicks[n] = append(m.nicks[n], id)
		}
		keys := []string{sports.Normalize(name)}
		if location != "" && short != "" {
			keys = append(keys, sports.Normalize(location+" "+short))
		}
		for i, k := range keys {
			// A one-word name ("Liverpool") is too often something else.
			if strings.Contains(k, " ") && (i == 0 || k != keys[0]) {
				m.teams[k] = append(m.teams[k], id)
			}
		}
	}
	return m, trows.Err()
}

// teamPrefixWords are dropped from the front of a team channel's name:
// countries, leagues and the like ("US NFL Sample Hawks").
var teamPrefixWords = map[string]bool{"us": true, "usa": true, "uk": true, "ca": true, "can": true, "nfl": true,
	"nba": true, "nhl": true, "mlb": true, "mls": true, "wnba": true, "ncaa": true, "ncaaf": true, "ncaab": true,
	"epl": true, "team": true, "live": true, "nbalp": true, "nhlcc": true, "mlbtv": true}

// teamChannel returns the team ids a stream name is just the name of.
func (m *matcher) teamChannel(name string) []int64 {
	if m == nil || len(m.teams) == 0 {
		return nil
	}
	w := strings.Fields(sports.Normalize(name))
	for len(w) > 0 && teamPrefixWords[w[0]] {
		w = w[1:]
	}
	if ids := m.teams[strings.Join(w, " ")]; ids != nil {
		return ids
	}
	// A team code in front: "US NBA (BOS) Boston Celtics".
	if len(w) > 2 && len(w[0]) <= 4 {
		return m.teams[strings.Join(w[1:], " ")]
	}
	return nil
}

// teamsByNick returns the teams with these nicknames ("Bills Giants Jets"),
// nil when none is known.
func (m *matcher) teamsByNick(nicknames []string) []int64 {
	if m == nil {
		return nil
	}
	var out []int64
	for _, n := range nicknames {
		out = append(out, m.nicks[sports.Normalize(n)]...)
	}
	return out
}

// nextGameOf is the first game of these teams that hasn't ended: on now or
// the next one scheduled.
// A non-empty series keeps it to that series (Cardinals play NFL and MLB).
func (m *matcher) nextGameOf(teamIDs []int64, series string) *candidate {
	var best *candidate
	for _, c := range m.all {
		if (c.HomeID == 0 && c.AwayID == 0) || (series != "" && c.Series != series) {
			continue
		}
		mine := false
		for _, id := range teamIDs {
			if c.HomeID == id || c.AwayID == id {
				mine = true
			}
		}
		if !mine || c.Status == sports.StatusFinal || !m.now.Before(c.Start.Add(duration(c))) {
			continue
		}
		if best == nil || c.Start.Before(best.Start) {
			best = c
		}
	}
	return best
}

// typical lengths when a schedule has no end time.
func duration(c *candidate) time.Duration {
	if c.End != nil && c.End.After(c.Start) {
		return c.End.Sub(c.Start)
	}
	return typicalLength(c.Kind, c.Sport, c.Session)
}

func typicalLength(kind sports.Kind, sport string, session sports.Session) time.Duration {
	return sports.TypicalLength(kind, sport, session)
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
	// "Power Stage" without its number is a rally's last stage: the time
	// decides which.
	case (a == sports.SessionPowerStage && b.Stage() > 0) || (b == sports.SessionPowerStage && a.Stage() > 0):
		return 0.9, true
	}
	return 0, false
}

// sportWord finds a sport named in a slot prefix ("Flo Hockey").
func sportWord(s string) string {
	s = strings.ToLower(s)
	for _, w := range []string{"hockey", "basketball", "football", "soccer", "baseball", "lacrosse", "volleyball", "rugby"} {
		if strings.Contains(s, w) {
			return w
		}
	}
	return ""
}

// siblingSeries are tried when a listing's own series has no match.
var siblingSeries = map[string][]string{"NCAAF": {"NCAAB"}, "NCAAB": {"NCAAF"}}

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
	// A slot prefix that names no known series ("Flo Hockey 007:", a
	// streaming service's slots) leaves the league open: try every
	// scheduled team game of that sport (all of them if no sport is named),
	// a little less sure.
	q, open := p, false
	if p.Series != "" && len(pool) == 0 && p.Home != "" && p.Away != "" {
		q.Series, open = "", true
		sport := sportWord(p.Series)
		pool = nil
		for _, c := range m.all {
			if c.Source != sports.SourceProvider && (sport == "" || strings.Contains(strings.ToLower(c.Sport), sport)) {
				pool = append(pool, c)
			}
		}
	}
	var out []Match
	for _, c := range pool {
		conf, reason := m.score(q, c)
		if open {
			conf *= 0.95
			reason = "found in " + c.LeagueName + ": " + reason
		}
		if conf <= 0 {
			continue
		}
		if c.Source == sports.SourceProvider {
			conf *= 0.95 // a real schedule wins ties over names
		}
		out = append(out, Match{EventID: c.ID, EventName: c.Name, LeagueName: c.LeagueName, StartAt: c.Start,
			Confidence: math.Round(math.Min(conf, 0.99)*100) / 100, Reason: reason, cand: c})
	}
	if len(out) == 0 && p.Home != "" && p.Away != "" {
		// Providers mislabel college games ("NCAAF 58: A at B" in
		// basketball season): try the sibling series, a little less sure.
		for _, sib := range siblingSeries[p.Series] {
			q := p
			q.Series = sib
			for _, c := range m.bySeries[sib] {
				conf, reason := m.score(q, c)
				if conf <= 0 {
					continue
				}
				if c.Source == sports.SourceProvider {
					conf *= 0.95
				}
				conf *= 0.95
				out = append(out, Match{EventID: c.ID, EventName: c.Name, LeagueName: c.LeagueName, StartAt: c.Start,
					Confidence: math.Round(math.Min(conf, 0.99)*100) / 100,
					Reason:     "listed as " + p.Series + ", found in " + c.LeagueName + ": " + reason, cand: c})
			}
		}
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
	if p.TimeOnly {
		// A clock time without a date: same time of day, from games that
		// started up to 12 hours ago (an 8 PM game seen after midnight)
		// to a week ahead (weekly listings name Sunday's games on Tuesday).
		back := max(duration(c)+time.Hour, timeOnlyBack)
		if c.Start.Before(m.now.Add(-back)) || c.Start.After(m.now.Add(max(noTimeAhead, 7*24*time.Hour))) {
			return 0, "", false
		}
		d %= 24 * time.Hour
		d = min(d, 24*time.Hour-d)
	}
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
		h2, a2 := c.Home.score(p.Away), c.Away.score(p.Home)
		swapped := false
		if math.Min(h2, a2) > math.Min(hs, as) {
			hs, as, swapped = h2, a2, true
		}
		if hs < 0.6 || as < 0.6 {
			return m.oneSided(p, c, math.Max(hs, h2), math.Max(as, a2))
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
		case p.Meeting != "" && (sports.MeetingKey(p.Meeting) == c.meetingKey ||
			strings.ReplaceAll(sports.MeetingKey(p.Meeting), " ", "") == strings.ReplaceAll(c.meetingKey, " ", "")):
			// "Bio Bio" and "Biobío" spell one place.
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
	case p.Home == "" && p.Away == "" && p.Slotted && !p.Motorsport && c.Home != nil && c.Away != nil:
		return m.unsplit(p, c)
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

// unsplit scores a team slot's title that names two teams without "vs" or
// "at" ("NBA 2: Warriors Timberwolves"), trying every split of its words.
func (m *matcher) unsplit(p sports.ParsedName, c *candidate) (float64, string) {
	words := strings.Fields(sports.Normalize(p.Title))
	if len(words) < 2 || len(words) > 6 {
		return 0, ""
	}
	best := 0.0
	for i := 1; i < len(words); i++ {
		l, r := strings.Join(words[:i], " "), strings.Join(words[i:], " ")
		hs, as := c.Home.fit(l), c.Away.fit(r)
		if h2, a2 := c.Home.fit(r), c.Away.fit(l); math.Min(h2, a2) > math.Min(hs, as) {
			hs, as = h2, a2
		}
		if hs >= 0.6 && as >= 0.6 {
			best = math.Max(best, (hs+as)/2)
		}
	}
	if best == 0 {
		return 0, ""
	}
	tf, treason, ok := m.timeFit(p, c, 18*time.Hour, 3*24*time.Hour)
	if !ok {
		return 0, ""
	}
	return best * tf, "both teams named without \"vs\", " + treason
}

// fit is score with room for one typo in a one-word name.
func (t *team) fit(name string) float64 {
	if s := t.score(name); s > 0 {
		return s
	}
	return t.typo(name)
}

// typo accepts a one-word name of 6+ letters that is one edit away from
// one of the team's words ("Worriors" for Warriors), at 0.7. Shorter words
// are too alike ("Kings", "Wings") to guess at.
func (t *team) typo(name string) float64 {
	n := sports.Normalize(name)
	if t == nil || strings.Contains(n, " ") || len(n) < 6 {
		return 0
	}
	for _, w := range t.all {
		if len(w) >= 6 && oneEdit(n, w) {
			return 0.7
		}
	}
	return 0
}

// oneEdit reports whether a and b differ by exactly one substitution,
// insertion or deletion.
func oneEdit(a, b string) bool {
	if a == b {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) == len(b) {
		return a[i+1:] == b[i+1:]
	}
	return a[i:] == b[i+1:]
}

// oneSided accepts a team game where only one side is a scheduled team,
// for opponents the schedule doesn't know (ESPN lists a Division I team's
// game against a small college under a name the stream spells differently,
// or not at all). It needs a strong match on one team and a dated start
// within the hour: a team can't play two games at once.
func (m *matcher) oneSided(p sports.ParsedName, c *candidate, hs, as float64) (float64, string) {
	best := math.Max(hs, as)
	if best < 0.8 || p.Start == nil || p.TimeOnly || p.DateOnly {
		return 0, ""
	}
	if d := absDur(p.Start.Sub(c.Start)); d > time.Hour {
		return 0, ""
	}
	known := c.Home // hs is c.Home's best score, as c.Away's
	if as > hs {
		known = c.Away
	}
	return (1 + best) / 2 * 0.95, "one team matches (" + known.Name + "), same start time"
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

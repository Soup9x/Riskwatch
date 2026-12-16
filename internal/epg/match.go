package epg

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Confidence of each kind of match. Auto matching applies a match only when
// its confidence reaches the match threshold setting.
const (
	confTvgID        = 1.0
	confStreamTvgID  = 0.97
	confName         = 0.92
	confStreamName   = 0.88
	confFuzzyMax     = 0.85
	minFuzzyDice     = 0.5
	maxPosting       = 2000
	maxSuggestions   = 8
	defaultThreshold = 0.75
)

const countries = `(?:us|usa|uk|gb|ca|au|nz|ie|de|fr|es|it|nl|be|pt|br|mx|ar|in|za|se|no|dk|fi|pl|tr|gr|ro|hu|cz|ch|at|latam|eu)`

var (
	// countryPrefix strips "US:", "UK |", "[CA]", "(AU) -" and similar from
	// the start of a name.
	countryPrefix = regexp.MustCompile(`^\s*(?:[\[(]\s*` + countries + `\s*[\])]\s*[:|\-]*|` + countries + `\s*[:|\-]+)\s*`)
	// qualityTags are dropped anywhere in a name.
	qualityTags = regexp.MustCompile(`\b(?:uhd|fhd|hd|sd|hq|lq|hevc|h\.?26[45]|[48]k|1080[pi]|720p|2160p|\d{2,3}\s?fps|hdr|backup|raw)\b`)
	// timeshift keeps "+1" distinct from the live channel.
	timeshift = regexp.MustCompile(`\+\s*(\d+)`)
	stopwords = map[string]bool{"tv": true, "the": true, "channel": true, "network": true}
)

// tokens normalises a channel name into comparable words: lower case,
// country prefixes and quality tags removed, "&" as "and", letters and digits
// split ("espn2" -> "espn", "2").
func tokens(name string) []string {
	s := strings.ToLower(name)
	s = strings.ReplaceAll(s, "&", " and ")
	s = countryPrefix.ReplaceAllString(s, " ")
	s = qualityTags.ReplaceAllString(s, " ")
	s = timeshift.ReplaceAllString(s, " plus $1 ")
	var (
		out []string
		cur []rune
		dig bool
	)
	emit := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Lm, r): // e.g. superscript "ᴴᴰ" quality marks
			emit()
		case unicode.IsDigit(r):
			if !dig {
				emit()
			}
			dig = true
			cur = append(cur, r)
		case unicode.IsLetter(r):
			if dig {
				emit()
			}
			dig = false
			cur = append(cur, r)
		default:
			emit()
		}
	}
	emit()
	return out
}

// compact is the key for exact name matching: "BBC One HD" and "BBCOne" both
// become "bbcone".
func compact(toks []string) string { return strings.Join(toks, "") }

func numbers(toks []string) string {
	var n []string
	for _, t := range toks {
		if t[0] >= '0' && t[0] <= '9' || t == "plus" {
			n = append(n, t)
		}
	}
	sort.Strings(n)
	return strings.Join(n, " ")
}

func words(toks []string) map[string]bool {
	m := make(map[string]bool, len(toks))
	for _, t := range toks {
		if !stopwords[t] {
			m[t] = true
		}
	}
	return m
}

// dice is the Sørensen–Dice coefficient of two word sets.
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

// xmltvBase turns ids like "ESPN.us" or "bbc.one.uk" into a name-like
// string ("ESPN", "bbc one").
func xmltvBase(id string) string {
	if i := strings.LastIndexByte(id, '.'); i > 0 && len(id)-i <= 4 {
		id = id[:i]
	}
	return strings.ReplaceAll(id, ".", " ")
}

// thinMatch: two names that agree only on a short word once stop words
// are dropped ("F1 TV" and "F1 Channel", "BT TV" and "BT Network") are
// different channels more often than not, so they are not a fuzzy match.
func thinMatch(a, b nameForm) bool {
	if a.key == b.key || len(a.wordSt) != len(b.wordSt) {
		return false
	}
	n := 0
	for w := range a.wordSt {
		if !b.wordSt[w] {
			return false
		}
		n += len(w)
	}
	return n <= 3 // "f"+"1": too little left to tell channels apart
}

type nameForm struct {
	raw    string
	key    string
	nums   string
	wordSt map[string]bool
}

func form(raw string) nameForm {
	t := tokens(raw)
	return nameForm{raw: raw, key: compact(t), nums: numbers(t), wordSt: words(t)}
}

type candidate struct {
	ch       GuideChannel
	priority int
	names    []nameForm
}

// matcher indexes every active guide channel of enabled sources.
type matcher struct {
	byID   map[string][]*candidate
	byKey  map[string][]*candidate
	byWord map[string][]*candidate
	all    []*candidate
	byChID map[int64]*candidate
}

func (st *Store) loadMatcher(ctx context.Context) (*matcher, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+guideChannelCols+`, s.priority`+guideChannelFrom+`
		WHERE s.enabled = ? AND e.removed_at IS NULL ORDER BY s.priority, e.source_id, e.id`, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	m := &matcher{byID: map[string][]*candidate{}, byKey: map[string][]*candidate{}, byWord: map[string][]*candidate{}, byChID: map[int64]*candidate{}}
	for rows.Next() {
		c := &candidate{}
		if err := scanGuideChannel(rowWithExtra{rows, &c.priority}, &c.ch); err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, n := range append(append([]string{c.ch.Name}, c.ch.AltNames...), xmltvBase(c.ch.XMLTVID)) {
			f := form(n)
			if f.key == "" || seen[f.key] {
				continue
			}
			seen[f.key] = true
			c.names = append(c.names, f)
			m.byKey[f.key] = append(m.byKey[f.key], c)
			for w := range f.wordSt {
				if l := m.byWord[w]; len(l) == 0 || l[len(l)-1] != c {
					m.byWord[w] = append(l, c)
				}
			}
		}
		id := strings.ToLower(c.ch.XMLTVID)
		m.byID[id] = append(m.byID[id], c)
		m.all = append(m.all, c)
		m.byChID[c.ch.ID] = c
	}
	return m, rows.Err()
}

type rowWithExtra struct {
	rows  *sql.Rows
	extra any
}

func (r rowWithExtra) Scan(dest ...any) error { return r.rows.Scan(append(dest, r.extra)...) }

// subject is a Riskwatch channel with the names and ids it can match on.
type subject struct {
	id          int64
	tvgID       string
	streamTvgID []string
	name        nameForm
	streamNames []nameForm
}

// Suggestion is a candidate guide channel for a channel.
type Suggestion struct {
	GuideChannel GuideChannel `json:"guide_channel"`
	Confidence   float64      `json:"confidence"`
	Reason       string       `json:"reason"`
}

func (m *matcher) suggest(s subject, limit int) []Suggestion {
	best := map[*candidate]Suggestion{}
	offer := func(c *candidate, conf float64, reason string) {
		if cur, ok := best[c]; ok && cur.Confidence >= conf {
			return
		}
		best[c] = Suggestion{GuideChannel: c.ch, Confidence: math.Round(conf*100) / 100, Reason: reason}
	}
	if s.tvgID != "" {
		for _, c := range m.byID[strings.ToLower(s.tvgID)] {
			offer(c, confTvgID, fmt.Sprintf("tvg-id %q matches", s.tvgID))
		}
	}
	for _, id := range s.streamTvgID {
		for _, c := range m.byID[strings.ToLower(id)] {
			offer(c, confStreamTvgID, fmt.Sprintf("stream tvg-id %q matches", id))
		}
	}
	exact := func(f nameForm, conf float64, label string) {
		if f.key == "" {
			return
		}
		for _, c := range m.byKey[f.key] {
			offer(c, conf, fmt.Sprintf("%s %q matches", label, f.raw))
		}
	}
	exact(s.name, confName, "name")
	for _, f := range s.streamNames {
		exact(f, confStreamName, "stream name")
	}

	// Fuzzy: compare against guide channels sharing at least one word.
	forms := append([]nameForm{s.name}, s.streamNames...)
	for _, f := range forms {
		pool := map[*candidate]bool{}
		var smallest []*candidate
		for w := range f.wordSt {
			l := m.byWord[w]
			if smallest == nil || len(l) < len(smallest) {
				smallest = l
			}
			if len(l) <= maxPosting {
				for _, c := range l {
					pool[c] = true
				}
			}
		}
		if len(pool) == 0 {
			for _, c := range smallest {
				pool[c] = true
			}
		}
		for c := range pool {
			for _, cf := range c.names {
				if cf.nums != f.nums {
					continue // "Sports 1" is never "Sports 2", "+1" never live
				}
				d := dice(f.wordSt, cf.wordSt)
				if d < minFuzzyDice || thinMatch(f, cf) {
					continue
				}
				offer(c, d*confFuzzyMax, fmt.Sprintf("%q is similar to %q", f.raw, cf.raw))
			}
		}
	}

	out := make([]Suggestion, 0, len(best))
	for _, sg := range best {
		out = append(out, sg)
	}
	prio := func(sg Suggestion) int { return m.byChID[sg.GuideChannel.ID].priority }
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Confidence != b.Confidence {
			return a.Confidence > b.Confidence
		}
		if (a.GuideChannel.ProgrammeCount > 0) != (b.GuideChannel.ProgrammeCount > 0) {
			return a.GuideChannel.ProgrammeCount > 0
		}
		if prio(a) != prio(b) {
			return prio(a) < prio(b)
		}
		if a.GuideChannel.ProgrammeCount != b.GuideChannel.ProgrammeCount {
			return a.GuideChannel.ProgrammeCount > b.GuideChannel.ProgrammeCount
		}
		return a.GuideChannel.ID < b.GuideChannel.ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// loadSubjects returns channels (all, or only id when id > 0) with their
// linked active streams' names and tvg-ids.
func (st *Store) loadSubjects(ctx context.Context, id int64) ([]subject, error) {
	q := `SELECT id, name, tvg_id FROM channels`
	args := []any{}
	if id > 0 {
		q += ` WHERE id = ?`
		args = append(args, id)
	} else {
		// Automatic event channels get their guide from the schedule.
		q += ` WHERE id NOT IN (SELECT channel_id FROM channel_auto WHERE kind = 'event')`
	}
	rows, err := st.db.QueryContext(ctx, q+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	var (
		out []subject
		idx = map[int64]int{}
	)
	for rows.Next() {
		var (
			s    subject
			name string
		)
		if err := rows.Scan(&s.id, &name, &s.tvgID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		s.tvgID = strings.TrimSpace(s.tvgID)
		s.name = form(name)
		idx[s.id] = len(out)
		out = append(out, s)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	q = `SELECT cs.channel_id, s.tvg_id, s.name, s.tvg_name FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
		WHERE s.removed_at IS NULL`
	if id > 0 {
		q += ` AND cs.channel_id = ?`
	}
	rows, err = st.db.QueryContext(ctx, q+` ORDER BY cs.channel_id, cs.priority`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			chID                 int64
			tvgID, name, tvgName string
		)
		if err := rows.Scan(&chID, &tvgID, &name, &tvgName); err != nil {
			return nil, err
		}
		i, ok := idx[chID]
		if !ok {
			continue
		}
		s := &out[i]
		if tvgID = strings.TrimSpace(tvgID); tvgID != "" && !contains(s.streamTvgID, tvgID) && len(s.streamTvgID) < 5 {
			s.streamTvgID = append(s.streamTvgID, tvgID)
		}
		for _, n := range []string{name, tvgName} {
			if f := form(n); f.key != "" && f.key != s.name.key && len(s.streamNames) < 6 && !hasKey(s.streamNames, f.key) {
				s.streamNames = append(s.streamNames, f)
			}
		}
	}
	return out, rows.Err()
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func hasKey(l []nameForm, key string) bool {
	for _, f := range l {
		if f.key == key {
			return true
		}
	}
	return false
}

// Suggestions returns the best guide channels for a channel, best first.
func (st *Store) Suggestions(ctx context.Context, channelID int64) ([]Suggestion, error) {
	subs, err := st.loadSubjects(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, ErrNotFound
	}
	m, err := st.loadMatcher(ctx)
	if err != nil {
		return nil, err
	}
	return m.suggest(subs[0], maxSuggestions), nil
}

// MatchResult summarises an auto-match run.
type MatchResult struct {
	Matched   int `json:"matched"`
	Unmatched int `json:"unmatched"`
	Changed   int `json:"changed"`
	Manual    int `json:"manual"`
}

type mapping struct {
	mode       string
	epgID      sql.NullInt64
	confidence float64
	reason     string
}

// AutoMatch matches every channel in auto mode to its best guide channel.
// Channels with a manual, dummy or none setting are left alone.
func (st *Store) AutoMatch(ctx context.Context) (MatchResult, error) { return st.autoMatch(ctx, 0) }

// autoMatch matches one channel, or all when channelID is 0.
func (st *Store) autoMatch(ctx context.Context, channelID int64) (MatchResult, error) {
	var res MatchResult
	set, err := st.Settings(ctx)
	if err != nil {
		return res, err
	}
	subs, err := st.loadSubjects(ctx, channelID)
	if err != nil {
		return res, err
	}
	m, err := st.loadMatcher(ctx)
	if err != nil {
		return res, err
	}
	current := map[int64]mapping{}
	rows, err := st.db.QueryContext(ctx, `SELECT channel_id, mode, epg_channel_id, confidence, reason FROM channel_epg`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var (
			id int64
			mp mapping
		)
		if err := rows.Scan(&id, &mp.mode, &mp.epgID, &mp.confidence, &mp.reason); err != nil {
			_ = rows.Close()
			return res, err
		}
		current[id] = mp
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}

	type change struct {
		id int64
		mp mapping
	}
	var changes []change
	for _, s := range subs {
		cur, has := current[s.id]
		if has && cur.mode != "auto" {
			res.Manual++
			continue
		}
		next := mapping{mode: "auto"}
		if sg := m.suggest(s, 1); len(sg) > 0 {
			next.confidence, next.reason = sg[0].Confidence, sg[0].Reason
			if sg[0].Confidence >= set.MatchThreshold {
				next.epgID = sql.NullInt64{Int64: sg[0].GuideChannel.ID, Valid: true}
			} else {
				next.reason = fmt.Sprintf("best guess %s (%d%%) is below the %d%% threshold: %s",
					sg[0].GuideChannel.Name, int(sg[0].Confidence*100), int(set.MatchThreshold*100), sg[0].Reason)
			}
		}
		if next.epgID.Valid {
			res.Matched++
		} else {
			res.Unmatched++
		}
		if has && cur == next {
			continue
		}
		changes = append(changes, change{s.id, next})
	}
	if len(changes) == 0 {
		return res, nil
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	ups, err := tx.PrepareContext(ctx, `INSERT INTO channel_epg (channel_id, mode, epg_channel_id, confidence, reason, updated_at)
		SELECT ?, 'auto', ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM channels WHERE id = ?)
		ON CONFLICT (channel_id) DO UPDATE SET epg_channel_id = excluded.epg_channel_id, confidence = excluded.confidence,
			reason = excluded.reason, updated_at = excluded.updated_at
		WHERE channel_epg.mode = 'auto'`)
	if err != nil {
		return res, err
	}
	defer func() { _ = ups.Close() }()
	now := st.now().UTC()
	for _, c := range changes {
		if _, err := ups.ExecContext(ctx, c.id, c.mp.epgID, c.mp.confidence, c.mp.reason, now, c.id); err != nil {
			return res, err
		}
	}
	res.Changed = len(changes)
	return res, tx.Commit()
}

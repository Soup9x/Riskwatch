package sports

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/search"
	"github.com/Soup9x/Riskwatch/internal/slate"
)

// Channel kinds in "where to watch".
const (
	// WatchEvent is an automatic event channel made for this event (M5).
	WatchEvent = "event"
	// WatchGuide is a channel whose guide shows the event.
	WatchGuide = "guide"
)

// WatchChannel is a channel that carries an event.
type WatchChannel struct {
	ChannelID int64  `json:"channel_id"`
	Name      string `json:"name"`
	Number    *int   `json:"number"`
	LogoURL   string `json:"logo_url"`
	Kind      string `json:"kind"`
	// Feed is the event channel's feed label (empty for the main one).
	Feed string `json:"feed"`
	// Programme is the guide title the channel shows (guide channels).
	Programme string `json:"programme"`
	// ActiveFrom and ActiveUntil bound when an event channel is listed in
	// client playlists. The browser player can play it any time.
	ActiveFrom  *time.Time `json:"active_from"`
	ActiveUntil *time.Time `json:"active_until"`
	// Waiting: every stream of the event channel shows the provider's
	// waiting screen ("waiting for the live signal") right now.
	Waiting bool `json:"waiting"`
}

// Limits for where-to-watch lookups.
const (
	// MaxGuideWindow bounds the span of events whose guide channels are
	// looked up in one call; longer lists only get event channels.
	MaxGuideWindow = 4 * 24 * time.Hour
	// maxGuideChannels per event.
	maxGuideChannels = 8
	// guideLead: a programme may start this long before the event (a
	// pre-game show that runs into it).
	guideLead = 90 * time.Minute
)

// WhereToWatch fills in each event's Channels: automatic event channels
// linked to it, and, when withGuide is set and the events span at most
// MaxGuideWindow, enabled channels whose guide shows a programme naming the
// event around its start. Only enabled channels with at least one stream
// are listed.
func (st *Store) WhereToWatch(ctx context.Context, list []Event, withGuide bool) error {
	if len(list) == 0 {
		return nil
	}
	idx := map[int64]int{}
	ids := make([]any, 0, len(list))
	for i := range list {
		list[i].Channels = []WatchChannel{}
		idx[list[i].ID] = i
		ids = append(ids, list[i].ID)
	}
	for len(ids) > 0 {
		batch := ids[:min(len(ids), 400)]
		ids = ids[len(batch):]
		in := `(?` + strings.Repeat(", ?", len(batch)-1) + `)`
		//nolint:gosec // G202: only fixed SQL and "?" placeholders are joined in
		query := `SELECT ca.event_id, c.id, c.name, c.number, c.logo_url, ca.feed, ca.active_from, ca.active_until,
			` + slate.ChannelWaitingSQL("c.id") + `
			FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id
			WHERE ca.kind = 'event' AND ca.event_id IN ` + in + ` AND c.enabled = ?
			AND EXISTS (SELECT 1 FROM channel_streams cs WHERE cs.channel_id = c.id)
			ORDER BY ca.event_id, ca.feed, c.number, c.id`
		rows, err := st.db.QueryContext(ctx, query, append(append([]any{st.now().UTC()}, batch...), true)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				eventID     int64
				c           WatchChannel
				num         sql.NullInt64
				from, until sql.NullTime
			)
			if err := rows.Scan(&eventID, &c.ChannelID, &c.Name, &num, &c.LogoURL, &c.Feed, &from, &until, &c.Waiting); err != nil {
				_ = rows.Close()
				return err
			}
			c.Kind = WatchEvent
			c.Number = intPtr(num)
			c.ActiveFrom, c.ActiveUntil = timePtr(from), timePtr(until)
			i := idx[eventID]
			list[i].Channels = append(list[i].Channels, c)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if !withGuide {
		return nil
	}
	return st.guideChannels(ctx, list)
}

type guideRow struct {
	ch          WatchChannel
	title       string
	start, stop time.Time
}

// guideChannels adds channels whose guide shows each event. One query
// reads the programmes of every mapped channel around the events, using
// the (channel, start) index; matching titles to events happens here.
func (st *Store) guideChannels(ctx context.Context, list []Event) error {
	from, to := list[0].StartAt, list[0].EstimatedEnd
	for _, e := range list {
		if e.TimeTBD {
			continue
		}
		if e.StartAt.Before(from) {
			from = e.StartAt
		}
		if e.EstimatedEnd.After(to) {
			to = e.EstimatedEnd
		}
	}
	if to.Sub(from) > MaxGuideWindow {
		return nil
	}
	rows, err := st.db.QueryContext(ctx, `SELECT c.id, c.name, c.number, c.logo_url, p.title, p.sub_title,
		p.start_at, p.stop_at, COALESCE(ce.shift_minutes, 0)
		FROM channel_epg ce JOIN channels c ON c.id = ce.channel_id
		JOIN epg_programmes p ON p.epg_channel_id = ce.epg_channel_id
		JOIN epg_sources s ON s.id = p.source_id AND s.generation = p.generation
		WHERE ce.mode IN ('auto', 'manual') AND c.enabled = ? AND s.enabled = ?
		AND p.start_at >= ? AND p.start_at < ?
		AND EXISTS (SELECT 1 FROM channel_streams cs WHERE cs.channel_id = c.id)
		AND NOT EXISTS (SELECT 1 FROM channel_auto ca WHERE ca.channel_id = c.id AND ca.kind = 'event')
		ORDER BY c.number, c.id, p.start_at`, true, true, from.Add(-guideLead-6*time.Hour).UTC(), to.UTC())
	if err != nil {
		return err
	}
	var progs []guideRow
	for rows.Next() {
		var (
			g     guideRow
			num   sql.NullInt64
			sub   string
			shift int
		)
		if err := rows.Scan(&g.ch.ChannelID, &g.ch.Name, &num, &g.ch.LogoURL, &g.title, &sub, &g.start, &g.stop,
			&shift); err != nil {
			_ = rows.Close()
			return err
		}
		g.ch.Kind = WatchGuide
		g.ch.Number = intPtr(num)
		d := time.Duration(shift) * time.Minute
		g.start, g.stop = g.start.Add(d).UTC(), g.stop.Add(d).UTC()
		if sub != "" {
			g.title += ": " + sub
		}
		g.ch.Programme = g.title
		progs = append(progs, g)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range list {
		e := &list[i]
		if e.TimeTBD {
			continue
		}
		m := newEventMatcher(*e)
		seen := map[int64]bool{}
		for _, c := range e.Channels {
			seen[c.ChannelID] = true
		}
		n := 0
		for _, g := range progs {
			if n >= maxGuideChannels {
				break
			}
			if seen[g.ch.ChannelID] || !overlaps(g, *e) || !m.matches(g.title) {
				continue
			}
			seen[g.ch.ChannelID] = true
			e.Channels = append(e.Channels, g.ch)
			n++
		}
	}
	return nil
}

// overlaps: the programme starts no earlier than guideLead before the event
// and is still on 10 minutes after the event starts, or starts during it.
func overlaps(g guideRow, e Event) bool {
	if g.start.Before(e.StartAt.Add(-guideLead)) {
		// A long block that began earlier still counts if it covers the start.
		return !g.start.After(e.StartAt) && g.stop.After(e.StartAt.Add(10*time.Minute)) &&
			g.stop.Sub(g.start) <= 6*time.Hour
	}
	return g.start.Before(e.EstimatedEnd) && g.stop.After(e.StartAt.Add(10*time.Minute))
}

// eventMatcher decides whether a programme title names an event.
type eventMatcher struct {
	teams   [][][]string // per team: alternative names, each as words
	series  string
	session Session
	words   []string // other events: words of the name that must appear
}

// minor words that don't identify an event.
var minorWords = map[string]bool{"the": true, "a": true, "of": true, "vs": true, "v": true, "at": true,
	"and": true, "in": true, "de": true, "live": true}

func newEventMatcher(e Event) eventMatcher {
	var m eventMatcher
	switch {
	case e.Home != nil && e.Away != nil:
		for _, t := range []*TeamRef{e.Home, e.Away} {
			var alts [][]string
			for _, n := range []string{t.Name, t.ShortName} {
				if w := search.Tokens(n); len(w) > 1 || len(w) == 1 && len(w[0]) >= 3 {
					alts = append(alts, w)
				}
			}
			m.teams = append(m.teams, alts)
		}
	case e.Kind == KindMotorsport || e.Session != SessionNone:
		m.series = SeriesOf(e.LeagueName + " " + e.LeagueAbbreviation + " " + e.Name)
		m.session = e.Session
	default:
		name := e.ShortName
		if name == "" {
			name = e.Name
		}
		for _, w := range search.Tokens(name) {
			if !minorWords[w] && len(w) > 1 {
				m.words = append(m.words, w)
			}
		}
	}
	return m
}

func (m eventMatcher) matches(title string) bool {
	words := search.Tokens(title)
	switch {
	case len(m.teams) == 2:
		for _, alts := range m.teams {
			if !slices.ContainsFunc(alts, func(p []string) bool { return hasPhrase(words, p) }) {
				return false
			}
		}
		return true
	case m.series != "":
		if SeriesOf(title) != m.series {
			return false
		}
		// A title without a session (a whole-day block) still counts.
		s := ParseSession(title)
		return s == SessionNone || m.session == SessionNone || s == m.session
	case len(m.words) > 0:
		for _, w := range m.words {
			if !slices.Contains(words, w) {
				return false
			}
		}
		return true
	}
	return false
}

// hasPhrase reports whether phrase appears in words as consecutive words.
func hasPhrase(words, phrase []string) bool {
	if len(phrase) == 0 {
		return false
	}
	for i := 0; i+len(phrase) <= len(words); i++ {
		if slices.Equal(words[i:i+len(phrase)], phrase) {
			return true
		}
	}
	return false
}

func intPtr(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

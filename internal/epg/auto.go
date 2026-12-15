package epg

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"time"
)

// NameMatcher matches provider streams to guide channels with the same
// rules as channel auto-matching. Automatic channels (M5) use it to decide
// which streams are the same channel and what that channel is called.
type NameMatcher struct {
	m         *matcher
	threshold float64
}

// NewNameMatcher indexes the active guide channels of enabled sources.
func (st *Store) NewNameMatcher(ctx context.Context) (*NameMatcher, error) {
	set, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	m, err := st.loadMatcher(ctx)
	if err != nil {
		return nil, err
	}
	return &NameMatcher{m: m, threshold: set.MatchThreshold}, nil
}

// Empty reports whether there are no guide channels to match.
func (nm *NameMatcher) Empty() bool { return nm == nil || nm.m == nil || len(nm.m.all) == 0 }

// Best returns the best guide channel for a stream with this tvg-id and
// names (the first is treated as the channel name), if its confidence
// reaches the match threshold.
func (nm *NameMatcher) Best(tvgID string, names ...string) (Suggestion, bool) {
	if nm == nil || nm.m == nil || len(nm.m.all) == 0 {
		return Suggestion{}, false
	}
	s := subject{}
	if tvgID != "" {
		s.streamTvgID = []string{tvgID}
	}
	for i, n := range names {
		if strings.TrimSpace(n) == "" {
			continue
		}
		if i == 0 {
			s.name = form(n)
		} else {
			s.streamNames = append(s.streamNames, form(n))
		}
	}
	sg := nm.m.suggest(s, 1)
	if len(sg) == 0 || sg[0].Confidence < nm.threshold {
		return Suggestion{}, false
	}
	return sg[0], true
}

// NameKey is the comparable form of a channel name used for exact matching:
// lower case, country prefixes and quality tags dropped, punctuation and
// spaces removed ("UK: Sky Sports F1 HD" -> "skysportsf1").
func NameKey(name string) string { return compact(tokens(name)) }

// countryPrefixAnyCase is countryPrefix for names that aren't lower-cased.
var countryPrefixAnyCase = regexp.MustCompile(`(?i)` + countryPrefix.String())

// StripCountry removes a country prefix ("US:", "[UK]", "(CA) -") from a
// display name, keeping its case.
func StripCountry(name string) string { return countryPrefixAnyCase.ReplaceAllString(name, "") }

// NowPlaying returns the titles of what the guide channels with these
// XMLTV ids (any enabled source) show between from and to, for reading
// event details from the guide when a stream name has none.
func (st *Store) NowPlaying(ctx context.Context, xmltvID string, from, to time.Time) ([]string, error) {
	if xmltvID == "" {
		return nil, nil
	}
	rows, err := st.db.QueryContext(ctx, `SELECT p.title, p.sub_title FROM epg_programmes p
		JOIN epg_sources s ON s.id = p.source_id AND s.generation = p.generation
		JOIN epg_channels e ON e.id = p.epg_channel_id
		WHERE LOWER(e.xmltv_id) = ? AND e.removed_at IS NULL AND s.enabled = ? AND p.stop_at > ? AND p.start_at < ?
		ORDER BY s.priority, p.start_at LIMIT 5`, strings.ToLower(xmltvID), true, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var t, sub string
		if err := rows.Scan(&t, &sub); err != nil {
			return nil, err
		}
		if sub != "" {
			t += ": " + sub
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func nullTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

// eventProgrammes is the guide of an automatic event channel within
// [from, to): a "starting soon" block from when the channel appears, the
// event itself, and an "ended" block until the channel goes away.
func eventProgrammes(ev *EventGuide, from, to time.Time) []Programme {
	out := []Programme{}
	if ev == nil || ev.StartsAt == nil {
		return out
	}
	start := *ev.StartsAt
	end := start.Add(3 * time.Hour)
	if ev.EndsAt != nil && ev.EndsAt.After(start) {
		end = *ev.EndsAt
	}
	cats := []string{}
	if ev.Category != "" {
		cats = append(cats, ev.Category)
	}
	add := func(a, b time.Time, title, desc string, live bool) {
		if !b.After(a) || !b.After(from) || !a.Before(to) {
			return
		}
		out = append(out, Programme{Start: a, Stop: b, Title: title, Description: desc, Categories: cats, Live: live})
	}
	if ev.ActiveFrom != nil && ev.ActiveFrom.Before(start) {
		add(*ev.ActiveFrom, start, "Starting soon: "+ev.Title, ev.Description, false)
	}
	add(start, end, ev.Title, ev.Description, true)
	if ev.ActiveUntil != nil && ev.ActiveUntil.After(end) {
		add(end, *ev.ActiveUntil, "Ended: "+ev.Title, "", false)
	}
	return out
}

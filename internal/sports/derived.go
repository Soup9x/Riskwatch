package sports

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Derived builds a schedule from the user's own provider streams: event
// streams whose names carry a start time, such as
// "(F1TV 13) | 0001 Sample GP F1 Race (2026 12 06 08:00:00)". Streams for the
// same session or game (main feed, onboard cameras, other broadcasters) are
// grouped into one event and linked to it. Placeholder slots (2098 dates,
// empty "F1 01:" names) and names without a time are skipped.
type Derived struct {
	DB  *sql.DB
	Now func() time.Time
}

// Fetch implements ScheduleProvider.
func (d *Derived) Fetch(ctx context.Context, l League, from, to time.Time) (Schedule, error) {
	sch := Schedule{From: from, To: to}
	loc, err := time.LoadLocation(l.TimeZone)
	if err != nil || l.TimeZone == "" {
		loc = time.UTC
	}
	groupRe, err := regexp.Compile("(?i)" + l.GroupFilter)
	if err != nil {
		return sch, invalid("group_filter: %v", err)
	}
	nameRe, err := regexp.Compile("(?i)" + l.NameFilter)
	if err != nil {
		return sch, invalid("name_filter: %v", err)
	}
	q := `SELECT s.id, s.name, s.group_title FROM streams s JOIN providers p ON p.id = s.provider_id
		WHERE s.removed_at IS NULL AND p.enabled = ?`
	args := []any{true}
	if l.ProviderID != nil {
		q += ` AND s.provider_id = ?`
		args = append(args, *l.ProviderID)
	}
	rows, err := d.DB.QueryContext(ctx, q+` ORDER BY s.id`, args...)
	if err != nil {
		return sch, err
	}
	defer func() { _ = rows.Close() }()

	now := d.Now()
	byKey := map[string]int{}
	teams := map[string]bool{}
	for rows.Next() {
		var (
			id          int64
			name, group string
		)
		if err := rows.Scan(&id, &name, &group); err != nil {
			return sch, err
		}
		if (l.GroupFilter != "" && !groupRe.MatchString(group)) || (l.NameFilter != "" && !nameRe.MatchString(name)) {
			continue
		}
		p := ParseName(name, loc, now)
		if p.Placeholder || p.Start == nil || p.Title == "" {
			sch.Skipped++
			continue
		}
		// A listing left up from an older game ("(11.21 1:00 PM ET)" in
		// December) or dated past the window isn't this schedule's.
		if p.Start.Before(from.Add(-12*time.Hour)) || p.Start.After(to) {
			sch.Skipped++
			continue
		}
		ev, key := derivedEvent(p, loc)
		link := EventStreamData{StreamID: id, Feed: p.Feed}
		if i, ok := byKey[key]; ok {
			e := &sch.Events[i]
			// Feeds of one session can start at different times (a
			// build-up show first); the event starts with the earliest.
			if ev.Start.Before(e.Start) {
				e.Start = ev.Start
			}
			e.Streams = append(e.Streams, link)
			continue
		}
		ev.Streams = []EventStreamData{link}
		byKey[key] = len(sch.Events)
		sch.Events = append(sch.Events, ev)
		for _, t := range []*TeamData{ev.Home, ev.Away} {
			if t != nil && !teams[t.ExtID] {
				teams[t.ExtID] = true
				sch.Teams = append(sch.Teams, *t)
			}
		}
	}
	return sch, rows.Err()
}

// derivedEvent turns a parsed name into an event and its grouping key.
func derivedEvent(p ParsedName, loc *time.Location) (EventData, string) {
	day := p.Start.In(loc).Format("2006-01-02")
	ev := EventData{Name: p.Title, ShortName: p.Series, Start: *p.Start, TimeTBD: p.DateOnly, Status: StatusScheduled,
		Session: p.Session}
	var key string
	switch {
	case p.Motorsport && p.Meeting != "":
		// F1 meetings are "X Grand Prix"; other series are named by place,
		// so the series goes in front ("F2 Sample Bay").
		ev.Meeting = p.Meeting
		if p.Series != "F1" {
			ev.Meeting = p.Series + " " + p.Meeting
		}
		ev.MeetingExtID = "m:" + Normalize(p.Series) + ":" + MeetingKey(p.Meeting)
		ev.Name = ev.Meeting
		if p.Session != SessionNone {
			ev.Name += " - " + p.Session.Label()
			key = fmt.Sprintf("s:%s|%s|%s|%s", Normalize(p.Series), MeetingKey(p.Meeting), p.Session, day)
		} else {
			key = fmt.Sprintf("s:%s|%s|%s|%s", Normalize(p.Series), MeetingKey(p.Meeting), Normalize(p.Title), day)
		}
	case p.Home != "" && p.Away != "":
		ev.Home = &TeamData{ExtID: "n:" + Normalize(p.Home), Name: p.Home}
		ev.Away = &TeamData{ExtID: "n:" + Normalize(p.Away), Name: p.Away}
		key = fmt.Sprintf("g:%s|%s|%s|%s", Normalize(p.Series), TeamKey(p.Home), TeamKey(p.Away), day)
	default:
		key = fmt.Sprintf("o:%s|%s", Normalize(p.Title), p.Start.UTC().Format("2006-01-02T15:04"))
	}
	ev.ExtID = key
	return ev, key
}

// NamePreview is one stream name and what Riskwatch reads from it.
type NamePreview struct {
	StreamID int64      `json:"stream_id,omitempty"`
	Name     string     `json:"name"`
	Group    string     `json:"group,omitempty"`
	Parsed   ParsedName `json:"parsed"`
	// Event is the event name the stream would be grouped under, empty
	// when the name is skipped (placeholder or no start time).
	Event string `json:"event"`
}

// PreviewNames parses names in time zone tz.
func PreviewNames(names []string, tz string, now time.Time) ([]NamePreview, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, invalid("time_zone %q is not a known IANA zone", tz)
	}
	out := make([]NamePreview, 0, len(names))
	for _, n := range names {
		out = append(out, preview(NamePreview{Name: n}, loc, now))
	}
	return out, nil
}

// PreviewLeague parses the streams a provider league reads, up to limit.
func (d *Derived) PreviewLeague(ctx context.Context, l League, limit int) ([]NamePreview, error) {
	if l.Source != SourceProvider {
		return nil, invalid("only provider leagues read stream names")
	}
	loc, err := time.LoadLocation(l.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	groupRe, nameRe := regexp.MustCompile("(?i)"+l.GroupFilter), regexp.MustCompile("(?i)"+l.NameFilter)
	q := `SELECT s.id, s.name, s.group_title FROM streams s WHERE s.removed_at IS NULL`
	var args []any
	if l.ProviderID != nil {
		q += ` AND s.provider_id = ?`
		args = append(args, *l.ProviderID)
	}
	rows, err := d.DB.QueryContext(ctx, q+` ORDER BY s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	now := d.Now()
	out := []NamePreview{}
	for rows.Next() && len(out) < limit {
		var p NamePreview
		if err := rows.Scan(&p.StreamID, &p.Name, &p.Group); err != nil {
			return nil, err
		}
		if (l.GroupFilter != "" && !groupRe.MatchString(p.Group)) || (l.NameFilter != "" && !nameRe.MatchString(p.Name)) {
			continue
		}
		out = append(out, preview(p, loc, now))
	}
	return out, rows.Err()
}

func preview(p NamePreview, loc *time.Location, now time.Time) NamePreview {
	p.Parsed = ParseName(p.Name, loc, now)
	if !p.Parsed.Placeholder && p.Parsed.Start != nil && p.Parsed.Title != "" {
		ev, _ := derivedEvent(p.Parsed, loc)
		p.Event = ev.Name
	}
	return p
}

// clubWords are football club markers that providers and schedules add or
// leave out at will ("Arsenal FC", "Hull City AFC", "AFC Bournemouth"), and
// "and", which is "&" in some names ("Brighton and Hove Albion").
var clubWords = map[string]bool{"fc": true, "afc": true, "cf": true, "and": true}

// TeamKey is a normalized team name without clubWords (unless nothing else
// is left), so "Liverpool" and "Liverpool FC" are the same team, and so are
// "Brighton & Hove Albion" and "Brighton and Hove Albion".
func TeamKey(name string) string {
	n := Normalize(name)
	words := strings.Fields(n)
	out := words[:0:0]
	for _, w := range words {
		if !clubWords[w] {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return n
	}
	return strings.Join(out, " ")
}

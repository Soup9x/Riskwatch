package sports

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ICalOptions shape a calendar feed.
type ICalOptions struct {
	Name string
	// SpoilerFree leaves out scores and final results.
	SpoilerFree bool
	Now         time.Time
}

// Title is how an event is named in calendars and alerts: the meeting and
// session for motorsport, "Away at Home" for games from a schedule source,
// else the event name (provider names keep their own wording).
func (e Event) Title() string {
	switch {
	case e.Meeting != "" && e.SessionLabel != "":
		return e.Meeting + " - " + e.SessionLabel
	case e.Home != nil && e.Away != nil && e.Source != SourceProvider:
		return e.Away.Name + " at " + e.Home.Name
	}
	return e.Name
}

// WriteICal writes events as an iCalendar (RFC 5545) feed that calendar
// apps can subscribe to. Events whose time is not known yet are all-day
// entries on their day (UTC).
func WriteICal(w io.Writer, events []Event, o ICalOptions) error {
	bw := bufio.NewWriter(w)
	line := func(name, value string) { writeFolded(bw, name+":"+value) }
	raw := func(s string) { writeFolded(bw, s) }
	stamp := o.Now.UTC().Format("20060102T150405Z")
	raw("BEGIN:VCALENDAR")
	line("VERSION", "2.0")
	line("PRODID", "-//Riskwatch//Sports//EN")
	line("CALSCALE", "GREGORIAN")
	line("METHOD", "PUBLISH")
	if o.Name != "" {
		line("X-WR-CALNAME", icalText(o.Name))
	}
	line("REFRESH-INTERVAL;VALUE=DURATION", "PT1H")
	line("X-PUBLISHED-TTL", "PT1H")
	for _, e := range events {
		raw("BEGIN:VEVENT")
		line("UID", "riskwatch-event-"+strconv.FormatInt(e.ID, 10)+"@riskwatch")
		line("DTSTAMP", stamp)
		if e.TimeTBD {
			day := e.StartAt.UTC()
			line("DTSTART;VALUE=DATE", day.Format("20060102"))
			line("DTEND;VALUE=DATE", day.AddDate(0, 0, 1).Format("20060102"))
		} else {
			line("DTSTART", e.StartAt.UTC().Format("20060102T150405Z"))
			line("DTEND", e.EstimatedEnd.UTC().Format("20060102T150405Z"))
		}
		summary := e.Title()
		if e.TimeTBD {
			summary += " (time TBD)"
		}
		line("SUMMARY", icalText(summary))
		if loc := joinNonEmpty(", ", e.Venue, e.City, e.Country); loc != "" {
			line("LOCATION", icalText(loc))
		}
		line("DESCRIPTION", icalText(icalDescription(e, o.SpoilerFree)))
		line("CATEGORIES", icalText(joinNonEmpty(",", e.LeagueAbbreviation, e.Sport)))
		switch e.Status {
		case StatusCanceled:
			line("STATUS", "CANCELLED")
		case StatusPostponed:
			line("STATUS", "TENTATIVE")
		default:
			line("STATUS", "CONFIRMED")
		}
		line("TRANSP", "TRANSPARENT")
		raw("END:VEVENT")
	}
	raw("END:VCALENDAR")
	return bw.Flush()
}

func icalDescription(e Event, spoilerFree bool) string {
	var b strings.Builder
	b.WriteString(e.LeagueName)
	if e.Round != "" && e.Kind == KindMotorsport {
		b.WriteString(", round " + e.Round)
	}
	switch e.Status {
	case StatusPostponed, StatusCanceled:
		b.WriteString("\n" + strings.ToUpper(e.Status[:1]) + e.Status[1:])
		if e.StatusDetail != "" && !strings.EqualFold(e.StatusDetail, e.Status) {
			b.WriteString(": " + e.StatusDetail)
		}
	case StatusFinal:
		if !spoilerFree && e.Home != nil && e.Away != nil && e.HomeScore != "" && e.AwayScore != "" {
			fmt.Fprintf(&b, "\nFinal: %s %s, %s %s", e.Away.Name, e.AwayScore, e.Home.Name, e.HomeScore)
		}
	}
	var chans []string
	for _, c := range e.Channels {
		name := c.Name
		if c.Number != nil {
			name = fmt.Sprintf("%d %s", *c.Number, c.Name)
		}
		chans = append(chans, name)
	}
	if len(chans) > 0 {
		b.WriteString("\nWatch on: " + strings.Join(chans, ", "))
	}
	return b.String()
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// icalText escapes a TEXT value.
func icalText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", "")
	return r.Replace(s)
}

// writeFolded writes one content line, folded at 75 octets without
// splitting a UTF-8 character, ending in CRLF.
func writeFolded(w *bufio.Writer, s string) {
	limit := 75
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		_, _ = w.WriteString(s[:cut] + "\r\n ")
		s = s[cut:]
		limit = 74 // the leading space counts
	}
	_, _ = w.WriteString(s + "\r\n")
}

package sports

import "time"

// SeriesOf returns the series named in text ("Formula 1" -> "F1", "NBA"),
// or "" when none is recognised. The same table ParseName uses decides.
func SeriesOf(text string) string {
	for _, d := range seriesDefs {
		if d.re.MatchString(text) {
			return d.name
		}
	}
	return ""
}

// IsMotorsport reports whether series (as SeriesOf returns it) is a
// motorsport series.
func IsMotorsport(series string) bool {
	for _, d := range seriesDefs {
		if d.name == series {
			return d.motorsport
		}
	}
	return false
}

// DeriveEvent turns a parsed stream name into the event it describes and the
// key that groups the feeds of one event, as provider leagues do.
func DeriveEvent(p ParsedName, loc *time.Location) (EventData, string) {
	if loc == nil {
		loc = time.UTC
	}
	return derivedEvent(p, loc)
}

package sports

import (
	"strings"

	"github.com/Soup9x/Riskwatch/internal/search"
)

// eventSearchFields are what an event search looks at: names, the meeting,
// the league, both teams and the session ("practice1", "sprintqualifying").
var eventSearchFields = []string{
	"LOWER(e.name) LIKE ?", "LOWER(e.short_name) LIKE ?", "LOWER(e.meeting) LIKE ?",
	"LOWER(l.name) LIKE ?", "LOWER(l.abbreviation) LIKE ?", "LOWER(l.sport) LIKE ?",
	"LOWER(REPLACE(e.session, '_', '')) LIKE ?",
	"LOWER(COALESCE(h.name, '')) LIKE ?", "LOWER(COALESCE(a.name, '')) LIKE ?",
	"LOWER(COALESCE(h.short_name, '')) LIKE ?", "LOWER(COALESCE(a.short_name, '')) LIKE ?",
	"LOWER(COALESCE(h.abbreviation, '')) LIKE ?", "LOWER(COALESCE(a.abbreviation, '')) LIKE ?",
}

// queryWords rewrites the words people type for sports into the words
// stored: session codes become the session ("fp2" -> "practice2"), "gp"
// finds Grand Prix meetings. Joining words ("vs", "at") and time words
// ("tonight") are dropped; search results list live and upcoming events
// first anyway.
var queryWords = map[string]string{
	"fp1": "practice1", "fp2": "practice2", "fp3": "practice3",
	"p1": "practice1", "p2": "practice2", "p3": "practice3",
	"quali": "qualifying", "qualy": "qualifying", "qual": "qualifying",
	"sq": "sprintqualifying", "shootout": "sprintqualifying",
	"gp": "prix",
	"vs": "", "v": "", "versus": "", "at": "", "and": "",
	"live": "", "today": "", "tonight": "", "tomorrow": "", "game": "", "match": "",
}

// Query turns a free-text query into the words an event search uses.
// A query made only of dropped words is kept as typed.
func Query(q string) string {
	var out []string
	for _, w := range search.Tokens(q) {
		r, ok := queryWords[w]
		switch {
		case !ok:
			out = append(out, w)
		case r != "":
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return q
	}
	return strings.Join(out, " ")
}

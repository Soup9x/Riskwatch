package sports

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "time/tzdata" // the distroless image has no zoneinfo
)

// ParsedName is what Riskwatch can read from a provider's stream name.
type ParsedName struct {
	// Placeholder marks an empty slot: a far-future date (providers use
	// 2098/2099 for "nothing scheduled") or a name with no title at all.
	Placeholder bool `json:"placeholder"`
	// Series is the competition, e.g. "F1", "F2", "MotoGP" or "NBA".
	Series string `json:"series"`
	// Motorsport is true when Series is a motorsport series.
	Motorsport bool `json:"motorsport"`
	// Title is the name without prefixes, slot numbers, feed or time.
	Title string `json:"title"`
	// Meeting is a motorsport race weekend, e.g. "Abu Dhabi Grand Prix".
	Meeting string  `json:"meeting"`
	Session Session `json:"session"`
	// Feed is a bracketed feed label, e.g. "Main Broadcast", "Onboard".
	Feed string `json:"feed"`
	// Home and Away are set for team games ("A vs B", "A @ B").
	Home string `json:"home"`
	Away string `json:"away"`
	// Start is the embedded start time, nil when the name has none.
	Start *time.Time `json:"start"`
	// DateOnly means the name had a date but no time of day.
	DateOnly bool `json:"date_only"`
	// TimeOnly means the name had a time of day but no date ("1pm A At B"):
	// Start is the next such time, but the game may be days later.
	TimeOnly bool `json:"time_only"`
	// Slotted means a numbered slot of a team sport's series ("NBA 2:",
	// "NFL 05 |") carries the name: whatever follows is a game listing,
	// never a linear channel, even with no time or "vs" in it.
	Slotted bool `json:"-"`
}

// ClockStart is the start a time-only listing seen at ref means: listed
// games are on now or coming up, so the first occurrence of that clock
// time in loc from 6 hours before ref. In UTC.
func ClockStart(hour, minute int, loc *time.Location, ref time.Time) time.Time {
	r := ref.In(loc)
	var t time.Time
	for dd := -1; dd <= 1; dd++ {
		t = time.Date(r.Year(), r.Month(), r.Day()+dd, hour, minute, 0, 0, loc)
		if !t.Before(ref.Add(-clockLookBack)) {
			break
		}
	}
	return t.UTC()
}

// placeholderYear: providers park empty event slots at dates like
// "2098 12 31"; anything this far ahead is not a real event.
const placeholderYear = 2090

// clockLookBack: a dateless clock time up to this long ago is taken as
// today's (a game in progress), anything earlier as tomorrow's.
const clockLookBack = 6 * time.Hour

var (
	// "(2026 12 06 08:00:00)", "2026-12-06 08:00", "2026.12.06".
	// "2026 12 16 10:30 AM EST": a 12-hour clock and a zone may follow.
	timestampRe = regexp.MustCompile(`(?i)\(?\b(\d{4})[ ./-](\d{1,2})[ ./-](\d{1,2})(?:[ T]+(\d{1,2}):(\d{2})(?::(\d{2}))?(?:\s*(am|pm)\b)?(?:\s*(et|est|edt|ct|cst|cdt|mt|mst|mdt|pt|pst|pdt|uk|gmt|bst|utc|cet|cest)\b)?)?\b\)?`)
	// A clock time at the end: "7:00 PM ET", "19:45 UK", "8pm ET".
	clockRe = regexp.MustCompile(`(?i)(?:^|[\s@,-])(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*(et|est|edt|ct|cst|cdt|mt|mst|mdt|pt|pst|pdt|uk|gmt|bst|utc|cet|cest)?\s*$`)
	// A month-name date just before the clock: "Dec 15", "15 Dec".
	monthDayRe = regexp.MustCompile(`(?i)(?:\b(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?|\b(\d{1,2})(?:st|nd|rd|th)?\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?)\s*[,-]?\s*$`)
	// A numeric month.day just before the clock: "12.20", "12/20".
	numDateRe = regexp.MustCompile(`(?:^|\s)(\d{1,2})[./](\d{1,2})\s*[,-]?\s*$`)
	// "start:2026 12 05 03:55:00 stop:2026 12 05 09:00:00" listings.
	stopStampRe = regexp.MustCompile(`(?i)\s*\b(?:stop|end)\s*:\s*\d{4}[ ./-]\d{1,2}[ ./-]\d{1,2}(?:[ T]+\d{1,2}:\d{2}(?::\d{2})?)?`)
	startWordRe = regexp.MustCompile(`(?i)\bstart\s*:\s*`)
	// A clock at the front: "05:00PM UFC 335 ... (DEC 12)".
	// An optional quality and tag ("4k", "MNF") may come before it, and a date
	// too: "4k MNF 8:15pm A At B", "12/25 8:15pm A at B".
	leadClockRe = regexp.MustCompile(`(?i)^(?:(?:4k|uhd|fhd|hd|sd)\s+)?(?:([a-z]{2,4})\s+)?(?:(\d{1,2}[./]\d{1,2}|(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+\d{1,2}(?:st|nd|rd|th)?),?\s+)?(\d{1,2}:\d{2}\s*(?:am|pm)?(?:\s*(?:et|est|edt|ct|cst|cdt|mt|mst|mdt|pt|pst|pdt|uk|gmt|bst|utc|cet|cest))?|\d{1,2}\s*(?:am|pm)(?:\s*(?:et|est|edt|ct|cst|cdt|mt|mst|mdt|pt|pst|pdt|uk|gmt|bst|utc|cet|cest))?)\s+`)
	// A slot number without a separator: "UEFA 04 Home Vs Away 5:45 PM".
	bareSlotRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+&']{1,11}(?:\s[A-Za-z]{2,3})?)\s+\d{2,3}\s+`)
	// A written date with a year, maybe a weekday and a 24-hour or am/pm
	// clock: "Sunday, 13 December 2026 14:00", "December 13, 2026 2:00 PM".
	longDateRe = regexp.MustCompile(`(?i)(?:\b(?:mon|tue|wed|thu|fri|sat|sun)[a-z]*\.?,?\s+)?(?:\b(\d{1,2})(?:st|nd|rd|th)?\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?|\b(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?),?\s+(\d{4})\b(?:,?\s+(?:at\s+)?(\d{1,2}):(\d{2})\s*(am|pm)?)?`)
	// "Title // UK Fri 11 Sep 7:50pm // ET Fri 11 Sep 2:50pm": one
	// segment per zone.
	zoneSegRe = regexp.MustCompile(`(?i)^(et|est|edt|ct|cst|cdt|mt|mst|mdt|pt|pst|pdt|uk|gmt|bst|utc|cet|cest)\s+(.*)$`)
	weekdayRe = regexp.MustCompile(`(?i)\b(?:mon|tue|tues|wed|thu|thur|thurs|fri|sat|sun)(?:day|nesday|sday|rsday|urday)?\b\.?,?`)
	// A title that is only a date: "Sunday, 20 December 2026", "12/20/2026".
	dateWordsRe = regexp.MustCompile(`(?i)\b(?:mon|tue|tues|wed|thu|thur|thurs|fri|sat|sun)(?:day|nesday|sday|rsday|urday)?\b|\b(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\b|\b\d{1,4}(?:st|nd|rd|th)?\b|\bof\b|\bthe\b`)
	// "A @ B | Home Stream | 11:00 PM ET": a feed segment and a clock
	// segment after the title.
	feedSegRe   = regexp.MustCompile(`(?i)^(?:home|away|national|local|alt(?:ernate)?|main|backup)\s+(?:stream|feed|broadcast)$`)
	clockSegRe  = regexp.MustCompile(`(?i)^\d{1,2}(?::\d{2}\s*(?:am|pm)?|\s*(?:am|pm))(?:\s*(?:et|est|edt|ct|cst|cdt|mt|mst|mdt|pt|pst|pdt|uk|gmt|bst|utc|cet|cest))?$`)
	bracketRe   = regexp.MustCompile(`\[([^\]]*)\]`)
	leadParenRe = regexp.MustCompile(`^\s*\(([^)]*)\)\s*`)
	tailParenRe = regexp.MustCompile(`\s*\(([^)]*)\)\s*$`)
	leadNumRe   = regexp.MustCompile(`^\d{1,5}\s+`)
	// A numbered slot prefix: "NBA 01:", "F1 07:", "EPL 12 -".
	slotRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+&' ]{0,24}?)\s+\d{2,3}\s*(?::|-|\||$)\s*`)
	// "NBA 5: ...": a one-digit slot, only when the prefix names a series
	// ("Sky Sports 1: Golf" stays a channel name).
	shortSlotRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+&' ]{0,24}?)\s+\d\s*:\s*`)
	// The same slot at the end: "Reds vs Blues @ Dec 12 6:30 PM :MLS 02".
	tailSlotRe = regexp.MustCompile(`(?:^|\s+):\s*([A-Za-z][A-Za-z0-9+&']{0,11})\s+\d{1,3}\s*$`)
	vsRe       = regexp.MustCompile(`(?i)\s+(?:vs\.?|v\.?|x)\s+`)
	atRe       = regexp.MustCompile(`(?i)\s+(?:@|at)\s+`)
	// A broadcaster, and maybe a local station's call sign, after a team:
	// "Baltimore Ravens @ PIT CBS WJZ", "Chiefs vs NE ESPN".
	networkTailRe = regexp.MustCompile(`\s+((?:CBS|CBSSN|(?i:CBS\s+Sports\s+Network|SEC\s+Network|ACC\s+Network|Big\s+Ten\s+Network|Pac-12\s+Network|ESPN\s+News)|FOX|NBC|ABC|ESPN2|ESPNU|ESPNEWS|ESPN\+?|(?i:prime\s+video)|Amazon|(?i:NFL\s+Network)|NFLN|NFL\+|Peacock|Netflix|CW|TNT|TBS|truTV|Paramount\+|YouTube|Apple\s+TV\+?|FS1|FS2|BTN|B1G\+|SECN\+?|ACCN|ACCNX|NBCSN|TSN\d?|Sportsnet)(?:\s+[KW][A-Z]{2,3})?)$`)
	rankRe        = regexp.MustCompile(`#\d{1,2}\b|\(#?\d{1,2}\)`)
	tbdRe         = regexp.MustCompile(`(?i)(?:^|\s)(?:tbd|tba)$`)
	gpRe          = regexp.MustCompile(`(?i)\bgp\b`)
	grandPrixW    = regexp.MustCompile(`(?i)\bgrand\s+prix\b`)
	separators    = regexp.MustCompile(`\s*(?:[:|–—]|\s-\s)\s*`)
	spaces        = regexp.MustCompile(`\s+`)
	noiseRe       = regexp.MustCompile(`(?i)\b(?:live|hd|fhd|uhd|4k|sd|replay|show|session)\b`)
)

// gpSeries name their race weekends "X Grand Prix".
var gpSeries = map[string]bool{"F1": true, "F2": true, "F3": true, "F1 Academy": true, "MotoGP": true}

type seriesDef struct {
	name       string
	re         *regexp.Regexp
	motorsport bool
}

// seriesDefs are tried in order (F1 Academy before F1).
var seriesDefs = []seriesDef{
	{"F1 Academy", regexp.MustCompile(`(?i)\bf1\s*academy\b`), true},
	{"F1", regexp.MustCompile(`(?i)\bformula\s*(?:1|one)\b|\bf1(?:\s*tv)?\b|\bf1tv\b`), true},
	{"F2", regexp.MustCompile(`(?i)\bformula\s*(?:2|two)\b|\bf2\b`), true},
	{"F3", regexp.MustCompile(`(?i)\bformula\s*(?:3|three)\b|\bf3\b`), true},
	{"Formula E", regexp.MustCompile(`(?i)\bformula\s*e\b`), true},
	{"MotoGP", regexp.MustCompile(`(?i)\bmoto\s*gp\b`), true},
	{"Moto2", regexp.MustCompile(`(?i)\bmoto\s*2\b`), true},
	{"Moto3", regexp.MustCompile(`(?i)\bmoto\s*3\b`), true},
	{"IndyCar", regexp.MustCompile(`(?i)\bindy\s*car\b`), true},
	{"NASCAR", regexp.MustCompile(`(?i)\bnascar\b`), true},
	{"WEC", regexp.MustCompile(`(?i)\bwec\b`), true},
	{"WRC", regexp.MustCompile(`(?i)\bwrc\b|\bworld\s*rally\s*championship\b`), true},
	{"ERC", regexp.MustCompile(`(?i)\berc\b|\beuropean\s*rally\s*championship\b`), true},
	{"World RX", regexp.MustCompile(`(?i)\bworld\s*rx\b|\bworld\s*rallycross\b`), true},
	{"NFL", regexp.MustCompile(`(?i)\bnfl\b`), false},
	{"WNBA", regexp.MustCompile(`(?i)\bwnba\b`), false},
	{"G League", regexp.MustCompile(`(?i)\bnba\s*g\b|\bnbag\b|\bg\s*league\b`), false},
	{"NBA", regexp.MustCompile(`(?i)\bnba\b`), false},
	{"NHL", regexp.MustCompile(`(?i)\bnhl\b`), false},
	{"AHL", regexp.MustCompile(`(?i)\bahl\b|\bamerican\s*hockey\s*league\b`), false},
	{"MLB", regexp.MustCompile(`(?i)\bmlb\b`), false},
	{"MLS", regexp.MustCompile(`(?i)\bmls\b`), false},
	{"NCAAF", regexp.MustCompile(`(?i)\bncaaf\b|\bcfb\b|\bcollege\s*football\b`), false},
	{"NCAAB", regexp.MustCompile(`(?i)\bncaa[bmw]\b|\bcbb\b|\bcollege\s*basketball\b`), false},
	{"Premier League", regexp.MustCompile(`(?i)\bepl\b|\bpremier\s*league\b`), false},
	{"Champions League", regexp.MustCompile(`(?i)\bucl\b|\buefa\s*cl\b|\bchampions\s*league\b`), false},
	{"UFC", regexp.MustCompile(`(?i)\bufc\b`), false},
}

// otherLeagueRe finds competitions that share a known series' name but
// aren't it: "Azerbaijan, Premier League", "Egyptian Premier League", "CAF
// Champions League". Only a space or comma may join the two: a country before
// a "|" or ":" is the market a listing is for ("CA | Premier League 03:").
// "Canada" needs the comma, since "Canada EPL"-style names are markets too.
var otherLeagueRe = regexp.MustCompile(`(?i)\b(armenian?|azerbaijani?|bahraini?|bangladeshi?|belarus(?:ian)?|bosnian?(?:\s*(?:and|&)\s*herzegovina)?|canadian|canada\s*,|caribbean|egypt(?:ian)?|ethiopian?|faroe\s*islands|ghana(?:ian)?|hong\s*kong|iceland(?:ic)?|indian?|iran(?:ian)?|iraqi?|israeli?|jamaican?|jordan(?:ian)?|kazakhstani?|kazakh|kenyan?|kuwaiti?|lanka|lebanon|lebanese|malaysian?|malta|maltese|mongolian?|myanmar|nepal|nigerian?|omani?|pakistani?|palestin(?:e|ian)|qatari?|russian?|rwandan?|saudi(?:\s*arabian?)?|scotland|scottish|sierra\s*leone|singapore|south\s*african?|sri\s*lankan?|sudan(?:ese)?|syrian?|tajikistan|tanzanian?|thai(?:land)?|trinidad(?:\s*(?:and|&)\s*tobago)?|ugandan?|ukrain(?:e|ian)|uzbekistan|vietnam(?:ese)?|wales|welsh|zambian?|zimbabwe(?:an)?)\s*,?\s*(premier\s*league)\b` +
	`|\b((?:(?:africa|asia)\s*,\s*)?(?:caf|afc|concacaf|ofc)|african?|asian?)\s*,?\s*(champions\s*league)\b`)

// names reports whether text names the series, leaving out other countries'
// competitions of the same name.
func (d *seriesDef) names(text string) bool {
	return d.re.MatchString(text) && d.re.MatchString(otherLeagueRe.ReplaceAllString(text, " "))
}

// otherLeague returns the competition otherLeagueRe finds in text, tidied
// ("Azerbaijan, Premier League" -> "Azerbaijan Premier League"), or "".
func otherLeague(text string) string {
	m := otherLeagueRe.FindString(text)
	return strings.Join(strings.Fields(strings.ReplaceAll(m, ",", " ")), " ")
}

var zoneAbbr = map[string]string{
	"et": "America/New_York", "est": "America/New_York", "edt": "America/New_York",
	"ct": "America/Chicago", "cst": "America/Chicago", "cdt": "America/Chicago",
	"mt": "America/Denver", "mst": "America/Denver", "mdt": "America/Denver",
	"pt": "America/Los_Angeles", "pst": "America/Los_Angeles", "pdt": "America/Los_Angeles",
	"uk": "Europe/London", "gmt": "Europe/London", "bst": "Europe/London",
	"utc": "UTC", "cet": "Europe/Paris", "cest": "Europe/Paris",
}

var months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8,
	"sep": 9, "sept": 9, "oct": 10, "nov": 11, "dec": 12}

// ParseName reads a provider stream name such as
//
//	(F1TV 13) | 0001 Abu Dhabi GP F1 Race (2026 12 06 08:00:00)
//	(Apple) (F1) 001 | Formula 1: Abu Dhabi: Practice 3 [Main Broadcast] (2026 12 05 05:05:00)
//	NBA 01: Raptors vs Hornets 7:00 PM ET
//
// Embedded times without a zone are in loc (nil means UTC). ref is "now": a
// clock time without a date is taken as the occurrence nearest to ref.
func ParseName(raw string, loc *time.Location, ref time.Time) ParsedName {
	if loc == nil {
		loc = time.UTC
	}
	var p ParsedName
	s := spaces.ReplaceAllString(CleanName(raw), " ")

	s = startWordRe.ReplaceAllString(stopStampRe.ReplaceAllString(s, " "), " ")

	// 1. A full timestamp anywhere in the name.
	if m := timestampRe.FindStringSubmatchIndex(s); m != nil {
		n := func(i int) int {
			if m[2*i] < 0 {
				return 0
			}
			v, _ := strconv.Atoi(s[m[2*i]:m[2*i+1]])
			return v
		}
		year, month, day := n(1), n(2), n(3)
		if year >= placeholderYear {
			p.Placeholder = true
		}
		hour := n(4)
		if m[14] >= 0 { // am/pm
			switch pm := strings.EqualFold(s[m[14]:m[15]], "pm"); {
			case pm && hour >= 1 && hour < 12:
				hour += 12
			case !pm && hour == 12:
				hour = 0
			}
		}
		tl := loc
		if m[16] >= 0 {
			if l, err := time.LoadLocation(zoneAbbr[strings.ToLower(s[m[16]:m[17]])]); err == nil {
				tl = l
			}
		}
		if month >= 1 && month <= 12 && day >= 1 && day <= 31 && year >= 1990 {
			t := time.Date(year, time.Month(month), day, hour, n(5), n(6), 0, tl).UTC()
			p.Start, p.DateOnly = &t, m[8] < 0
			// "Title | 2026 12 16 ...": the separator before the stamp goes too.
			s = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s[:m[0]]), " |-,") + " " + s[m[1]:])
		}
	}

	// 1b. A written date with a year and a clock: "| Sunday, 13 December
	// 2026 14:00". (A date alone is an idle slot's title, read below.)
	if m := longDateRe.FindStringSubmatchIndex(s); m != nil && p.Start == nil && m[12] >= 0 {
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return strings.ToLower(s[m[2*i]:m[2*i+1]])
		}
		day, mon := g(1), g(2)
		if mon == "" {
			mon, day = g(3), g(4)
		}
		d, _ := strconv.Atoi(day)
		year, _ := strconv.Atoi(g(5))
		hour, _ := strconv.Atoi(g(6))
		minute, _ := strconv.Atoi(g(7))
		switch ampm := g(8); {
		case ampm == "pm" && hour >= 1 && hour < 12:
			hour += 12
		case ampm == "am" && hour == 12:
			hour = 0
		}
		if year >= placeholderYear {
			p.Placeholder = true
		}
		if d >= 1 && d <= 31 && hour <= 23 && minute <= 59 && year >= 1990 {
			t := time.Date(year, months[mon], d, hour, minute, 0, 0, loc).UTC()
			p.Start = &t
			s = strings.TrimRight(strings.TrimSpace(s[:m[0]]), " |-,") + " " + s[m[1]:]
			s = strings.TrimSpace(s)
		}
	}

	// "Title // UK Sat 21 Mar 3:55pm // ET Sat 21 Mar 10:55am": keep the
	// title and one zone's time, Eastern when it has a clock.
	if parts := strings.Split(s, "//"); len(parts) >= 2 && p.Start == nil {
		title, when := strings.TrimSpace(parts[0]), ""
		for _, part := range parts[1:] {
			m := zoneSegRe.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				continue
			}
			t := strings.TrimSpace(weekdayRe.ReplaceAllString(m[2], " ")) + " " + m[1]
			var probe ParsedName
			if probe.parseClock(t, loc, ref); probe.Start == nil {
				continue
			}
			if when == "" || zoneAbbr[strings.ToLower(m[1])] == "America/New_York" {
				when = t
			}
		}
		if when != "" {
			s = title + " " + spaces.ReplaceAllString(when, " ")
		}
	}

	// "A @ B • ESPN •": bullets only separate a network from the title.
	s = strings.ReplaceAll(s, "•", " ")

	// "Title | Home Stream | 11:00 PM ET": put the feed and clock where
	// the steps below expect them ("Title [Home Stream] 11:00 PM ET").
	if parts := strings.Split(s, "|"); len(parts) >= 2 {
		clock, feed := "", ""
		if last := strings.TrimSpace(parts[len(parts)-1]); clockSegRe.MatchString(last) {
			clock, parts = last, parts[:len(parts)-1]
		} else if when, ok := dateClockSeg(last, loc, ref); ok {
			// "| Wed 16th Dec 7:00PM ET": a day and a clock.
			clock, parts = when, parts[:len(parts)-1]
		}
		if n := len(parts); n >= 2 && feedSegRe.MatchString(strings.TrimSpace(parts[n-1])) {
			feed, parts = strings.TrimSpace(parts[n-1]), parts[:n-1]
		}
		if clock != "" || feed != "" {
			s = strings.Join(parts, "|")
			if feed != "" {
				s += " [" + feed + "]"
			}
			s += " " + clock
		}
	}

	// 2. Provider prefixes: "(F1TV 13) | ...", "(Apple) (F1) 001 | ...".
	var hints []string
	slot, pendingDate := "", ""
	if i := strings.LastIndex(s, "|"); i >= 0 {
		hints = append(hints, s[:i])
		s = s[i+1:]
	}
	// The feed label first, so a broadcaster tag in front of it
	// ("Practice 3 (Sky TV) [Sky TV]") is still read as a trailing tag.
	if m := bracketRe.FindAllStringSubmatch(s, -1); m != nil {
		p.Feed = strings.TrimSpace(m[len(m)-1][1])
		s = strings.TrimSpace(bracketRe.ReplaceAllString(s, " "))
	}
	for {
		m := leadParenRe.FindStringSubmatch(s)
		if m == nil {
			break
		}
		hints = append(hints, m[1])
		s = s[len(m[0]):]
	}
	for {
		m := tailParenRe.FindStringSubmatchIndex(s)
		if m == nil {
			break
		}
		inner := s[m[2]:m[3]]
		// "(DEC 12)": the date of a clock at the front of the title.
		if p.Start == nil && pendingDate == "" && isMonthDay(inner) {
			pendingDate = strings.TrimSpace(inner)
			s = s[:m[0]]
			continue
		}
		// "(12.20 1:00PM ET)": a start time in brackets.
		if p.Start == nil {
			if rest := p.parseClock(inner, loc, ref); p.Start != nil {
				if strings.TrimSpace(rest) != "" {
					hints = append(hints, rest)
				}
				s = s[:m[0]]
				continue
			}
		}
		hints = append(hints, inner)
		s = s[:m[0]]
	}
	s = strings.TrimSpace(s)
	if m := tailSlotRe.FindStringSubmatchIndex(s); m != nil {
		slot = s[m[2]:m[3]]
		hints = append(hints, slot)
		s = s[:m[0]]
	}
	// ("Dec 12 4:30 PM A at B" starts with a date, not a slot.)
	if m := bareSlotRe.FindStringSubmatch(s); m != nil && slot == "" && !slotRe.MatchString(s) && !leadClockRe.MatchString(s) &&
		(vsRe.MatchString(s[len(m[0]):]) || atRe.MatchString(s[len(m[0]):])) {
		slot = strings.TrimSpace(m[1])
		hints = append(hints, slot)
		s = s[len(m[0]):]
	}
	if m := slotRe.FindStringSubmatch(s); m != nil && slot == "" {
		slot = strings.TrimSpace(m[1])
		hints = append(hints, slot)
		s = s[len(m[0]):]
	}
	if m := shortSlotRe.FindStringSubmatch(s); m != nil && slot == "" && seriesOf(m[1]) != nil {
		slot = strings.TrimSpace(m[1])
		hints = append(hints, slot)
		s = s[len(m[0]):]
	}
	s = strings.TrimSpace(leadNumRe.ReplaceAllString(s, ""))

	if pendingDate != "" {
		if m := leadClockRe.FindStringSubmatch(s); m != nil && p.Start == nil {
			s = s[len(m[0]):] + " " + pendingDate + " " + m[3]
		} else if p.Start == nil {
			// Only a date: the day is known, not the time.
			if rest := p.parseClock(s+" "+pendingDate+" 12:00 AM", loc, ref); p.Start != nil {
				s, p.DateOnly = strings.TrimSpace(rest), true
			}
		}
	}

	// A clock at the front ("1pm A At B", "MNF 8:15pm A At B"), with its
	// date if it has one ("12/25 1pm A at B"), moves to the end, where step 3
	// reads it.
	if m := leadClockRe.FindStringSubmatch(s); m != nil && p.Start == nil {
		if m[1] != "" {
			hints = append(hints, m[1])
		}
		s = s[len(m[0]):] + " " + m[2] + " " + m[3]
	}

	// 3. A clock time (and maybe a month-name date) at the end.
	if p.Start == nil {
		s = p.parseClock(s, loc, ref)
	}

	p.Title = strings.Trim(spaces.ReplaceAllString(s, " "), " -:|,@")
	if !hasLetters(p.Title) || onlyDate(p.Title) {
		p.Placeholder = true
		p.Title = ""
	}

	// 4. Series, then motorsport sessions or team match-ups.
	// The title wins over prefixes: an "F1TV" slot can carry an F2 race.
	// "NBC (WRC)": a station's call sign after its network, not a series
	// (Washington's WRC is no rally).
	seriesHints := hints
	if stationNetRe.MatchString(p.Title) {
		seriesHints = nil
		for _, h := range hints {
			if !callSignRe.MatchString(strings.TrimSpace(h)) {
				seriesHints = append(seriesHints, h)
			}
		}
	}
	var series *seriesDef
	for _, text := range []string{p.Title, strings.Join(seriesHints, " | ")} {
		for i := range seriesDefs {
			if series == nil && seriesDefs[i].names(text) {
				series = &seriesDefs[i]
			}
		}
	}
	if series != nil {
		p.Series, p.Motorsport = series.name, series.motorsport
	} else if other := orElse(otherLeague(p.Title), otherLeague(strings.Join(seriesHints, " | "))); other != "" {
		p.Series = other
	} else if slot != "" {
		p.Series = strings.ToUpper(slot)
	}
	if sd := seriesOf(slot); sd != nil && !sd.motorsport {
		p.Slotted = true
	}
	if p.Title == "" {
		return p
	}
	if p.Motorsport {
		p.parseMotorsport(series)
		return p
	}
	// "A vs. B: Press Conference": what follows the matchup describes it
	// and is no part of the second team.
	matchup := p.Title
	if i := strings.LastIndex(matchup, ": "); i > 0 {
		head, tail := matchup[:i], matchup[i+2:]
		if (vsRe.MatchString(head) || atRe.MatchString(head)) && !vsRe.MatchString(tail) && !atRe.MatchString(tail) {
			matchup = head
		}
	}
	if parts := atRe.Split(matchup, 2); len(parts) == 2 && hasLetters(parts[0]) && hasLetters(parts[1]) {
		p.Away, p.Home = cleanTeam(parts[0], series), cleanTeam(parts[1], series)
	} else if parts := vsRe.Split(matchup, 2); len(parts) == 2 && hasLetters(parts[0]) && hasLetters(parts[1]) {
		p.Home, p.Away = cleanTeam(parts[0], series), cleanTeam(parts[1], series)
	}
	// A market's broadcast of the game: the network (and station) is the feed.
	for _, side := range []*string{&p.Home, &p.Away} {
		if m := networkTailRe.FindStringSubmatchIndex(*side); m != nil && hasLetters((*side)[:m[0]]) {
			if p.Feed == "" {
				p.Feed = (*side)[m[2]:m[3]]
			}
			*side = strings.TrimSpace((*side)[:m[0]])
		}
	}
	// "TBD vs TBD": the teams aren't known yet, so there is no game to find.
	if tbdRe.MatchString(p.Home) || tbdRe.MatchString(p.Away) {
		p.Home, p.Away = "", ""
	}
	return p
}

// seriesOf returns the series a slot prefix names, if any.
func seriesOf(s string) *seriesDef {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	for i := range seriesDefs {
		if seriesDefs[i].names(s) {
			return &seriesDefs[i]
		}
	}
	return nil
}

// dateClockSeg reads a name segment that is only a day and a clock ("Wed
// 16th Dec 7:00PM ET", "Dec 16 7:00 PM"), returning it without the weekday.
func dateClockSeg(seg string, loc *time.Location, ref time.Time) (string, bool) {
	when := strings.TrimSpace(spaces.ReplaceAllString(weekdayRe.ReplaceAllString(seg, " "), " "))
	var probe ParsedName
	rest := probe.parseClock(when, loc, ref)
	if probe.Start == nil || probe.TimeOnly || strings.Trim(rest, " ,-") != "" {
		return "", false
	}
	return when, true
}

// isMonthDay says whether s is just a month-name date: "DEC 12", "12 Dec".
func isMonthDay(s string) bool {
	m := monthDayRe.FindStringIndex(strings.TrimSpace(s))
	return m != nil && m[0] == 0
}

// onlyDate says whether a title is nothing but a date ("Sunday, 20
// December 2026"): providers name idle slots that way.
func onlyDate(s string) bool {
	if !hasLetters(s) {
		return false
	}
	rest := dateWordsRe.ReplaceAllString(s, "")
	return !hasLetters(rest) && !strings.ContainsFunc(rest, unicode.IsDigit)
}

// parseClock takes a trailing clock time (and optional month-name date) off
// s and sets Start.
func (p *ParsedName) parseClock(s string, loc *time.Location, ref time.Time) string {
	m := clockRe.FindStringSubmatchIndex(s)
	if m == nil {
		return s
	}
	get := func(i int) string {
		if m[2*i] < 0 {
			return ""
		}
		return strings.ToLower(s[m[2*i]:m[2*i+1]])
	}
	hour, _ := strconv.Atoi(get(1))
	minute, _ := strconv.Atoi(get(2))
	ampm, zone := get(3), get(4)
	// A bare number ("Sky Sports 2") is not a time: need minutes or am/pm.
	if get(2) == "" && ampm == "" {
		return s
	}
	if hour > 23 || minute > 59 || (ampm != "" && (hour < 1 || hour > 12)) {
		return s
	}
	switch {
	case ampm == "pm" && hour != 12:
		hour += 12
	case ampm == "am" && hour == 12:
		hour = 0
	}
	if zone != "" {
		if l, err := time.LoadLocation(zoneAbbr[zone]); err == nil {
			loc = l
		}
	}
	rest := s[:m[0]]

	month, d, dateLen := time.Month(0), 0, 0
	if dm := monthDayRe.FindStringSubmatch(rest); dm != nil {
		mon, day := dm[1], dm[2]
		if mon == "" {
			mon, day = dm[4], dm[3]
		}
		d, _ = strconv.Atoi(day)
		month, dateLen = months[strings.ToLower(mon)], len(dm[0])
	} else if dm := numDateRe.FindStringSubmatch(rest); dm != nil {
		// "12.20" or "12/20": US order, month first.
		mo, _ := strconv.Atoi(dm[1])
		d, _ = strconv.Atoi(dm[2])
		if mo >= 1 && mo <= 12 && d >= 1 && d <= 31 {
			month, dateLen = time.Month(mo), len(dm[0])
		}
	}
	if dateLen > 0 {
		// The year nearest to ref (a December listing may name January).
		best := time.Time{}
		for _, y := range []int{ref.Year() - 1, ref.Year(), ref.Year() + 1} {
			t := time.Date(y, month, d, hour, minute, 0, 0, loc)
			if best.IsZero() || absDur(t.Sub(ref)) < absDur(best.Sub(ref)) {
				best = t
			}
		}
		t := best.UTC()
		p.Start = &t
		return rest[:len(rest)-dateLen]
	}

	p.TimeOnly = true
	t := ClockStart(hour, minute, loc, ref)
	p.Start = &t
	return rest
}

// parseMotorsport fills Session and Meeting from the title.
func (p *ParsedName) parseMotorsport(series *seriesDef) {
	text := p.Title
	if s, i, j := findSession(text); s != SessionNone {
		p.Session = s
		text = text[:i] + " : " + text[j:]
	}
	text = series.re.ReplaceAllString(text, " : ")
	for _, d := range seriesDefs {
		if d.motorsport {
			text = d.re.ReplaceAllString(text, " : ")
		}
	}
	text = noiseRe.ReplaceAllString(rallyTVRe.ReplaceAllString(text, " : "), " ")
	var parts []string
	for _, part := range separators.Split(text, -1) {
		if part = strings.TrimSpace(part); hasLetters(part) {
			parts = append(parts, part)
		}
	}
	// A rally's name is the part that says so ("WRC 2026: Rally Chile
	// Biobío 2026 SS16 WOLF Power Stage BioBio 2": the stage's own name and
	// the season are no part of it).
	for _, part := range parts {
		if rallyWordRe.MatchString(part) {
			parts = []string{rallyName(part)}
			break
		}
	}
	meeting := spaces.ReplaceAllString(strings.Join(parts, " "), " ")
	hadGP := grandPrixW.MatchString(meeting) || gpRe.MatchString(meeting) || rallyWordRe.MatchString(meeting)
	if p.Session == SessionNone && !hadGP {
		return // a channel or onboard camera, not a race weekend
	}
	meeting = gpRe.ReplaceAllString(meeting, "Grand Prix")
	// F2, F3 and F1 Academy race on F1 weekends: the same meeting name.
	if meeting != "" && gpSeries[p.Series] && !grandPrixW.MatchString(meeting) {
		meeting += " Grand Prix"
	}
	p.Meeting = meeting
}

func cleanTeam(s string, series *seriesDef) string {
	// "Cup Final: Reds" -> "Reds"
	if i := strings.LastIndexAny(s, ":|"); i >= 0 {
		s = s[i+1:]
	}
	// Poll rankings: "#19 Ohio State", "Ohio State (19)".
	s = rankRe.ReplaceAllString(s, " ")
	s = otherLeagueRe.ReplaceAllString(s, " ")
	if series != nil {
		s = series.re.ReplaceAllString(s, " ")
	}
	return strings.Trim(spaces.ReplaceAllString(s, " "), " -:|,")
}

// IsNetworkFeed says whether a feed label is a broadcaster (and maybe a
// station's call sign) taken from after a team's name: a market's main
// broadcast of the game, not an alternate view.
func IsNetworkFeed(feed string) bool {
	return networkTailRe.MatchString(" " + feed)
}

func orElse(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func hasLetters(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// cp1252 maps the characters Windows-1252 puts in 0x80-0x9F back to bytes.
var cp1252 = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89,
	'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94,
	'•': 0x95, '–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// CleanName repairs mojibake and drops invisible format characters
// (bidi isolates like U+2069, zero-width spaces, BOMs) that some providers
// leave in names.
func CleanName(s string) string {
	s = FixMojibake(s)
	if strings.IndexFunc(s, invisible) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if invisible(r) {
			return -1
		}
		return r
	}, s)
}

// invisible drops format characters and enclosed letters and digits
// ("EPL 05ⓧ:" markers).
func invisible(r rune) bool { return unicode.Is(unicode.Cf, r) || (r >= 0x2460 && r <= 0x24FF) }

// FixMojibake repairs UTF-8 text that was decoded as Latin-1/Windows-1252
// somewhere upstream ("SÃ£o Paulo" -> "São Paulo"). Text that doesn't look
// double-encoded is returned unchanged.
func FixMojibake(s string) string {
	if !strings.ContainsAny(s, "ÃÂâÅ") {
		return s
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r < 0x100:
			b = append(b, byte(r)) //nolint:gosec // G115: r < 0x100 here
		default:
			c, ok := cp1252[r]
			if !ok {
				return s
			}
			b = append(b, c)
		}
	}
	if !utf8.Valid(b) || utf8.RuneCount(b) >= utf8.RuneCountInString(s) {
		return s
	}
	return string(b)
}

// Normalize lower-cases s and keeps letters and digits separated by single
// spaces, for comparing names ("Abu Dhabi GP" vs "abu-dhabi gp").
func Normalize(s string) string {
	f := strings.FieldsFunc(strings.ToLower(FixMojibake(s)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(f, " ")
}

// MeetingKey normalizes a meeting name so "Abu Dhabi GP", "Abu Dhabi Grand
// Prix" and "Abu Dhabi" group together.
func MeetingKey(s string) string {
	s = grandPrixW.ReplaceAllString(s, " ")
	s = gpRe.ReplaceAllString(s, " ")
	// "Rallye Monte-Carlo 2026", "Rali Ceredigion": rallies by any
	// spelling, without the season.
	s = rallyWordRe.ReplaceAllString(s, "rally")
	s = yearRe.ReplaceAllString(s, " ")
	return accentFold.Replace(Normalize(s))
}

// accentFold drops accents from lower-case Latin letters, so schedules
// and providers that spell a place with or without them agree ("Biobío").
var accentFold = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a",
	"ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n",
	"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y",
)

var (
	// A US network at the end of a title, and a call sign on its own.
	stationNetRe = regexp.MustCompile(`(?i)\b(?:nbc|cbs|fox|abc|cw|pbs)\s*$`)
	callSignRe   = regexp.MustCompile(`^[KW][A-Z]{2,3}$`)
	// rallyWordRe is "rally" in the languages rallies are named in.
	rallyWordRe = regexp.MustCompile(`(?i)\b(?:rally|rallye|rali|rallya)\b`)
	rallyShowRe = regexp.MustCompile(`(?i)\b(?:wrap[\s-]*up|media\s*zone|ceremonial\s*start|welcome|highlights|full\s*stage|catch[\s-]*up)\b`)
	yearRe      = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
	// rallyTVRe is the broadcaster's name, not a rally's.
	rallyTVRe = regexp.MustCompile(`(?i)\brally\s*tv\b(?:\s+live)?`)
)

// rallyName tidies a rally's name: no season, no broadcaster.
func rallyName(s string) string {
	// "Rally Chile 2026 Wrap Up Show": a show about the rally.
	if loc := rallyShowRe.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	s = yearRe.ReplaceAllString(s, " ")
	return strings.Trim(spaces.ReplaceAllString(s, " "), " -:|,&")
}

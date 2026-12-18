package auto

import (
	"regexp"
	"strings"

	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

// Kind is what a stream of a managed source turned out to be.
type Kind string

// Stream kinds.
const (
	// KindPlaceholder is an empty slot (a 2098 date, a title-less "F1 01:").
	KindPlaceholder Kind = "placeholder"
	// KindEvent is the main feed of an event (a start time and a title,
	// two teams, or a race weekend session).
	KindEvent Kind = "event"
	// KindAlternate is another feed of an event: a driver cam, onboard,
	// tracker or another broadcaster.
	KindAlternate Kind = "alternate"
	// KindCamera is a camera feed without event details; it belongs to
	// whichever event of its series is on.
	KindCamera Kind = "camera"
	// KindRegular is a linear channel.
	KindRegular Kind = "regular"
	// KindTeam is a team's own channel ("US NFL Sample Hawks"): it carries
	// that team's games and a slate in between, so it is a backup feed of
	// the team's next game, never a 24/7 channel.
	KindTeam Kind = "team"
)

var (
	cameraRe = regexp.MustCompile(`(?i)\b(?:cams?|camera|on[\s-]?board|driver\s*tracker|tracker|pit\s*lane|heli\s*cam|data\s*channel|live\s*timing)\b`)
	// Feed labels that mean "the main broadcast".
	// Status tags aren't feeds either: Rally TV's stage slots say "[Live]"
	// or "[Replay available]" about the same broadcast.
	mainFeedRe = regexp.MustCompile(`(?i)^\s*(?:main(?:\s*(?:broadcast|feed|event))?|broadcast|live(?:\s*now)?|english|eng?|world\s*feed|international|intl|u?hd|fhd|sd|4k|(?:full\s*)?replay(?:\s*available)?|on\s*demand)?\s*$`)
	// Team sports' broadcast feeds ("[NBC Feed]", "[Home Feed]", "Away Stream") are the
	// game itself, so they share the game's channel as more streams.
	teamFeedRe = regexp.MustCompile(`(?i)\bfeed\b|\bbroadcast\b|\bstream\b`)
	// Quality tags and decorations dropped from display names.
	qualityRe = regexp.MustCompile(`(?i)\s*[\[(]?\b(?:uhd|fhd|hd|sd|hq|hevc|h\.?26[45]|[48]k|1080[pi]|720p|2160p|\d{2,3}\s?fps|hdr|backup|raw)\b[\])]?`)
	// Quality rank: lower first among a channel's streams.
	rankRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:fhd|1080[pi])\b`),
		regexp.MustCompile(`(?i)\b(?:uhd|4k|2160p)\b`),
		regexp.MustCompile(`(?i)\bhd\b|\b720p\b`),
	}
	sdRe = regexp.MustCompile(`(?i)\bsd\b|\b(?:480|576)[pi]\b`)
	// Driver info feeds: "Driver Name | Team | ABC" (name, team, the
	// three-letter timing code). They are onboard feeds, never channels.
	// Slate names providers give idle event slots: "Offline", "No Event
	// Scheduled", "Off Air", "Coming Soon".
	slateRe = regexp.MustCompile(`(?i)^\s*(?:offline|off[\s-]*air|(?:no|nothing)\s+scheduled(?:\s+(?:events?|games?|today))?|no\s+(?:live\s+)?(?:events?|games?|stream|signal)(?:\s+(?:scheduled|today|on|now|available))*|coming\s+soon|tba|tbd|not\s+(?:live|started)|event\s+(?:not\s+started|ended)|stand\s*by|channel\s+(?:offline|unavailable))\s*$`)
	// Local stations carrying a team's games:
	// "NFL Teams: CBS Hawks Owls (WABC) Sample City ST" -> network, team
	// nicknames, call sign, market.
	affiliateRe  = regexp.MustCompile(`^(?:[^:|]*[:|]\s*)?(CBS|FOX|NBC|ABC|CW|MyNetwork|PBS)\s+(.*?)\s*\(([KW][A-Z]{2,3})\)\s*(.*?)\s*$`)
	driverInfoRe = regexp.MustCompile(`^\s*([^|]*\p{L}[^|]*?)\s*\|\s*([^|]*\p{L}[^|]*?)\s*\|\s*(\p{Lu}{3})\s*$`)
)

// classify decides what a parsed stream name is.
func classify(raw string, p sports.ParsedName) Kind {
	if p.Placeholder || (p.Start == nil && slateRe.MatchString(displayName(orDefault(p.Title, raw)))) {
		return KindPlaceholder
	}
	camera := cameraRe.MatchString(raw) || driverInfoRe.MatchString(raw)
	// A team series' numbered slot ("NBA 2: ...") lists games, even when
	// the name has no time and no "vs".
	eventish := p.Title != "" && (p.Start != nil || (p.Home != "" && p.Away != "") ||
		(p.Meeting != "" && p.Session != sports.SessionNone) || p.Slotted)
	switch {
	case eventish && (camera || !isMainFeed(p)):
		return KindAlternate
	case eventish:
		return KindEvent
	case camera:
		return KindCamera
	}
	return KindRegular
}

func mainFeed(feed string) bool { return mainFeedRe.MatchString(feed) }

// isMainFeed: the main broadcast, or a team sport's broadcast feed.
func isMainFeed(p sports.ParsedName) bool {
	return mainFeed(p.Feed) || (!p.Motorsport && (teamFeedRe.MatchString(p.Feed) || sports.IsNetworkFeed(p.Feed)))
}

// qualityRank orders a channel's streams: FHD, UHD, HD, unlabelled, SD.
func qualityRank(name string) int {
	for i, re := range rankRes {
		if re.MatchString(name) {
			return i
		}
	}
	if sdRe.MatchString(name) {
		return 4
	}
	return 3
}

// displayName tidies a provider title for a channel name: quality tags and
// doubled spaces go, case is kept.
func displayName(s string) string {
	s = qualityRe.ReplaceAllString(epg.StripCountry(sports.CleanName(s)), "")
	s = strings.Join(strings.Fields(s), " ")
	return strings.Trim(s, " -:|,")
}

// feedLabel names an alternate feed: its bracketed label, else the part of
// the name that isn't prefixes ("Ferrari Lewis Hamilton").
func feedLabel(raw string, p sports.ParsedName) string {
	if m := driverInfoRe.FindStringSubmatch(sports.CleanName(raw)); m != nil {
		return m[1] + " (" + m[2] + ")"
	}
	if p.Feed != "" {
		return p.Feed
	}
	if p.Title != "" {
		return displayName(p.Title)
	}
	return displayName(raw)
}

// affiliate reads a local station name: the network, the nicknames of the
// teams it carries, its call sign and market. ok is false for other names.
func affiliate(raw string) (network string, nicknames []string, call, market string, ok bool) {
	m := affiliateRe.FindStringSubmatch(sports.CleanName(raw))
	if m == nil {
		return "", nil, "", "", false
	}
	return m[1], strings.Fields(m[2]), m[3], m[4], true
}

// affiliateName is a clean channel name for a local station: "CBS Sample
// City ST (WABC)".
func affiliateName(network, call, market string) string {
	return strings.TrimSpace(network+" "+market) + " (" + call + ")"
}

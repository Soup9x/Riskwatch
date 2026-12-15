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
)

var (
	cameraRe = regexp.MustCompile(`(?i)\b(?:cams?|camera|on[\s-]?board|driver\s*tracker|tracker|pit\s*lane|heli\s*cam|data\s*channel|live\s*timing)\b`)
	// Feed labels that mean "the main broadcast".
	mainFeedRe = regexp.MustCompile(`(?i)^\s*(?:main(?:\s*(?:broadcast|feed|event))?|broadcast|live|english|eng?|world\s*feed|international|intl|u?hd|fhd|sd|4k)?\s*$`)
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
	driverInfoRe = regexp.MustCompile(`^\s*([^|]*\p{L}[^|]*?)\s*\|\s*([^|]*\p{L}[^|]*?)\s*\|\s*(\p{Lu}{3})\s*$`)
)

// classify decides what a parsed stream name is.
func classify(raw string, p sports.ParsedName) Kind {
	if p.Placeholder {
		return KindPlaceholder
	}
	camera := cameraRe.MatchString(raw) || driverInfoRe.MatchString(raw)
	eventish := p.Title != "" && (p.Start != nil || (p.Home != "" && p.Away != "") ||
		(p.Meeting != "" && p.Session != sports.SessionNone))
	switch {
	case eventish && (camera || !mainFeed(p.Feed)):
		return KindAlternate
	case eventish:
		return KindEvent
	case camera:
		return KindCamera
	}
	return KindRegular
}

func mainFeed(feed string) bool { return mainFeedRe.MatchString(feed) }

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
	s = qualityRe.ReplaceAllString(epg.StripCountry(sports.FixMojibake(s)), "")
	s = strings.Join(strings.Fields(s), " ")
	return strings.Trim(s, " -:|,")
}

// feedLabel names an alternate feed: its bracketed label, else the part of
// the name that isn't prefixes ("Ferrari Lewis Hamilton").
func feedLabel(raw string, p sports.ParsedName) string {
	if m := driverInfoRe.FindStringSubmatch(sports.FixMojibake(raw)); m != nil {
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

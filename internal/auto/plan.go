package auto

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

// item is one stream of a managed source and what was decided for it.
type item struct {
	ID         int64
	ProviderID int64
	Name       string
	Group      string
	TvgID      string
	Logo       string
	src        *Source
	loc        *time.Location
	p          sports.ParsedName
	kind       Kind
	match      *Match
	manual     bool
	ignored    bool
	alternate  bool
	feed       string
	target     *target
	note       string
}

// target is a channel automatic management wants to exist.
type target struct {
	key         string
	kind        string // regular | event
	src         *Source
	eventID     *int64
	feed        string
	name        string
	logo        string
	tvgID       string
	groupLabel  string
	providerGrp string
	title       string
	description string
	category    string
	starts      *time.Time
	ends        *time.Time
	from        *time.Time
	until       *time.Time
	guided      bool
	streams     []*item
}

// issue is a problem for the Fix screen.
type issue struct {
	key       string
	kind      string
	streamID  *int64
	channelID *int64
	message   string
}

// Issue kinds.
const (
	IssueUnmatched     = "unmatched_event"
	IssueLowConfidence = "low_confidence"
	IssueNoGuide       = "no_guide"
)

// lowConfidence: matches below this are linked but listed for review.
const lowConfidence = 0.85

type plan struct {
	now      time.Time
	set      Settings
	sources  []*Source
	items    []*item
	targets  map[string]*target
	issues   map[string]issue
	matcher  *matcher
	hasGuide bool
}

type compiledSource struct {
	src                 *Source
	loc                 *time.Location
	groupIn, groupEx    *regexp.Regexp
	nameEx              *regexp.Regexp
	hasIn, hasEx, hasNx bool
}

func compileSource(s *Source) compiledSource {
	c := compiledSource{src: s, hasIn: s.GroupInclude != "", hasEx: s.GroupExclude != "", hasNx: s.NameExclude != ""}
	c.groupIn, _ = regexp.Compile("(?i)" + s.GroupInclude)
	c.groupEx, _ = regexp.Compile("(?i)" + s.GroupExclude)
	c.nameEx, _ = regexp.Compile("(?i)" + s.NameExclude)
	loc, err := time.LoadLocation(s.TimeZone)
	if err != nil || s.TimeZone == "" {
		loc, _ = time.LoadLocation(DefaultTimeZone)
	}
	c.loc = loc
	return c
}

func (c compiledSource) matches(providerID int64, group, name string) bool {
	if c.src.ProviderID != nil && *c.src.ProviderID != providerID {
		return false
	}
	if c.hasIn && (c.groupIn == nil || !c.groupIn.MatchString(group)) {
		return false
	}
	if c.hasEx && c.groupEx != nil && c.groupEx.MatchString(group) {
		return false
	}
	if c.hasNx && c.nameEx != nil && c.nameEx.MatchString(name) {
		return false
	}
	return true
}

// loadItems returns the active streams of enabled providers that enabled
// sources claim; each stream belongs to the first source (in order) that
// matches it.
func loadItems(ctx context.Context, db *sql.DB, sources []*Source) ([]*item, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	comp := make([]compiledSource, len(sources))
	for i, s := range sources {
		comp[i] = compileSource(s)
	}
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.provider_id, s.name, s.group_title, s.tvg_id, s.tvg_logo
		FROM streams s JOIN providers p ON p.id = s.provider_id
		WHERE s.removed_at IS NULL AND p.enabled = ? ORDER BY s.provider_id, s.id`, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*item
	for rows.Next() {
		it := &item{}
		if err := rows.Scan(&it.ID, &it.ProviderID, &it.Name, &it.Group, &it.TvgID, &it.Logo); err != nil {
			return nil, err
		}
		for _, c := range comp {
			if c.matches(it.ProviderID, it.Group, it.Name) {
				it.src, it.loc = c.src, c.loc
				out = append(out, it)
				break
			}
		}
	}
	return out, rows.Err()
}

func enabledSources(all []Source) []*Source {
	var out []*Source
	for i := range all {
		if all[i].Enabled {
			out = append(out, &all[i])
		}
	}
	return out
}

// buildPlan decides, for every claimed stream, which channel it belongs in.
// It writes nothing.
func (s *Service) buildPlan(ctx context.Context) (*plan, error) {
	now := s.now().UTC()
	set, err := s.Store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	pl := &plan{now: now, set: set, sources: enabledSources(all), targets: map[string]*target{}, issues: map[string]issue{}}
	if pl.items, err = loadItems(ctx, s.db, pl.sources); err != nil {
		return nil, err
	}
	if pl.matcher, err = loadMatcher(ctx, s.db, now); err != nil {
		return nil, err
	}
	links, err := s.Store.userLinks(ctx)
	if err != nil {
		return nil, err
	}
	var names *epg.NameMatcher
	if s.guide != nil {
		if names, err = s.guide.NewNameMatcher(ctx); err != nil {
			return nil, err
		}
		pl.hasGuide = !names.Empty()
	}
	lead := time.Duration(set.EventLeadMinutes) * time.Minute

	for _, it := range pl.items {
		it.p = sports.ParseName(it.Name, it.loc, now)
		it.kind = classify(it.Name, it.p)
		if l, ok := links[it.ID]; ok {
			if l.mode == "ignored" {
				it.ignored, it.note = true, "ignored: you marked it as not an event"
				continue
			}
			if c := pl.matcher.byID[l.eventID]; c != nil {
				it.manual = true
				it.match = &Match{EventID: c.ID, EventName: c.Name, LeagueName: c.LeagueName, StartAt: c.Start,
					Confidence: 1, Reason: "linked by you", cand: c}
				if it.kind != KindAlternate && it.kind != KindCamera {
					it.kind = KindEvent
				}
			}
		}
		switch it.kind {
		case KindPlaceholder:
			it.note = "empty slot"
		case KindEvent, KindAlternate:
			s.planEvent(ctx, pl, it, lead)
		case KindCamera:
			if it.match == nil {
				if c := pl.matcher.liveFor(it.p.Series, lead); c != nil {
					it.match = &Match{EventID: c.ID, EventName: c.Name, LeagueName: c.LeagueName, StartAt: c.Start,
						Confidence: 0.8, Reason: "camera feed of the " + c.Series + " session on now", cand: c}
				}
			}
			if it.match == nil {
				it.note = "camera feed; no " + orDefault(it.p.Series, "matching") + " session is on"
				continue
			}
			it.alternate, it.feed = true, feedLabel(it.Name, it.p)
			pl.addEventTarget(it, it.match.cand)
		case KindRegular:
			pl.addRegular(it, names)
		}
	}
	return pl, nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// planEvent matches an event or alternate feed and adds it to a target.
func (s *Service) planEvent(ctx context.Context, pl *plan, it *item, lead time.Duration) {
	it.alternate = it.kind == KindAlternate
	if it.alternate {
		it.feed = feedLabel(it.Name, it.p)
	}
	threshold := pl.set.MatchThreshold
	var best []Match
	if it.match == nil {
		best = pl.matcher.candidates(it.p, 3)
		stale := it.p.Start != nil && it.p.Start.Before(pl.now.Add(-12*time.Hour))
		if (len(best) == 0 || best[0].Confidence < threshold || stale) && it.TvgID != "" && s.guide != nil {
			// The name may be stale or thin: see what the guide says is on.
			if m := s.fromGuide(ctx, pl, it, lead); m != nil && (len(best) == 0 || m.Confidence > best[0].Confidence || stale) {
				best = append([]Match{*m}, best...)
			}
		}
		if len(best) > 0 && best[0].Confidence >= threshold {
			m := best[0]
			it.match = &m
		}
	}
	if it.match != nil {
		if !it.manual && it.match.Confidence < lowConfidence {
			id := it.ID
			pl.issues["low:"+fmt.Sprint(it.ID)] = issue{key: "low:" + fmt.Sprint(it.ID), kind: IssueLowConfidence, streamID: &id,
				message: fmt.Sprintf("%q was linked to %s with %d%% confidence (%s)", it.Name, it.match.EventName,
					int(it.match.Confidence*100), it.match.Reason)}
		}
		pl.addEventTarget(it, it.match.cand)
		return
	}

	// No scheduled event. A name with a time still makes a channel, named
	// from the name; it is a problem only if a schedule should have had it.
	recent := it.p.Start == nil || (it.p.Start.After(pl.now.Add(-12*time.Hour)) && it.p.Start.Before(pl.now.Add(matchAhead)))
	if pl.matcher.scheduled[it.p.Series] && recent && !it.alternate {
		id := it.ID
		msg := fmt.Sprintf("%q looks like a %s event, but no scheduled event matches it", it.Name, it.p.Series)
		if len(best) > 0 {
			msg += fmt.Sprintf(" (closest: %s, %d%%)", best[0].EventName, int(best[0].Confidence*100))
		}
		pl.issues["unmatched:"+fmt.Sprint(it.ID)] = issue{key: "unmatched:" + fmt.Sprint(it.ID), kind: IssueUnmatched,
			streamID: &id, message: msg}
	}
	if it.p.Start == nil {
		it.note = "no scheduled event matches and the name has no start time"
		return
	}
	pl.addDerivedTarget(it)
}

// fromGuide reads the stream's guide programme around now and matches it.
func (s *Service) fromGuide(ctx context.Context, pl *plan, it *item, lead time.Duration) *Match {
	titles, err := s.guide.NowPlaying(ctx, it.TvgID, pl.now.Add(-time.Hour), pl.now.Add(lead))
	if err != nil || len(titles) == 0 {
		return nil
	}
	for _, t := range titles {
		gp := sports.ParseName(t, it.loc, pl.now)
		if gp.Series == "" {
			gp.Series, gp.Motorsport = it.p.Series, it.p.Motorsport
			if gp.Motorsport && gp.Session == sports.SessionNone {
				gp.Session = sports.ParseSession(t)
			}
		}
		if c := pl.matcher.candidates(gp, 1); len(c) > 0 && c[0].Confidence >= pl.set.MatchThreshold {
			m := c[0]
			m.Reason = fmt.Sprintf("the guide shows %q: %s", t, m.Reason)
			return &m
		}
	}
	return nil
}

func titleCase(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// eventTitle is how an event is named: "Away @ Home" for team games.
func eventTitle(c *candidate) string {
	if c.Home != nil && c.Away != nil {
		return c.Away.Name + " @ " + c.Home.Name
	}
	return c.Name
}

func prefixed(prefix, title string) string {
	if prefix == "" || strings.HasPrefix(strings.ToLower(title), strings.ToLower(prefix)) {
		return title
	}
	return prefix + ": " + title
}

func timePtr(t time.Time) *time.Time { return &t }

func (pl *plan) window(start, end time.Time, live bool) (from, until time.Time) {
	from = start.Add(-time.Duration(pl.set.EventLeadMinutes) * time.Minute)
	until = end.Add(time.Duration(pl.set.EventLagMinutes) * time.Minute)
	if live && pl.now.Add(time.Duration(pl.set.EventLagMinutes)*time.Minute).After(until) {
		// Still on past its usual length (overtime, red flag): keep it.
		until = pl.now.Add(time.Duration(pl.set.EventLagMinutes) * time.Minute)
	}
	return from, until
}

func feedKey(label string) string { return strings.ReplaceAll(sports.Normalize(label), " ", "-") }

// addEventTarget puts a matched feed into its event's channel (or, for an
// alternate feed with alternate channels on, its own channel).
func (pl *plan) addEventTarget(it *item, c *candidate) {
	if !it.src.EventChannels || (it.alternate && !it.src.AlternateFeeds) {
		it.note = "linked to the event"
		if it.alternate {
			it.note += " as an alternate feed"
		}
		return
	}
	key := fmt.Sprintf("e:%d", c.ID)
	if it.alternate {
		key += ":" + feedKey(it.feed)
	}
	t := pl.targets[key]
	if t == nil {
		id := c.ID
		start := c.Start
		end := start.Add(duration(c))
		from, until := pl.window(start, end, c.Status == sports.StatusLive)
		prefix := orDefault(c.Series, c.LeagueAbbr)
		title := eventTitle(c)
		desc := c.LeagueName
		if place := strings.Trim(strings.Join([]string{c.Venue, c.City}, ", "), ", "); place != "" {
			desc += " · " + place
		}
		logo := c.LeagueLogo
		if logo == "" && c.Home != nil {
			logo = c.Home.Logo
		}
		t = &target{key: key, kind: "event", src: it.src, eventID: &id, title: prefixed(prefix, title), description: desc,
			category: orDefault(titleCase(c.Sport), "Sports"), starts: timePtr(start), ends: timePtr(end),
			from: timePtr(from), until: timePtr(until), logo: logo, groupLabel: orDefault(c.Series, c.LeagueName),
			providerGrp: it.Group}
		t.name = t.title
		if it.alternate {
			t.feed = it.feed
			t.name += " - " + it.feed
		}
		pl.targets[key] = t
	}
	t.streams = append(t.streams, it)
	it.target = t
}

// addDerivedTarget makes an event channel from a stream name alone.
func (pl *plan) addDerivedTarget(it *item) {
	if !it.src.EventChannels || (it.alternate && !it.src.AlternateFeeds) {
		it.note = "no scheduled event; would get a channel named from the stream"
		return
	}
	ev, dkey := sports.DeriveEvent(it.p, it.loc)
	key := "p:" + dkey
	if it.alternate {
		key += ":" + feedKey(it.feed)
	}
	t := pl.targets[key]
	if t == nil {
		kind := sports.KindTeam
		if it.p.Motorsport {
			kind = sports.KindMotorsport
		}
		start := ev.Start
		end := start.Add(typicalLength(kind, "", it.p.Session))
		from, until := pl.window(start, end, false)
		title := ev.Name
		if it.p.Home != "" && it.p.Away != "" {
			title = it.p.Away + " @ " + it.p.Home
		}
		t = &target{key: key, kind: "event", src: it.src, title: prefixed(it.p.Series, displayName(title)),
			description: "From the provider's stream name", category: "Sports", starts: timePtr(start),
			ends: timePtr(end), from: timePtr(from), until: timePtr(until), logo: it.Logo,
			groupLabel: it.p.Series, providerGrp: it.Group}
		t.name = t.title
		if it.alternate {
			t.feed = it.feed
			t.name += " - " + it.feed
		}
		pl.targets[key] = t
	} else if ev.Start.Before(*t.starts) {
		// Feeds of one event can start at different times: the earliest wins.
		d := t.ends.Sub(*t.starts)
		t.starts, t.ends = timePtr(ev.Start), timePtr(ev.Start.Add(d))
		from, until := pl.window(*t.starts, *t.ends, false)
		t.from, t.until = &from, &until
	}
	t.streams = append(t.streams, it)
	it.target = t
	it.note = "no scheduled event; channel named from the stream"
}

// addRegular merges a linear channel with the same channel from elsewhere:
// by guide channel when the guide knows it, else by cleaned name.
func (pl *plan) addRegular(it *item, names *epg.NameMatcher) {
	if !it.src.RegularChannels {
		it.note = "regular channels are off for this source"
		return
	}
	base := displayName(orDefault(it.p.Title, it.Name))
	var (
		key, name, logo, tvg string
		guided               bool
	)
	if sg, ok := names.Best(it.TvgID, base, it.Name); ok {
		key = "g:" + strings.ToLower(sg.GuideChannel.XMLTVID)
		name, logo, tvg, guided = sg.GuideChannel.Name, sg.GuideChannel.IconURL, sg.GuideChannel.XMLTVID, true
	} else {
		k := epg.NameKey(base)
		if k == "" {
			it.note = "no usable name"
			return
		}
		key, name = "n:"+k, base
	}
	t := pl.targets[key]
	if t == nil {
		series := sports.SeriesOf(base)
		if series == "" {
			series = it.p.Series
		}
		t = &target{key: key, kind: "regular", src: it.src, name: name, logo: logo, tvgID: tvg, guided: guided,
			groupLabel: orDefault(series, it.Group), providerGrp: it.Group}
		pl.targets[key] = t
	}
	if t.logo == "" {
		t.logo = it.Logo
	}
	t.streams = append(t.streams, it)
	it.target = t
}

// sortStreams orders each target's streams: best quality, then provider,
// then stream id; and names unguided regular channels after their first
// stream.
func (pl *plan) sortStreams() {
	for _, t := range pl.targets {
		sort.SliceStable(t.streams, func(i, j int) bool {
			a, b := t.streams[i], t.streams[j]
			if ra, rb := qualityRank(a.Name), qualityRank(b.Name); ra != rb {
				return ra < rb
			}
			if a.ProviderID != b.ProviderID {
				return a.ProviderID < b.ProviderID
			}
			return a.ID < b.ID
		})
		if t.kind == "regular" && !t.guided {
			t.name = displayName(orDefault(t.streams[0].p.Title, t.streams[0].Name))
		}
	}
}

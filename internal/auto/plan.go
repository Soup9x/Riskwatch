package auto

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strconv"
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
	// nameSince: when the stream got its current name (nil: unknown).
	nameSince *time.Time
	src       *Source
	loc       *time.Location
	p         sports.ParsedName
	kind      Kind
	match     *Match
	manual    bool
	ignored   bool
	alternate bool
	feed      string
	target    *target
	note      string
	best      []Match
	// backup: a stream no source claims, added to a regular channel as a
	// backup because it is the same channel (see addBackups).
	backup bool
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
	key        string
	streamName string
	kind       string
	streamID   *int64
	channelID  *int64
	message    string
}

// Issue kinds.
const (
	IssueUnmatched     = "unmatched_event"
	IssueLowConfidence = "low_confidence"
	IssueNoGuide       = "no_guide"
)

// guideNameConfidence: a regular channel takes its guide channel's name only
// for a tvg-id or exact name match, not a merely similar name.
const guideNameConfidence = 0.88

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
	// leagues holds, for sources limited to some leagues, the league ids
	// whose games they keep (see Source.Leagues).
	leagues map[*Source]map[int64]bool
	// pending are event and alternate feeds the schedule didn't match;
	// they are settled once every feed has been seen (see settlePending).
	pending []*item
	// derived holds the name-only team games seen so far, by key base.
	derived map[string][]derivedSlot
}

type compiledSource struct {
	src                 *Source
	loc                 *time.Location
	groupIn, groupEx    *regexp.Regexp
	nameIn, nameEx      *regexp.Regexp
	hasIn, hasEx, hasNx bool
	hasNi               bool
}

func compileSource(s *Source) compiledSource {
	c := compiledSource{src: s, hasIn: s.GroupInclude != "", hasEx: s.GroupExclude != "", hasNx: s.NameExclude != "",
		hasNi: s.NameInclude != ""}
	c.nameIn, _ = regexp.Compile("(?i)" + s.NameInclude)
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
	if c.hasNi && (c.nameIn == nil || !c.nameIn.MatchString(name)) {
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
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.provider_id, s.name, s.group_title, s.tvg_id, s.tvg_logo, s.name_since
		FROM streams s JOIN providers p ON p.id = s.provider_id
		WHERE s.removed_at IS NULL AND p.enabled = ? ORDER BY s.provider_id, s.id`, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*item
	for rows.Next() {
		it := &item{}
		var since sql.NullTime
		if err := rows.Scan(&it.ID, &it.ProviderID, &it.Name, &it.Group, &it.TvgID, &it.Logo, &since); err != nil {
			return nil, err
		}
		if since.Valid {
			t := since.Time.UTC()
			it.nameSince = &t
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
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	return s.buildPlanFor(ctx, all)
}

// buildPlanFor is buildPlan with the given sources (in claim order), so a
// preview can plan with a source that isn't saved yet.
func (s *Service) buildPlanFor(ctx context.Context, all []Source) (*plan, error) {
	now := s.now().UTC()
	set, err := s.Store.Settings(ctx)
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
	if pl.leagues, err = leagueSets(ctx, s.db, pl.sources); err != nil {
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
		if it.kind == KindCamera && it.p.Series == "" {
			// "Driver | Team | ABC" names no series; its group usually does.
			if series := sports.SeriesOf(it.Group); series != "" {
				it.p.Series, it.p.Motorsport = series, sports.IsMotorsport(series)
			}
		}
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
				if c := pl.matcher.liveFor(it.p.Series, lead); c != nil && pl.keeps(it, c) {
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
			if ids := pl.matcher.teamChannel(displayName(orDefault(it.p.Title, it.Name))); ids != nil {
				it.kind = KindTeam
				pl.addTeamFeed(it, ids)
				continue
			}
			if network, nicks, call, market, ok := affiliate(it.Name); ok {
				if ids := pl.matcher.teamsByNick(nicks); ids != nil {
					// A local station: a backup for its teams' next game.
					it.kind = KindTeam
					pl.addTeamFeed(it, ids)
					continue
				}
				it.p.Title = affiliateName(network, call, market)
			}
			pl.addRegular(it, names)
		}
	}
	pl.settlePending()
	if err := pl.addBackups(ctx, s.db); err != nil {
		return nil, err
	}
	return pl, nil
}

// addBackups adds streams no source claims to regular channels as backups
// when they are clearly the same channel: the same guide id, or the same
// name once country and quality tags are dropped ("UK: Sample TV HD" for
// "Sample TV"). That finds a channel's copies in a provider's other groups.
// A source limited to one provider only takes backups from that provider;
// its "skip stream names" pattern still applies. Nothing new is created.
func (pl *plan) addBackups(ctx context.Context, db *sql.DB) error {
	index := map[string]*target{}
	claimed := map[int64]bool{}
	for _, it := range pl.items {
		claimed[it.ID] = true
	}
	for _, t := range pl.targets {
		if t.kind != "regular" {
			continue
		}
		if t.guided {
			index["g:"+strings.ToLower(t.tvgID)] = t
		}
		for _, it := range t.streams {
			if k := epg.NameKey(displayName(orDefault(it.p.Title, it.Name))); k != "" && index["n:"+k] == nil {
				index["n:"+k] = t
			}
		}
	}
	if len(index) == 0 {
		return nil
	}
	nameEx, nameIn := map[*Source]*regexp.Regexp{}, map[*Source]*regexp.Regexp{}
	for _, src := range pl.sources {
		if src.NameExclude != "" {
			nameEx[src], _ = regexp.Compile("(?i)" + src.NameExclude)
		}
		if src.NameInclude != "" {
			nameIn[src], _ = regexp.Compile("(?i)" + src.NameInclude)
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.provider_id, s.name, s.group_title, s.tvg_id, s.tvg_logo
		FROM streams s JOIN providers p ON p.id = s.provider_id
		WHERE s.removed_at IS NULL AND p.enabled = ? ORDER BY s.provider_id, s.id`, true)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		it := &item{}
		if err := rows.Scan(&it.ID, &it.ProviderID, &it.Name, &it.Group, &it.TvgID, &it.Logo); err != nil {
			return err
		}
		if claimed[it.ID] {
			continue
		}
		var t *target
		if it.TvgID != "" {
			t = index["g:"+strings.ToLower(it.TvgID)]
		}
		if t == nil {
			it.p = sports.ParseName(it.Name, nil, pl.now)
			if it.p.Placeholder || classify(it.Name, it.p) != KindRegular {
				continue
			}
			if k := epg.NameKey(displayName(orDefault(it.p.Title, it.Name))); k != "" {
				t = index["n:"+k]
			}
		}
		if t == nil || (t.src.ProviderID != nil && *t.src.ProviderID != it.ProviderID) {
			continue
		}
		if re := nameEx[t.src]; re != nil && re.MatchString(it.Name) {
			continue
		}
		if re := nameIn[t.src]; re != nil && !re.MatchString(it.Name) {
			continue
		}
		it.src, it.kind, it.target, it.backup = t.src, KindRegular, t, true
		it.note = "backup stream from another group (same channel)"
		t.streams = append(t.streams, it)
	}
	return rows.Err()
}

// addTeamFeed puts a team's own channel into its next game's event channel,
// after the game's own feeds.
func (pl *plan) addTeamFeed(it *item, teamIDs []int64) {
	series := it.p.Series
	if series == "" {
		series = sports.SeriesOf(it.Group)
	}
	c := pl.matcher.nextGameOf(teamIDs, series)
	if c == nil {
		it.note = "team channel or local station; no upcoming game of its team in the schedule"
		return
	}
	it.match = &Match{EventID: c.ID, EventName: c.Name, LeagueName: c.LeagueName, StartAt: c.Start, Confidence: 0.9,
		Reason: "the team's own channel, used for its next game", cand: c}
	pl.addEventTarget(it, c)
	if it.target != nil {
		it.note = "team channel: a backup feed of " + c.Name + ", listed only around game time"
	}
}

// sessionKey groups the feeds of one event by their names alone (series,
// race weekend, session, day; or teams and day), as provider leagues do.
func sessionKey(it *item) string {
	if it.p.Start == nil || it.p.Title == "" {
		return ""
	}
	_, key := sports.DeriveEvent(it.p, it.loc)
	return key
}

// settlePending handles feeds the schedule didn't match. A feed of the same
// session as a matched one (an Apple main feed matched through the guide, a
// driver feed of it) joins that match; the rest are named from the stream.
func (pl *plan) settlePending() {
	matched := map[string]*item{}
	for _, it := range pl.items {
		if it.match != nil && (it.kind == KindEvent || it.kind == KindAlternate) {
			if k := sessionKey(it); k != "" && matched[k] == nil {
				matched[k] = it
			}
		}
	}
	for _, it := range pl.pending {
		if sib := matched[sessionKey(it)]; sib != nil && sessionKey(it) != "" && pl.keeps(it, sib.match.cand) {
			m := *sib.match
			m.Reason = "same session as " + strconv.Quote(sib.Name)
			it.match = &m
			pl.addEventTarget(it, m.cand)
			continue
		}
		pl.unmatched(it)
	}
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
		best = pl.allowed(it, pl.matcher.candidates(it.p, candidatePool(pl.leagues[it.src])))
		stale := it.p.Start != nil && it.p.Start.Before(pl.now.Add(-12*time.Hour))
		if (len(best) == 0 || best[0].Confidence < threshold || stale) && it.TvgID != "" && s.guide != nil {
			// The name may be stale or thin: see what the guide says is on.
			if m := s.fromGuide(ctx, pl, it, lead); m != nil && pl.keeps(it, m.cand) && (len(best) == 0 || m.Confidence > best[0].Confidence || stale) {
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
				message: fmt.Sprintf("%s was linked to %s with %d%% confidence (%s)", quoteName(it.Name), it.match.EventName,
					int(it.match.Confidence*100), it.match.Reason)}
		}
		pl.addEventTarget(it, it.match.cand)
		return
	}
	it.best = best
	pl.pending = append(pl.pending, it)
}

// unmatched handles a feed no scheduled event matches. A name with a time
// still makes a channel, named from the name; it is a problem only if a
// schedule should have had it.
func (pl *plan) unmatched(it *item) {
	best := it.best
	if pl.leagues[it.src] != nil {
		// The source keeps only games of its leagues: anything else (junior
		// games in a streaming service's group) is left out, quietly.
		it.note = "not a game of this source's leagues; no channel"
		return
	}
	recent := it.p.Start == nil || (it.p.Start.After(pl.now.Add(-12*time.Hour)) && it.p.Start.Before(pl.now.Add(matchAhead)))
	// Shows (build-up, reviews, studio shows like "Countdown" or "Wrap Up",
	// which name no teams) aren't in schedules: not a problem.
	// A team slot naming two teams without "vs" ("NBA 2: A B") is a game
	// when some game comes close: worth a look on the Fix page.
	show := it.p.Session.IsShow() || (!it.p.Motorsport && (it.p.Home == "" || it.p.Away == "") &&
		(!it.p.Slotted || len(best) == 0))
	// A dated name the schedule has nothing near (off-season, an old
	// listing) is stale, not missing from the schedule.
	if it.p.Start != nil && !pl.matcher.scheduledNear(it.p.Series, *it.p.Start, staleDateWindow) {
		recent = false
	}
	// A time-only listing left up after its game ("A @ B | 8:00 PM ET" the
	// morning after) is stale too.
	past := pl.matcher.pastGame(it.p)
	listed := staleListing(it)
	if past != nil || listed != nil {
		recent = false
	}
	if pl.matcher.scheduled[it.p.Series] && recent && !it.alternate && !show {
		id := it.ID
		msg := fmt.Sprintf("%s looks like a %s event, but no scheduled event matches it", quoteName(it.Name), it.p.Series)
		if len(best) > 0 {
			msg += fmt.Sprintf(" (closest: %s, %d%%)", best[0].EventName, int(best[0].Confidence*100))
		}
		pl.issues["unmatched:"+fmt.Sprint(it.ID)] = issue{key: "unmatched:" + fmt.Sprint(it.ID), kind: IssueUnmatched,
			streamID: &id, streamName: it.Name, message: msg}
	}
	if it.p.Start == nil {
		it.note = "no scheduled event matches and the name has no start time"
		return
	}
	if past != nil {
		it.note = fmt.Sprintf("listing of %s, which started %s; no channel", past.Name,
			past.Start.In(it.loc).Format("Jan 2 3:04 PM"))
		return
	}
	if listed != nil {
		it.note = fmt.Sprintf("time-only listing named %s, so for %s; no channel",
			it.nameSince.In(it.loc).Format("Jan 2 3:04 PM"), listed.In(it.loc).Format("Jan 2 3:04 PM"))
		return
	}
	pl.addDerivedTarget(it)
}

// staleListing returns the start a time-only listing meant when the stream
// got its name, if that is an earlier day than the one the name reads as
// now: "A vs B 3:00 PM" named last Thursday is last Thursday's game, not
// today's. Nil when the start isn't time-only or the name's age is unknown.
func staleListing(it *item) *time.Time {
	if !it.p.TimeOnly || it.p.Start == nil || it.nameSince == nil {
		return nil
	}
	local := it.p.Start.In(it.loc)
	listed := sports.ClockStart(local.Hour(), local.Minute(), it.loc, *it.nameSince)
	if !listed.Before(it.p.Start.Add(-timeOnlyBack)) {
		return nil
	}
	return &listed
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

// derivedTitle names an event from a stream name alone, the same way as
// scheduled ones: "F1: Sample Bay Grand Prix - Practice 3",
// "F2: Sample Bay Grand Prix - Sprint", "NBA: Away @ Home".
func derivedTitle(p sports.ParsedName, eventName string) string {
	title := eventName
	switch {
	case p.Home != "" && p.Away != "" && p.Series != "UFC": // fight cards keep "A vs B"
		title = p.Away + " @ " + p.Home
	case p.Motorsport && p.Meeting != "":
		title = p.Meeting
		if p.Session != sports.SessionNone {
			title += " - " + p.Session.Label()
		}
	}
	return prefixed(p.Series, displayName(title))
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
		if c.Session == sports.SessionPractice && strings.HasPrefix(string(it.p.Session), "practice_") {
			// The schedule says "Practice"; the feed knows which one.
			if base, ok := strings.CutSuffix(title, " - "+sports.SessionPractice.Label()); ok {
				title = base + " - " + it.p.Session.Label()
			}
		}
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

// derivedAhead: name-only events further ahead get no channel yet.
const derivedAhead = 7 * 24 * time.Hour

// addDerivedTarget makes an event channel from a stream name alone.
func (pl *plan) addDerivedTarget(it *item) {
	ev, dkey := sports.DeriveEvent(it.p, it.loc)
	switch {
	case it.alternate && !it.src.AlternateFeeds:
		it.note = fmt.Sprintf("alternate feed (%s) of %s; no channel of its own (alternate feeds are off)", it.feed,
			derivedTitle(it.p, ev.Name))
		return
	case !it.src.EventChannels:
		it.note = "no scheduled event; event channels are off for this source"
		return
	case it.p.Start != nil && !it.p.TimeOnly && it.p.Start.After(pl.now.Add(derivedAhead)):
		// A listing for months ahead is usually a stale slot; a schedule
		// match would still make a channel.
		it.note = fmt.Sprintf("no scheduled event; listed for %s, more than %d days ahead, so no channel yet",
			it.p.Start.In(it.loc).Format("Jan 2, 2006"), int(derivedAhead.Hours()/24))
		return
	}
	key := "p:" + pl.derivedKey(it, ev.Start, dkey)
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
		end := start.Add(derivedLength(it, kind))
		from, until := pl.window(start, end, false)
		t = &target{key: key, kind: "event", src: it.src, title: derivedTitle(it.p, ev.Name),
			description: "From the provider's stream name", category: "Sports", starts: timePtr(start),
			ends: timePtr(end), from: timePtr(from), until: timePtr(until), logo: it.Logo,
			groupLabel: it.p.Series, providerGrp: it.Group}
		t.name = t.title
		if it.alternate {
			t.feed = it.feed
			t.name += " - " + it.feed
		}
		if t.logo == "" {
			t.logo = pl.matcher.derivedLogo(it.p)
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

// sameGameGap: feeds of one name-only game listed further apart than this
// are different games (the same two junior teams at 3:30 and 6 PM).
const sameGameGap = 2 * time.Hour

type derivedSlot struct {
	key   string
	start time.Time
}

// derivedKey is the channel key of a name-only event. A team game listed
// under a channel brand rather than a known series ("DAZN UK: A @ B",
// "FNTZ: A vs B", "B1G+: A at B", plain "A @ B") is keyed by its teams
// (in either order) and day alone, so the same game listed by two services
// makes one channel; known series (NBA, NHL, ...) keep their own key. Team
// games of one key starting more than sameGameGap apart get keys of their own.
func (pl *plan) derivedKey(it *item, start time.Time, dkey string) string {
	p := it.p
	if p.Motorsport || p.Home == "" || p.Away == "" {
		return dkey
	}
	base := dkey
	if p.Series == "" || sports.SeriesOf(p.Series) != p.Series {
		teams := []string{sports.TeamKey(p.Home), sports.TeamKey(p.Away)}
		sort.Strings(teams)
		base = fmt.Sprintf("g:|%s|%s|%s", teams[0], teams[1], start.In(it.loc).Format("2006-01-02"))
	}
	if pl.derived == nil {
		pl.derived = map[string][]derivedSlot{}
	}
	for _, sl := range pl.derived[base] {
		if absDur(sl.start.Sub(start)) <= sameGameGap {
			return sl.key
		}
	}
	key := base
	if len(pl.derived[base]) > 0 {
		key += "@" + start.UTC().Format("1504")
	}
	pl.derived[base] = append(pl.derived[base], derivedSlot{key: key, start: start})
	return key
}

// showRe: listings around a fight or game that aren't the event itself.
var showRe = regexp.MustCompile(`(?i)\b(?:press\s*conference|presser|weigh[\s-]*ins?|media\s*day|open\s*workouts?)\b`)

// derivedLength is how long a name-only event lasts: an hour for a press
// conference or weigh-in, else the sport's typical length.
func derivedLength(it *item, kind sports.Kind) time.Duration {
	if showRe.MatchString(it.p.Title) {
		return time.Hour
	}
	return typicalLength(kind, derivedSport(it), it.p.Session)
}

// derivedSport is the sport a name-only listing's prefix or group names
// ("Flo Hockey 007:", a "Basketball" group), so its channel lasts as long
// as that sport's games rather than the 3-hour default. "Football" is left
// out: it is soccer to half the providers.
func derivedSport(it *item) string {
	for _, s := range []string{it.p.Series, it.Group} {
		if w := sportWord(s); w != "" {
			if w == "football" {
				return ""
			}
			return w
		}
	}
	return ""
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
		if sg.Confidence < guideNameConfidence {
			// A similar name gets the guide, not the guide's name.
			name = base
		}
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
			if a.backup != b.backup {
				return !a.backup // the source's own streams first
			}
			if ta, tb := a.kind == KindTeam, b.kind == KindTeam; ta != tb {
				return !ta // a team's channel after the game's own feeds
			}
			if ra, rb := qualityRank(a.Name), qualityRank(b.Name); ra != rb {
				return ra < rb
			}
			if a.ProviderID != b.ProviderID {
				return a.ProviderID < b.ProviderID
			}
			return a.ID < b.ID
		})
		if t.kind == "regular" && !t.guided {
			first := t.streams[0]
			for _, it := range t.streams {
				if !it.backup {
					first = it
					break
				}
			}
			t.name = displayName(orDefault(first.p.Title, first.Name))
		}
	}
}

// staleDateWindow: a dated feed is only a schedule problem when the
// schedule has an event of its series within this long of its time.
const staleDateWindow = 36 * time.Hour

// quoteName quotes a stream name for messages, without Go escapes for the
// invisible characters some providers leave in names.
func quoteName(s string) string { return "\"" + sports.CleanName(s) + "\"" }

// leagueSets resolves sources' Leagues to league ids, adding leagues of the
// same name from another data source (NFL from ESPN and from TheSportsDB).
func leagueSets(ctx context.Context, db *sql.DB, sources []*Source) (map[*Source]map[int64]bool, error) {
	out := map[*Source]map[int64]bool{}
	need := false
	for _, s := range sources {
		need = need || len(s.Leagues) > 0
	}
	if !need {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM sports_leagues`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := map[int64]string{}
	for rows.Next() {
		var (
			id   int64
			name string
		)
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = strings.ToLower(strings.TrimSpace(name))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, s := range sources {
		if len(s.Leagues) == 0 {
			continue
		}
		set := map[int64]bool{}
		chosen := map[string]bool{}
		for _, id := range s.Leagues {
			set[id] = true
			if n := names[id]; n != "" {
				chosen[n] = true
			}
		}
		for id, n := range names {
			if chosen[n] {
				set[id] = true
			}
		}
		out[s] = set
	}
	return out, nil
}

// keeps reports whether it's source keeps games of c's league.
func (pl *plan) keeps(it *item, c *candidate) bool {
	set := pl.leagues[it.src]
	return set == nil || (c != nil && set[c.LeagueID])
}

// allowed drops candidates of leagues it's source doesn't keep, keeping
// the best three.
func (pl *plan) allowed(it *item, ms []Match) []Match {
	if pl.leagues[it.src] != nil {
		out := ms[:0]
		for _, m := range ms {
			if pl.keeps(it, m.cand) {
				out = append(out, m)
			}
		}
		ms = out
	}
	if len(ms) > 3 {
		ms = ms[:3]
	}
	return ms
}

// candidatePool is how many candidates to rank before filtering by league.
func candidatePool(leagues map[int64]bool) int {
	if leagues != nil {
		return 50
	}
	return 3
}

package sports

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TheSportsDBBaseURL is TheSportsDB's v1 JSON API.
const TheSportsDBBaseURL = "https://www.thesportsdb.com/api/v1/json"

// TheSportsDBFreeKey is the public test key. It returns few events per call
// (about 15 per season and 1 next/previous), so a personal key from
// thesportsdb.com is worth setting for serious use.
const TheSportsDBFreeKey = "123"

// TheSportsDB reads schedules from TheSportsDB's v1 API: the league's
// details (current season), its season's events and its next and previous
// events. Motorsport sessions are separate events there ("Bahrain Grand
// Prix Qualifying"); the session is read from the name.
type TheSportsDB struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client

	cache tsdbLeagueCache // all_leagues.php, for the league search
}

// flexString accepts a JSON string, number or null.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if bytes.Equal(b, []byte("null")) {
		*f = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = flexString(s)
		return nil
	}
	*f = flexString(b)
	return nil
}

type tsdbEvent struct {
	ID         flexString `json:"idEvent"`
	Event      flexString `json:"strEvent"`
	EventAlt   flexString `json:"strEventAlternate"`
	Season     flexString `json:"strSeason"`
	Round      flexString `json:"intRound"`
	Timestamp  flexString `json:"strTimestamp"`
	Date       flexString `json:"dateEvent"`
	Time       flexString `json:"strTime"`
	HomeTeam   flexString `json:"strHomeTeam"`
	AwayTeam   flexString `json:"strAwayTeam"`
	HomeTeamID flexString `json:"idHomeTeam"`
	AwayTeamID flexString `json:"idAwayTeam"`
	HomeBadge  flexString `json:"strHomeTeamBadge"`
	AwayBadge  flexString `json:"strAwayTeamBadge"`
	HomeScore  flexString `json:"intHomeScore"`
	AwayScore  flexString `json:"intAwayScore"`
	Venue      flexString `json:"strVenue"`
	City       flexString `json:"strCity"`
	Country    flexString `json:"strCountry"`
	Status     flexString `json:"strStatus"`
	Postponed  flexString `json:"strPostponed"`
	LeagueID   flexString `json:"idLeague"`
	SportName  flexString `json:"strSport"`
	LeagueName flexString `json:"strLeague"`
}

type tsdbLeague struct {
	Leagues []struct {
		Name          flexString `json:"strLeague"`
		Sport         flexString `json:"strSport"`
		CurrentSeason flexString `json:"strCurrentSeason"`
		Badge         flexString `json:"strBadge"`
	} `json:"leagues"`
}

// Fetch implements ScheduleProvider.
func (t *TheSportsDB) Fetch(ctx context.Context, l League, from, to time.Time) (Schedule, error) {
	sch := Schedule{From: from, To: to}
	key := t.APIKey
	if key == "" {
		key = TheSportsDBFreeKey
	}
	base := strings.TrimRight(t.BaseURL, "/") + "/" + url.PathEscape(key) + "/"
	id := url.QueryEscape(l.SourceKey)

	var lg tsdbLeague
	if err := getJSON(ctx, t.HTTP, base+"lookupleague.php?id="+id, &lg); err != nil {
		return sch, fmt.Errorf("TheSportsDB league %s: %w", l.SourceKey, err)
	}
	if len(lg.Leagues) == 0 {
		return sch, fmt.Errorf("TheSportsDB has no league %s", l.SourceKey)
	}
	info := lg.Leagues[0]
	sch.LeagueName, sch.Sport, sch.LogoURL = string(info.Name), string(info.Sport), string(info.Badge)

	urls := []string{base + "eventsnextleague.php?id=" + id, base + "eventspastleague.php?id=" + id}
	if info.CurrentSeason != "" {
		urls = append([]string{base + "eventsseason.php?id=" + id + "&s=" + url.QueryEscape(string(info.CurrentSeason))}, urls...)
	}
	seen := map[string]bool{}
	for _, u := range urls {
		// The lists come back as "events" or "results" depending on the call.
		var body struct {
			Events  []tsdbEvent `json:"events"`
			Results []tsdbEvent `json:"results"`
		}
		if err := getJSON(ctx, t.HTTP, u, &body); err != nil {
			return sch, fmt.Errorf("TheSportsDB league %s: %w", l.SourceKey, err)
		}
		for _, ev := range append(body.Events, body.Results...) {
			if ev.ID == "" || seen[string(ev.ID)] {
				continue
			}
			seen[string(ev.ID)] = true
			if d, ok := tsdbEventData(l, ev); ok {
				sch.Events = append(sch.Events, d)
			} else {
				sch.Skipped++
			}
		}
	}
	if err := t.rounds(ctx, base, id, l, from, to, seen, &sch); err != nil {
		return sch, fmt.Errorf("TheSportsDB league %s: %w", l.SourceKey, err)
	}
	if l.Kind == KindTeam && !strings.EqualFold(string(info.Sport), "Motorsport") {
		// The whole team list, so every team can be followed even when the
		// event lists (short on the free key) name only a few. Optional: a
		// failure here doesn't fail the refresh.
		sch.Teams = t.teams(ctx, base, id, string(info.Name))
	}
	return sch, nil
}

// maxRounds caps the extra round lookups per refresh: three for a race
// weekend, four for a team league (the rounds on now, one before, one
// after).
const (
	maxRounds     = 3
	maxTeamRounds = 4
)

// rounds completes the schedule around the window. The free key cuts a
// season's list at 15 events (a team league's first weeks, or a rally's
// special stages, 15-20 a weekend), the next and past lists hold one or two
// games, and the league's "current season" can lag a year behind. A round's
// list is complete, so each round that an event already read places near
// the window is read whole. In team leagues a round is a week or a matchday
// (the AHL's round 12 held all 44 games of Dec 13-19), so the round after
// the latest one is read too: the next list's one game can sit in the
// round before the games coming up. Rounds follow UTC dates, so an
// evening's West Coast games (01:00 UTC) open the next round while the
// day's other games close the one before: the past and next lists then both
// point at the new round, and the round before it is read as well (Dec 27:
// both lists in round 14, the day's 9 eastern games in round 13).
//
// A round that can't be read fails the refresh: a partial schedule would
// soft-remove the missing round's games, so the last good one is kept.
func (t *TheSportsDB) rounds(ctx context.Context, base, id string, l League, from, to time.Time,
	seen map[string]bool, sch *Schedule) error {
	type round struct{ season, round string }
	var want []round
	have := map[round]bool{}
	for _, e := range sch.Events {
		r := round{e.Season, e.Round}
		// A weekend runs a few days either side of its listed date.
		if r.season == "" || r.round == "" || have[r] ||
			e.Start.Before(from.Add(-4*24*time.Hour)) || e.Start.After(to.Add(4*24*time.Hour)) {
			continue
		}
		have[r] = true
		want = append(want, r)
	}
	limit := maxRounds
	if l.Kind == KindTeam {
		limit = maxTeamRounds
		// The rounds before the earliest and after the latest, per season.
		first, last := map[string]int{}, map[string]int{}
		for _, r := range want {
			n, err := strconv.Atoi(r.round)
			if err != nil || n <= 0 {
				continue
			}
			if f, ok := first[r.season]; !ok || n < f {
				first[r.season] = n
			}
			last[r.season] = max(last[r.season], n)
		}
		for season, n := range first {
			if n > 1 && !have[round{season, strconv.Itoa(n - 1)}] {
				want = append(want, round{season, strconv.Itoa(n - 1)})
			}
		}
		for season, n := range last {
			want = append(want, round{season, strconv.Itoa(n + 1)})
		}
	}
	sort.Slice(want, func(i, j int) bool {
		if want[i].season != want[j].season {
			return want[i].season < want[j].season
		}
		a, _ := strconv.Atoi(want[i].round)
		b, _ := strconv.Atoi(want[j].round)
		return a < b
	})
	if len(want) > limit {
		want = want[len(want)-limit:] // the latest: what's on and coming up
	}
	for _, r := range want {
		var body struct {
			Events []tsdbEvent `json:"events"`
		}
		u := base + "eventsround.php?id=" + id + "&r=" + url.QueryEscape(r.round) + "&s=" + url.QueryEscape(r.season)
		if err := getJSON(ctx, t.HTTP, u, &body); err != nil {
			return fmt.Errorf("round %s: %w", r.round, err)
		}
		for _, ev := range body.Events {
			if ev.ID == "" || seen[string(ev.ID)] {
				continue
			}
			seen[string(ev.ID)] = true
			if d, ok := tsdbEventData(l, ev); ok {
				sch.Events = append(sch.Events, d)
			} else {
				sch.Skipped++
			}
		}
	}
	return nil
}

type tsdbTeams struct {
	Teams []struct {
		ID        flexString `json:"idTeam"`
		Name      flexString `json:"strTeam"`
		Short     flexString `json:"strTeamShort"`
		Badge     flexString `json:"strBadge"`
		TeamBadge flexString `json:"strTeamBadge"`
		Location  flexString `json:"strLocation"`
		Colour    flexString `json:"strColour1"`
	} `json:"teams"`
}

// teams reads the league's teams by id and, because the free key cuts
// that list short, also by league name; the results are merged.
func (t *TheSportsDB) teams(ctx context.Context, base, id, leagueName string) []TeamData {
	urls := []string{base + "lookup_all_teams.php?id=" + id}
	if leagueName != "" {
		urls = append(urls, base+"search_all_teams.php?l="+url.QueryEscape(leagueName))
	}
	var out []TeamData
	seen := map[string]bool{}
	for _, u := range urls {
		var body tsdbTeams
		if err := getJSON(ctx, t.HTTP, u, &body); err != nil {
			continue
		}
		for _, tm := range body.Teams {
			if tm.ID == "" || tm.Name == "" || seen[string(tm.ID)] {
				continue
			}
			seen[string(tm.ID)] = true
			logo := string(tm.Badge)
			if logo == "" {
				logo = string(tm.TeamBadge)
			}
			color := strings.TrimPrefix(string(tm.Colour), "#")
			out = append(out, TeamData{ExtID: string(tm.ID), Name: string(tm.Name), Abbreviation: string(tm.Short),
				Location: string(tm.Location), LogoURL: logo, Color: color})
		}
	}
	return out
}

func tsdbEventData(l League, ev tsdbEvent) (EventData, bool) {
	start, ok := parseAPITime(string(ev.Timestamp))
	if !ok {
		clock := string(ev.Time)
		if clock == "" {
			clock = "00:00:00"
		}
		if start, ok = parseAPITime(string(ev.Date) + "T" + strings.TrimSuffix(clock, "Z")); !ok {
			if start, ok = parseAPITime(string(ev.Date) + "T00:00:00"); !ok {
				return EventData{}, false
			}
		}
	}
	d := EventData{ExtID: string(ev.ID), Name: strings.TrimSpace(string(ev.Event)), Start: start,
		Venue: string(ev.Venue), City: string(ev.City), Country: string(ev.Country), Season: string(ev.Season),
		Round: string(ev.Round)}
	if d.Name == "" {
		d.Name = string(ev.EventAlt)
	}
	// An unknown kick-off comes back as an empty time (or midnight for
	// motorsport sessions that aren't timed yet).
	d.TimeTBD = ev.Time == "" || (l.Kind == KindMotorsport && strings.HasPrefix(string(ev.Time), "00:00:00"))
	d.Status, d.StatusDetail = tsdbStatus(string(ev.Status), string(ev.Postponed))

	if l.Kind == KindMotorsport {
		text := d.Name
		if s, i, j := findSession(text); s != SessionNone {
			d.Session = s
			text = text[:i] + text[j:]
		}
		// "WRC Rallye Monte-Carlo SS1": the rally is "Rallye Monte-Carlo".
		if rallyWordRe.MatchString(text) {
			for _, sd := range seriesDefs {
				if sd.motorsport {
					text = sd.re.ReplaceAllString(text, " ")
				}
			}
			text = rallyName(text)
		}
		d.Meeting = strings.Trim(spaces.ReplaceAllString(text, " "), " -:")
		if d.Meeting == "" {
			d.Meeting = d.Name
		}
		d.MeetingExtID = "r:" + string(ev.Season) + ":" + string(ev.Round)
		if ev.Round == "" {
			d.MeetingExtID = "m:" + MeetingKey(d.Meeting)
		}
		if d.Session != SessionNone {
			d.Name = d.Meeting + " - " + d.Session.Label()
		}
		return d, true
	}
	if ev.HomeTeamID != "" && ev.HomeTeam != "" {
		d.Home = &TeamData{ExtID: string(ev.HomeTeamID), Name: string(ev.HomeTeam), LogoURL: string(ev.HomeBadge)}
	}
	if ev.AwayTeamID != "" && ev.AwayTeam != "" {
		d.Away = &TeamData{ExtID: string(ev.AwayTeamID), Name: string(ev.AwayTeam), LogoURL: string(ev.AwayBadge)}
	}
	if d.Status == StatusLive || d.Status == StatusFinal {
		d.HomeScore, d.AwayScore = string(ev.HomeScore), string(ev.AwayScore)
	}
	return d, true
}

func tsdbStatus(status, postponed string) (string, string) {
	s := strings.ToLower(strings.TrimSpace(status))
	switch {
	case strings.EqualFold(postponed, "yes") || s == "postponed" || s == "pst":
		return StatusPostponed, status
	case strings.HasPrefix(s, "cancel") || s == "canc" || s == "abandoned" || s == "abd":
		return StatusCanceled, status
	case s == "" || s == "not started" || s == "ns" || s == "tbd" || s == "time to be defined":
		return StatusScheduled, ""
	case s == "match finished" || s == "ft" || s == "aet" || s == "pen" || s == "finished" || s == "aot" ||
		s == "after over time" || strings.HasPrefix(s, "final"):
		return StatusFinal, status
	}
	return StatusLive, status
}

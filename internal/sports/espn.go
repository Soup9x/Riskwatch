package sports

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ESPNBaseURL is ESPN's public site API.
const ESPNBaseURL = "https://site.api.espn.com/apis/site/v2/sports"

// ESPN reads schedules from ESPN's public (unauthenticated, undocumented)
// JSON API: /{sport}/{league}/scoreboard?dates=YYYYMMDD and /teams.
// Racing scoreboards list one event per race weekend with a competition per
// session, so they are fetched by year and each session becomes an event.
type ESPN struct {
	BaseURL string
	HTTP    *http.Client
}

// espnZone is the zone ESPN's ?dates= days are counted in.
var espnZone = mustZone("America/New_York")

func mustZone(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

type espnTeam struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	ShortDisplayName string `json:"shortDisplayName"`
	Abbreviation     string `json:"abbreviation"`
	Location         string `json:"location"`
	Color            string `json:"color"`
	Logo             string `json:"logo"`
	Logos            []struct {
		Href string `json:"href"`
	} `json:"logos"`
}

func (t espnTeam) data() *TeamData {
	if t.ID == "" || t.DisplayName == "" {
		return nil
	}
	logo := t.Logo
	if logo == "" && len(t.Logos) > 0 {
		logo = t.Logos[0].Href
	}
	return &TeamData{ExtID: t.ID, Name: t.DisplayName, ShortName: t.ShortDisplayName, Abbreviation: t.Abbreviation,
		Location: t.Location, LogoURL: logo, Color: t.Color}
}

// espnScore is a score: a string in scoreboards, an object with a
// displayValue in some other ESPN responses. Anything else is ignored rather
// than failing the refresh.
type espnScore string

func (e *espnScore) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*e = espnScore(s)
		return nil
	}
	var n json.Number
	if json.Unmarshal(b, &n) == nil {
		*e = espnScore(n.String())
		return nil
	}
	var o struct {
		DisplayValue string `json:"displayValue"`
	}
	if json.Unmarshal(b, &o) == nil {
		*e = espnScore(o.DisplayValue)
	}
	return nil
}

type espnStatus struct {
	Type struct {
		Name        string `json:"name"`
		State       string `json:"state"`
		Completed   bool   `json:"completed"`
		Detail      string `json:"detail"`
		ShortDetail string `json:"shortDetail"`
	} `json:"type"`
}

func (s espnStatus) status() (string, string) {
	detail := s.Type.ShortDetail
	if detail == "" {
		detail = s.Type.Detail
	}
	switch {
	case strings.Contains(s.Type.Name, "POSTPONED"):
		return StatusPostponed, detail
	case strings.Contains(s.Type.Name, "CANCELED"), strings.Contains(s.Type.Name, "CANCELLED"),
		strings.Contains(s.Type.Name, "ABANDONED"):
		return StatusCanceled, detail
	case s.Type.State == "in":
		return StatusLive, detail
	case s.Type.State == "post" || s.Type.Completed:
		return StatusFinal, detail
	}
	return StatusScheduled, detail
}

type espnVenue struct {
	FullName string `json:"fullName"`
	Address  struct {
		City    string `json:"city"`
		State   string `json:"state"`
		Country string `json:"country"`
	} `json:"address"`
}

type espnCompetition struct {
	ID        string     `json:"id"`
	Date      string     `json:"date"`
	TimeValid *bool      `json:"timeValid"`
	Status    espnStatus `json:"status"`
	Type      struct {
		ID           string `json:"id"`
		Abbreviation string `json:"abbreviation"`
		Text         string `json:"text"`
	} `json:"type"`
	Venue       espnVenue `json:"venue"`
	Competitors []struct {
		HomeAway string    `json:"homeAway"`
		Team     espnTeam  `json:"team"`
		Score    espnScore `json:"score"`
	} `json:"competitors"`
}

type espnEvent struct {
	ID        string     `json:"id"`
	Date      string     `json:"date"`
	EndDate   string     `json:"endDate"`
	Name      string     `json:"name"`
	ShortName string     `json:"shortName"`
	TimeValid *bool      `json:"timeValid"`
	Status    espnStatus `json:"status"`
	Season    struct {
		Year int `json:"year"`
	} `json:"season"`
	Week struct {
		Number int `json:"number"`
	} `json:"week"`
	Circuit struct {
		FullName string `json:"fullName"`
		Address  struct {
			City    string `json:"city"`
			Country string `json:"country"`
		} `json:"address"`
	} `json:"circuit"`
	Competitions []espnCompetition `json:"competitions"`
}

type espnScoreboard struct {
	Leagues []struct {
		Name  string `json:"name"`
		Logos []struct {
			Href string `json:"href"`
		} `json:"logos"`
	} `json:"leagues"`
	Events []espnEvent `json:"events"`
}

type espnTeams struct {
	Sports []struct {
		Leagues []struct {
			Teams []struct {
				Team espnTeam `json:"team"`
			} `json:"teams"`
		} `json:"leagues"`
	} `json:"sports"`
}

// Fetch implements ScheduleProvider.
func (e *ESPN) Fetch(ctx context.Context, l League, from, to time.Time) (Schedule, error) {
	sch := Schedule{From: from, To: to}
	base := strings.TrimRight(e.BaseURL, "/") + "/" + l.SourceKey

	var urls []string
	if l.Kind == KindMotorsport {
		for y := from.In(espnZone).Year(); y <= to.In(espnZone).Year(); y++ {
			urls = append(urls, fmt.Sprintf("%s/scoreboard?dates=%d&limit=500", base, y))
		}
	} else {
		day := from.In(espnZone)
		day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, espnZone)
		for ; day.Before(to); day = day.AddDate(0, 0, 1) {
			urls = append(urls, espnDayURLs(base, l.SourceKey, day)...)
		}
	}

	seen := map[string]bool{}
	for _, u := range urls {
		var sb espnScoreboard
		if err := getJSON(ctx, e.HTTP, u, &sb); err != nil {
			return sch, fmt.Errorf("ESPN %s: %w", l.SourceKey, err)
		}
		if len(sb.Leagues) > 0 {
			sch.LeagueName = sb.Leagues[0].Name
			if len(sb.Leagues[0].Logos) > 0 {
				sch.LogoURL = sb.Leagues[0].Logos[0].Href
			}
		}
		for _, ev := range sb.Events {
			for _, d := range espnEventData(l.Kind, ev) {
				if !seen[d.ExtID] {
					seen[d.ExtID] = true
					sch.Events = append(sch.Events, d)
				}
			}
		}
	}

	if l.Kind == KindTeam {
		// The full team list helps M6's "My teams" even in the off-season.
		// It is optional: a failure here doesn't fail the refresh.
		var tl espnTeams
		if err := getJSON(ctx, e.HTTP, base+"/teams?limit=1000", &tl); err == nil {
			for _, s := range tl.Sports {
				for _, lg := range s.Leagues {
					for _, t := range lg.Teams {
						if d := t.Team.data(); d != nil {
							sch.Teams = append(sch.Teams, *d)
						}
					}
				}
			}
		}
	}
	return sch, nil
}

// espnGroups widens a college scoreboard to the whole division: without
// it ESPN lists only featured/ranked games (a few a day in basketball).
// College football has no Division I group, so FBS (80) and FCS (81) are
// fetched one after the other (FCS playoff games are in December).
func espnGroups(slug string) []string {
	switch slug {
	case "basketball/mens-college-basketball", "basketball/womens-college-basketball":
		return []string{"&groups=50"} // Division I
	case "football/college-football":
		return []string{"&groups=80", "&groups=81"} // FBS, FCS
	}
	return []string{""}
}

// espnDayURLs are the scoreboard URLs of one US-Eastern day.
func espnDayURLs(base, slug string, day time.Time) []string {
	var out []string
	for _, g := range espnGroups(slug) {
		out = append(out, fmt.Sprintf("%s/scoreboard?dates=%s&limit=500%s", base, day.In(espnZone).Format("20060102"), g))
	}
	return out
}

// espnEventData converts one ESPN event: a game, a whole event (golf, MMA)
// or, for racing, one event per session.
func espnEventData(kind Kind, ev espnEvent) []EventData {
	start, ok := parseAPITime(ev.Date)
	if !ok || ev.ID == "" {
		return nil
	}
	season := ""
	if ev.Season.Year > 0 {
		season = fmt.Sprint(ev.Season.Year)
	}
	if kind == KindMotorsport && len(ev.Competitions) > 0 {
		var out []EventData
		for _, c := range ev.Competitions {
			cs, ok := parseAPITime(c.Date)
			if !ok || c.ID == "" {
				continue
			}
			code := c.Type.Abbreviation
			if code == "" {
				code = c.Type.Text
			}
			sess := ParseSession(code)
			label := sess.Label()
			if label == "" {
				label = code
			}
			status, detail := c.Status.status()
			name := ev.Name
			if label != "" {
				name += " - " + label
			}
			out = append(out, EventData{ExtID: c.ID, Name: name, ShortName: ev.ShortName, Start: cs,
				TimeTBD: c.TimeValid != nil && !*c.TimeValid, Status: status, StatusDetail: detail, Meeting: ev.Name,
				MeetingExtID: ev.ID, Session: sess, Venue: ev.Circuit.FullName, City: ev.Circuit.Address.City,
				Country: ev.Circuit.Address.Country, Season: season})
		}
		return out
	}

	d := EventData{ExtID: ev.ID, Name: ev.Name, ShortName: ev.ShortName, Start: start, Season: season}
	d.Status, d.StatusDetail = ev.Status.status()
	if end, ok := parseAPITime(ev.EndDate); ok && end.After(start) {
		d.End = &end
	}
	if ev.Week.Number > 0 {
		d.Round = fmt.Sprint(ev.Week.Number)
	}
	if len(ev.Competitions) > 0 {
		c := ev.Competitions[0]
		if c.TimeValid != nil && !*c.TimeValid {
			d.TimeTBD = true
		}
		d.Venue, d.City, d.Country = c.Venue.FullName, c.Venue.Address.City, c.Venue.Address.Country
		if kind == KindTeam && len(c.Competitors) == 2 {
			for _, cp := range c.Competitors {
				// A score before kick-off is a placeholder "0".
				score := ""
				if d.Status == StatusLive || d.Status == StatusFinal {
					score = string(cp.Score)
				}
				switch cp.HomeAway {
				case "home":
					d.Home, d.HomeScore = cp.Team.data(), score
				case "away":
					d.Away, d.AwayScore = cp.Team.data(), score
				}
			}
		}
	}
	if ev.TimeValid != nil && !*ev.TimeValid {
		d.TimeTBD = true
	}
	return []EventData{d}
}

// Live implements LiveProvider: the scoreboards of the given US-Eastern
// days, for status and score updates of games in progress.
func (e *ESPN) Live(ctx context.Context, l League, days []time.Time) ([]EventData, error) {
	if l.Kind != KindTeam {
		return nil, nil
	}
	base := strings.TrimRight(e.BaseURL, "/") + "/" + l.SourceKey
	var out []EventData
	seen := map[string]bool{}
	for _, day := range days {
		for _, u := range espnDayURLs(base, l.SourceKey, day) {
			var sb espnScoreboard
			if err := getJSON(ctx, e.HTTP, u, &sb); err != nil {
				return out, fmt.Errorf("ESPN %s: %w", l.SourceKey, err)
			}
			for _, ev := range sb.Events {
				if seen[ev.ID] { // a game between the two groups is in both
					continue
				}
				seen[ev.ID] = true
				out = append(out, espnEventData(l.Kind, ev)...)
			}
		}
	}
	return out, nil
}

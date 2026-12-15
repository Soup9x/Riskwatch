package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

func TestSportsAPI(t *testing.T) {
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	_, viewer := env.viewer(t, "fan", 1)

	// A provider whose event streams carry times (synthetic names).
	ny, _ := time.LoadLocation("America/New_York")
	at := time.Now().Add(48 * time.Hour).In(ny).Format("2006 01 02 15:04:05")
	playlist := fmt.Sprintf(`#EXTM3U
#EXTINF:-1 group-title="F1 Events",(Brand) (F1) 001 | Formula 1: Sample Bay: Qualifying [Main Broadcast] (%[1]s)
http://provider.example.test/live/u/p/11.ts
#EXTINF:-1 group-title="F1 Events",(Brand) (F1) 002 | Formula 1: Sample Bay: Qualifying [Onboard] (%[1]s)
http://provider.example.test/live/u/p/12.ts
#EXTINF:-1 group-title="F1 Events",(F1TV 47) | (2098 12 31 08:00:33)
http://provider.example.test/live/u/p/13.ts
#EXTINF:-1 group-title="News",Sample News HD
http://provider.example.test/live/u/p/14.ts
`, at)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)

	// Viewers read; only admins change leagues.
	call(t, viewer, "POST", "/api/v1/sports/leagues", `{"source":"provider","name":"x","group_filter":"F1"}`, 403, nil)
	call(t, viewer, "GET", "/api/v1/sports/catalog", "", 403, nil)

	var l sports.League
	call(t, admin, "POST", "/api/v1/sports/leagues",
		`{"source":"provider","name":"F1 from my provider","group_filter":"^F1","enabled":false}`, 201, &l)
	if l.Source != sports.SourceProvider || l.TimeZone != "America/New_York" || l.Refreshing {
		t.Fatalf("league = %+v", l)
	}
	call(t, admin, "POST", "/api/v1/sports/leagues", `{"source":"provider","name":"x"}`, 400, nil)
	call(t, admin, "POST", fmt.Sprintf("/api/v1/sports/leagues/%d/refresh", l.ID), "", 202, nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		call(t, admin, "GET", fmt.Sprintf("/api/v1/sports/leagues/%d", l.ID), "", 200, &l)
		if !l.Refreshing && l.LastRefreshAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if l.EventCount != 1 || l.LastError != "" {
		t.Fatalf("league after refresh = %+v", l)
	}
	var refreshes []sports.Refresh
	call(t, admin, "GET", fmt.Sprintf("/api/v1/sports/leagues/%d/refreshes", l.ID), "", 200, &refreshes)
	if len(refreshes) != 1 || refreshes[0].Status != "ok" || refreshes[0].Added != 1 {
		t.Errorf("refreshes = %+v", refreshes)
	}

	var pg page[sports.Event]
	call(t, viewer, "GET", "/api/v1/sports/events?q=sample+qualifying", "", 200, &pg)
	if pg.Total != 1 || len(pg.Items[0].Streams) != 2 || pg.Items[0].Name != "Sample Bay Grand Prix - Qualifying" ||
		pg.Items[0].SessionLabel != "Qualifying" {
		t.Fatalf("events = %+v", pg)
	}
	var ev sports.Event
	call(t, viewer, "GET", fmt.Sprintf("/api/v1/sports/events/%d", pg.Items[0].ID), "", 200, &ev)
	if ev.Meeting != "Sample Bay Grand Prix" {
		t.Errorf("event = %+v", ev)
	}
	call(t, viewer, "GET", "/api/v1/sports/events/999", "", 404, nil)
	call(t, viewer, "GET", "/api/v1/sports/events?from=yesterday", "", 400, nil)
	from := url.QueryEscape(time.Now().Format(time.RFC3339))
	call(t, viewer, "GET", "/api/v1/sports/events?from="+from+"&to="+from, "", 400, nil)
	var leagues []sports.League
	call(t, viewer, "GET", "/api/v1/sports/leagues", "", 200, &leagues)
	if len(leagues) != 1 {
		t.Errorf("leagues = %+v", leagues)
	}

	// Parse previews: given names, or a provider league's streams.
	var previews []sports.NamePreview
	call(t, admin, "POST", "/api/v1/sports/parse",
		`{"names":["NBA 01: Hawks vs Owls 7:00 PM ET","F1 01:"],"time_zone":"UTC"}`, 200, &previews)
	if len(previews) != 2 || previews[0].Parsed.Home != "Hawks" || previews[0].Event == "" ||
		!previews[1].Parsed.Placeholder || previews[1].Event != "" {
		t.Errorf("previews = %+v", previews)
	}
	call(t, admin, "POST", "/api/v1/sports/parse", fmt.Sprintf(`{"league_id":%d}`, l.ID), 200, &previews)
	if len(previews) != 3 || previews[2].Event != "" || previews[0].Parsed.Feed != "Main Broadcast" {
		t.Errorf("league previews = %+v", previews)
	}
	call(t, admin, "POST", "/api/v1/sports/parse", `{"names":[]}`, 400, nil)
	call(t, admin, "POST", "/api/v1/sports/parse", `{"names":["x"],"time_zone":"Nowhere/Land"}`, 400, nil)

	// Catalog leagues; duplicates conflict.
	var catalog []sports.CatalogItem
	call(t, admin, "GET", "/api/v1/sports/catalog", "", 200, &catalog)
	if len(catalog) == 0 {
		t.Error("empty catalog")
	}
	call(t, admin, "POST", "/api/v1/sports/leagues", `{"source":"espn","source_key":"hockey/nhl","enabled":false}`, 201, nil)
	var e apiError
	call(t, admin, "POST", "/api/v1/sports/leagues", `{"source":"espn","source_key":"hockey/nhl"}`, 409, &e)
	if e.Error.Code != "conflict" {
		t.Errorf("conflict = %+v", e)
	}
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/sports/leagues/%d", l.ID), `{"name":"Renamed"}`, 200, &l)
	if l.Name != "Renamed" || !strings.Contains(l.GroupFilter, "F1") {
		t.Errorf("updated = %+v", l)
	}
	// M6: follow the league, spoiler-free, followed filter, meeting, search, calendar.
	var mine sports.Follows
	call(t, viewer, "GET", "/api/v1/me/sports", "", 200, &mine)
	if !mine.SpoilerFree || len(mine.Leagues) != 0 {
		t.Errorf("default follows = %+v", mine)
	}
	call(t, viewer, "GET", "/api/v1/sports/events?followed=true", "", 200, &pg)
	if pg.Total != 0 {
		t.Errorf("followed events before following = %+v", pg)
	}
	call(t, viewer, "PATCH", "/api/v1/me/sports", fmt.Sprintf(`{"league_ids":[%d],"spoiler_free":false}`, l.ID), 200, &mine)
	if mine.SpoilerFree || len(mine.Leagues) != 1 || mine.Leagues[0].Name != "Renamed" {
		t.Errorf("follows = %+v", mine)
	}
	call(t, viewer, "PATCH", "/api/v1/me/sports", `{"team_ids":[12345]}`, 400, nil)
	call(t, viewer, "PATCH", "/api/v1/me/sports", `{"teams":[1]}`, 400, nil)
	call(t, viewer, "GET", "/api/v1/sports/events?followed=true&watch=true", "", 200, &pg)
	if pg.Total != 1 || pg.Items[0].Channels == nil {
		t.Errorf("followed events = %+v", pg)
	}
	call(t, admin, "GET", "/api/v1/sports/events?followed=true", "", 200, &pg)
	if pg.Total != 0 {
		t.Errorf("admin follows nothing but got %+v", pg)
	}
	call(t, viewer, "GET", fmt.Sprintf("/api/v1/sports/events?meeting_of=%d", ev.ID), "", 200, &pg)
	if pg.Total != 1 {
		t.Errorf("meeting sessions = %+v", pg)
	}
	var found struct {
		Events      []sports.Event `json:"events"`
		EventsTotal int            `json:"events_total"`
	}
	call(t, viewer, "GET", "/api/v1/search?q=f1+quali", "", 200, &found)
	if found.EventsTotal != 1 || found.Events[0].ID != ev.ID {
		t.Errorf("sports search = %+v", found)
	}
	var outs Outputs
	call(t, viewer, "GET", "/api/v1/me/outputs", "", 200, &outs)
	if !strings.HasSuffix(outs.CalendarURL, "/sports.ics") {
		t.Fatalf("calendar url = %q", outs.CalendarURL)
	}
	u, _ := url.Parse(outs.CalendarURL)
	req := httptest.NewRequest(http.MethodGet, u.Path, nil)
	rec := httptest.NewRecorder()
	env.h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/calendar") ||
		!strings.Contains(body, "SUMMARY:Sample Bay Grand Prix - Qualifying") ||
		!strings.Contains(body, "X-WR-CALNAME:Riskwatch: my teams") {
		t.Errorf("calendar = %d %q", rec.Code, body)
	}
	rec = httptest.NewRecorder()
	env.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/o/not-a-token/sports.ics", nil))
	if rec.Code != 401 {
		t.Errorf("bad token calendar = %d", rec.Code)
	}

	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/sports/leagues/%d", l.ID), "", 204, nil)
	call(t, viewer, "GET", "/api/v1/sports/events", "", 200, &pg)
	if pg.Total != 0 {
		t.Errorf("events after delete = %+v", pg)
	}
}

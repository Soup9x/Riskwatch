package server

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/auto"
	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

func TestAutoChannelsAPI(t *testing.T) {
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	_, viewer := env.viewer(t, "fan", 1)

	// Synthetic provider names: one session about to start, its onboard
	// feed, an empty slot and a linear channel.
	ny, _ := time.LoadLocation("America/New_York")
	at := time.Now().Add(time.Hour).In(ny).Format("2006 01 02 15:04:05")
	playlist := fmt.Sprintf(`#EXTM3U
#EXTINF:-1 group-title="F1 Events",(Brand) (F1) 001 | Formula 1: Sample Bay: Qualifying [Main Broadcast] (%[1]s)
http://provider.example.test/live/u/p/11.ts
#EXTINF:-1 group-title="F1 Events",(Brand) (F1) 002 | Formula 1: Sample Bay: Qualifying [Onboard] (%[1]s)
http://provider.example.test/live/u/p/12.ts
#EXTINF:-1 group-title="F1 Events",(F1TV 47) | (2098 12 31 08:00:33)
http://provider.example.test/live/u/p/13.ts
#EXTINF:-1 group-title="F1 Events",(ES) (DZ) Sample Motor TV (FHD)
http://provider.example.test/live/u/p/14.ts
#EXTINF:-1 group-title="News",Sample News HD
http://provider.example.test/live/u/p/15.ts
`, at)
	call(t, admin, "POST", "/api/v1/providers", `{"name":"Up","kind":"m3u_upload"}`, 201, nil)
	call(t, admin, "POST", "/api/v1/providers/1/upload", playlist, 200, nil)

	// The schedule comes from the provider's own names here.
	var l sports.League
	call(t, admin, "POST", "/api/v1/sports/leagues", `{"source":"provider","name":"F1","group_filter":"^F1","enabled":false}`, 201, &l)
	if _, err := env.sports.RefreshNow(t.Context(), l.ID, false); err != nil {
		t.Fatal(err)
	}

	call(t, viewer, "GET", "/api/v1/auto/sources", "", 403, nil)
	call(t, admin, "POST", "/api/v1/auto/sources", `{"name":"F1","group_include":"("}`, 400, nil)
	var src auto.Source
	call(t, admin, "POST", "/api/v1/auto/sources", `{"name":"F1","group_include":"^F1"}`, 201, &src)
	if src.GroupMode != "league" || !src.EventChannels || src.AlternateFeeds {
		t.Fatalf("source = %+v", src)
	}

	var prev auto.Preview
	call(t, admin, "GET", fmt.Sprintf("/api/v1/auto/sources/%d/preview", src.ID), "", 200, &prev)
	if prev.Counts[auto.KindEvent] != 1 || prev.Counts[auto.KindAlternate] != 1 || prev.Counts[auto.KindPlaceholder] != 1 ||
		prev.Counts[auto.KindRegular] != 1 || prev.Channels != 2 {
		t.Fatalf("preview = %+v", prev)
	}

	var res auto.Result
	call(t, admin, "POST", "/api/v1/auto/run", "", 200, &res)
	if res.ChannelsCreated != 2 || res.EventChannels != 1 || res.RegularChannels != 1 {
		t.Fatalf("run = %+v", res)
	}
	var page struct {
		Items []channels.Channel `json:"items"`
	}
	call(t, viewer, "GET", "/api/v1/channels?q=qualifying", "", 200, &page)
	if len(page.Items) != 1 || page.Items[0].Auto == nil || page.Items[0].Auto.Kind != "event" || !page.Items[0].Auto.Active ||
		!strings.HasPrefix(page.Items[0].Name, "F1: ") {
		t.Fatalf("event channel = %+v", page.Items)
	}
	ev := page.Items[0]

	// Editing locks the field; unlocking hands it back.
	var ch channels.Channel
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/channels/%d", ev.ID), `{"name":"Quali"}`, 200, &ch)
	if len(ch.Auto.Locked) != 1 || ch.Auto.Locked[0] != "name" {
		t.Fatalf("locks = %+v", ch.Auto)
	}
	call(t, admin, "PATCH", fmt.Sprintf("/api/v1/channels/%d", ev.ID), `{"unlock":["name"]}`, 200, &ch)
	call(t, admin, "POST", "/api/v1/auto/run", "", 200, &res)
	call(t, admin, "GET", fmt.Sprintf("/api/v1/channels/%d", ev.ID), "", 200, &ch)
	if ch.Name != ev.Name || len(ch.Auto.Locked) != 0 {
		t.Fatalf("unlocked channel = %+v", ch)
	}

	// The onboard feed is watchable as a feed of the event; the news stream
	// is not linked to anything.
	call(t, viewer, "GET", "/api/v1/streams/5/watch", "", 404, nil)

	// Fix: the onboard is "not an event".
	call(t, admin, "GET", "/api/v1/streams/2/event-candidates", "", 200, nil)
	call(t, admin, "PUT", "/api/v1/streams/2/event-link", `{"mode":"manual"}`, 400, nil)
	call(t, admin, "PUT", "/api/v1/streams/2/event-link", `{"mode":"ignored"}`, 200, &res)
	call(t, admin, "GET", fmt.Sprintf("/api/v1/auto/sources/%d/preview?kind=ignored", src.ID), "", 200, &prev)
	if prev.Total != 1 || prev.Items[0].StreamID != 2 {
		t.Fatalf("ignored preview = %+v", prev)
	}

	var issues struct {
		Items   []auto.Issue      `json:"items"`
		Summary auto.IssueSummary `json:"summary"`
	}
	call(t, admin, "GET", "/api/v1/auto/issues", "", 200, &issues)
	call(t, admin, "GET", "/api/v1/auto/issues?kind=bogus", "", 400, nil)
	call(t, admin, "POST", "/api/v1/auto/issues/bulk", `{"ids":[1],"action":"bogus"}`, 400, nil)
	call(t, viewer, "POST", "/api/v1/auto/issues/bulk", `{"ids":[1],"action":"dismiss"}`, 403, nil)
	var bulk auto.BulkResult
	call(t, admin, "POST", "/api/v1/auto/issues/bulk", `{"ids":[999],"action":"dismiss"}`, 200, &bulk)
	if bulk.Updated != 0 || bulk.Skipped != 1 {
		t.Fatalf("bulk = %+v", bulk)
	}

	// The Add form previews settings before they are saved.
	call(t, admin, "POST", "/api/v1/auto/sources/preview", `{"group_include":"("}`, 400, nil)
	call(t, admin, "POST", fmt.Sprintf("/api/v1/auto/sources/preview?source_id=%d&kind=ignored", src.ID), `{}`, 200, &prev)
	if prev.Total != 1 {
		t.Fatalf("draft preview = %+v", prev)
	}
	call(t, admin, "POST", "/api/v1/auto/sources/preview?source_id=999", `{}`, 404, nil)

	// Channel state filters.
	var states struct {
		Items  []channels.Channel    `json:"items"`
		Total  int                   `json:"total"`
		States *channels.StateCounts `json:"states"`
	}
	// The session is about to start: listed already, but upcoming until it starts.
	call(t, viewer, "GET", "/api/v1/channels?state=upcoming,regular&counts=true", "", 200, &states)
	if states.States == nil || states.States.Live != 0 || states.States.Upcoming != 1 || states.Total != states.States.Upcoming+states.States.Regular {
		t.Fatalf("states = %+v", states)
	}
	call(t, viewer, "GET", "/api/v1/channels?state=bogus", "", 400, nil)

	// Deleting an automatic channel is remembered and can be undone.
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/channels/%d", ev.ID), "", 204, nil)
	var ignored []auto.Ignored
	call(t, admin, "GET", "/api/v1/auto/ignored", "", 200, &ignored)
	if len(ignored) != 1 {
		t.Fatalf("ignored = %+v", ignored)
	}
	call(t, admin, "DELETE", "/api/v1/auto/ignored?key="+url.QueryEscape(ignored[0].Key), "", 204, nil)
	call(t, admin, "POST", "/api/v1/auto/run", "", 200, &res)
	if res.ChannelsCreated != 1 {
		t.Fatalf("restored run = %+v", res)
	}

	var set auto.Settings
	call(t, admin, "PATCH", "/api/v1/auto/settings", `{"event_lead_minutes":90}`, 200, &set)
	if set.EventLeadMinutes != 90 {
		t.Fatalf("settings = %+v", set)
	}
	call(t, admin, "GET", "/api/v1/auto/status", "", 200, nil)
	call(t, admin, "DELETE", fmt.Sprintf("/api/v1/auto/sources/%d", src.ID), "", 204, nil)
}

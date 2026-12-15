package server

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
)

func TestGuideAPIFlow(t *testing.T) {
	h := newCatalogServer(t, "test-key")
	call(t, h, "POST", "/api/v1/providers", `{"name":"Upload","kind":"m3u_upload"}`, 201, nil)
	call(t, h, "POST", "/api/v1/providers/1/upload", testPlaylist, 200, nil)
	call(t, h, "POST", "/api/v1/channels", `{"name":"ESPN","number":1,"stream_ids":[1]}`, 201, nil)
	call(t, h, "POST", "/api/v1/channels", `{"name":"BBC One","number":2}`, 201, nil)
	call(t, h, "POST", "/api/v1/channels", `{"name":"Mystery","number":3}`, 201, nil)

	var src epg.Source
	call(t, h, "POST", "/api/v1/guide/sources", `{"name":"File","kind":"xmltv_upload"}`, 201, &src)
	call(t, h, "POST", "/api/v1/guide/sources", `{"name":"Bad","kind":"xmltv_url","url":"ftp://x"}`, 400, nil)

	start := time.Now().UTC().Truncate(time.Hour)
	ts := func(d time.Duration) string { return start.Add(d).Format("20060102150405 +0000") }
	doc := fmt.Sprintf(`<tv>
		<channel id="espn.us"><display-name>ESPN US</display-name></channel>
		<channel id="bbc1.uk"><display-name>BBC One HD</display-name></channel>
		<programme channel="espn.us" start="%s" stop="%s"><title>SportsCenter</title></programme>
		<programme channel="bbc1.uk" start="%s" stop="%s"><title>News</title></programme>
	</tv>`, ts(0), ts(time.Hour), ts(0), ts(2*time.Hour))
	var rec epg.Refresh
	call(t, h, "POST", fmt.Sprintf("/api/v1/guide/sources/%d/upload", src.ID), doc, 200, &rec)
	if rec.Status != "ok" || rec.Programmes != 2 {
		t.Fatalf("upload = %+v", rec)
	}

	var maps struct {
		Items   []epg.Mapping      `json:"items"`
		Summary epg.MappingSummary `json:"summary"`
	}
	call(t, h, "GET", "/api/v1/guide/mappings", "", 200, &maps)
	if maps.Summary.Total != 3 || maps.Summary.Matched != 2 || maps.Summary.Unmatched != 1 {
		t.Fatalf("summary = %+v", maps.Summary)
	}
	if m := maps.Items[0]; m.GuideChannel == nil || m.GuideChannel.XMLTVID != "espn.us" || m.Confidence < 0.9 {
		t.Fatalf("espn mapping = %+v", m)
	}
	call(t, h, "GET", "/api/v1/guide/mappings?status=bogus", "", 400, nil)

	var sg []epg.Suggestion
	call(t, h, "GET", "/api/v1/channels/2/guide/suggestions", "", 200, &sg)
	if len(sg) == 0 || sg[0].GuideChannel.XMLTVID != "bbc1.uk" {
		t.Fatalf("suggestions = %+v", sg)
	}
	var m epg.Mapping
	call(t, h, "PUT", "/api/v1/channels/3/guide", fmt.Sprintf(`{"mode":"manual","guide_channel_id":%d}`, sg[0].GuideChannel.ID), 200, &m)
	if m.Mode != "manual" || m.Effective != "guide" {
		t.Fatalf("manual = %+v", m)
	}
	call(t, h, "PUT", "/api/v1/channels/3/guide", `{"mode":"manual"}`, 400, nil)
	call(t, h, "PUT", "/api/v1/channels/99/guide", `{"mode":"none"}`, 404, nil)

	var g epg.Guide
	call(t, h, "GET", "/api/v1/guide?hours=3&start="+url.QueryEscape(start.Format(time.RFC3339)), "", 200, &g)
	if g.Total != 3 || len(g.Channels[0].Programmes) != 1 || g.Channels[0].Programmes[0].Title != "SportsCenter" {
		t.Fatalf("guide = %+v", g)
	}
	call(t, h, "GET", "/api/v1/guide?start=yesterday", "", 400, nil)

	var set epg.Settings
	call(t, h, "PATCH", "/api/v1/guide/settings", `{"dummy_minutes":30}`, 200, &set)
	if set.DummyMinutes != 30 || !set.DummyUnmatched {
		t.Fatalf("settings = %+v", set)
	}
	call(t, h, "PATCH", "/api/v1/guide/settings", `{"match_threshold":2}`, 400, nil)
	call(t, h, "POST", "/api/v1/guide/match", "", 200, nil)
	call(t, h, "DELETE", fmt.Sprintf("/api/v1/guide/sources/%d", src.ID), "", 204, nil)
	call(t, h, "GET", fmt.Sprintf("/api/v1/guide/sources/%d", src.ID), "", 404, nil)
}

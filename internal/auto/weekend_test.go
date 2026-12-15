package auto

import (
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

// A race weekend listing shaped like a real provider's (synthetic names):
// several providers' feeds of one practice session, driver feeds, driver
// info streams, another broadcaster, shows and an unscheduled F2 session.
func TestF1WeekendFeeds(t *testing.T) {
	f := newFixture(t)
	p3Start := time.Date(2026, 12, 5, 14, 5, 0, 0, time.UTC) // 09:05 US Eastern
	f.now = p3Start.Add(-30 * time.Minute)
	f1 := f.league("thesportsdb", "F1", "Formula 1", "motorsport", "motorsport")
	// The schedule only says "Practice"; the feeds know it is Practice 3.
	p3 := f.event(f1, "p3", "Sample Grand Prix - Practice", p3Start, "Sample Grand Prix", sports.SessionPractice, nil, nil)

	names := []string{
		"(Brand) (F1) 001 | Formula 1: Sample: Practice 3 [Main Broadcast] (UHD) (2026 12 05 09:05:00)",
		"(F1TV 06) | 2623 Sample GP F1 Practice 3 (2026 12 05 09:30:00)",
		"(Brand) (F1) 010 | Formula 1: Sample: Practice 3 [Driver One] (2026 12 05 09:05:45)",
		"(Brand) (F1) 027 | Formula 1: Sample: Practice 3 (Other TV) [Other TV] (2026 12 05 09:10:00)",
		"Driver One | Team Red | DRO",
		"Driver Two | Team Blue | DRT",
		"(F1TV 03) | 2623 Sample GP F2 Sprint Race (2026 12 05 10:15:00)",
		"(Brand) (F2) 004 | Formula 2: Sample: Sprint [Driver Three] (2026 12 05 10:15:00)",
		"(F1TV 07) | 2623 Sample GP F1 PreQualifying Show (2026 12 05 11:00:00)",
		"(F1TV 08) | 2623 Sample GP F1 Weekend WarmUp (2026 12 05 08:00:00)",
	}
	ids := map[string]int64{}
	for _, n := range names {
		ids[n] = f.stream(f.provA, "F1 Weekend", n)
	}
	f.source(SourceInput{Name: ptr("F1"), GroupInclude: ptr("^F1 Weekend$")})
	f.run()

	got := f.channelsByKey()
	want := map[string]int{ // channel name -> streams
		"F1: Sample Grand Prix - Practice 3":      2,
		"F2: Sample Grand Prix - Sprint":          1,
		"F1: Sample Grand Prix - Pre-qualifying":  1,
		"F1: Sample Grand Prix - Weekend warm-up": 1,
	}
	if len(got) != len(want) {
		t.Fatalf("channels = %v, want %v", got, want)
	}
	for name, n := range want {
		if _, c := f.findByName(name); len(c.streams) != n {
			t.Errorf("%s: streams = %v", name, c.streams)
		}
	}
	if c := got["e:"+itoa(p3)]; c.name != "F1: Sample Grand Prix - Practice 3" {
		t.Errorf("practice channel = %+v", c)
	}

	// Driver feeds, driver info streams and the other broadcaster are listed
	// on the practice, not channels.
	for _, n := range []string{names[2], names[3], names[4], names[5]} {
		var alt bool
		if err := f.db.QueryRowContext(f.ctx, `SELECT alternate FROM event_stream_links WHERE stream_id = ? AND event_id = ?`,
			ids[n], p3).Scan(&alt); err != nil || !alt {
			t.Errorf("%q not linked to the practice as an alternate: %v", n, err)
		}
	}

	pv, err := f.svc.Preview(f.ctx, 1, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range pv.Items {
		switch it.Name {
		case names[4]:
			if it.Kind != KindCamera {
				t.Errorf("driver info stream kind = %s", it.Kind)
			}
		case names[3]:
			if it.Parsed.Feed != "Other TV" || it.Parsed.Meeting != "Sample Grand Prix" {
				t.Errorf("broadcaster feed parsed as %+v", it.Parsed)
			}
		case names[7]:
			if it.Channel != "" || !strings.Contains(it.Note, "alternate feeds are off") ||
				!strings.Contains(it.Note, "F2: Sample Grand Prix - Sprint") {
				t.Errorf("unscheduled alternate: channel %q, note %q", it.Channel, it.Note)
			}
		}
	}
	// Shows aren't in schedules, so they aren't problems to fix.
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", sum)
	}
}

// Changing a source's filters removes the channels it no longer produces,
// except ones the user edited; a disabled provider pauses rather than removes.
func TestSourceChangeCleansUp(t *testing.T) {
	f := newFixture(t)
	f.stream(f.provA, "Sports", "Sample Sports 1")
	f.stream(f.provA, "Sports", "Sample Sports 2")
	f.stream(f.provA, "Sports", "Sample Sports 3")
	f.stream(f.provB, "Other", "Other Sports 1")
	src := f.source(SourceInput{Name: ptr("All")})
	f.run()
	if n := len(f.channelsByKey()); n != 4 {
		t.Fatalf("channels = %v", f.channelsByKey())
	}
	_, two := f.findByName("Sample Sports 2")
	if _, err := f.chans.Update(f.ctx, two.id, channels.Input{Name: ptr("My Sports 2")}); err != nil {
		t.Fatal(err)
	}

	// Provider B switched off: its channel waits.
	f.exec(`UPDATE providers SET enabled = ? WHERE id = ?`, false, f.provB)
	if res := f.run(); res.ChannelsRemoved != 0 {
		t.Fatalf("disabled provider removed channels: %+v", res)
	}

	// The source now skips Sample Sports 1-2: 1 goes, the edited 2 stays.
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{NameExclude: ptr(`sports [12]$`)}); err != nil {
		t.Fatal(err)
	}
	res := f.run()
	got := f.channelsByKey()
	if res.ChannelsRemoved != 1 || len(got) != 3 {
		t.Fatalf("after filter change: %+v %v", res, got)
	}
	f.findByName("My Sports 2")
	f.findByName("Sample Sports 3")
	f.findByName("Other Sports 1")
}

// Regular channels pick up the same channel from groups no source claims as
// backups, and a merely similar guide channel lends its guide, not its name.
func TestRegularBackupsAndGuideNames(t *testing.T) {
	f := newFixture(t)
	src := f.exec(`INSERT INTO epg_sources (name, kind, generation, created_at, updated_at) VALUES ('Guide', 'xmltv_upload', 1, ?, ?)`, f.now, f.now)
	f.exec(`INSERT INTO epg_channels (source_id, xmltv_id, name, icon_url, seen_generation, first_seen_at)
		VALUES (?, 'samplechannel.us', 'F1 Channel', '', 1, ?)`, src, f.now)
	f.exec(`INSERT INTO epg_channels (source_id, xmltv_id, name, icon_url, seen_generation, first_seen_at)
		VALUES (?, 'SportsNet.us', 'Sample Regional Sports Net', '', 1, ?)`, src, f.now)

	f.stream(f.provA, "Motor", "F1 TV")
	f.stream(f.provA, "Motor", "Sample Sports 1")
	f.stream(f.provA, "Motor", "Sample Regional Sports Net East") // similar to the guide channel
	f.stream(f.provA, "UK Sports", "UK: Sample Sports 1 HD")      // same channel, other group
	f.stream(f.provA, "UK Sports", "UK: F1 TV FHD")
	f.stream(f.provA, "UK Sports", "UK: Sample Sports 1 Replay") // skipped by the source's pattern
	f.stream(f.provA, "UK Sports", "NBA 01: Raptors vs Hornets 7:00 PM ET")
	f.stream(f.provB, "Other", "Sample Sports 1") // another provider: the source is provider A only
	f.source(SourceInput{Name: ptr("Motor"), ProviderID: &f.provA, GroupInclude: ptr("^Motor$"), NameExclude: ptr("replay")})
	f.run()

	got := f.channelsByKey()
	if len(got) != 3 {
		t.Fatalf("channels = %v", got)
	}
	if _, c := f.findByName("F1 TV"); len(c.streams) != 2 {
		t.Errorf("F1 TV streams = %v", c.streams)
	}
	if _, c := f.findByName("Sample Sports 1"); len(c.streams) != 2 || c.streams[1] != "UK: Sample Sports 1 HD" {
		t.Errorf("Sample Sports 1 streams = %v", c.streams)
	}
	// Fuzzy guide match: the guide is used, the stream keeps its name.
	k, _ := f.findByName("Sample Regional Sports Net East")
	if k != "g:sportsnet.us" {
		t.Errorf("similar channel key = %q", k)
	}
	// Backups are not claimed: sync rules still see them.
	claimed, err := f.svc.ClaimedStreams(f.ctx)
	if err != nil || len(claimed) != 3 {
		t.Errorf("claimed = %v %v", claimed, err)
	}
}

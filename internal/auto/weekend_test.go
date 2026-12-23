package auto

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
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

// Team games listed days ahead as "NFL 08: Home vs Away (12.20 1:00PM ET)"
// match the schedule's "Away at Home"; many new problems send one alert;
// "Link all suggested" links weak suggestions in one go.
func TestNFLSlotsDaysAhead(t *testing.T) {
	f := newFixture(t)
	kick := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC) // 1:00 PM US Eastern
	f.now = kick.Add(-5 * 24 * time.Hour)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	pit := f.team(nfl, "Pittsburgh Steelers", "Steelers", "PIT", "Pittsburgh")
	bal := f.team(nfl, "Baltimore Ravens", "Ravens", "BAL", "Baltimore")
	ind := f.team(nfl, "Indianapolis Colts", "Colts", "IND", "Indianapolis")
	ten := f.team(nfl, "Tennessee Titans", "Titans", "TEN", "Tennessee")
	game := f.event(nfl, "g1", "Baltimore Ravens at Pittsburgh Steelers", kick, "", sports.SessionNone, pit, bal)
	f.event(nfl, "g2", "Tennessee Titans at Indianapolis Colts", kick, "", sports.SessionNone, ind, ten)

	f.stream(f.provA, "NFL", "NFL 08: Steelers vs Ravens (12.20 1:00PM ET)")
	f.stream(f.provA, "NFL", "NFL 10: Titans vs Colts (12.20 1:00PM ET)")
	for i, n := range []string{"Hawks vs Owls", "Bears vs Wolves", "Lions vs Tigers", "Sharks vs Jets"} {
		f.stream(f.provA, "NFL", fmt.Sprintf("NFL %02d: %s (12.20 1:00PM ET)", 20+i, n))
	}
	f.source(SourceInput{Name: ptr("NFL"), GroupInclude: ptr("^NFL$")})
	f.run()

	if c := f.channelsByKey()["e:"+itoa(game)]; len(c.streams) != 1 || c.name != "NFL: Baltimore Ravens @ Pittsburgh Steelers" {
		t.Fatalf("game channel = %+v (all %v)", c, f.channelsByKey())
	}
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Unmatched != 4 {
		t.Fatalf("issues = %+v", sum)
	}
	alerts := 0
	for _, e := range f.bus.Recent(0) {
		if e.Type == EventUnresolved {
			alerts++
			if !strings.Contains(e.Message, "4 event streams") {
				t.Errorf("summary = %q", e.Message)
			}
		}
	}
	if alerts != 1 {
		t.Fatalf("alerts = %d, want one summary", alerts)
	}

	// Link all suggested: nothing here is close enough to link.
	res, err := f.svc.LinkSuggested(f.ctx, 0)
	if err != nil || res.Linked != 0 || res.Skipped != 4 {
		t.Fatalf("link suggested = %+v %v", res, err)
	}
	// A closer schedule entry appears: it is suggested and linked.
	f.event(nfl, "g3", "Owls at Hawks", kick, "", sports.SessionNone,
		f.team(nfl, "Sample Hawks", "Hawks", "HAW", "Sample"), f.team(nfl, "Sample Owls", "Owl", "OWL", "Sample"))
	res, err = f.svc.LinkSuggested(f.ctx, 0.5)
	if err != nil || res.Linked != 1 {
		t.Fatalf("link suggested = %+v %v", res, err)
	}
}

// A team's own channel ("US NFL Sample Hawks") is a backup feed of the team's
// next game, shown around game time, never a 24/7 regular channel.
func TestTeamChannelsFollowGames(t *testing.T) {
	f := newFixture(t)
	kick := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	f.now = kick.Add(-2 * time.Hour)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	haw := f.team(nfl, "Sample Hawks", "Hawks", "HAW", "Sample")
	owl := f.team(nfl, "Other Owls", "Owls", "OWL", "Other")
	f.team(nfl, "Idle Lions", "Lions", "LIO", "Idle")
	game := f.event(nfl, "g1", "Other Owls at Sample Hawks", kick, "", sports.SessionNone, haw, owl)

	f.stream(f.provA, "NFL", "NFL 01: Hawks vs Owls (12.20 1:00PM ET)")
	f.stream(f.provA, "NFL Teams", "US NFL Sample Hawks")
	f.stream(f.provA, "NFL Teams", "Other Owls HD")
	f.stream(f.provA, "NFL Teams", "US NFL Idle Lions") // no game: no channel
	f.stream(f.provA, "NFL Teams", "Hawks")             // one word: just a name
	f.source(SourceInput{Name: ptr("NFL"), GroupInclude: ptr("^NFL")})
	res := f.run()

	got := f.channelsByKey()
	c, ok := got["e:"+itoa(game)]
	if !ok || len(c.streams) != 3 || c.streams[0] != "NFL 01: Hawks vs Owls (12.20 1:00PM ET)" {
		t.Fatalf("game channel = %+v (all %v)", c, got)
	}
	if len(got) != 2 { // the game, and "Hawks" as a regular channel
		t.Fatalf("channels = %v", got)
	}
	// The team channels are backups (failover keeps them after the game's
	// own feed, whatever their picture); the game's slot is not.
	backups := func() (ids []int64, names []string) {
		rows, err := f.db.QueryContext(f.ctx, `SELECT s.id, s.name, cs.backup FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
			WHERE cs.channel_id = ? ORDER BY cs.priority`, c.id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var (
				id     int64
				n      string
				backup bool
			)
			if err := rows.Scan(&id, &n, &backup); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
			if backup {
				names = append(names, n)
			}
		}
		return ids, names
	}
	ids, names := backups()
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"Other Owls HD", "US NFL Sample Hawks"}) {
		t.Errorf("backups = %v", names)
	}
	// Editing the list (here: reversing it) keeps them backups.
	slices.Reverse(ids)
	if _, err := f.chans.SetStreams(f.ctx, c.id, ids); err != nil {
		t.Fatal(err)
	}
	_, names = backups()
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"Other Owls HD", "US NFL Sample Hawks"}) {
		t.Errorf("backups after an edit = %v", names)
	}
	if res.EventFeeds != 4 {
		t.Errorf("counts = %+v", res)
	}
	pv, err := f.svc.Preview(f.ctx, 1, string(KindTeam), 10)
	if err != nil || pv.Total != 3 {
		t.Fatalf("team preview = %+v %v", pv, err)
	}
}

// Real sports groups also hold slates, local stations and unrelated channels.
func TestSportsGroupOddities(t *testing.T) {
	f := newFixture(t)
	kick := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	f.now = kick.Add(-time.Hour)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	haw := f.team(nfl, "Sample Hawks", "Hawks", "HAW", "Sample")
	owl := f.team(nfl, "Other Owls", "Owls", "OWL", "Other")
	game := f.event(nfl, "g1", "Other Owls at Sample Hawks", kick, "", sports.SessionNone, haw, owl)
	mlb := f.league("espn", "MLB", "MLB", "baseball", "team")
	f.team(mlb, "Sample Hawks Baseball", "Hawks", "HWB", "Sample") // same nickname, other league
	f.event(mlb, "b1", "Sample Hawks Baseball game", kick.Add(-30*time.Minute), "", sports.SessionNone, nil, nil)

	for _, n := range []string{"Offline", "Offline ", "No Event Scheduled", "COMING SOON"} {
		f.stream(f.provA, "NFL", n)
	}
	f.stream(f.provA, "NFL", "NFL Teams: CBS Hawks (WAAA) Sample City ST")
	f.stream(f.provA, "NFL", "NFL Teams: FOX Owls Bears (KBBB) Other Town ST")
	f.stream(f.provA, "NFL", "NFL Teams: CBS Comets (WCCC) Far City ST") // unknown team
	f.source(SourceInput{Name: ptr("NFL"), GroupInclude: ptr("^NFL$")})
	res := f.run()

	if res.Placeholders != 4 {
		t.Errorf("slates = %+v", res)
	}
	got := f.channelsByKey()
	if c := got["e:"+itoa(game)]; len(c.streams) != 2 {
		t.Fatalf("game channel = %+v (all %v)", c, got)
	}
	f.findByName("CBS Far City ST (WCCC)")
	if len(got) != 2 {
		t.Fatalf("channels = %v", got)
	}
}

// "Name @ Mon DD h:mm PM :MLS NN" listings: studio shows and games the
// schedule has nothing near (an old listing, the off-season) are not
// problems; a game the schedule should have had still is.
func TestDatedSlotsAndShows(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	mls := f.league("espn", "MLS", "MLS", "soccer", "team")
	reds := f.team(mls, "Sample Reds", "Reds", "RED", "Sample")
	blues := f.team(mls, "Other Blues", "Blues", "BLU", "Other")
	kick := time.Date(2026, 12, 18, 0, 30, 0, 0, time.UTC) // Dec 17, 7:30 PM ET
	f.event(mls, "m1", "Other Blues at Sample Reds", kick, "", sports.SessionNone, reds, blues)

	f.stream(f.provA, "MLS", "MLS Countdown @ Dec 17 5:30 PM :MLS 01")
	f.stream(f.provA, "MLS", "MLS Wrap Up\u2069 @ Dec 17 11:30 PM :MLS 04")
	f.stream(f.provA, "MLS", "Hawks FC vs Owls SC @ Dec 12 6:30 PM :MLS 02")   // past, nothing scheduled then
	f.stream(f.provA, "MLS", "Hawks FC vs Owls SC @ Dec 28 6:30 PM :MLS 05")   // off-season date
	f.stream(f.provA, "MLS", "Lions FC vs Tigers SC @ Dec 17 7:30 PM :MLS 06") // the schedule should have it
	f.stream(f.provA, "MLS", "Sample Reds vs Other Blues @ Dec 17 7:30 PM :MLS 03")
	f.source(SourceInput{Name: ptr("MLS"), GroupInclude: ptr("^MLS$")})
	f.run()

	issues, sum, err := f.svc.Store.ListIssues(f.ctx, "", false)
	if err != nil || sum.Unmatched != 1 {
		t.Fatalf("issues = %+v %+v %v", sum, issues, err)
	}
	for _, is := range issues {
		if strings.Contains(is.Message, `\u`) || !strings.Contains(is.Message, `"Lions FC vs Tigers SC @ Dec 17 7:30 PM :MLS 06"`) {
			t.Errorf("issue message = %q", is.Message)
		}
	}
	got := f.channelsByKey()
	matched := false
	for k, c := range got {
		if strings.HasPrefix(k, "e:") && len(c.streams) == 1 {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("game not matched: %v", got)
	}
}

// Disabling or deleting a source removes the channels it made, except ones
// the user edited; a disabled provider only pauses them.
func TestSourceOffOrDeletedRemovesChannels(t *testing.T) {
	f := newFixture(t)
	f.stream(f.provA, "Live", "Sample Sports 1")
	f.stream(f.provA, "Live", "Sample Sports 2")
	src := f.source(SourceInput{Name: ptr("Live")})
	f.run()
	if n := len(f.channelsByKey()); n != 2 {
		t.Fatalf("channels = %v", f.channelsByKey())
	}
	_, two := f.findByName("Sample Sports 2")
	if _, err := f.chans.Update(f.ctx, two.id, channels.Input{Name: ptr("My Sports 2")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if res := f.run(); res.ChannelsRemoved != 1 {
		t.Fatalf("disabled source: %+v %v", res, f.channelsByKey())
	}
	if err := f.svc.Store.DeleteSource(f.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, err := f.db.QueryContext(f.ctx, `SELECT name FROM channels`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		left = append(left, n)
	}
	_ = rows.Close()
	if len(left) != 1 || left[0] != "My Sports 2" {
		t.Fatalf("after delete: %v", left)
	}
}

// A PPV group: slots named only by a date are idle, never channels; fight
// cards keep their own names.
func TestPPVGroup(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)
	f.stream(f.provA, "PPV Live Events", "PPV 01 | Sunday, 20 December 2026")
	f.stream(f.provA, "PPV Live Events", "PPV 02 | Saturday, 28 February 2026")
	f.stream(f.provA, "PPV Live Events", "UFC 04 :")
	f.stream(f.provA, "PPV Live Events", "PPV 04 | 05:00PM UFC 335 SAMPLE V OTHER (DEC 12)")
	f.source(SourceInput{Name: ptr("PPV"), GroupInclude: ptr("^PPV"), RegularChannels: ptr(true)})
	res := f.run()
	got := f.channelsByKey()
	if res.Placeholders != 3 || len(got) != 1 {
		t.Fatalf("res = %+v channels = %v", res, got)
	}
	for _, c := range got {
		if c.name != "UFC 335 SAMPLE V OTHER" {
			t.Errorf("name = %q", c.name)
		}
	}
}

// More real listing shapes (synthetic names): broadcast feed tags share the
// game's channel, a clock in front of the teams matches a game days ahead,
// slot numbers without a colon, bare slots, and team channels with a team
// code or a league pass prefix.
func TestListingShapes(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC) // Dec 15, 10 PM ET
	nba := f.league("espn", "NBA", "NBA", "basketball", "team")
	hawks := f.team(nba, "Sample Hawks", "Hawks", "SHK", "Sample")
	owls := f.team(nba, "Other Owls", "Owls", "OOW", "Other")
	tonight := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC) // 8 PM ET
	game := f.event(nba, "n1", "Sample Hawks at Other Owls", tonight, "", sports.SessionNone, owls, hawks)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	bears := f.team(nfl, "Sample Bears", "Bears", "SBR", "Sample")
	wolves := f.team(nfl, "Other Wolves", "Wolves", "OWV", "Other")
	sunday := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC) // Sun 1 PM ET
	nflGame := f.event(nfl, "f1", "Sample Bears at Other Wolves", sunday, "", sports.SessionNone, wolves, bears)

	f.stream(f.provA, "NBA", "NBA 01: Sample Hawks @ Other Owls [National Feed] (12.15 8:00 PM ET)")
	f.stream(f.provA, "NBA", "NBA 02: Sample Hawks @ Other Owls [Owls Feed] (12.15 8:00 PM ET)")
	f.stream(f.provA, "NBA", "NBA 11:")
	f.stream(f.provA, "NBA", "No Games Scheduled")
	f.stream(f.provA, "NBA", "US NBA (SHK) Sample Hawks (A)")
	f.stream(f.provA, "NBA", "NBALP: Other Owls")
	f.stream(f.provA, "NFL", "NFL | 11 1pm Bears At Wolves")
	f.stream(f.provA, "NFL", "(NFL) Sample Bears (P)")
	f.stream(f.provA, "MiLB", ":Milb 23")
	f.stream(f.provA, "MiLB", "US (MiLB 035) | (2098 12 31 08:00:27)")
	f.source(SourceInput{Name: ptr("Sports"), RegularChannels: ptr(true)})
	res := f.run()

	got := f.channelsByKey()
	if c := got["e:"+itoa(game)]; len(c.streams) != 4 {
		t.Errorf("NBA game channel = %+v (want both feeds and both team channels)", c)
	}
	if c := got["e:"+itoa(nflGame)]; len(c.streams) != 2 {
		t.Errorf("NFL game channel = %+v", c)
	}
	if len(got) != 2 || res.Placeholders != 4 {
		t.Fatalf("res = %+v channels = %v", res, got)
	}
}

// "NFL | 05 12/26 4:30pm A at B": the date and clock in front are read, so
// the game matches surely, also more than three days ahead (as far as names
// without a time are matched). They used to be weak matches, or unmatched.
func TestDateInFrontOfTeams(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	bears := f.team(nfl, "Sample Bears", "Bears", "SBR", "Sample")
	wolves := f.team(nfl, "Other Wolves", "Wolves", "OWV", "Other")
	hawks := f.team(nfl, "Third Hawks", "Hawks", "THK", "Third")
	owls := f.team(nfl, "Fourth Owls", "Owls", "FOW", "Fourth")
	thu := f.event(nfl, "f1", "Third Hawks at Fourth Owls", time.Date(2026, 12, 25, 1, 15, 0, 0, time.UTC), "",
		sports.SessionNone, owls, hawks)
	sat := f.event(nfl, "f2", "Sample Bears at Other Wolves", time.Date(2026, 12, 26, 21, 30, 0, 0, time.UTC), "",
		sports.SessionNone, wolves, bears)
	f.stream(f.provA, "NFL", "NFL | 05 12/26 4:30pm Bears at Wolves")
	f.stream(f.provA, "NFL", "NFL | 4k TNF 8:15pm Hawks at Owls")
	f.source(SourceInput{Name: ptr("NFL")})
	res := f.run()
	got := f.channelsByKey()
	if len(got) != 2 || len(got["e:"+itoa(thu)].streams) != 1 || len(got["e:"+itoa(sat)].streams) != 1 {
		t.Errorf("res = %+v channels = %v", res, got)
	}
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", sum)
	}
}

// "NHL | 09 8pm A @ B" seen hours after an 8 PM start: the time-only name
// still matches tonight's game (it used to be unmatched, and alerted, once
// the game was past its usual length).
func TestTimeOnlyLateNight(t *testing.T) {
	start := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC) // Dec 15, 8 PM ET
	for _, now := range []time.Time{
		time.Date(2026, 12, 16, 3, 1, 0, 0, time.UTC), // 10:01 PM ET
		time.Date(2026, 12, 16, 5, 1, 0, 0, time.UTC), // 12:01 AM ET
	} {
		f := newFixture(t)
		f.now = now
		nhl := f.league("espn", "NHL", "NHL", "hockey", "team")
		leafs := f.team(nhl, "Sample Maple Leafs", "Maple Leafs", "SML", "Sample")
		wild := f.team(nhl, "Other Wild", "Wild", "OWL", "Other")
		f.event(nhl, "h1", "Sample Maple Leafs at Other Wild", start, "", sports.SessionNone, wild, leafs)
		f.stream(f.provA, "NHL", "NHL | 09 8pm Maple Leafs @ Wild")
		f.source(SourceInput{Name: ptr("NHL")})
		res := f.run()
		if res.Matched != 1 {
			t.Errorf("%s: result = %+v", now, res)
		}
		if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
			t.Errorf("%s: issues = %+v", now, sum)
		}
	}
}

// Every listing shape one provider uses for a single NBA game ends up on
// that game's channel: name timestamps with an "(X In Arena)" feed tag,
// "[Team Feed]", "| Home Stream |" and "@ Mon DD" slots, plus the teams'
// own channels.
func TestOneGameManyShapes(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 5, 31, 0, 0, time.UTC) // 12:31 AM ET
	nba := f.league("espn", "NBA", "NBA", "basketball", "team")
	nug := f.team(nba, "Sample Nuggets", "Nuggets", "SNU", "Sample")
	tb := f.team(nba, "Other Trail Blazers", "Trail Blazers", "OTB", "Other")
	start := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC) // Dec 15, 11 PM ET
	game := f.event(nba, "n1", "Sample Nuggets at Other Trail Blazers", start, "", sports.SessionNone, tb, nug)
	names := []string{
		"(NBA 03) | Trail Blazers vs Nuggets (Nuggets In Arena) (2026 12 15 23:00:00)",
		"(NBA 04) | Trail Blazers vs Nuggets (Nuggets In Arena) (2026 12 15 23:00:05)",
		"NBA 03: Sample Nuggets @ Other Trail Blazers [NBC Feed] (12.15 11:00PM ET)",
		"NBA 03: Sample Nuggets @ Other Trail Blazers | Home Stream | 11:00 PM ET",
		"NBA 04: Sample Nuggets @ Other Trail Blazers [Nuggets Feed] (12.15 11:00PM ET)",
		"NBA 04: Sample Nuggets @ Other Trail Blazers | Away Stream | 11:00 PM ET",
		"Other Trail Blazers vs Sample Nuggets @ Dec 15 11:00 PM :NBA 02",
		"NBALP: Sample Nuggets",
		"US NBA (SNU) Sample Nuggets (A)",
		"US NBA Sample Nuggets (HD) (S)",
	}
	for _, n := range names {
		f.stream(f.provA, "NBA", n)
	}
	f.source(SourceInput{Name: ptr("NBA"), GroupInclude: ptr("^NBA$")})
	f.run()
	got := f.channelsByKey()
	if c := got["e:"+itoa(game)]; len(c.streams) != len(names) || len(got) != 1 {
		t.Fatalf("channels = %v", got)
	}
}

// A deleted channel's entry stays while something still produces it, and
// leaves the list by itself an hour after nothing does.
func TestIgnoredEntriesPrune(t *testing.T) {
	f := newFixture(t)
	f.stream(f.provA, "Live", "Sample Sports 1")
	f.stream(f.provA, "Live", "Sample Sports 2")
	src := f.source(SourceInput{Name: ptr("Live")})
	f.run()
	_, one := f.findByName("Sample Sports 1")
	_, two := f.findByName("Sample Sports 2")
	for _, id := range []int64{one.id, two.id} {
		if err := f.chans.Delete(f.ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		l, err := f.svc.Store.ListIgnored(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	// Deleted two hours ago (on the fixture's clock).
	f.exec(`UPDATE auto_ignores SET created_at = ?`, f.now.Add(-2*time.Hour))
	f.run()
	if n := count(); n != 2 {
		t.Fatalf("still produced, entries = %d", n)
	}
	// The source stops producing Sample Sports 1: its entry goes.
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{NameExclude: ptr(`sports 1$`)}); err != nil {
		t.Fatal(err)
	}
	f.run()
	if n := count(); n != 1 {
		t.Fatalf("after source change, entries = %d", n)
	}
	if len(f.channelsByKey()) != 0 {
		t.Fatalf("deleted channel came back: %v", f.channelsByKey())
	}
	// Restore all.
	if _, err := f.svc.Store.RestoreAllIgnored(f.ctx); err != nil || count() != 0 {
		t.Fatalf("restore all: %v %d", err, count())
	}
	f.run()
	f.findByName("Sample Sports 2")
}

func TestSourceNameInclude(t *testing.T) {
	f := newFixture(t)
	f.stream(f.provA, "PPV Events", "Sample Fight Night 1")
	f.stream(f.provA, "PPV Events", "Sample Boxing Card")
	f.stream(f.provA, "PPV Events", "Sample Wrestling Show")
	src := f.source(SourceInput{Name: ptr("PPV"), GroupInclude: ptr("^PPV Events$"), NameInclude: ptr(`fight night`)})
	f.run()
	for _, c := range f.channelsByKey() {
		if c.name != "Sample Fight Night 1" {
			t.Fatalf("a stream outside the name pattern got a channel: %v", f.channelsByKey())
		}
	}
	f.findByName("Sample Fight Night 1")
	// A bad pattern is refused.
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{NameInclude: ptr("(")}); err == nil {
		t.Fatal("bad pattern accepted")
	}
	// Clearing it keeps every name again.
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{NameInclude: ptr("")}); err != nil {
		t.Fatal(err)
	}
	f.run()
	f.findByName("Sample Boxing Card")
}

// Per-market NFL listings name one team in full and the other by its code,
// then the network and local station: they are main feeds of the game.
// College games under the wrong sport's label, and TBD finals, don't raise
// issues.
func TestMarketFeedsMislabelsAndTBD(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	nfl := f.league("espn", "NFL", "NFL", "american football", "team")
	hawks := f.team(nfl, "Sample Hawks", "Hawks", "SHK", "Sample")
	bears := f.team(nfl, "Other Bears", "Bears", "OBR", "Other")
	start := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC) // Sun 1 PM ET
	game := f.event(nfl, "g1", "Sample Hawks at Other Bears", start, "", sports.SessionNone, bears, hawks)
	f.league("espn", "NCAAF", "College Football", "american football", "team")
	mcb := f.league("espn", "NCAAM", "Men's College Basketball", "basketball", "team")
	north := f.team(mcb, "North Sample Owls", "Owls", "NSO", "North Sample")
	city := f.team(mcb, "Sample City Foxes", "Foxes", "SCF", "Sample City")
	hoops := f.event(mcb, "b1", "North Sample Owls at Sample City Foxes", time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC),
		"", sports.SessionNone, city, north)
	f.league("espn", "MLS", "MLS", "soccer", "team")

	names := []string{
		"NFL: Sample Hawks @ OBR CBS WAAA (Sun 12.20 1:00PM ET)",
		"NFL: Other Bears vs SHK FOX KBBB (Sun 12.20 1:00PM ET)",
		"NFL: Sample Hawks @ OBR Prime Video (Sun 12.20 1:00PM ET)",
	}
	for _, n := range names {
		f.stream(f.provA, "NFL", n)
	}
	f.stream(f.provA, "College", "NCAAF 58: 6PM North Sample at Sample City")
	f.stream(f.provA, "MLS", "MLS 03: MLS Cup TBD vs TBD Dec 19 12:00 PM")
	f.source(SourceInput{Name: ptr("Sports"), GroupInclude: ptr("^(NFL|College|MLS)$")})
	f.run()
	got := f.channelsByKey()
	if c := got["e:"+itoa(game)]; len(c.streams) != len(names) {
		t.Fatalf("NFL channel = %+v (all channels %v)", c, got)
	}
	if _, ok := got["e:"+itoa(hoops)]; !ok {
		t.Fatalf("mislabelled college game not found: %v", got)
	}
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Unmatched != 0 {
		t.Fatalf("issues = %+v", issues)
	}
}

// Different providers' labels for one college game ("CFB: A @ B • ESPN •",
// "NCAAF: Full A @ Full B") land on one channel; a game with no schedule
// takes its league's logo; poll rankings don't stop a match.
func TestCollegeLabelsAndDerivedLogos(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	cfb := f.league("espn", "NCAAF", "College Football", "american football", "team")
	bulls := f.team(cfb, "Sample Bulls", "Bulls", "SBU", "Sample")
	green := f.team(cfb, "North Sample Mean Green", "Mean Green", "NSM", "North Sample")
	start := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	game := f.event(cfb, "c1", "Sample Bulls at North Sample Mean Green", start, "", sports.SessionNone, green, bulls)
	mcb := f.league("espn", "NCAAM", "Men's College Basketball", "basketball", "team")
	owls := f.team(mcb, "Sample State Owls", "Owls", "SSO", "Sample State")
	foxes := f.team(mcb, "Miami (OH) Foxes", "Foxes", "MOF", "Miami (OH)")
	hoops := f.event(mcb, "b1", "Miami (OH) Foxes at Sample State Owls", start, "", sports.SessionNone, owls, foxes)
	g := f.league("thesportsdb", "G League", "NBA G League", "basketball", "team")
	f.exec(`UPDATE sports_leagues SET logo_url = 'https://example.test/g.png' WHERE id = ?`, g)

	f.stream(f.provA, "CFB", "CFB: SAMPLE @ NORTH SAMPLE • ESPN • (12.18 3:00PM ET)")
	f.stream(f.provA, "NCAAF", "NCAAF: Sample Bulls @ North Sample Mean Green (12.18 3:00PM ET)")
	f.stream(f.provA, "Big Plus", "Miami (OH) @ #19 Sample State 3:00 PM ET")
	f.stream(f.provA, "NBAG", "NBAG: Sample Stars @ Other Skyforce (12.18 3:00PM ET)")
	f.source(SourceInput{Name: ptr("College"), GroupInclude: ptr("^(CFB|NCAAF|Big Plus|NBAG)$")})
	f.run()
	got := f.channelsByKey()
	if c := got["e:"+itoa(game)]; len(c.streams) != 2 {
		t.Fatalf("football channel = %+v (all %v)", c, got)
	}
	if _, ok := got["e:"+itoa(hoops)]; !ok {
		t.Fatalf("ranked game not matched: %v", got)
	}
	var gl chanRow
	for k, c := range got {
		if strings.HasPrefix(k, "p:") {
			gl = c
		}
	}
	if len(got) != 3 || gl.name != "G League: Sample Stars @ Other Skyforce" {
		t.Fatalf("channels = %v", got)
	}
	var logo string
	if err := f.db.QueryRow(`SELECT logo_url FROM channels WHERE id = ?`, gl.id).Scan(&logo); err != nil || logo != "https://example.test/g.png" {
		t.Fatalf("logo = %q, %v", logo, err)
	}
}

// Listings seen on the Fix page before PR 13: a late NHL game checked hours
// after its start, and dated college slots with poll rankings.
func TestLateNHLAndCollegeSlots(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 6, 32, 0, 0, time.UTC) // 1:32 AM ET
	nhl := f.league("espn", "NHL", "NHL", "hockey", "team")
	caps := f.team(nhl, "Sample Capitals", "Capitals", "SCA", "Sample")
	stars := f.team(nhl, "Other Stars", "Stars", "OST", "Other")
	f.event(nhl, "h1", "Sample Capitals at Other Stars", time.Date(2026, 12, 16, 2, 30, 0, 0, time.UTC),
		"", sports.SessionNone, stars, caps)
	mcb := f.league("espn", "NCAAM", "Men's College Basketball", "basketball", "team")
	poly := f.team(mcb, "Cal Sample Mustangs", "Mustangs", "CSM", "Cal Sample")
	colo := f.team(mcb, "Sampleado Buffaloes", "Buffaloes", "SBF", "Sampleado")
	weber := f.team(mcb, "Weber Sample Wildcats", "Wildcats", "WSW", "Weber Sample")
	byu := f.team(mcb, "SYU Cougars", "Cougars", "SYU", "SYU")
	f.event(mcb, "b1", "Cal Sample Mustangs at Sampleado Buffaloes", time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC),
		"", sports.SessionNone, colo, poly)
	f.event(mcb, "b2", "Weber Sample Wildcats at SYU Cougars", time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC),
		"", sports.SessionNone, byu, weber)
	f.stream(f.provA, "Sports", "NHL | 11 9:30pm Capitals @ Stars")
	f.stream(f.provA, "Sports", "NCAAM: Cal Sample vs Sampleado @ Dec 15 9:00 PM :NCAAB 25")
	f.stream(f.provA, "Sports", "NCAAM: Weber Sample vs #24 SYU @ Dec 15 9:00 PM :NCAAB 26")
	f.source(SourceInput{Name: ptr("Sports")})
	// The games are over by now (no channels any more), but every listing
	// still matches its game.
	if res := f.run(); res.Matched != 3 {
		t.Errorf("result = %+v", res)
	}
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", issues)
	}
}

// College listings in the "CBB NN: A @ B • NETWORK • MON D, H:MM PM ET" shape,
// with shortened team names, small-college opponents the schedule doesn't
// know, and basketball games filed under NCAAF.
func TestCollegeListings(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC) // 5 PM ET
	mcb := f.league("espn", "NCAAM", "Men's College Basketball", "basketball", "team")
	cfb := f.league("espn", "NCAAF", "College Football", "football", "team")
	marlow := f.team(mcb, "Marlow Southern Buccaneers", "Marlow Southern", "MSB", "Marlow Southern")
	dunmore := f.team(mcb, "Dunmore Sample Owls", "Dunmore Sample", "DSO", "Dunmore Sample")
	hollin := f.team(mcb, "Hollin State Eagles", "Eagles", "HSE", "Hollin State")
	gray := f.team(mcb, "Grayfield Seminary Saints", "Grayfield", "GSS", "Grayfield Seminary")
	calS := f.team(mcb, "Cal Sample Mustangs", "Cal Sample", "CSM", "Cal Sample")
	minor := f.team(mcb, "Westbrook College Rams", "Westbrook", "WCR", "Westbrook College")
	north := f.team(mcb, "Northsample Tar Heels", "Northsample", "NTH", "Northsample")
	charl := f.team(mcb, "Charlotte Sample 49ers", "Charlotte Sample", "CS9", "Charlotte Sample")
	bowlA := f.team(cfb, "Bowl Home Tigers", "Bowl Home", "BHT", "Bowl Home")
	bowlB := f.team(cfb, "Bowl Away Bears", "Bowl Away", "BAB", "Bowl Away")
	f.event(cfb, "f1", "Bowl Away Bears at Bowl Home Tigers", time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC),
		"", sports.SessionNone, bowlA, bowlB)
	g1 := f.event(mcb, "b1", "Marlow Southern Buccaneers at Dunmore Sample Owls", time.Date(2026, 12, 16, 23, 30, 0, 0, time.UTC),
		"", sports.SessionNone, dunmore, marlow)
	g2 := f.event(mcb, "b2", "Grayfield Seminary Saints at Hollin State Eagles", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		"", sports.SessionNone, hollin, gray)
	g3 := f.event(mcb, "b3", "Westbrook College Rams at Cal Sample Mustangs", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		"", sports.SessionNone, calS, minor)
	g4 := f.event(mcb, "b4", "Northsample Tar Heels at Charlotte Sample 49ers", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		"", sports.SessionNone, charl, north)
	f.stream(f.provA, "Sports", "CBB 12: MARLOW SO @ DUNMORE SAMPLE • SEC NETWORK • DEC 16, 6:30 PM ET")
	f.stream(f.provA, "Sports", "CBB 13: BIBLICAL STUD @ HOLLIN ST • ESPN2 • DEC 16, 7:00 PM ET")
	f.stream(f.provA, "Sports", "NCAAM: Lady of the Glen vs Cal Sample @ Dec 16 7:00 PM :NCAAB 25")
	f.stream(f.provA, "Sports", "NCAAF 58: 7PM Northsample at Charlotte Sample")
	// One known team but a day later: not this game.
	f.stream(f.provA, "Sports", "CBB 14: NOBODY U @ HOLLIN ST • ESPN • DEC 17, 7:00 PM ET")
	f.source(SourceInput{Name: ptr("Sports")})
	res := f.run()
	if res.Matched != 4 {
		t.Errorf("result = %+v", res)
	}
	chans := f.channelsByKey()
	for _, id := range []int64{g1, g2, g3, g4} {
		c, ok := chans[fmt.Sprintf("e:%d", id)]
		if !ok || len(c.streams) != 1 {
			t.Errorf("event %d channel = %+v (ok %v); have %v", id, c, ok, chans)
		}
		if strings.Contains(strings.Join(c.streams, ","), "NOBODY") {
			t.Errorf("event %d took the next day's listing: %v", id, c.streams)
		}
	}
	if c := chans[fmt.Sprintf("e:%d", g1)]; c.kind != "" && !strings.Contains(c.name, "Marlow") {
		t.Errorf("g1 name = %q", c.name)
	}
}

// Football listings with a written date and UK times, club suffixes, and a
// rugby listing in the same group with two zones' times.
func TestFootballListings(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 13, 13, 0, 0, 0, time.UTC)
	epl := f.league("espn", "EPL", "Premier League", "soccer", "team")
	home := f.team(epl, "Sampleton", "Sampleton", "SAM", "Sampleton")
	away := f.team(epl, "AFC Testmouth", "Testmouth", "TES", "Testmouth")
	hull := f.team(epl, "Hullsample City", "Hullsample", "HUL", "Hullsample")
	spurs := f.team(epl, "Tottensample Hotspur", "Tottensample", "TOT", "Tottensample")
	g1 := f.event(epl, "e1", "AFC Testmouth at Sampleton", time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC),
		"", sports.SessionNone, home, away)
	g2 := f.event(epl, "e2", "Tottensample Hotspur at Hullsample City", time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC),
		"", sports.SessionNone, hull, spurs)
	// A league without a series or abbreviation must not lend its logo
	// to unrelated name-only events.
	ahl := f.league("thesportsdb", "", "Some Hockey League", "ice hockey", "team")
	f.exec(`UPDATE sports_leagues SET logo_url = 'https://example.test/hockey.png' WHERE id = ?`, ahl)

	f.stream(f.provA, "EPL Sample", "EPL 05ⓧ: Sampleton FC vs. AFC Testmouth | Sunday, 13 December 2026 14:00")
	f.stream(f.provA, "EPL Sample", "EPL 10ⓧ: Hullsample City AFC vs. Tottensample Hotspur | Monday, 14 December 2026 20:00")
	f.stream(f.provA, "EPL Sample", "Sample Rugby League // UK Sat 21 Mar 3:55pm // ET Sat")
	f.stream(f.provA, "EPL Sample", "Rugby Plus Event 1 | Sample Leopards vs Sample Trinity // UK Mon 14 Dec 7:50pm // ET Mon 14 Dec 2:50pm")
	f.source(SourceInput{Name: ptr("EPL Sample"), TimeZone: ptr("Europe/London")})
	res := f.run()
	if res.Matched != 2 {
		t.Errorf("result = %+v", res)
	}
	chans := f.channelsByKey()
	for _, id := range []int64{g1, g2} {
		if c, ok := chans[fmt.Sprintf("e:%d", id)]; !ok || len(c.streams) != 1 {
			t.Errorf("event %d channel = %+v (ok %v); have %v", id, c, ok, chans)
		}
	}
	// The rugby listing for March gets no channel; the one for tomorrow
	// does, at 2:50 PM ET, without the hockey league's logo.
	var n int
	for k, c := range chans {
		if strings.HasPrefix(k, "p:") {
			n++
			var logo string
			var start time.Time
			if err := f.db.QueryRow(`SELECT c.logo_url, a.starts_at FROM channels c JOIN channel_auto a ON a.channel_id = c.id WHERE c.id = ?`,
				c.id).Scan(&logo, &start); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(c.name, "Leopards") || logo != "" || !start.Equal(time.Date(2026, 12, 14, 19, 50, 0, 0, time.UTC)) {
				t.Errorf("name-only channel %q logo %q start %v", c.name, logo, start)
			}
		}
	}
	if n != 1 {
		t.Errorf("name-only channels = %d; have %v", n, chans)
	}
}

// Time-only listings left up the morning after their games ("A @ B | Away
// Stream | 8:00 PM ET") are stale, not missing from the schedule: no issue
// and no channel for tonight.
func TestStaleTimeOnlyListings(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 13, 47, 0, 0, time.UTC) // 8:47 AM ET
	nhl := f.league("espn", "NHL", "NHL", "hockey", "team")
	leafs := f.team(nhl, "Sample Maple Leafs", "Maple Leafs", "SML", "Sample")
	wild := f.team(nhl, "Other Wild", "Wild", "OWI", "Other")
	jets := f.team(nhl, "Third Jets", "Jets", "TJT", "Third")
	blues := f.team(nhl, "Fourth Blues", "Blues", "FBL", "Fourth")
	f.event(nhl, "n1", "Sample Maple Leafs at Other Wild", time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC),
		"", sports.SessionNone, wild, leafs)
	// Tonight's games at the same time, between other teams.
	f.event(nhl, "n2", "Third Jets at Fourth Blues", time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC),
		"", sports.SessionNone, blues, jets)
	mcb := f.league("espn", "NCAAM", "Men's College Basketball", "basketball", "team")
	f.league("espn", "NCAAF", "College Football", "football", "team")
	alb := f.team(mcb, "Ualbsample Great Danes", "Ualbsample", "UAS", "Ualbsample")
	iowa := f.team(mcb, "Iowsample Hawkeyes", "Iowsample", "IOS", "Iowsample")
	f.event(mcb, "b1", "Ualbsample Great Danes at Iowsample Hawkeyes", time.Date(2026, 12, 15, 23, 0, 0, 0, time.UTC),
		"", sports.SessionNone, iowa, alb)

	f.stream(f.provA, "Sports", "NHL 18: Sample Maple Leafs @ Other Wild | Away Stream | 8:00 PM ET")
	f.stream(f.provA, "Sports", "NHL 17: Sample Maple Leafs @ Other Wild | Home Stream | 8:00 PM ET")
	f.stream(f.provA, "Sports", "NCAAF 34: Ualbsample at Iowsample 6pm")
	// Tonight's listing still matches.
	f.stream(f.provA, "Sports", "NHL 13: Third Jets @ Fourth Blues | Home Stream | 8:00 PM ET")
	f.source(SourceInput{Name: ptr("Sports")})
	res := f.run()
	if res.Matched != 1 {
		t.Errorf("result = %+v", res)
	}
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", issues)
	}
	for k, c := range f.channelsByKey() {
		if strings.HasPrefix(k, "p:") {
			t.Errorf("name-only channel for a finished game: %q %v", c.name, c.streams)
		}
	}
}

// A streaming service's slots ("Flo Hockey 007: City vs City (Home) |
// 2026 12 16 10:30 AM EST") name a sport but no league: the game is found
// among that sport's scheduled games, with city-only team names.
func TestServiceSlotsFindLeague(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 14, 20, 0, 0, time.UTC)
	ahl := f.league("thesportsdb", "AHL", "American Hockey League", "ice hockey", "team")
	rock := f.team(ahl, "Rocksample IceHogs", "IceHogs", "RSI", "Rocksample")
	mani := f.team(ahl, "Manisample Moose", "Moose", "MSM", "Manisample")
	game := f.event(ahl, "a1", "Rocksample IceHogs vs Manisample Moose", time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC),
		"", sports.SessionNone, rock, mani)
	// A basketball game between same-named cities at the same time must not be picked.
	nba := f.league("espn", "NBA", "NBA", "basketball", "team")
	f.event(nba, "b1", "Rocksample Owls vs Manisample Hawks", time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC), "",
		sports.SessionNone, f.team(nba, "Rocksample Owls", "Owls", "RSO", "Rocksample"),
		f.team(nba, "Manisample Hawks", "Hawks", "MSH", "Manisample"))

	f.stream(f.provA, "Flo Sports", "Flo Hockey 007: Rocksample vs Manisample (Home) | 2026 12 16 10:30 AM EST")
	f.stream(f.provA, "Flo Sports", "Flo Hockey 008: Rocksample vs Manisample (Away) | 2026 12 16 10:30 AM EST")
	f.source(SourceInput{Name: ptr("Flo Sports")})
	if res := f.run(); res.Matched != 2 {
		t.Errorf("result = %+v", res)
	}
	c, ok := f.channelsByKey()[fmt.Sprintf("e:%d", game)]
	if !ok || len(c.streams) != 2 {
		t.Fatalf("AHL game channel = %+v (ok %v); have %v", c, ok, f.channelsByKey())
	}
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", issues)
	}
}

// AHL slots ("AHL 05: City vs City (12.16 10:30AM ET)") are an AHL series:
// they match AHL games only, with city-only names, and an ECHL game of the
// same cities at the same time is never picked.
func TestAHLSlots(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 14, 20, 0, 0, time.UTC)
	ahl := f.league("thesportsdb", "AHL", "American Hockey League", "ice hockey", "team")
	game := f.event(ahl, "a1", "Utisample Comets vs Bellsample Senators", time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC),
		"", sports.SessionNone, f.team(ahl, "Utisample Comets", "Comets", "UTC", "Utisample"),
		f.team(ahl, "Bellsample Senators", "Senators", "BSS", "Bellsample"))
	echl := f.league("thesportsdb", "ECHL", "ECHL", "ice hockey", "team")
	f.event(echl, "e1", "Utisample Owls vs Bellsample Hawks", time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC), "",
		sports.SessionNone, f.team(echl, "Utisample Owls", "Owls", "UTO", "Utisample"),
		f.team(echl, "Bellsample Hawks", "Hawks", "BSH", "Bellsample"))

	f.stream(f.provA, "AHL Hockey", "AHL 05: Bellsample vs Utisample (12.16 10:30AM ET)")
	f.source(SourceInput{Name: ptr("AHL Hockey")})
	if res := f.run(); res.Matched != 1 {
		t.Errorf("result = %+v", res)
	}
	if c, ok := f.channelsByKey()[fmt.Sprintf("e:%d", game)]; !ok || len(c.streams) != 1 {
		t.Fatalf("AHL game channel = %+v (ok %v); have %v", c, ok, f.channelsByKey())
	}
}

// A source limited to some leagues keeps only their games: a streaming
// service's group also carries junior games, which get no channel and no
// issue. Same-named leagues from another data source count too.
func TestSourceLeagues(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 14, 20, 0, 0, time.UTC)
	ahl := f.league("thesportsdb", "AHL", "American Hockey League", "ice hockey", "team")
	ahl2 := f.league("espn", "AHL2", "American Hockey League", "ice hockey", "team")
	nhl := f.league("espn", "NHL", "National Hockey League", "ice hockey", "team")
	rock := f.team(ahl, "Rocksample IceHogs", "IceHogs", "RSI", "Rocksample")
	mani := f.team(ahl, "Manisample Moose", "Moose", "MSM", "Manisample")
	game := f.event(ahl, "a1", "Rocksample IceHogs vs Manisample Moose", time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC),
		"", sports.SessionNone, rock, mani)
	other := f.event(ahl2, "a2", "Westsample Wolves vs Eastsample Eagles", time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC),
		"", sports.SessionNone, f.team(ahl2, "Westsample Wolves", "Wolves", "WSW", "Westsample"),
		f.team(ahl2, "Eastsample Eagles", "Eagles", "ESE", "Eastsample"))
	pro := f.event(nhl, "n1", "Northsample Bears vs Southsample Stars", time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC),
		"", sports.SessionNone, f.team(nhl, "Northsample Bears", "Bears", "NSB", "Northsample"),
		f.team(nhl, "Southsample Stars", "Stars", "SSS", "Southsample"))

	f.stream(f.provA, "Flo Sports", "Flo Hockey 007: Rocksample vs Manisample (Home) | 2026 12 16 10:30 AM EST")
	f.stream(f.provA, "Flo Sports", "Flo Hockey 009: Westsample vs Eastsample (Home) | 2026 12 16 02:00 PM EST")
	f.stream(f.provA, "Flo Sports", "Flo Hockey 010: Northsample vs Southsample (Home) | 2026 12 16 02:00 PM EST")
	f.stream(f.provA, "Flo Sports", "Flo Hockey 020: Juniorton vs Youthville (Home) | 2026 12 16 02:00 PM EST")
	src := f.source(SourceInput{Name: ptr("Flo Sports")})

	// Without leagues: every game, plus a name-only channel for the junior one.
	f.run()
	keys := f.channelsByKey()
	if len(keys) != 4 {
		t.Fatalf("unlimited channels = %v", keys)
	}

	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{Leagues: &[]int64{ahl, ahl}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.svc.Store.GetSource(f.ctx, src.ID); len(got.Leagues) != 1 || got.Leagues[0] != ahl {
		t.Fatalf("leagues = %v", got.Leagues)
	}
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{Leagues: &[]int64{999}}); err == nil {
		t.Error("unknown league accepted")
	}
	f.run()
	keys = f.channelsByKey()
	for _, id := range []int64{game, other} {
		if _, ok := keys[fmt.Sprintf("e:%d", id)]; !ok {
			t.Errorf("AHL game %d has no channel; have %v", id, keys)
		}
	}
	if _, ok := keys[fmt.Sprintf("e:%d", pro)]; ok || len(keys) != 2 {
		t.Errorf("limited channels = %v, want only the AHL games", keys)
	}
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", issues)
	}
}

// Name-only channels last as long as the sport their prefix or group names:
// a "Flo Hockey" slot is a hockey game (2h45), not the 3-hour default.
func TestDerivedSportLength(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 19, 20, 0, 0, time.UTC)
	f.stream(f.provA, "Flo Sports", "Flo Hockey 020: Juniorton vs Youthville (Home) | 2026 12 16 02:00 PM EST")
	f.stream(f.provA, "Events", "Football Event: Northsample vs Southsample | 2026 12 16 02:00 PM EST")
	f.source(SourceInput{Name: ptr("All")})
	f.run()
	ends := map[string]time.Duration{}
	rows, err := f.db.QueryContext(f.ctx, `SELECT c.name, ca.starts_at, ca.ends_at FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var (
			name       string
			start, end time.Time
		)
		if err := rows.Scan(&name, &start, &end); err != nil {
			t.Fatal(err)
		}
		ends[name] = end.Sub(start)
	}
	_ = rows.Close()
	if len(ends) != 2 {
		t.Fatalf("channels = %v", ends)
	}
	for name, d := range ends {
		want := 3 * time.Hour // "football" may be soccer: default length
		if strings.Contains(name, "Hockey") || strings.Contains(name, "HOCKEY") {
			want = 165 * time.Minute
		}
		if d != want {
			t.Errorf("%s lasts %v, want %v", name, d, want)
		}
	}
}

func TestDerivedSport(t *testing.T) {
	for _, tc := range []struct{ series, group, want string }{
		{"FLO HOCKEY", "Flo Sports", "hockey"},
		{"", "NCAA Basketball", "basketball"},
		{"FOOTBALL EVENT", "Events", ""},
		{"DAZN UK", "DAZN", ""},
	} {
		it := &item{p: sports.ParsedName{Series: tc.series}}
		it.Group = tc.group
		if got := derivedSport(it); got != tc.want {
			t.Errorf("derivedSport(%q, %q) = %q, want %q", tc.series, tc.group, got, tc.want)
		}
	}
}

// One name-only game listed by two services under different brands merges
// into one channel; the same teams playing again later that day don't.
func TestDerivedMergeAcrossBrands(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 23, 30, 0, 0, time.UTC)
	f.stream(f.provA, "Events", "BRAND A 04: Sampleport vs Testfield (12.16 3:40PM ET)")
	f.stream(f.provA, "Events", "Other Event 37: Testfield vs. Sampleport (16 Dec 03:40 PM ET)")
	f.stream(f.provA, "College", "BRAND B 01: Westsample at Eastsample (12.16 6:00PM ET)")
	f.stream(f.provA, "College", "(US) (SVC 001) | Basketball (W): Westsample at Eastsample (2026 12 16 17:50:00)")
	f.stream(f.provA, "Flo Sports", "Flo Hockey 003: Juniorton vs Youthville | 2026 12 16 03:30 PM EST")
	f.stream(f.provA, "Flo Sports", "Flo Hockey 007: Juniorton vs Youthville | 2026 12 16 06:00 PM EST")
	f.stream(f.provA, "Fights", "SAMPLE TV 04: Boxer vs. Fighter: Press Conference (12.16 6:00PM ET)")
	f.source(SourceInput{Name: ptr("All")})
	f.run()
	keys := f.channelsByKey()
	if len(keys) != 5 {
		t.Fatalf("channels = %v, want 5 (two merged games, two Flo games, one press conference)", keys)
	}
	for k, c := range keys {
		switch {
		case strings.Contains(k, "sampleport"), strings.Contains(k, "westsample"):
			if len(c.streams) != 2 {
				t.Errorf("%s (%s) has streams %v, want both listings", k, c.name, c.streams)
			}
		default:
			if len(c.streams) != 1 {
				t.Errorf("%s (%s) has streams %v, want one", k, c.name, c.streams)
			}
		}
	}
	var start, end time.Time
	if err := f.db.QueryRowContext(f.ctx, `SELECT ca.starts_at, ca.ends_at FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id
		WHERE c.name LIKE '%Boxer%'`).Scan(&start, &end); err != nil {
		t.Fatal(err)
	}
	if d := end.Sub(start); d != time.Hour {
		t.Errorf("press conference lasts %v, want 1h", d)
	}
}

// A group still holding last week's cup games under time-only names
// ("UEFA 03: A vs B 12:45 PM"): the schedule had those teams at that time
// of day days ago, so they are old listings, not today's games. The
// listings name no series, so any scheduled team game counts.
func TestStaleUndatedListingsFromLastWeek(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 17, 1, 14, 0, 0, time.UTC) // Dec 16, 8:14 PM ET
	uel := f.league("espn", "UEL", "UEFA Sample League", "soccer", "team")
	alpha := f.team(uel, "Alphasample FC", "Alphasample", "ALS", "Alphasample")
	beta := f.team(uel, "Betasample", "Betasample", "BTS", "Betasample")
	gamma := f.team(uel, "Gammasample United", "Gammasample", "GMS", "Gammasample")
	delta := f.team(uel, "Deltasample City", "Deltasample", "DLS", "Deltasample")
	// Last Thursday: 12:45 PM and 3:00 PM ET.
	f.event(uel, "u1", "Betasample at Alphasample FC", time.Date(2026, 12, 10, 17, 45, 0, 0, time.UTC),
		"", sports.SessionNone, alpha, beta)
	f.event(uel, "u2", "Deltasample City at Gammasample United", time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC),
		"", sports.SessionNone, gamma, delta)

	f.stream(f.provA, "UEFA Championship", "UEFA 03: Alphasample vs Betasample 12:45 PM")
	f.stream(f.provA, "UEFA Championship", "UEFA 04: Gammasample United vs Deltasample City 3:00 PM ET")
	// Teams the schedule doesn't know, tonight: still a name-only channel.
	f.stream(f.provA, "UEFA Championship", "UEFA 05: Epsilonsample vs Zetasample 9:00 PM ET")
	f.source(SourceInput{Name: ptr("UEFA")})
	f.run()
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", issues)
	}
	var names []string
	for k, c := range f.channelsByKey() {
		if strings.HasPrefix(k, "p:") {
			names = append(names, c.name)
		}
	}
	if len(names) != 1 || !strings.Contains(names[0], "Epsilonsample") {
		t.Errorf("name-only channels = %q, want only tonight's unknown game", names)
	}
}

// Without any schedule, a time-only listing's age tells: a stream named
// days ago (or last night, for a 1 PM game) means that day's game, not
// today's. Streams whose naming time is unknown keep the old reading.
func TestStaleUndatedListingsByNameAge(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 17, 1, 14, 0, 0, time.UTC) // Dec 16, 8:14 PM ET
	named := func(name string, at time.Time) {
		id := f.stream(f.provA, "Soccer", name)
		f.exec(`UPDATE streams SET name_since = ? WHERE id = ?`, at, id)
	}
	named("SOC 01: Etasample vs Thetasample 3:00 PM ET", time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC))
	// Named last night for a 1 PM game: today's 1 PM, over by now.
	named("SOC 02: Iotasample vs Kappasample 1:00 PM ET", time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC))
	// Named this afternoon for tonight.
	named("SOC 03: Lambdasample vs Musample 9:00 PM ET", time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC))
	// Named this morning for the 7:30 PM game on now.
	named("SOC 04: Nusample vs Xisample 7:30 PM ET", time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC))
	// Unknown age (named before name_since existed).
	f.stream(f.provA, "Soccer", "SOC 05: Omicronsample vs Pisample 10:00 PM ET")
	f.source(SourceInput{Name: ptr("Soccer")})
	f.run()
	var names []string
	for k, c := range f.channelsByKey() {
		if strings.HasPrefix(k, "p:") {
			names = append(names, c.name)
		}
	}
	all := strings.Join(names, " | ")
	for _, team := range []string{"Lambdasample", "Nusample", "Omicronsample"} {
		if !strings.Contains(all, team) {
			t.Errorf("no channel for the current %s listing; have %q", team, names)
		}
	}
	for _, c := range f.channelsByKey() {
		for _, team := range []string{"Etasample", "Iotasample"} {
			if strings.Contains(c.name, team) {
				t.Errorf("channel for an old listing: %q", c.name)
			}
		}
	}
}

// Country-prefixed slots with the day after a bar ("USA | NBA 01ⓧ: A at B |
// Wed 16th Dec 7:00PM ET"), their slates, one-digit slots and slot titles
// that name two teams without "vs".
func TestCountrySlotListings(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 16, 23, 0, 0, 0, time.UTC) // Dec 16, 6 PM ET
	nba := f.league("espn", "NBA", "NBA", "basketball", "team")
	wiz := f.team(nba, "Sample Wizards", "Wizards", "SWZ", "Sample")
	celts := f.team(nba, "Other Celtics", "Celtics", "OCE", "Other")
	lakers := f.team(nba, "Sample Lakers", "Lakers", "SLK", "Sample")
	wolves := f.team(nba, "Other Timberwolves", "Timberwolves", "OTW", "Other")
	hawks := f.team(nba, "Third Warriors", "Warriors", "TWA", "Third")
	owls := f.team(nba, "Fourth Owls", "Owls", "FOW", "Fourth")
	g1 := f.event(nba, "n1", "Sample Wizards at Other Celtics", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		"", sports.SessionNone, celts, wiz)
	g2 := f.event(nba, "n2", "Sample Lakers at Other Timberwolves", time.Date(2026, 12, 17, 2, 30, 0, 0, time.UTC),
		"", sports.SessionNone, wolves, lakers)
	f.event(nba, "n3", "Third Warriors at Fourth Owls", time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC),
		"", sports.SessionNone, owls, hawks)

	f.stream(f.provA, "NBA", "USA | NBA 01ⓧ: Sample Wizards at Other Celtics | Wed 16th Dec 7:00PM ET")
	f.stream(f.provA, "NBA", "USA | NBA 13ⓧ: Sample Lakers at Other Timberwolves | Wed 16th Dec 9:30PM ET")
	f.stream(f.provA, "NBA", "USA | NBA 15ⓧ: No Scheduled Event")
	f.stream(f.provA, "NBA", "NBA 5: No Games Scheduled")
	f.stream(f.provA, "NBA", "NBA 4: Lakers Timberwolves")
	typo := f.stream(f.provA, "NBA", "NBA 2: worriors owls")
	f.source(SourceInput{Name: ptr("NBA"), RegularChannels: ptr(true)})
	res := f.run()

	got := f.channelsByKey()
	if c := got["e:"+itoa(g1)]; len(c.streams) != 1 {
		t.Errorf("Wizards game channel = %+v", c)
	}
	if c := got["e:"+itoa(g2)]; len(c.streams) != 2 {
		t.Errorf("Lakers game channel = %+v (want the dated listing and the one without vs)", c)
	}
	if len(got) != 2 || res.Placeholders != 2 {
		t.Fatalf("res = %+v channels = %v", res, got)
	}
	// The misspelt listing isn't linked, but Fix suggests its game.
	issues, sum, err := f.svc.Store.ListIssues(f.ctx, "", false)
	if err != nil || sum.Total != 1 {
		t.Fatalf("issues = %+v %v", issues, err)
	}
	if is := issues[0]; is.Kind != IssueUnmatched || is.StreamID == nil || *is.StreamID != typo ||
		!strings.Contains(is.Message, "closest: Third Warriors at Fourth Owls") {
		t.Errorf("issue = %+v", is)
	}
}

// Entries remember whether a source still produces them, and Clear finished
// drops the ones nothing lists without waiting for the grace period.
func TestIgnoredListedAndClearFinished(t *testing.T) {
	f := newFixture(t)
	f.stream(f.provA, "Live", "Sample Sports 1")
	f.stream(f.provA, "Live", "Sample Sports 2")
	src := f.source(SourceInput{Name: ptr("Live")})
	f.run()
	for _, n := range []string{"Sample Sports 1", "Sample Sports 2"} {
		_, c := f.findByName(n)
		if err := f.chans.Delete(f.ctx, c.id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.Store.UpdateSource(f.ctx, src.ID, SourceInput{NameExclude: ptr(`sports 1$`)}); err != nil {
		t.Fatal(err)
	}
	f.run()
	listed := func() map[string]bool {
		l, err := f.svc.Store.ListIgnored(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, i := range l {
			m[i.Name] = i.Listed
		}
		return m
	}
	if got := listed(); len(got) != 2 || got["Sample Sports 1"] || !got["Sample Sports 2"] {
		t.Fatalf("listed = %v", got)
	}
	if n, err := f.svc.Store.ClearFinishedIgnored(f.ctx); err != nil || n != 1 {
		t.Fatalf("clear finished = %d, %v", n, err)
	}
	if got := listed(); len(got) != 1 || !got["Sample Sports 2"] {
		t.Fatalf("after clear = %v", got)
	}
	f.run()
	if len(f.channelsByKey()) != 0 {
		t.Fatalf("deleted channel came back: %v", f.channelsByKey())
	}
}

// Listings from Nolan's Fix page (Dec 2026), synthetic names of the same
// shapes: FCS playoff games with initials ("SF X", "S X ST"), "and" for
// "&", and a Belgian club's "K." prefix. All are full matches, no issues.
func TestFixPageListings(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	cfb := f.league("espn", "NCAAF", "College Football", "football", "team")
	sfh := f.team(cfb, "Stephen F. Hollin Lumberjacks", "SF Hollin", "SFH", "Stephen F. Hollin")
	mst := f.team(cfb, "Marlow State Bobcats", "Marlow St", "MSU", "Marlow State")
	sm := f.team(cfb, "South Marlow Coyotes", "South Marlow", "SM", "South Marlow")
	sms := f.team(cfb, "South Marlow State Jackrabbits", "S Marlow St", "SMST", "South Marlow State")
	g1 := f.event(cfb, "c1", "Stephen F. Hollin Lumberjacks at Marlow State Bobcats", time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC),
		"", sports.SessionNone, mst, sfh)
	g2 := f.event(cfb, "c2", "South Marlow Coyotes at South Marlow State Jackrabbits", time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC),
		"", sports.SessionNone, sms, sm)
	epl := f.league("espn", "EPL", "Premier League", "soccer", "team")
	bha := f.team(epl, "Sampleton & Hove Albion", "Sampleton", "BHA", "Sampleton & Hove Albion")
	ips := f.team(epl, "Testwich Town", "Testwich", "ITF", "Testwich Town")
	g3 := f.event(epl, "e1", "Testwich Town at Sampleton & Hove Albion", time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC),
		"", sports.SessionNone, bha, ips)
	uecl := f.league("espn", "", "UEFA Conference League", "soccer", "team")
	lug := f.team(uecl, "FC Lugsample", "Lugsample", "LUG", "FC Lugsample")
	stv := f.team(uecl, "Sint-Samplen", "Sint-Samplen", "STV", "Sint-Samplen")
	g4 := f.event(uecl, "u1", "Sint-Samplen at FC Lugsample", time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC),
		"", sports.SessionNone, lug, stv)
	f.now = time.Date(2026, 12, 17, 19, 0, 0, 0, time.UTC)

	f.stream(f.provA, "Sports", "CFB 08: SF HOLLIN @ MARLOW ST • ESPN2 • DEC 19, 8:00 PM ET")
	f.stream(f.provA, "Sports", "CFB 06: SOUTH MARLOW @ S MARLOW ST • ABC • DEC 19, 4:00 PM ET")
	f.stream(f.provA, "Sports", "EPL 06ⓧ: Sampleton and Hove Albion vs. Testwich Town FC | Sunday, 20 December 2026 14:00")
	f.stream(f.provA, "Sports", "P+ 10: FC Lugsample vs. K. Sint Samplen (12.17 3:00PM ET)")
	f.source(SourceInput{Name: ptr("Sports"), TimeZone: ptr("Europe/London")})
	res := f.run()
	if res.Matched != 4 {
		t.Errorf("result = %+v", res)
	}
	if issues, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", issues)
	}
	chans := f.channelsByKey()
	for _, id := range []int64{g1, g2, g3, g4} {
		if c, ok := chans[fmt.Sprintf("e:%d", id)]; !ok || len(c.streams) != 1 {
			t.Errorf("event %d channel = %+v (ok %v); have %v", id, c, ok, chans)
		}
	}
}

// Rally TV's numbered slots name a WRC rally's special stage without a
// time ("RallyTV 08 | WRC 2026: WRC Rally ... SS16 ... Power Stage ..."):
// each finds its stage of the scheduled rally, whose name the schedule
// spells differently ("Bio Bio" vs "Biobío").
func TestRallyStageSlots(t *testing.T) {
	f := newFixture(t)
	ss15 := time.Date(2026, 12, 18, 13, 5, 0, 0, time.UTC)
	f.now = ss15.Add(10 * time.Minute)
	wrc := f.league("thesportsdb", "WRC", "World Rally Championship", "motorsport", "motorsport")
	e15 := f.event(wrc, "s15", "Rally Sampleland Bio Bio - SS15", ss15, "Rally Sampleland Bio Bio", sports.StageSession(15), nil, nil)
	e16 := f.event(wrc, "s16", "Rally Sampleland Bio Bio - SS16", ss15.Add(70*time.Minute), "Rally Sampleland Bio Bio",
		sports.StageSession(16), nil, nil)
	f.stream(f.provA, "PPV Live Events", "RallyTV 08 | WRC 2026: WRC Rally Sampleland Biobío 2026   SS16 SAMPLE Power Stage Hillside 2")
	f.stream(f.provA, "PPV Live Events", "RallyTV 09 | WRC 2026: WRC Rally Sampleland Biobío 2026   SS15 Hillside 1 [Replay available]")
	f.stream(f.provA, "PPV Live Events", "RallyTV 46 | No Event")
	f.source(SourceInput{Name: ptr("Rally"), GroupInclude: ptr("^PPV Live Events$")})
	f.run()

	got := f.channelsByKey()
	if len(got) != 2 {
		pv, _ := f.svc.Preview(f.ctx, 1, "", 100)
		for _, it := range pv.Items {
			t.Logf("%s: kind %s channel %q note %q parsed %+v", it.Name, it.Kind, it.Channel, it.Note, it.Parsed)
		}
		t.Fatalf("channels = %v", got)
	}
	for key, name := range map[string]string{
		"e:" + itoa(e15): "WRC: Rally Sampleland Bio Bio - SS15",
		"e:" + itoa(e16): "WRC: Rally Sampleland Bio Bio - SS16",
	} {
		if got[key].name != name {
			t.Errorf("%s = %+v, want %q", key, got[key], name)
		}
	}
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 {
		t.Errorf("issues = %+v", sum)
	}
}

// Another country's Premier League is no Premier League game: no Fix issue
// and a channel outside that section, but its games still match when its own
// league is added.
func TestOtherCountryPremierLeague(t *testing.T) {
	f := newFixture(t)
	f.now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	epl := f.league("espn", "EPL", "Premier League", "soccer", "team")
	f.exec(`UPDATE sports_leagues SET logo_url = 'https://example.test/epl.png' WHERE id = ?`, epl)
	f.event(epl, "e1", "Testmouth at Sampleton", time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC), "", sports.SessionNone,
		f.team(epl, "Sampleton", "Sampleton", "SAM", "Sampleton"), f.team(epl, "Testmouth", "Testmouth", "TES", "Testmouth"))
	f.stream(f.provA, "PPV", "Football Event 02ⓧ: Azerbaijan, Premier League | Sample Baku FK vs. Testabag FK | Monday, 21 December 2026 14:00")
	f.stream(f.provA, "PPV", "Football Event 03ⓧ: England, Premier League | Unknown Town vs. Missing City | Monday, 21 December 2026 14:00")
	f.source(SourceInput{Name: ptr("PPV")})
	if res := f.run(); res.Matched != 0 {
		t.Errorf("result = %+v", res)
	}
	var issues int
	var message string
	if err := f.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(message), '') FROM auto_issues`).Scan(&issues, &message); err != nil {
		t.Fatal(err)
	}
	if issues != 1 || !strings.Contains(message, "Unknown Town") {
		t.Errorf("%d issues, %q; want only the English game", issues, message)
	}
	var name, logo string
	if err := f.db.QueryRow(`SELECT name, logo_url FROM channels WHERE name LIKE '%Baku%'`).Scan(&name, &logo); err != nil {
		t.Fatal(err)
	}
	if name != "Azerbaijan Premier League: Testabag FK @ Sample Baku FK" || logo != "" {
		t.Errorf("channel %q logo %q", name, logo)
	}

	aze := f.league("thesportsdb", "AZE", "Azerbaijan Premier League", "Soccer", "team")
	id := f.event(aze, "a1", "Sample Baku vs Testabag", time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC), "", sports.SessionNone,
		f.team(aze, "Sample Baku FK", "Sample Baku", "SBA", "Sample Baku"), f.team(aze, "Testabag FK", "Testabag", "TBG", "Testabag"))
	f.run()
	if _, ok := f.channelsByKey()[fmt.Sprintf("e:%d", id)]; !ok {
		t.Errorf("the added league's game wasn't matched: %v", f.channelsByKey())
	}
}

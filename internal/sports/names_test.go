package sports

import (
	"strings"
	"testing"
	"time"
)

// Names below are synthetic, shaped like real provider event names.
func TestParseName(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	ref := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	at := func(s string) *time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	tests := []struct {
		name string
		in   string
		want ParsedName
	}{
		{"college bullets with network and dated clock", "CBB 35: CAL SAMPLE @ SAMPLEADO • ESPN • DEC 15, 9:00 PM ET",
			ParsedName{Series: "NCAAB", Title: "CAL SAMPLE @ SAMPLEADO ESPN", Feed: "ESPN", Home: "SAMPLEADO", Away: "CAL SAMPLE",
				Start: at("2026-12-16T02:00:00Z")}},
		{"multi-word network in capitals", "CBB 12: MARLOW SO @ DUNMORE ST • SEC NETWORK • DEC 16, 12:00 PM ET",
			ParsedName{Series: "NCAAB", Title: "MARLOW SO @ DUNMORE ST SEC NETWORK", Feed: "SEC NETWORK", Home: "DUNMORE ST", Away: "MARLOW SO",
				Start: at("2026-12-16T17:00:00Z")}},
		{"written date with year and clock, circled marker", "EPL 05ⓧ: Sampleton FC vs. AFC Testmouth | Sunday, 13 December 2026 14:00",
			ParsedName{Series: "Premier League", Title: "Sampleton FC vs. AFC Testmouth", Home: "Sampleton FC", Away: "AFC Testmouth",
				Start: at("2026-12-13T19:00:00Z")}},
		{"two zones, Eastern preferred", "Rugby Plus Event 1 | Sample Leopards vs Sample Trinity // UK Fri 11 Dec 7:50pm // ET Fri 11 Dec 2:50pm",
			ParsedName{Title: "Sample Leopards vs Sample Trinity", Home: "Sample Leopards", Away: "Sample Trinity",
				Start: at("2026-12-11T19:50:00Z")}},
		{"two zones, Eastern without a clock", "Sample Rugby League // UK Sat 21 Mar 3:55pm // ET Sat",
			ParsedName{Title: "Sample Rugby League", Start: at("2027-03-21T15:55:00Z")}},
		{"stamp with a 12-hour clock and zone after a bar", "Flo Hockey 008: Rocksample vs Manisample (Away) | 2026 12 16 7:05 PM EST",
			ParsedName{Series: "FLO HOCKEY", Title: "Rocksample vs Manisample", Home: "Rocksample", Away: "Manisample",
				Start: at("2026-12-17T00:05:00Z")}},
		{"matchup with a description after a colon", "SAMPLE TV 04: Boxer vs. Fighter: Press Conference (12.16 6:00PM ET)",
			ParsedName{Series: "SAMPLE TV", Title: "Boxer vs. Fighter: Press Conference", Home: "Boxer", Away: "Fighter",
				Start: at("2026-12-16T23:00:00Z")}},
		{"rally stage slot", "RallyTV 08 | WRC 2026: WRC Rally Sampleland Biobío 2026   SS16 SAMPLE Power Stage Hillside 2 [Replay available]",
			ParsedName{Series: "WRC", Motorsport: true, Title: "WRC 2026: WRC Rally Sampleland Biobío 2026 SS16 SAMPLE Power Stage Hillside 2",
				Meeting: "Rally Sampleland Biobío", Session: StageSession(16), Feed: "Replay available"}},
		{"rally shakedown", "RallyTV 27 | WRC 2026: WRC Rallye Sampleville 2026   Shakedown",
			ParsedName{Series: "WRC", Motorsport: true, Title: "WRC 2026: WRC Rallye Sampleville 2026 Shakedown",
				Meeting: "Rallye Sampleville", Session: SessionShakedown}},
		{"European rally stage", "RallyTV 40 | ERC: ERC Sample Machinery Rali Ceredig 2026   SS 4 Hillside & Catch Up",
			ParsedName{Series: "ERC", Motorsport: true, Title: "ERC: ERC Sample Machinery Rali Ceredig 2026 SS 4 Hillside & Catch Up",
				Meeting: "Sample Machinery Rali Ceredig", Session: StageSession(4)}},
		{"rally channel is no event", "(US) (DZ) Rally TV (FHD)", ParsedName{Title: "Rally TV"}},
		{"station call sign is no series", "USA REG: NBC (WRC)", ParsedName{Title: "USA REG: NBC"}},
		{"call sign in a station name", "(US) (A) (Sampletown) NBC WRCB", ParsedName{Title: "NBC WRCB"}},
		{"numbered slot with GP and session", "(F1TV 21) | 4410 Sample Bay GP F1 Race (2026 12 06 08:00:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Bay GP F1 Race", Meeting: "Sample Bay Grand Prix",
				Session: SessionRace, Start: at("2026-12-06T13:00:00Z")}},
		{"colon separated with feed", "(Brand) (F1) 002 | Formula 1: Sample Bay: Practice 3 [Main Broadcast] (2026 12 05 05:05:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Formula 1: Sample Bay: Practice 3", Meeting: "Sample Bay Grand Prix",
				Session: SessionPractice3, Feed: "Main Broadcast", Start: at("2026-12-05T10:05:00Z")}},
		{"driver feed", "(Brand) (F1) 007 | Formula 1: Sample Bay: Qualifying [Driver Tracker] (2026 12 05 08:45:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Formula 1: Sample Bay: Qualifying", Meeting: "Sample Bay Grand Prix",
				Session: SessionQualifying, Feed: "Driver Tracker", Start: at("2026-12-05T13:45:00Z")}},
		{"sprint qualifying beats sprint", "F1TV | Sample Bay GP Sprint Qualifying (2026 12 05 04:30:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Bay GP Sprint Qualifying", Meeting: "Sample Bay Grand Prix",
				Session: SessionSprintQualifying, Start: at("2026-12-05T09:30:00Z")}},
		{"F2 feature race", "(F1TV 30) | Formula 2: Sample Bay: Feature Race (2026 12 06 04:15:00)",
			ParsedName{Series: "F2", Motorsport: true, Title: "Formula 2: Sample Bay: Feature Race", Meeting: "Sample Bay Grand Prix",
				Session: SessionRace, Start: at("2026-12-06T09:15:00Z")}},
		{"pre race show", "(F1TV 22) | Sample Bay GP F1 Pre-Race Show (2026 12 06 07:00:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Bay GP F1 Pre-Race Show", Meeting: "Sample Bay Grand Prix",
				Session: SessionPreRace, Start: at("2026-12-06T12:00:00Z")}},
		{"placeholder year", "(F1TV 47) | (2098 12 31 08:00:33)",
			ParsedName{Placeholder: true, Series: "F1", Motorsport: true, Start: at("2098-12-31T13:00:33Z")}},
		{"empty numbered slot", "F1 01:", ParsedName{Placeholder: true, Series: "F1", Motorsport: true}},
		{"onboard camera, no time", "(Brand F1 CAM) Team Red Driver Name",
			ParsedName{Series: "F1", Motorsport: true, Title: "Team Red Driver Name"}},
		{"team game with clock", "NBA 01: Raptors vs Hornets 7:00 PM ET",
			ParsedName{Series: "NBA", Title: "Raptors vs Hornets", Home: "Raptors", Away: "Hornets", Start: at("2026-12-06T00:00:00Z"), TimeOnly: true}},
		{"at means away first", "NHL 04: Sharks @ Kings 10:30 PM ET",
			ParsedName{Series: "NHL", Title: "Sharks @ Kings", Home: "Kings", Away: "Sharks", Start: at("2026-12-06T03:30:00Z"), TimeOnly: true}},
		{"unknown slot league with date", "XFL 03: Hawks vs Owls Dec 7 1:00 PM ET",
			ParsedName{Series: "XFL", Title: "Hawks vs Owls", Home: "Hawks", Away: "Owls", Start: at("2026-12-07T18:00:00Z")}},
		{"uk clock", "EPL 02: North Town v South City 19:45 UK",
			ParsedName{Series: "Premier League", Title: "North Town v South City", Home: "North Town", Away: "South City",
				Start: at("2026-12-05T19:45:00Z"), TimeOnly: true}},
		{"plain channel", "(ES) (DZ) Sample Sports F1 (FHD)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Sports F1"}},
		{"number is not a time", "Sample Sports 2", ParsedName{Title: "Sample Sports 2"}},
		{"date only", "Cup Final: Reds vs Blues (2026-12-20)",
			ParsedName{Title: "Cup Final: Reds vs Blues", Home: "Reds", Away: "Blues", Start: at("2026-12-20T05:00:00Z"), DateOnly: true}},
		{"broadcaster tag before the feed label", "(Brand) (F1) 027 | Formula 1: Sample Bay: Practice 3 (Other TV) [Other TV] (2026 12 05 05:10:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Formula 1: Sample Bay: Practice 3", Meeting: "Sample Bay Grand Prix",
				Session: SessionPractice3, Feed: "Other TV", Start: at("2026-12-05T10:10:00Z")}},
		{"quality tag after the feed label", "(Brand) (F1) 001 | Formula 1: Sample Bay: Practice 3 [Main Broadcast] (UHD) (2026 12 05 05:05:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Formula 1: Sample Bay: Practice 3", Meeting: "Sample Bay Grand Prix",
				Session: SessionPractice3, Feed: "Main Broadcast", Start: at("2026-12-05T10:05:00Z")}},
		{"pre-qualifying show", "(F1TV 07) | 2623 Sample Bay GP F1 PreQualifying Show (2026 12 05 08:00:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Bay GP F1 PreQualifying Show", Meeting: "Sample Bay Grand Prix",
				Session: SessionPreQualifying, Start: at("2026-12-05T13:00:00Z")}},
		{"post-qualifying show", "(F1TV 08) | 2623 Sample Bay GP F1 PostQualifying Show (2026 12 05 10:00:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Bay GP F1 PostQualifying Show", Meeting: "Sample Bay Grand Prix",
				Session: SessionPostQualifying, Start: at("2026-12-05T15:00:00Z")}},
		{"weekend warm-up", "(F1TV 10) | 2623 Sample Bay GP F1 Weekend WarmUp (2026 12 04 07:00:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Sample Bay GP F1 Weekend WarmUp", Meeting: "Sample Bay Grand Prix",
				Session: SessionWarmUp, Start: at("2026-12-04T12:00:00Z")}},
		{"F2 on an F1 slot", "(F1TV 02) | 2623 Sample Bay GP F2 Practice (2026 12 04 02:05:00)",
			ParsedName{Series: "F2", Motorsport: true, Title: "Sample Bay GP F2 Practice", Meeting: "Sample Bay Grand Prix",
				Session: SessionPractice, Start: at("2026-12-04T07:05:00Z")}},
		{"date and time in brackets", "NFL 08: Steelers vs Ravens (12.06 1:00PM ET)",
			ParsedName{Series: "NFL", Title: "Steelers vs Ravens", Home: "Steelers", Away: "Ravens", Start: at("2026-12-06T18:00:00Z")}},
		{"slash date in brackets", "NFL 10: Titans vs Colts (12/07 8:15 PM ET)",
			ParsedName{Series: "NFL", Title: "Titans vs Colts", Home: "Titans", Away: "Colts", Start: at("2026-12-08T01:15:00Z")}},
		{"date and clock in front, after a slot number", "NFL | 04 12/12 8:15pm Hawks at Wolves",
			ParsedName{Series: "NFL", Title: "Hawks at Wolves", Home: "Wolves", Away: "Hawks", Start: at("2026-12-13T01:15:00Z")}},
		{"date in front into the new year", "NFL | 02 SUN 1/3 1pm Hawks at Wolves",
			ParsedName{Series: "NFL", Title: "Hawks at Wolves", Home: "Wolves", Away: "Hawks", Start: at("2027-01-03T18:00:00Z")}},
		{"month-name date and clock in front", "NFL | Dec 12 4:30 PM ET Hawks at Wolves",
			ParsedName{Series: "NFL", Title: "Hawks at Wolves", Home: "Wolves", Away: "Hawks", Start: at("2026-12-12T21:30:00Z")}},
		{"quality and tag before a clock in front", "NFL | 4k TNF 8:15pm Hawks at Wolves",
			ParsedName{Series: "NFL", Title: "Hawks at Wolves", Home: "Wolves", Away: "Hawks", Start: at("2026-12-06T01:15:00Z"), TimeOnly: true}},
		{"date, time and slot at the end", "Reds FC vs Blues United @ Dec 12 6:30 PM :MLS 02",
			ParsedName{Series: "MLS", Title: "Reds FC vs Blues United", Home: "Reds FC", Away: "Blues United", Start: at("2026-12-12T23:30:00Z")}},
		{"studio show with an invisible mark", "MLS Wrap Up\u2069 @ Dec 12 11:30 PM :MLS 04",
			ParsedName{Series: "MLS", Title: "MLS Wrap Up", Start: at("2026-12-13T04:30:00Z")}},
		{"clock in front, date in brackets", "PPV 04 | 05:00PM UFC 335 SAMPLE V OTHER (DEC 12)",
			ParsedName{Series: "UFC", Title: "UFC 335 SAMPLE V OTHER", Home: "335 SAMPLE", Away: "OTHER", Start: at("2026-12-12T22:00:00Z")}},
		{"date only in brackets", "PPV 07 | Boxing: Reds vs Blues (DEC 20)",
			ParsedName{Title: "Boxing: Reds vs Blues", Home: "Reds", Away: "Blues", Start: at("2026-12-20T05:00:00Z"), DateOnly: true}},
		{"start and stop stamps", "UFC 03 : SAMPLE FIGHTS 159 start:2026 12 05 03:55:00 stop:2026 12 05 09:00:00",
			ParsedName{Series: "UFC", Title: "SAMPLE FIGHTS 159", Start: at("2026-12-05T08:55:00Z")}},
		{"slot number without a colon", "UEFA 04 Reds Vs Blues",
			ParsedName{Series: "UEFA", Title: "Reds Vs Blues", Home: "Reds", Away: "Blues"}},
		{"a colon slot alone is idle", ":Milb 23", ParsedName{Placeholder: true, Series: "MILB"}},
		{"UEFA CL is the Champions League", "UEFA CL 01: Reds Vs Blues",
			ParsedName{Series: "Champions League", Title: "Reds Vs Blues", Home: "Reds", Away: "Blues"}},
		{"broadcast feed tag", "NHL 16: Sharks @ Kings [Kings Feed]",
			ParsedName{Series: "NHL", Title: "Sharks @ Kings", Home: "Kings", Away: "Sharks", Feed: "Kings Feed"}},
		{"feed and clock segments", "NBA 03: Reds @ Blues | Home Stream | 11:00 PM ET",
			ParsedName{Series: "NBA", Title: "Reds @ Blues", Home: "Blues", Away: "Reds", Feed: "Home Stream",
				Start: at("2026-12-06T04:00:00Z"), TimeOnly: true}},
		{"market broadcast after a team code", "NFL: Sample Hawks @ OBR CBS WAAA (Sun 12.20 1:00PM ET)",
			ParsedName{Series: "NFL", Title: "NFL: Sample Hawks @ OBR CBS WAAA", Home: "OBR", Away: "Sample Hawks",
				Feed: "CBS WAAA", Start: at("2026-12-20T18:00:00Z")}},
		{"streaming network", "NFL: Reds vs BLU Prime Video (Thu 12.17 8:15PM ET)",
			ParsedName{Series: "NFL", Title: "NFL: Reds vs BLU Prime Video", Home: "Reds", Away: "BLU", Feed: "Prime Video",
				Start: at("2026-12-18T01:15:00Z")}},
		{"teams not known yet", "MLS 03: MLS Cup TBD vs TBD Dec 18 12:00 PM",
			ParsedName{Series: "MLS", Title: "MLS Cup TBD vs TBD", Start: at("2026-12-18T17:00:00Z")}},
		{"CFB with bullets and a network", "CFB: REDS @ NORTH BLUES • ESPN •",
			ParsedName{Series: "NCAAF", Title: "CFB: REDS @ NORTH BLUES ESPN", Home: "NORTH BLUES", Away: "REDS", Feed: "ESPN"}},
		{"poll rankings", "Miami (OH) @ #19 Sample State",
			ParsedName{Title: "Miami (OH) @ #19 Sample State", Home: "Sample State", Away: "Miami (OH)"}},
		{"G League", "NBAG: Sample Stars @ Other Skyforce",
			ParsedName{Series: "G League", Title: "NBAG: Sample Stars @ Other Skyforce", Home: "Other Skyforce", Away: "Sample Stars"}},
		{"AHL slot", "AHL 05: Sample Comets vs Other Senators (12.05 7:00PM ET)",
			ParsedName{Series: "AHL", Title: "Sample Comets vs Other Senators", Home: "Sample Comets", Away: "Other Senators",
				Start: at("2026-12-06T00:00:00Z")}},
		{"a bare date is an idle slot", "PPV 09 | Sunday, 20 December 2026", ParsedName{Placeholder: true}},
		{"a weekday in a title is not a date", "Monday Night Football", ParsedName{Title: "Monday Night Football"}},
		{"colon inside a title is not a slot", "Cup: Sample Sports 2",
			ParsedName{Title: "Cup: Sample Sports 2"}},
		{"country, slot and a day with a clock after a bar", "USA | NBA 01ⓧ: Sample Wizards at Other Celtics | Sat 5th Dec 7:00PM ET",
			ParsedName{Series: "NBA", Title: "Sample Wizards at Other Celtics", Home: "Other Celtics", Away: "Sample Wizards",
				Start: at("2026-12-06T00:00:00Z")}},
		{"month first, weekday spelled out", "USA | NHL 07: Sample Kings vs Other Wings | Saturday Dec 5 9:30 PM ET",
			ParsedName{Series: "NHL", Title: "Sample Kings vs Other Wings", Home: "Sample Kings", Away: "Other Wings",
				Start: at("2026-12-06T02:30:00Z")}},
		{"slate in a country-prefixed slot", "USA | NBA 15ⓧ: No Scheduled Event",
			ParsedName{Series: "NBA", Title: "No Scheduled Event"}},
		{"one-digit slot of a series", "NBA 5: No Games Scheduled",
			ParsedName{Series: "NBA", Title: "No Games Scheduled"}},
		{"one-digit slot, teams without vs", "NBA 2: worriers timberwolfs",
			ParsedName{Series: "NBA", Title: "worriers timberwolfs"}},
		{"one-digit number of a channel name", "Sample Sports 1: Golf",
			ParsedName{Title: "Sample Sports 1: Golf"}},
		{"mojibake", "Formula 1: SÃ£o Paulo: Race (2026 11 08 12:00:00)",
			ParsedName{Series: "F1", Motorsport: true, Title: "Formula 1: São Paulo: Race", Meeting: "São Paulo Grand Prix",
				Session: SessionRace, Start: at("2026-11-08T17:00:00Z")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseName(tt.in, ny, ref)
			if !sameTime(got.Start, tt.want.Start) {
				t.Errorf("Start = %v, want %v", got.Start, tt.want.Start)
			}
			got.Start, tt.want.Start = nil, nil
			got.Slotted = false // TestSlotted
			if got != tt.want {
				t.Errorf("ParseName(%q)\n got %+v\nwant %+v", tt.in, got, tt.want)
			}
		})
	}
}

func TestSlotted(t *testing.T) {
	ref := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]bool{
		"USA | NBA 01ⓧ: Sample Wizards at Other Celtics | Sat 5th Dec 7:00PM ET": true,
		"NBA 2: worriers timberwolfs":         true,
		"NHL 16: Sharks @ Kings [Kings Feed]": true,
		"UEFA CL 01: Reds Vs Blues":           true,
		"Sample Sports 1: Golf":               false,
		"(F1TV 13) | 0001 Sample GP F1 Race":  false, // motorsport
		"NBA 01 | Reds vs Blues 7:00 PM ET":   false, // the slot is a prefix, not read as one
		"US: Sports Network 2 HD":             false,
	} {
		if got := ParseName(in, nil, ref).Slotted; got != want {
			t.Errorf("Slotted(%q) = %v, want %v", in, got, want)
		}
	}
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func TestParseSession(t *testing.T) {
	tests := map[string]Session{
		"FP1": SessionPractice1, "fp2": SessionPractice2, "Free Practice 3": SessionPractice3, "Qual": SessionQualifying,
		"Sprint Shootout": SessionSprintQualifying, "SQ": SessionSprintQualifying, "Sprint": SessionSprint,
		"Sprint Race": SessionSprint, "Race": SessionRace, "Sample Grand Prix Qualifying": SessionQualifying,
		"Sample Grand Prix": SessionNone, "Post-Race Show": SessionPostRace, "Practice": SessionPractice,
		"WRC Rally Sample SS12": StageSession(12), "SS 4 Hillside": StageSession(4), "Special Stage 7": StageSession(7),
		"SS16 Power Stage": StageSession(16), "Power Stage": SessionPowerStage, "Shakedown": SessionShakedown,
		"SS": SessionSprintQualifying, "SS0": SessionNone,
	}
	for in, want := range tests {
		if got := ParseSession(in); got != want {
			t.Errorf("ParseSession(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFixMojibake(t *testing.T) {
	for in, want := range map[string]string{
		"SÃ£o Paulo":      "São Paulo",
		"MÃ©xico City GP": "México City GP",
		"Already São":     "Already São",
		"plain":           "plain",
		"Ã alone ok":      "Ã alone ok",
		"CafÃ©":           "Café",
	} {
		if got := FixMojibake(in); got != want {
			t.Errorf("FixMojibake(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMeetingKey(t *testing.T) {
	if a, b := MeetingKey("Sample Bay GP"), MeetingKey("Sample Bay Grand Prix"); a != b || a != "sample bay" {
		t.Errorf("MeetingKey mismatch: %q vs %q", a, b)
	}
}

func TestRallyMeetingKey(t *testing.T) {
	if a, b := MeetingKey("Rallye Sample-Cárlo 2026"), MeetingKey("Rally Sample Carlo"); a != b || a != "rally sample carlo" {
		t.Errorf("MeetingKey mismatch: %q vs %q", a, b)
	}
}

func TestStageSession(t *testing.T) {
	if s := StageSession(16); s.Label() != "SS16" || s.Stage() != 16 || !s.IsRally() {
		t.Errorf("stage 16 = %q %q", s, s.Label())
	}
	if SessionRace.Stage() != 0 || SessionRace.IsRally() || !SessionShakedown.IsRally() || Session("stage_x").Stage() != 0 {
		t.Error("Stage/IsRally on other sessions")
	}
	if TypicalLength(KindMotorsport, "Motorsport", StageSession(3)) != time.Hour {
		t.Error("a stage lasts an hour")
	}
}

func TestDropRallyTotals(t *testing.T) {
	day := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	evs := []EventData{
		{ExtID: "1", Meeting: "Rally Sample", MeetingExtID: "r:2026:1", Start: day},
		{ExtID: "2", Meeting: "Rally Sample", MeetingExtID: "r:2026:1", Session: StageSession(1), Start: day},
		{ExtID: "3", Meeting: "Rally Other", MeetingExtID: "r:2026:2", Start: day}, // no stages yet: kept
		{ExtID: "4", Meeting: "Sample Grand Prix", MeetingExtID: "r:2026:3", Start: day},
		{ExtID: "5", Meeting: "Sample Grand Prix", MeetingExtID: "r:2026:3", Session: SessionQualifying, Start: day},
	}
	var ids []string
	for _, e := range dropRallyTotals(evs) {
		ids = append(ids, e.ExtID)
	}
	if strings.Join(ids, ",") != "2,3,4,5" {
		t.Errorf("kept %v", ids)
	}
}

func TestNumberPractices(t *testing.T) {
	day := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	ev := func(id string, start time.Time, s Session, meeting string) EventData {
		name := "Sample Grand Prix"
		if s != SessionNone {
			name += " - " + s.Label()
		}
		return EventData{ExtID: id, Name: name, Start: start, Session: s, Meeting: meeting, MeetingExtID: meeting}
	}
	evs := []EventData{
		ev("3", day.Add(24*time.Hour), SessionPractice, "a"),
		ev("1", day, SessionPractice, "a"),
		ev("2", day.Add(4*time.Hour), SessionPractice, "a"),
		ev("r", day.Add(48*time.Hour), SessionRace, "a"),
		ev("x", day, SessionPractice, "b"), // one practice (F2): left alone
		ev("y", day, SessionPractice, "c"),
		ev("z", day.Add(time.Hour), SessionPractice2, "c"), // already numbered
	}
	numberPractices(evs)
	want := map[string]string{"1": "Sample Grand Prix - Practice 1", "2": "Sample Grand Prix - Practice 2",
		"3": "Sample Grand Prix - Practice 3", "r": "Sample Grand Prix - Race", "x": "Sample Grand Prix - Practice",
		"y": "Sample Grand Prix - Practice", "z": "Sample Grand Prix - Practice 2"}
	for _, e := range evs {
		if e.Name != want[e.ExtID] {
			t.Errorf("%s: %q, want %q", e.ExtID, e.Name, want[e.ExtID])
		}
	}
	if evs[0].Session != SessionPractice3 {
		t.Errorf("session = %s", evs[0].Session)
	}
}

// "NBC (WRC)" is Washington's NBC station, not the rally championship.
func TestStationCallSignIsNoSeries(t *testing.T) {
	ref := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, in := range []string{"USA REG: NBC (WRC)", "(US) (A) (Sampletown) NBC WRCB", "(US) (H) [Sample Beach] WRCF"} {
		if p := ParseName(in, nil, ref); p.Series != "" || p.Motorsport {
			t.Errorf("%q = series %q", in, p.Series)
		}
	}
	if p := ParseName("RallyTV 07 | WRC 2026: WRC Rally Sampleland 2026 Wrap Up Show", nil, ref); p.Series != "WRC" ||
		p.Session != SessionNone || p.Meeting != "Rally Sampleland" {
		t.Errorf("wrap up = %+v", p)
	}
}

// Other countries have a "Premier League" too, and other continents a
// "Champions League": neither is the series of that name.
func TestOtherCountriesLeagues(t *testing.T) {
	ref := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ in, series, home, away string }{
		{"Football Event 02ⓧ: Azerbaijan, Premier League | Sample Baku FK vs. Testabag FK | Monday, 21 December 2026 14:00",
			"Azerbaijan Premier League", "Sample Baku FK", "Testabag FK"},
		{"Football Event 03: Egypt, Premier League | A Town vs. B Town | Monday, 21 December 2026 14:00",
			"Egypt Premier League", "A Town", "B Town"},
		{"Football Event 04: Africa, CAF Champions League | A Town vs. B Town | Monday, 21 December 2026 14:00",
			"Africa CAF Champions League", "A Town", "B Town"},
		{"Scottish Premier League A Town vs B Town 7:00 PM", "Scottish Premier League", "A Town", "B Town"},
		{"Football Event 05: England, Premier League | A Town vs. B Town | Monday, 21 December 2026 14:00",
			"Premier League", "A Town", "B Town"},
		{"Football Event 06: Europe, UEFA Champions League | A Town vs. B Town | Monday, 21 December 2026 14:00",
			"Champions League", "A Town", "B Town"},
		// A market, not the league's country.
		{"India | Premier League 03: A Town vs B Town 7:00 PM", "Premier League", "A Town", "B Town"},
		{"Canada EPL 03: A Town vs B Town 7:00 PM", "Premier League", "A Town", "B Town"},
	} {
		p := ParseName(tc.in, nil, ref)
		if p.Series != tc.series || p.Home != tc.home || p.Away != tc.away {
			t.Errorf("%q = series %q, %q vs %q", tc.in, p.Series, p.Home, p.Away)
		}
	}
	for in, want := range map[string]string{
		"AZE Azerbaijan Premier League": "", "Russian Premier League": "", "EPL Premier League": "Premier League",
		"EPL English Premier League": "Premier League", "UCL UEFA Champions League": "Champions League",
		"AFC Champions League Elite": "",
	} {
		if got := SeriesOf(in); got != want {
			t.Errorf("SeriesOf(%q) = %q, want %q", in, got, want)
		}
	}
}

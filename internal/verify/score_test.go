package verify

import (
	"strings"
	"testing"
)

var (
	hawks  = Team{ID: 1, Name: "Riverton Hawks", ShortName: "Hawks", Location: "Riverton", Players: []string{"Marcus Okafor", "Dylan Price"}}
	comets = Team{ID: 2, Name: "Lakeside Comets", ShortName: "Comets", Location: "Lakeside", Players: []string{"Theo Brandvold"}}
	bears  = Team{ID: 3, Name: "Port Ellis Bears", ShortName: "Bears", Location: "Port Ellis", Players: []string{"Jalen Whitcombe"}}
	foxes  = Team{ID: 4, Name: "Riverton Foxes", ShortName: "Foxes", Location: "Riverton", Players: []string{"Ana Kowalczyk"}}
	heat   = Team{ID: 5, Name: "Dunmore Heat", ShortName: "Heat", Location: "Dunmore"}

	game1 = Game{EventID: 10, Title: "Lakeside Comets at Riverton Hawks", Teams: []Team{hawks, comets}}
	game2 = Game{EventID: 11, Title: "Dunmore Heat at Port Ellis Bears", Teams: []Team{bears, heat}}
	game3 = Game{EventID: 12, Title: "Riverton Foxes game", Teams: []Team{foxes, {ID: 6, Name: "Granby Owls", ShortName: "Owls"}}}
)

func TestJudge(t *testing.T) {
	others := []Game{game2, game3}
	for _, tc := range []struct {
		name, text string
		verdict    string
		reason     string
		detected   int64
	}{
		{"match", "OKAFOR DRIVES, HAWKS LEAD THE COMETS. BRANDVOLD FOR THREE. HAWKS BALL.", Match, "", 0},
		{"wrong", "WHITCOMBE WITH THE STEAL, BEARS UP SIX ON DUNMORE. PORT ELLIS BEARS TIMEOUT. BEARS!", Wrong, "", 11},
		{"no captions", "  ", Unknown, ReasonNoCaptions, 0},
		{"few names", "AND THAT IS A BIG SHOT FROM DOWNTOWN", Unknown, ReasonFewNames, 0},
		{"mixed", "HAWKS COMETS, MEANWHILE BEARS AND WHITCOMBE IN PORT ELLIS", Unknown, ReasonMixed, 11},
		// Riverton is both the Hawks' and the Foxes' city: it counts for neither.
		{"shared city ignored", "RIVERTON RIVERTON RIVERTON RIVERTON", Unknown, ReasonFewNames, 0},
		// "heat" is an everyday word: a few mentions don't make a wrong game.
		{"wordy nickname", "THE HEAT IS ON, WHAT A HEAT CHECK", Unknown, ReasonFewNames, 11},
		{"promo mention", "HAWKS COMETS HAWKS OKAFOR. NEXT ON TV: BEARS", Match, "", 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Judge(tc.text, game1, others)
			if r.Verdict != tc.verdict || r.Reason != tc.reason || r.DetectedEvent != tc.detected {
				t.Fatalf("got %+v", r)
			}
		})
	}
}

func TestJudgeRepeatsAndHeard(t *testing.T) {
	r := Judge("hawks hawks hawks. Riverton Hawks!", game1, nil)
	// Full name counted once (3), nickname three times (2x3).
	if r.Expected != 9 || r.Verdict != Match {
		t.Fatalf("got %+v", r)
	}
	if strings.Join(r.Heard, ",") != "Hawks ×3,Riverton Hawks" {
		t.Fatalf("heard = %q", r.Heard)
	}
}

func TestJudgeMergesDuplicateGames(t *testing.T) {
	// The same game from a second schedule source must not cancel out
	// the expected game's names.
	dup := Game{EventID: 99, Title: "Comets @ Hawks", Teams: []Team{
		{ID: 50, Name: "Riverton Hawks", ShortName: "Hawks", Players: []string{"Zed Quillfeather"}},
		{ID: 51, Name: "Lakeside Comets", ShortName: "Comets"}}}
	r := Judge("HAWKS COMETS HAWKS COMETS QUILLFEATHER", game1, []Game{dup, game2})
	if r.Verdict != Match || r.DetectedEvent != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestSure(t *testing.T) {
	r := Judge(strings.Repeat("Bears Whitcombe Port Ellis ", 4), game1, []Game{game2})
	if r.Verdict != Wrong || !r.Sure() {
		t.Fatalf("got %+v", r)
	}
	if r := Judge("hawks comets", game1, nil); r.Sure() {
		t.Fatalf("not sure yet: %+v", r)
	}
}

func TestNormalize(t *testing.T) {
	if got := normalize("José O'Neal—FOR 3!"); got != " jose oneal for 3 " {
		t.Fatalf("got %q", got)
	}
}

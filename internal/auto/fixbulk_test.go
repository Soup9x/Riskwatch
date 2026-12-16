package auto

import (
	"fmt"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

// Fix screen issues carry a league for grouping, and a league's issues can be
// dismissed or marked "not an event" in one go.
func TestIssueLeaguesAndBulk(t *testing.T) {
	f := newFixture(t)
	kick := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	f.now = kick.Add(-24 * time.Hour)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	f.event(nfl, "g1", "Baltimore Ravens at Pittsburgh Steelers", kick, "", sports.SessionNone,
		f.team(nfl, "Pittsburgh Steelers", "Steelers", "PIT", "Pittsburgh"), f.team(nfl, "Baltimore Ravens", "Ravens", "BAL", "Baltimore"))
	for i, n := range []string{"Hawks vs Owls", "Bears vs Wolves"} {
		f.stream(f.provA, "NFL", fmt.Sprintf("NFL %02d: %s (12.20 1:00PM ET)", 20+i, n))
	}
	f.source(SourceInput{Name: ptr("NFL"), GroupInclude: ptr("^NFL$")})
	f.run()

	list, sum, err := f.svc.Issues(f.ctx, "", false)
	if err != nil || sum.Unmatched != 2 || len(list) != 2 {
		t.Fatalf("issues = %+v %+v %v", list, sum, err)
	}
	ids := []int64{}
	for _, is := range list {
		if is.League != "NFL" || is.StreamGroup != "NFL" {
			t.Errorf("issue %q league = %q group = %q", is.StreamName, is.League, is.StreamGroup)
		}
		ids = append(ids, is.ID)
	}

	if _, err := f.svc.BulkIssues(f.ctx, ids, "bogus"); err == nil {
		t.Fatal("bad action accepted")
	}
	if _, err := f.svc.BulkIssues(f.ctx, nil, BulkDismiss); err == nil {
		t.Fatal("empty ids accepted")
	}
	res, err := f.svc.BulkIssues(f.ctx, append(ids, 9999), BulkDismiss)
	if err != nil || res.Updated != 2 || res.Skipped != 1 {
		t.Fatalf("dismiss = %+v %v", res, err)
	}
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", false); sum.Total != 0 || sum.Dismissed != 2 {
		t.Fatalf("after dismiss = %+v", sum)
	}
	if res, err := f.svc.BulkIssues(f.ctx, ids, BulkRestore); err != nil || res.Updated != 2 {
		t.Fatalf("restore = %+v %v", res, err)
	}
	res, err = f.svc.BulkIssues(f.ctx, ids, BulkNotEvent)
	if err != nil || res.Updated != 2 {
		t.Fatalf("not an event = %+v %v", res, err)
	}
	// The run that follows clears them: the streams are ignored now.
	if _, sum, _ := f.svc.Store.ListIssues(f.ctx, "", true); sum.Total != 0 {
		t.Fatalf("after not an event = %+v", sum)
	}
}

func TestIssueLeague(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		is   Issue
		want string
	}{
		{Issue{StreamName: "NFL 08: Hawks vs Owls"}, "NFL"},
		{Issue{StreamName: "Hawks vs Owls", StreamGroup: "NBA Games"}, "NBA"},
		{Issue{StreamName: "Hawks vs Owls", Candidates: []Match{{LeagueName: "MLS"}}}, "MLS"},
		{Issue{ChannelName: "F1: Sample Grand Prix - Race"}, "F1"},
		{Issue{StreamName: "Cooking Channel"}, ""},
	} {
		if got := issueLeague(tc.is, now); got != tc.want {
			t.Errorf("issueLeague(%+v) = %q, want %q", tc.is, got, tc.want)
		}
	}
}

// The Add/Edit form previews settings that aren't saved.
func TestPreviewDraft(t *testing.T) {
	f := newFixture(t)
	kick := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	f.now = kick.Add(-2 * time.Hour)
	nfl := f.league("espn", "NFL", "NFL", "football", "team")
	f.event(nfl, "g1", "Baltimore Ravens at Pittsburgh Steelers", kick, "", sports.SessionNone,
		f.team(nfl, "Pittsburgh Steelers", "Steelers", "PIT", "Pittsburgh"), f.team(nfl, "Baltimore Ravens", "Ravens", "BAL", "Baltimore"))
	f.stream(f.provA, "NFL", "NFL 08: Steelers vs Ravens (12.20 1:00PM ET)")
	f.stream(f.provA, "NBA", "NBA 01: Hawks vs Owls")

	// A new source, no name yet.
	p, err := f.svc.PreviewDraft(f.ctx, 0, SourceInput{GroupInclude: ptr("^NFL$")}, "", 0)
	if err != nil || p.Total != 1 || p.Channels != 1 || p.Items[0].Kind != KindEvent {
		t.Fatalf("new draft = %+v %v", p, err)
	}
	// Nothing was saved.
	if all, _ := f.svc.Store.ListSources(f.ctx); len(all) != 0 {
		t.Fatalf("sources = %+v", all)
	}
	if _, err := f.svc.PreviewDraft(f.ctx, 0, SourceInput{GroupInclude: ptr("(")}, "", 0); err == nil {
		t.Fatal("bad pattern accepted")
	}

	// Editing a saved source previews the edit, and other sources still
	// claim first by sort order.
	src := f.source(SourceInput{Name: ptr("NFL"), GroupInclude: ptr("^NFL$")})
	p, err = f.svc.PreviewDraft(f.ctx, src.ID, SourceInput{GroupInclude: ptr("^NBA$")}, "", 0)
	if err != nil || p.Total != 1 || p.Items[0].Group != "NBA" {
		t.Fatalf("edit draft = %+v %v", p, err)
	}
	// A new source after an existing one with the same groups claims nothing.
	p, err = f.svc.PreviewDraft(f.ctx, 0, SourceInput{GroupInclude: ptr("^NFL$")}, "", 0)
	if err != nil || p.Total != 0 {
		t.Fatalf("second source draft = %+v %v", p, err)
	}
	if _, err := f.svc.PreviewDraft(f.ctx, 999, SourceInput{}, "", 0); err == nil {
		t.Fatal("unknown source accepted")
	}
}

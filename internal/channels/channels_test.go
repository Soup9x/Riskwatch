package channels

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
)

func ptr[T any](v T) *T { return &v }

type fixture struct {
	st   *Store
	db   *sql.DB
	prov []int64
}

// newFixture creates two providers with synthetic streams.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	f := &fixture{st: NewStore(conn, nil), db: conn}
	now := time.Now().UTC()
	for _, name := range []string{"Alpha", "Beta"} {
		res, err := conn.Exec(`INSERT INTO providers (name, kind, created_at, updated_at) VALUES (?, 'm3u_upload', ?, ?)`, name, now, now)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		f.prov = append(f.prov, id)
	}
	f.addStream(t, 0, "US: ESPN HD", "US Sports")
	f.addStream(t, 0, "US: Fox Sports 1", "US Sports")
	f.addStream(t, 0, "UK: BBC One", "UK General")
	f.addStream(t, 0, "NBA 01: Raptors vs Hornets 7:00 PM ET", "NBA Events")
	f.addStream(t, 1, "ESPN FHD", "Sports")
	return f
}

func (f *fixture) addStream(t *testing.T, prov int, name, group string) int64 {
	t.Helper()
	now := time.Now().UTC()
	res, err := f.db.Exec(`INSERT INTO streams (provider_id, stream_key, name, group_title, tvg_logo, fingerprint, first_seen_at, last_seen_at)
		VALUES (?, ?, ?, ?, 'http://logo.test/x.png', 'fp', ?, ?)`, f.prov[prov], "k:"+name, name, group, now, now)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (f *fixture) streamID(t *testing.T, name string) int64 {
	t.Helper()
	var id int64
	if err := f.db.QueryRow(`SELECT id FROM streams WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) ruleChannels(t *testing.T, ruleID int64) map[string]Channel {
	t.Helper()
	list, _, err := f.st.List(context.Background(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Channel{}
	for _, c := range list {
		if c.RuleID != nil && *c.RuleID == ruleID {
			out[c.Name] = c
		}
	}
	return out
}

func TestRulesCreateMergeAndSurviveEdits(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	r, err := f.st.CreateRule(ctx, RuleInput{
		Name: ptr("Sports"), GroupInclude: ptr("sports"), NameStrip: ptr(`^(US|UK):\s*|\s+(HD|FHD)$`),
		GroupMode: ptr("source"), NumberStart: ptr(100), MergeByName: ptr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.st.ApplyRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// "US: ESPN HD" and "ESPN FHD" merge into ESPN; Fox Sports 1 separate.
	if res.ChannelsCreated != 2 || res.StreamsLinked != 3 {
		t.Fatalf("apply = %+v", res)
	}
	chans := f.ruleChannels(t, r.ID)
	espn, ok := chans["ESPN"]
	if !ok || espn.StreamCount != 2 || espn.Number == nil || *espn.Number != 100 || espn.GroupName != "US Sports" {
		t.Fatalf("channels = %+v", chans)
	}

	// Applying again is a no-op.
	if res, _ := f.st.ApplyRules(ctx); res != (ApplyResult{}) {
		t.Errorf("second apply = %+v", res)
	}

	// User edits survive re-application.
	if _, err := f.st.Update(ctx, espn.ID, Input{Name: ptr("ESPN East"), Number: ptr(7)}); err != nil {
		t.Fatal(err)
	}
	// User removes one stream; the rule must not re-link it.
	full, _ := f.st.Get(ctx, espn.ID)
	keep := full.Streams[1].ID
	if _, err := f.st.SetStreams(ctx, espn.ID, []int64{keep}); err != nil {
		t.Fatal(err)
	}
	// User deletes Fox; the rule must not recreate it.
	if err := f.st.Delete(ctx, chans["Fox Sports 1"].ID); err != nil {
		t.Fatal(err)
	}
	// A new matching stream arrives and joins the existing channel.
	newID := f.addStream(t, 1, "US: ESPN HD", "Sports Backup")
	res, err = f.st.ApplyRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.ChannelsCreated != 0 || res.StreamsLinked != 1 {
		t.Fatalf("apply after edits = %+v", res)
	}
	got, _ := f.st.Get(ctx, espn.ID)
	if got.Name != "ESPN East" || *got.Number != 7 || len(got.Streams) != 2 || got.Streams[1].ID != newID {
		t.Errorf("channel after re-apply = %+v", got)
	}
}

func TestRulesNoMergeKeepsProviderNames(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	g, err := f.st.CreateGroup(ctx, GroupInput{Name: ptr("Events")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CreateRule(ctx, RuleInput{Name: ptr("Events"), GroupInclude: ptr("events|sports$"),
		NameExclude: ptr("fox"), GroupMode: ptr("fixed"), TargetGroupID: ptr(g.ID)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ApplyRules(ctx); err != nil {
		t.Fatal(err)
	}
	list, total, _ := f.st.List(ctx, Filter{GroupID: g.ID})
	names := []string{}
	for _, c := range list {
		names = append(names, c.Name)
	}
	if total != 3 || strings.Join(names, "|") != "US: ESPN HD|NBA 01: Raptors vs Hornets 7:00 PM ET|ESPN FHD" {
		t.Errorf("channels = %v (total %d)", names, total)
	}
}

func TestPreviewAndValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p, err := f.st.PreviewRule(ctx, 0, RuleInput{NameInclude: ptr("espn"), NameStrip: ptr(`^US:\s*|\s+F?HD$`), MergeByName: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if p.MatchedStreams != 2 || p.ChannelCount != 1 || p.Channels[0].Name != "ESPN" || p.Channels[0].StreamCount != 2 {
		t.Errorf("preview = %+v", p)
	}
	var ve *ValidationError
	for i, in := range []RuleInput{
		{Name: ptr("x"), NameInclude: ptr("(")},
		{Name: ptr("")},
		{Name: ptr("x"), GroupMode: ptr("fixed")},
		{Name: ptr("x"), GroupMode: ptr("weird")},
		{Name: ptr("x"), ProviderID: ptr(int64(999))},
	} {
		if _, err := f.st.CreateRule(ctx, in); !errors.As(err, &ve) {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
}

func TestChannelCRUDNumberingAndBulk(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	espn := f.streamID(t, "US: ESPN HD")
	espn2 := f.streamID(t, "ESPN FHD")

	a, err := f.st.Create(ctx, Input{Name: ptr("ESPN"), StreamIDs: &[]int64{espn2, espn}})
	if err != nil {
		t.Fatal(err)
	}
	if *a.Number != 1 || len(a.Streams) != 2 || a.Streams[0].ID != espn2 || a.Streams[0].ProviderName != "Beta" {
		t.Fatalf("created = %+v", a)
	}
	b, _ := f.st.Create(ctx, Input{Name: ptr("B"), Number: ptr(5)})
	c, _ := f.st.Create(ctx, Input{Name: ptr("C")})
	if *c.Number != 2 {
		t.Errorf("next free number = %d, want 2", *c.Number)
	}
	if _, err := f.st.Create(ctx, Input{Name: ptr("dup"), Number: ptr(5)}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate number err = %v", err)
	}
	if _, err := f.st.Create(ctx, Input{Name: ptr("bad"), StreamIDs: &[]int64{99999}}); err == nil {
		t.Error("unknown stream accepted")
	}

	// Search finds channels by their streams' raw provider names, any word order.
	for _, q := range []string{"espn", "fhd espn", "Beta"[:0] + "us espn"} {
		if list, _, _ := f.st.List(ctx, Filter{Query: q}); len(list) != 1 || list[0].ID != a.ID {
			t.Errorf("search %q = %+v", q, list)
		}
	}

	// Renumber [c, a] from 5: 5 is taken by b (outside the selection), so 6, 7.
	if _, err := f.st.Bulk(ctx, BulkAction{IDs: []int64{c.ID, a.ID}, Action: "renumber", Start: 5}); err != nil {
		t.Fatal(err)
	}
	gotA, _ := f.st.Get(ctx, a.ID)
	gotC, _ := f.st.Get(ctx, c.ID)
	if *gotC.Number != 6 || *gotA.Number != 7 {
		t.Errorf("renumber: c=%d a=%d", *gotC.Number, *gotA.Number)
	}

	g, _ := f.st.CreateGroup(ctx, GroupInput{Name: ptr("Sports")})
	if _, err := f.st.CreateGroup(ctx, GroupInput{Name: ptr("sports")}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate group err = %v", err)
	}
	if _, err := f.st.Bulk(ctx, BulkAction{IDs: []int64{a.ID, b.ID}, Action: "update", Set: Input{GroupID: &g.ID, Enabled: ptr(false)}}); err != nil {
		t.Fatal(err)
	}
	list, total, _ := f.st.List(ctx, Filter{GroupID: g.ID})
	if total != 2 || list[0].Enabled || list[0].GroupName != "Sports" {
		t.Errorf("bulk update = %+v", list)
	}
	if _, total, _ := f.st.List(ctx, Filter{Ungrouped: true}); total != 1 {
		t.Errorf("ungrouped = %d", total)
	}
	if err := f.st.DeleteGroup(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Bulk(ctx, BulkAction{IDs: []int64{a.ID, b.ID, c.ID}, Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := f.st.List(ctx, Filter{}); total != 0 {
		t.Errorf("channels left = %d", total)
	}
}

package epg

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/secrets"
)

func ptr[T any](v T) *T { return &v }

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type fixture struct {
	db   *sql.DB
	svc  *Service
	srv  *httptest.Server
	mu   sync.Mutex
	doc  string
	code int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := db.Migrate(ctx, conn, log); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New("test-key")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: conn}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.code != 0 {
			http.Error(w, "down", f.code)
			return
		}
		_, _ = io.WriteString(w, f.doc)
	}))
	t.Cleanup(f.srv.Close)
	f.svc = NewService(NewStore(conn, box, func() time.Time { return t0 }), log, f.srv.Client())
	t.Cleanup(f.svc.Close)
	return f
}

func (f *fixture) serve(code int, doc string) {
	f.mu.Lock()
	f.code, f.doc = code, doc
	f.mu.Unlock()
}

func (f *fixture) source(t *testing.T, name string) Source {
	t.Helper()
	s, err := f.svc.Store.CreateSource(context.Background(), SourceInput{Name: &name, Kind: ptr(KindURL), URL: ptr(f.srv.URL + "/guide.xml?token=secret")})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fixture) channel(t *testing.T, name, tvgID string, number int) int64 {
	t.Helper()
	res, err := f.db.Exec(`INSERT INTO channels (name, number, tvg_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, name, number, tvgID, t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// prog is a programme for guide().
type prog struct {
	ch          string
	start, stop time.Duration // relative to t0; stop 0 = omitted
	title       string
}

// guide builds an XMLTV document. Channels are "id=Display Name" strings.
func guide(chans []string, progs []prog) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><tv>`)
	for _, c := range chans {
		id, name, _ := strings.Cut(c, "=")
		fmt.Fprintf(&b, `<channel id="%s"><display-name>%s</display-name></channel>`, id, name)
	}
	ts := func(d time.Duration) string { return t0.Add(d).Format("20060102150405 -0700") }
	for _, p := range progs {
		stop := ""
		if p.stop != 0 {
			stop = ` stop="` + ts(p.stop) + `"`
		}
		fmt.Fprintf(&b, `<programme channel="%s" start="%s"%s><title>%s</title></programme>`, p.ch, ts(p.start), stop, p.title)
	}
	b.WriteString(`</tv>`)
	return b.String()
}

func count(t *testing.T, conn *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestImportKeepsLastKnownGood(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	src := f.source(t, "Main")
	if src.SourceHost == "" || strings.Contains(src.SourceHost, "secret") {
		t.Fatalf("source host = %q", src.SourceHost)
	}

	h := time.Hour
	f.serve(0, guide([]string{"a.tv=Arena One", "b.tv=Bravo"}, []prog{
		{"a.tv", 0, h, "Morning"},
		{"a.tv", h, 0, "No stop"}, // ends when the next starts
		{"a.tv", 3 * h, 4 * h, "Afternoon"},
		{"b.tv", -48 * h, -47 * h, "Too old"},
		{"b.tv", 20 * 24 * h, 20*24*h + h, "Too far ahead"},
		{"b.tv", 0, 0, "Last one"}, // no stop, nothing after: one hour
		{"ghost.tv", 0, h, "Undeclared channel"},
	}))
	rec, err := f.svc.RefreshNow(ctx, src.ID, false)
	if err != nil || rec.Status != StatusOK {
		t.Fatalf("refresh: %+v %v", rec, err)
	}
	if rec.Programmes != 5 || rec.Channels != 3 {
		t.Fatalf("rec = %+v", rec)
	}
	var stop time.Time
	if err := f.db.QueryRow(`SELECT stop_at FROM epg_programmes WHERE title = 'No stop'`).Scan(&stop); err != nil || !stop.Equal(t0.Add(3*h)) {
		t.Fatalf("gap-filled stop = %v %v", stop, err)
	}
	if err := f.db.QueryRow(`SELECT stop_at FROM epg_programmes WHERE title = 'Last one'`).Scan(&stop); err != nil || !stop.Equal(t0.Add(h)) {
		t.Fatalf("default stop = %v %v", stop, err)
	}

	// A broken source, an HTML page and an empty guide never wipe the guide.
	for _, c := range []struct {
		code int
		doc  string
		want string
	}{
		{500, "", StatusFailed},
		{0, "<html><body>maintenance</body></html>", StatusFailed},
		{0, guide([]string{"a.tv=Arena One"}, nil), StatusKept},
	} {
		f.serve(c.code, c.doc)
		rec, err := f.svc.RefreshNow(ctx, src.ID, false)
		if err == nil || rec.Status != c.want {
			t.Fatalf("status = %s (%v), want %s", rec.Status, err, c.want)
		}
		if strings.Contains(rec.Message, "secret") {
			t.Fatalf("message leaks the URL: %q", rec.Message)
		}
		if n := count(t, f.db, `SELECT COUNT(*) FROM epg_programmes`); n != 5 {
			t.Fatalf("programmes after %s = %d", c.want, n)
		}
	}
	got, _ := f.svc.Store.GetSource(ctx, src.ID)
	if got.ProgrammeCount != 5 || got.ChannelCount != 3 || got.LastError == "" || got.LastSuccessAt == nil {
		t.Fatalf("source = %+v", got)
	}

	// A good refresh replaces the old generation and soft-removes channels.
	f.serve(0, guide([]string{"a.tv=Arena One"}, []prog{{"a.tv", 0, h, "New show"}}))
	if rec, err := f.svc.RefreshNow(ctx, src.ID, false); err != nil {
		t.Fatalf("refresh: %+v %v", rec, err)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM epg_programmes`); n != 1 {
		t.Fatalf("programmes = %d", n)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM epg_channels WHERE removed_at IS NULL`); n != 1 {
		t.Fatalf("active channels = %d", n)
	}
	refs, _ := f.svc.Store.Refreshes(ctx, src.ID)
	if len(refs) != 5 || refs[0].Status != StatusOK {
		t.Fatalf("refreshes = %+v", refs)
	}
}

func TestImportShrinkGuardAndOffset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	src := f.source(t, "Big")
	var progs []prog
	for i := range 1200 {
		progs = append(progs, prog{fmt.Sprintf("c%d.tv", i%20), time.Duration(i/20) * time.Hour, time.Duration(i/20+1) * time.Hour, "Show"})
	}
	f.serve(0, guide(nil, progs))
	if _, err := f.svc.RefreshNow(ctx, src.ID, false); err != nil {
		t.Fatal(err)
	}
	f.serve(0, guide(nil, progs[:50]))
	if rec, _ := f.svc.RefreshNow(ctx, src.ID, false); rec.Status != StatusKept {
		t.Fatalf("shrink status = %s", rec.Status)
	}
	if rec, err := f.svc.RefreshNow(ctx, src.ID, true); err != nil || rec.Programmes != 50 {
		t.Fatalf("forced: %+v %v", rec, err)
	}

	if _, err := f.svc.Store.UpdateSource(ctx, src.ID, SourceInput{TimeOffsetMinutes: ptr(-60)}); err != nil {
		t.Fatal(err)
	}
	f.serve(0, guide(nil, []prog{{"c0.tv", 2 * time.Hour, 3 * time.Hour, "Shifted"}}))
	if _, err := f.svc.RefreshNow(ctx, src.ID, true); err != nil {
		t.Fatal(err)
	}
	var start time.Time
	if err := f.db.QueryRow(`SELECT start_at FROM epg_programmes`).Scan(&start); err != nil || !start.Equal(t0.Add(time.Hour)) {
		t.Fatalf("offset start = %v %v", start, err)
	}
}

func TestUploadGzip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	src, err := f.svc.Store.CreateSource(ctx, SourceInput{Name: ptr("File"), Kind: ptr(KindUpload)})
	if err != nil {
		t.Fatal(err)
	}
	if src.RefreshIntervalMinutes != 0 {
		t.Fatalf("upload interval = %d", src.RefreshIntervalMinutes)
	}
	if err := f.svc.StartRefresh(src.ID, false); err == nil {
		t.Fatal("refreshing an upload source should fail")
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = io.WriteString(zw, guide([]string{"a.tv=A"}, []prog{{"a.tv", 0, time.Hour, "Zipped"}}))
	_ = zw.Close()
	rec, err := f.svc.Upload(ctx, src.ID, &buf, false)
	if err != nil || rec.Programmes != 1 {
		t.Fatalf("upload: %+v %v", rec, err)
	}
}

func TestSourceValidation(t *testing.T) {
	f := newFixture(t)
	st := f.svc.Store
	ctx := context.Background()
	cases := []SourceInput{
		{Name: ptr("x"), Kind: ptr(Kind("ftp"))},
		{Name: ptr(""), Kind: ptr(KindURL), URL: ptr("http://a.test/g.xml")},
		{Name: ptr("x"), Kind: ptr(KindURL)},
		{Name: ptr("x"), Kind: ptr(KindURL), URL: ptr("file:///etc/passwd")},
		{Name: ptr("x"), Kind: ptr(KindProvider)},
		{Name: ptr("x"), Kind: ptr(KindProvider), ProviderID: ptr(int64(99))},
		{Name: ptr("x"), Kind: ptr(KindURL), URL: ptr("http://a.test/g.xml"), RefreshIntervalMinutes: ptr(5)},
		{Name: ptr("x"), Kind: ptr(KindURL), URL: ptr("http://a.test/g.xml"), TimeOffsetMinutes: ptr(5000)},
	}
	for i, in := range cases {
		if _, err := st.CreateSource(ctx, in); err == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestTokens(t *testing.T) {
	cases := map[string][]string{
		"US: ESPN HD":           {"espn"},
		"[UK] Sky Sports 1 FHD": {"sky", "sports", "1"},
		"ESPN2":                 {"espn", "2"},
		"Channel 4 +1":          {"channel", "4", "plus", "1"},
		"AT&T SportsNet ᴴᴰ":     {"at", "and", "t", "sportsnet"},
		"BBC One (Backup)":      {"bbc", "one"},
		"TSN 4K":                {"tsn"},
	}
	for in, want := range cases {
		if got := tokens(in); !reflect.DeepEqual(got, want) {
			t.Errorf("tokens(%q) = %q, want %q", in, got, want)
		}
	}
	if compact(tokens("BBC One HD")) != compact(tokens("BBCOne")) {
		t.Error("compact keys should match")
	}
}

func TestAutoMatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	st := f.svc.Store
	src := f.source(t, "Main")
	h := time.Hour
	f.serve(0, guide([]string{
		"espn.us=ESPN", "espn2.us=ESPN 2", "sky1.uk=Sky Sports 1", "sky2.uk=Sky Sports 2",
		"ch4.uk=Channel 4", "ch4p1.uk=Channel 4 +1", "BBCOne.uk=BBC1", "golf.us=The Golf Channel",
	}, []prog{{"espn.us", 0, h, "SportsCenter"}, {"golf.us", 0, h, "Golf"}}))

	byTvg := f.channel(t, "Something Else", "ESPN.us", 1)
	byName := f.channel(t, "US: ESPN 2 HD", "", 2)
	sky := f.channel(t, "UK | Sky Sports 2 FHD", "", 3)
	ch4p1 := f.channel(t, "Channel 4 +1", "", 4)
	bbc := f.channel(t, "BBC One", "", 5) // "BBCOne" from the xmltv id
	golf := f.channel(t, "Golf Channel HD", "", 6)
	none := f.channel(t, "Totally Unrelated", "", 7)

	if _, err := f.svc.RefreshNow(ctx, src.ID, false); err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{byTvg: "espn.us", byName: "espn2.us", sky: "sky2.uk", ch4p1: "ch4p1.uk", bbc: "BBCOne.uk", golf: "golf.us"}
	for id, xid := range want {
		m, err := st.GetMapping(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if m.GuideChannel == nil || m.GuideChannel.XMLTVID != xid || m.Effective != EffectiveGuide {
			t.Errorf("%s: mapping = %+v %+v", m.ChannelName, m, m.GuideChannel)
		}
	}
	if m, _ := st.GetMapping(ctx, byTvg); m.Confidence != 1 {
		t.Errorf("tvg-id confidence = %v", m.Confidence)
	}
	m, _ := st.GetMapping(ctx, none)
	if m.GuideChannel != nil || m.Effective != EffectiveDummy {
		t.Errorf("unmatched = %+v", m)
	}

	// A manual override survives re-matching; auto puts it back.
	sky1 := guideChannelID(t, f.db, "sky1.uk")
	if _, err := st.SetMapping(ctx, sky, MappingInput{Mode: ModeManual, GuideChannelID: &sky1}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Match(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMapping(ctx, sky); m.Mode != ModeManual || m.GuideChannel.XMLTVID != "sky1.uk" {
		t.Errorf("manual lost: %+v", m)
	}
	if m, _ := st.SetMapping(ctx, sky, MappingInput{Mode: ModeAuto}); m.GuideChannel == nil || m.GuideChannel.XMLTVID != "sky2.uk" {
		t.Errorf("auto again: %+v", m)
	}

	// Suggestions rank the right channel first.
	sg, err := st.Suggestions(ctx, byName)
	if err != nil || len(sg) == 0 || sg[0].GuideChannel.XMLTVID != "espn2.us" {
		t.Fatalf("suggestions = %+v %v", sg, err)
	}
	for _, s := range sg {
		if s.GuideChannel.XMLTVID == "espn.us" {
			t.Errorf("ESPN 2 must not suggest ESPN: %+v", s)
		}
	}

	// A strict threshold leaves fuzzy matches unmatched.
	if _, err := st.UpdateSettings(ctx, SettingsInput{MatchThreshold: ptr(0.95)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Match(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMapping(ctx, golf); m.GuideChannel != nil || !strings.Contains(m.Reason, "below") {
		t.Errorf("golf with strict threshold = %+v", m)
	}
	list, total, sum, err := st.ListMappings(ctx, MappingFilter{Status: "unmatched"})
	if err != nil || total != len(list) || sum.Total != 7 || sum.Unmatched != total {
		t.Fatalf("list = %d %d %+v %v", len(list), total, sum, err)
	}
}

func guideChannelID(t *testing.T, conn *sql.DB, xmltvID string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`SELECT id FROM epg_channels WHERE xmltv_id = ?`, xmltvID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestGuideGrid(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	st := f.svc.Store
	src := f.source(t, "Main")
	h := time.Hour
	f.serve(0, guide([]string{"a.tv=Arena"}, []prog{
		{"a.tv", -h, h, "Pregame"},
		{"a.tv", 30 * time.Minute, 2 * h, "Overlapping game"},
		{"a.tv", 2 * h, 3 * h, "Postgame"},
		{"a.tv", 10 * h, 11 * h, "Outside window"},
	}))
	arena := f.channel(t, "Arena", "", 1)
	shifted := f.channel(t, "Arena +1", "", 2)
	other := f.channel(t, "Unmatched Channel", "", 3)
	off := f.channel(t, "No Guide", "", 4)
	if _, err := f.svc.RefreshNow(ctx, src.ID, false); err != nil {
		t.Fatal(err)
	}
	aid := guideChannelID(t, f.db, "a.tv")
	if _, err := st.SetMapping(ctx, shifted, MappingInput{Mode: ModeManual, GuideChannelID: &aid, ShiftMinutes: ptr(60)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetMapping(ctx, off, MappingInput{Mode: ModeNone}); err != nil {
		t.Fatal(err)
	}

	g, err := st.Guide(ctx, GuideFilter{Start: t0, Hours: 3})
	if err != nil {
		t.Fatal(err)
	}
	if g.Total != 4 || len(g.Channels) != 4 {
		t.Fatalf("guide = %+v", g)
	}
	row := g.Channels[0]
	if row.ChannelID != arena || row.Effective != EffectiveGuide || len(row.Programmes) != 3 {
		t.Fatalf("arena row = %+v", row)
	}
	if p := row.Programmes[1]; p.Title != "Overlapping game" || !p.Start.Equal(t0.Add(h)) {
		t.Errorf("overlap not trimmed: %+v", p)
	}
	if p := g.Channels[1].Programmes[0]; p.Title != "Pregame" || !p.Start.Equal(t0) {
		t.Errorf("shifted row = %+v", g.Channels[1].Programmes)
	}
	if r := g.Channels[2]; r.ChannelID != other || r.Effective != EffectiveDummy || len(r.Programmes) != 3 || !r.Programmes[0].Dummy || r.Programmes[0].Title != "Unmatched Channel" {
		t.Errorf("dummy row = %+v", r)
	}
	if r := g.Channels[3]; r.Effective != EffectiveNone || len(r.Programmes) != 0 {
		t.Errorf("none row = %+v", r)
	}

	// Without dummy fallback an unmatched channel is empty.
	if _, err := st.UpdateSettings(ctx, SettingsInput{DummyUnmatched: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	g, _ = st.Guide(ctx, GuideFilter{Start: t0, Hours: 3, Query: "unmatched"})
	if len(g.Channels) != 1 || g.Channels[0].Effective != EffectiveNone {
		t.Errorf("filtered guide = %+v", g)
	}
	if _, err := st.Guide(ctx, GuideFilter{Hours: 48}); err == nil {
		t.Error("48 hours should be rejected")
	}

	// Deleting the source drops its mappings back to auto.
	if err := st.DeleteSource(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMapping(ctx, shifted); m.Mode != ModeAuto || m.GuideChannel != nil {
		t.Errorf("after delete = %+v", m)
	}
}

func TestThinMatch(t *testing.T) {
	cases := []struct {
		a, b string
		thin bool
	}{
		{"F1 TV", "F1 Channel", true},       // different channels sharing one short word
		{"F1 TV", "UK: F1 TV HD", false},    // same name
		{"Golf Channel", "The Golf", false}, // a real word
		{"Sky Sports F1", "Sky F1", false},  // more than one word
	}
	for _, c := range cases {
		if got := thinMatch(form(c.a), form(c.b)); got != c.thin {
			t.Errorf("thinMatch(%q, %q) = %v, want %v", c.a, c.b, got, c.thin)
		}
	}
}

// A guide download that stalls mid-file must not hold SQLite's write lock:
// other writers (a provider refresh saving its streams) go ahead meanwhile.
func TestImportReleasesLockWhileDownloadStalls(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	src, err := f.svc.Store.CreateSource(ctx, SourceInput{Name: ptr("File"), Kind: ptr(KindUpload)})
	if err != nil {
		t.Fatal(err)
	}
	doc := guide([]string{"a.tv=A", "b.tv=B"}, []prog{
		{"a.tv", 0, time.Hour, "One"}, {"a.tv", time.Hour, 2 * time.Hour, "Two"},
		{"b.tv", 0, time.Hour, "Three"}, {"b.tv", time.Hour, 2 * time.Hour, "Four"},
	})
	half := strings.Index(doc, `<programme channel="b.tv"`)
	pr, pw := io.Pipe()
	type result struct {
		rec Refresh
		err error
	}
	done := make(chan result, 1)
	go func() {
		rec, err := f.svc.Upload(ctx, src.ID, pr, false)
		done <- result{rec, err}
	}()
	if _, err := io.WriteString(pw, doc[:half]); err != nil {
		t.Fatal(err)
	}
	// The importer has written the first channels and programmes and now
	// waits for more of the file. Another writer must not wait for it.
	time.Sleep(300 * time.Millisecond)
	wrote := make(chan error, 1)
	go func() {
		_, err := f.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('t.lock', 'x', ?)`, t0)
		wrote <- err
	}()
	select {
	case err := <-wrote:
		if err != nil {
			t.Fatalf("write during a stalled import: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("a write waited behind a stalled guide import")
	}
	if _, err := io.WriteString(pw, doc[half:]); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	r := <-done
	if r.err != nil || r.rec.Status != StatusOK || r.rec.Programmes != 4 {
		t.Fatalf("import: %+v %v", r.rec, r.err)
	}
	if t.Failed() {
		if err := <-wrote; err != nil {
			t.Log(err)
		}
	}
}

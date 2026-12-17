package providers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/secrets"
)

func testDB(t *testing.T) *sql.DB {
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
	return conn
}

func testService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	conn := testDB(t)
	box, err := secrets.New("test-key")
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(Options{DB: conn, Box: box, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(s.Close)
	return s, conn
}

// playlist serves a mutable M3U body.
type playlist struct {
	mu     sync.Mutex
	body   string
	status int
}

func (p *playlist) set(status int, body string) {
	p.mu.Lock()
	p.status, p.body = status, body
	p.mu.Unlock()
}

func (p *playlist) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status != 0 && p.status != 200 {
		http.Error(w, "down", p.status)
		return
	}
	_, _ = io.WriteString(w, p.body)
}

func m3uOf(names ...string) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for i, n := range names {
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-id=\"%s.test\" group-title=\"Group %d\",%s\nhttp://provider.example.test/live/user/pass/%d.ts\n",
			strings.ToLower(n), i%2, n, 100+i)
	}
	return b.String()
}

func ptr[T any](v T) *T { return &v }

func TestM3URefreshDiffAndLastKnownGood(t *testing.T) {
	s, conn := testService(t)
	ctx := context.Background()
	pl := &playlist{}
	srv := httptest.NewServer(pl)
	defer srv.Close()

	p, err := s.Store.Create(ctx, Input{Name: ptr("Test M3U"), Kind: ptr(KindM3UURL), URL: ptr(srv.URL + "/get.php?username=user&password=hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	if p.SourceHost == "" || p.RefreshIntervalMinutes != DefaultRefreshMinutes {
		t.Errorf("provider = %+v", p)
	}

	steps := []struct {
		name                        string
		status                      int
		body                        string
		force                       bool
		wantStatus                  string
		wantAdded, wantRem, wantChg int
		wantActive                  int
	}{
		{"initial", 200, m3uOf("Alpha", "Bravo", "Charlie"), false, StatusOK, 3, 0, 0, 3},
		{"no change", 200, m3uOf("Alpha", "Bravo", "Charlie"), false, StatusOK, 0, 0, 0, 3},
		{"rename and drop", 200, m3uOf("Alpha", "Bravo Two"), false, StatusOK, 0, 1, 1, 2},
		{"outage keeps", 503, "", false, StatusFailed, 0, 0, 0, 2},
		{"empty keeps", 200, "#EXTM3U\n", false, StatusKept, 0, 0, 0, 2},
		{"html keeps", 200, "<html>login</html>", false, StatusFailed, 0, 0, 0, 2},
		{"revive", 200, m3uOf("Alpha", "Bravo Two", "Charlie"), false, StatusOK, 1, 0, 0, 3},
	}
	for _, st := range steps {
		pl.set(st.status, st.body)
		rec, err := s.RefreshNow(ctx, p.ID, st.force)
		if (err == nil) != (st.wantStatus == StatusOK) {
			t.Fatalf("%s: err = %v", st.name, err)
		}
		if rec.Status != st.wantStatus || rec.Added != st.wantAdded || rec.Removed != st.wantRem || rec.Changed != st.wantChg {
			t.Errorf("%s: refresh = %+v", st.name, rec)
		}
		got, _ := s.Store.Get(ctx, p.ID)
		if got.StreamCount != st.wantActive {
			t.Errorf("%s: active streams = %d, want %d", st.name, got.StreamCount, st.wantActive)
		}
		if strings.Contains(rec.Message, "hunter2") || strings.Contains(got.LastError, "hunter2") {
			t.Errorf("%s: message leaks password: %q", st.name, rec.Message)
		}
	}

	hist, err := s.Store.Refreshes(ctx, p.ID, 0)
	if err != nil || len(hist) != len(steps) {
		t.Fatalf("history = %d, %v", len(hist), err)
	}
	if hist[len(hist)-3].Sample.Changed[0] != "Bravo Two" {
		t.Errorf("sample = %+v", hist[len(hist)-3].Sample)
	}

	// Credentials and stream URLs are encrypted at rest.
	var creds, urlEnc string
	_ = conn.QueryRow(`SELECT credentials_enc FROM providers WHERE id = ?`, p.ID).Scan(&creds)
	_ = conn.QueryRow(`SELECT url_enc FROM streams LIMIT 1`).Scan(&urlEnc)
	for _, v := range []string{creds, urlEnc} {
		if !strings.HasPrefix(v, "v1:") || strings.Contains(v, "hunter2") || strings.Contains(v, "provider.example.test") {
			t.Errorf("value not encrypted: %q", v)
		}
	}
}

func TestShrinkGuard(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	pl := &playlist{}
	srv := httptest.NewServer(pl)
	defer srv.Close()
	p, err := s.Store.Create(ctx, Input{Name: ptr("Big"), Kind: ptr(KindM3UURL), URL: ptr(srv.URL)})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 150)
	for i := range names {
		names[i] = fmt.Sprintf("Ch %d", i)
	}
	pl.set(200, m3uOf(names...))
	if _, err := s.RefreshNow(ctx, p.ID, false); err != nil {
		t.Fatal(err)
	}
	pl.set(200, m3uOf("Only One"))
	rec, err := s.RefreshNow(ctx, p.ID, false)
	if err == nil || rec.Status != StatusKept {
		t.Fatalf("shrink not guarded: %+v", rec)
	}
	rec, err = s.RefreshNow(ctx, p.ID, true)
	if err != nil || rec.Removed != 149 {
		t.Fatalf("forced refresh = %+v, %v", rec, err)
	}
}

func TestXtreamRefresh(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("password") != "pw" {
			_, _ = io.WriteString(w, `{"user_info":{"auth":0}}`)
			return
		}
		switch q.Get("action") {
		case "":
			_, _ = io.WriteString(w, `{"user_info":{"auth":1,"status":"Active","exp_date":null,"max_connections":"3"}}`)
		case "get_live_categories":
			_, _ = io.WriteString(w, `[{"category_id":"5","category_name":"Sports"}]`)
		case "get_live_streams":
			_, _ = io.WriteString(w, `[{"num":1,"name":"Sports 1","stream_id":11,"category_id":"5","epg_channel_id":"s1"},{"num":2,"name":"Sports 2","stream_id":12,"category_id":"5"}]`)
		}
	}))
	defer srv.Close()

	p, err := s.Store.Create(ctx, Input{Name: ptr("X"), Kind: ptr(KindXtream), Server: ptr(srv.URL + "/"), Username: ptr("u"), Password: ptr("pw")})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.RefreshNow(ctx, p.ID, false)
	if err != nil || rec.Added != 2 {
		t.Fatalf("refresh = %+v, %v", rec, err)
	}
	got, _ := s.Store.Get(ctx, p.ID)
	if got.AccountStatus != "Active" || got.AccountMaxConnections == nil || *got.AccountMaxConnections != 3 || got.Username != "u" || got.GroupCount != 1 {
		t.Errorf("provider = %+v", got)
	}
	streams, total, err := s.Store.ListStreams(ctx, StreamFilter{ProviderID: p.ID, Query: "sports 1"})
	if err != nil || total != 1 || streams[0].GroupTitle != "Sports" || streams[0].TvgID != "s1" {
		t.Fatalf("streams = %+v total=%d err=%v", streams, total, err)
	}

	// Updating without a password keeps the stored one; a wrong one fails auth.
	if _, err := s.Store.Update(ctx, p.ID, Input{Name: ptr("X2"), Password: ptr("")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshNow(ctx, p.ID, false); err != nil {
		t.Fatalf("refresh after update: %v", err)
	}
	if _, err := s.Store.Update(ctx, p.ID, Input{Password: ptr("wrong")}); err != nil {
		t.Fatal(err)
	}
	rec, err = s.RefreshNow(ctx, p.ID, false)
	if err == nil || rec.Status != StatusFailed || !strings.Contains(rec.Message, "rejected") {
		t.Fatalf("bad password refresh = %+v", rec)
	}
	if got, _ := s.Store.Get(ctx, p.ID); got.StreamCount != 2 {
		t.Errorf("streams wiped after auth failure: %d", got.StreamCount)
	}
}

func TestUploadAndValidation(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	p, err := s.Store.Create(ctx, Input{Name: ptr("Upload"), Kind: ptr(KindM3UUpload)})
	if err != nil {
		t.Fatal(err)
	}
	if p.RefreshIntervalMinutes != 0 {
		t.Errorf("upload refresh interval = %d", p.RefreshIntervalMinutes)
	}
	rec, err := s.Upload(ctx, p.ID, strings.NewReader(m3uOf("A", "B")), false)
	if err != nil || rec.Added != 2 {
		t.Fatalf("upload = %+v, %v", rec, err)
	}
	if err := s.StartRefresh(p.ID, false); err == nil {
		t.Error("refreshing an upload provider should fail")
	}

	var ve *ValidationError
	bad := []Input{
		{Name: ptr(""), Kind: ptr(KindM3UURL), URL: ptr("http://x.test")},
		{Name: ptr("a"), Kind: ptr(Kind("nope"))},
		{Name: ptr("a"), Kind: ptr(KindM3UURL), URL: ptr("file:///etc/passwd")},
		{Name: ptr("a"), Kind: ptr(KindXtream), Server: ptr("http://x.test"), Username: ptr("u")},
		{Name: ptr("a"), Kind: ptr(KindM3UURL), URL: ptr("http://x.test"), RefreshIntervalMinutes: ptr(5)},
	}
	for i, in := range bad {
		if _, err := s.Store.Create(ctx, in); !errors.As(err, &ve) {
			t.Errorf("case %d: err = %v, want validation error", i, err)
		}
	}

	noKey, _ := secrets.New("")
	st := NewStore(testDB(t), noKey, nil)
	if _, err := st.Create(ctx, Input{Name: ptr("a"), Kind: ptr(KindM3UUpload)}); !errors.Is(err, secrets.ErrNoKey) {
		t.Errorf("no key err = %v", err)
	}
}

func TestRefreshDue(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	pl := &playlist{}
	pl.set(200, m3uOf("A"))
	srv := httptest.NewServer(pl)
	defer srv.Close()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.Store.now = s.now

	p, err := s.Store.Create(ctx, Input{Name: ptr("Due"), Kind: ptr(KindM3UURL), URL: ptr(srv.URL), RefreshIntervalMinutes: ptr(60)})
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		h, _ := s.Store.Refreshes(ctx, p.ID, 0)
		return len(h)
	}
	_ = s.RefreshDue(ctx) // never refreshed: due
	now = now.Add(30 * time.Minute)
	_ = s.RefreshDue(ctx) // not due yet
	now = now.Add(31 * time.Minute)
	_ = s.RefreshDue(ctx) // due again
	if n := count(); n != 2 {
		t.Errorf("refreshes = %d, want 2", n)
	}
}

// A provider whose stream feeds an event channel inside its window is
// re-read every LiveRefreshInterval, whatever its own interval.
func TestRefreshDueLiveEvent(t *testing.T) {
	s, conn := testService(t)
	ctx := context.Background()
	pl := &playlist{}
	pl.set(200, m3uOf("NBA 03: A vs B"))
	srv := httptest.NewServer(pl)
	defer srv.Close()
	now := time.Date(2026, 12, 16, 23, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.Store.now = s.now

	p, err := s.Store.Create(ctx, Input{Name: ptr("Slots"), Kind: ptr(KindM3UURL), URL: ptr(srv.URL), RefreshIntervalMinutes: ptr(720)})
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		h, _ := s.Store.Refreshes(ctx, p.ID, 0)
		return len(h)
	}
	_ = s.RefreshDue(ctx) // never refreshed: due
	var streamID int64
	if err := conn.QueryRowContext(ctx, `SELECT id FROM streams WHERE provider_id = ?`, p.ID).Scan(&streamID); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO channels (id, name, created_at, updated_at) VALUES (1, 'NBA: A vs B', ?, ?)`, now, now)
	exec(`INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (1, ?, 0)`, streamID)
	exec(`INSERT INTO channel_auto (channel_id, kind, auto_key, active_from, active_until, updated_at)
		VALUES (1, 'event', 'p:x', ?, ?, ?)`, now.Add(-time.Hour), now.Add(2*time.Hour), now)

	now = now.Add(LiveRefreshInterval - time.Minute)
	_ = s.RefreshDue(ctx) // not due yet
	if n := count(); n != 1 {
		t.Fatalf("refreshes = %d, want 1", n)
	}
	now = now.Add(2 * time.Minute)
	_ = s.RefreshDue(ctx) // live: due
	if n := count(); n != 2 {
		t.Fatalf("refreshes = %d, want 2", n)
	}
	now = now.Add(2 * time.Hour) // the window has ended: back to 12 hours
	_ = s.RefreshDue(ctx)
	if n := count(); n != 2 {
		t.Errorf("refreshes after the window = %d, want 2", n)
	}
}

func TestM3UKey(t *testing.T) {
	s, _ := testService(t)
	tests := []struct{ url, wantPrefix string }{
		{"http://p.test/live/u/p/123.ts", "x:123"},
		{"http://p.test/u/p/456", "x:456"},
		{"http://p.test/live/u/p/789.m3u8?token=1", "x:789"},
		{"http://p.test/hls/channel.m3u8", "u:"},
	}
	for _, tt := range tests {
		if k, _ := s.m3uKey(tt.url); !strings.HasPrefix(k, tt.wantPrefix) {
			t.Errorf("m3uKey(%q) = %q, want prefix %q", tt.url, k, tt.wantPrefix)
		}
	}
}

func TestCheckKey(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	b1, _ := secrets.New("one")
	b2, _ := secrets.New("two")
	none, _ := secrets.New("")
	if err := CheckKey(ctx, conn, none, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := CheckKey(ctx, conn, b1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := CheckKey(ctx, conn, b1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := CheckKey(ctx, conn, b2, time.Now()); !errors.Is(err, secrets.ErrDecrypt) {
		t.Errorf("changed key err = %v", err)
	}
}

// name_since records when a stream got its current name: set on insert,
// moved by a rename or a revival, kept by other changes.
func TestStreamNameSince(t *testing.T) {
	conn := testDB(t)
	box, err := secrets.New("test-key")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s := NewService(Options{DB: conn, Box: box, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now }})
	t.Cleanup(s.Close)
	ctx := context.Background()
	pl := &playlist{}
	srv := httptest.NewServer(pl)
	defer srv.Close()
	p, err := s.Store.Create(ctx, Input{Name: ptr("Test M3U"), Kind: ptr(KindM3UURL), URL: ptr(srv.URL + "/get.php")})
	if err != nil {
		t.Fatal(err)
	}
	since := func(name string) time.Time {
		t.Helper()
		var v sql.NullTime
		if err := conn.QueryRow(`SELECT name_since FROM streams WHERE name = ?`, name).Scan(&v); err != nil || !v.Valid {
			t.Fatalf("name_since of %q: %v %v", name, v, err)
		}
		return v.Time.UTC()
	}
	refresh := func(body string) {
		t.Helper()
		pl.set(200, body)
		if _, err := s.RefreshNow(ctx, p.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	t0 := now
	refresh(m3uOf("Slot 1: A vs B 3:00 PM", "Slot 2: C vs D 5:00 PM"))
	if got := since("Slot 1: A vs B 3:00 PM"); !got.Equal(t0) {
		t.Errorf("inserted: name_since = %v, want %v", got, t0)
	}
	// A rename moves it; a stream whose only change is its logo keeps it.
	now = now.Add(24 * time.Hour)
	body := m3uOf("Slot 1: E vs F 1:00 PM", "Slot 2: C vs D 5:00 PM")
	body = strings.Replace(body, `tvg-id="slot 2: c vs d 5:00 pm.test"`, `tvg-id="slot 2: c vs d 5:00 pm.test" tvg-logo="http://logo.example.test/x.png"`, 1)
	refresh(body)
	if got := since("Slot 1: E vs F 1:00 PM"); !got.Equal(now) {
		t.Errorf("renamed: name_since = %v, want %v", got, now)
	}
	var logo string
	_ = conn.QueryRow(`SELECT tvg_logo FROM streams WHERE name = 'Slot 2: C vs D 5:00 PM'`).Scan(&logo)
	if logo == "" {
		t.Fatal("logo change not applied")
	}
	if got := since("Slot 2: C vs D 5:00 PM"); !got.Equal(t0) {
		t.Errorf("logo change: name_since = %v, want %v", got, t0)
	}
}

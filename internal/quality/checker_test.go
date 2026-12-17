package quality

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

type resolver map[int64][]stream.Source

func (r resolver) ChannelSources(_ context.Context, id int64) (string, []stream.Source, error) {
	s, ok := r[id]
	if !ok {
		return "", nil, stream.ErrNotFound
	}
	return fmt.Sprint(id), s, nil
}

func exec(t *testing.T, conn *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// newDB: provider 1 (limit 1) with streams 1-5. Channel 1 lists streams 1
// and 2, channel 2 stream 3, stream 4 is on no channel and stream 5 only on
// a disabled channel.
func newDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	exec(t, conn, `INSERT INTO providers (id, name, kind, max_connections, created_at, updated_at) VALUES (1, 'Prov', 'm3u_url', 1, ?, ?)`, now, now)
	for id := 1; id <= 5; id++ {
		exec(t, conn, `INSERT INTO streams (id, provider_id, stream_key, name, fingerprint, first_seen_at, last_seen_at)
			VALUES (?, 1, ?, ?, 'f', ?, ?)`, id, id, fmt.Sprint("Stream ", id), now, now)
	}
	exec(t, conn, `INSERT INTO channels (id, name, enabled, created_at, updated_at) VALUES (1, 'One', 1, ?, ?), (2, 'Two', 1, ?, ?),
		(3, 'Off', 0, ?, ?)`, now, now, now, now, now, now)
	exec(t, conn, `INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (1, 1, 0), (1, 2, 1), (2, 3, 0), (3, 5, 0)`)
	return conn
}

// upstream loops a file per stream id (garbage for ids without one).
func upstream(t *testing.T, files map[int64]string) (*httptest.Server, func(id int64) stream.Source) {
	t.Helper()
	data := map[string][]byte{}
	for id, f := range files {
		b, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		data[fmt.Sprintf("/%d.ts", id)] = b
	}
	junk := make([]byte, 188*50)
	for i := range junk {
		junk[i] = byte(i * 13)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := data[r.URL.Path]
		if !ok {
			b = junk
		}
		rc := http.NewResponseController(w)
		for r.Context().Err() == nil {
			if _, err := w.Write(b); err != nil {
				return
			}
			_ = rc.Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	t.Cleanup(up.Close)
	return up, func(id int64) stream.Source {
		return stream.Source{StreamID: id, ProviderID: 1, ProviderName: "Prov", MaxConnections: 1, URL: fmt.Sprintf("%s/%d.ts", up.URL, id)}
	}
}

// TestChecker measures streams through the real proxy on the free
// connection: one at a time (limit 1), channels with backups first, and a
// stream with no video is marked failed and left alone.
func TestChecker(t *testing.T) {
	conn := newDB(t)
	_, src := upstream(t, map[int64]string{1: "h264_1080p60.ts", 2: "h264_720p30.ts"})
	res := resolver{}
	for id := int64(1); id <= 5; id++ {
		res[-id] = []stream.Source{src(id)}
	}
	mgr := stream.NewManager(stream.Options{Resolver: res, StartTimeout: 3 * time.Second, ChunkSize: 4096, BufferChunks: 64})
	defer mgr.Close()
	store := NewStore(conn, nil, nil)
	defer store.Close()
	open := true
	c := NewChecker(CheckerOptions{DB: conn, Store: store, Prober: mgr, Open: func() bool { return open }})
	defer c.Close()
	c.sample = 3 * time.Second // looped fixtures never reach enoughSpan

	ctx := context.Background()
	list, err := c.candidates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, cd := range list {
		ids = append(ids, cd.streamID)
	}
	if fmt.Sprint(ids) != "[1 2 3]" {
		t.Fatalf("candidates = %v", ids)
	}
	for range 3 {
		if err := c.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		c.Wait()
	}
	got, err := store.Get(ctx, []int64{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if got[1].Label != "1080p60" || got[2].Label != "720p30" || len(got) != 2 {
		t.Fatalf("measured = %+v", got)
	}
	var failed sql.NullTime
	if err := conn.QueryRow(`SELECT failed_at FROM stream_quality WHERE stream_id = 3`).Scan(&failed); err != nil || !failed.Valid {
		t.Fatalf("stream 3 not marked failed: %v %v", failed, err)
	}
	// Nothing is due now.
	if list, _ := c.candidates(ctx); len(list) != 0 {
		t.Fatalf("still due: %+v", list)
	}
	// Ranks feed failover: 1080p60 over 720p30, unknown in between.
	ranks, err := store.Ranks(ctx, []int64{1, 2, 4})
	if err != nil {
		t.Fatal(err)
	}
	if ranks[1] != 35 || ranks[2] != 20 || ranks[4] != Unknown {
		t.Fatalf("ranks = %v", ranks)
	}
	// Off: no checks.
	exec(t, conn, `DELETE FROM stream_quality`)
	open = false
	if err := c.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if n := count(t, conn); n != 0 {
		t.Fatalf("checked while off: %d rows", n)
	}
}

func count(t *testing.T, conn *sql.DB) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM stream_quality`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPassive: whatever the proxy plays is measured from its own bytes,
// and the channel's failover order puts the better picture first.
func TestPassive(t *testing.T) {
	conn := newDB(t)
	_, src := upstream(t, map[int64]string{1: "h264_720p30.ts", 2: "h264_1080p60.ts"})
	store := NewStore(conn, nil, nil)
	defer store.Close()
	mgr := stream.NewManager(stream.Options{Resolver: resolver{1: {src(1)}, 2: {src(2)}}, StartTimeout: 3 * time.Second,
		ChunkSize: 4096, BufferChunks: 64, Pictures: store})
	defer mgr.Close()
	ctx := context.Background()
	for _, ch := range []int64{1, 2} {
		sub, err := mgr.Open(ctx, ch, stream.Viewer{UserID: 1, Username: "u", Output: "browser"})
		if err != nil {
			t.Fatal(err)
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = sub.Copy(cctx, discard{}, nil)
		cancel()
		sub.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for count(t, conn) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("measured %d streams", count(t, conn))
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := store.Get(ctx, []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if got[1].Label != "720p30" || got[2].Label != "1080p60" {
		t.Fatalf("measured = %+v", got)
	}
	// Equal reliability (both unrated): the listed order would be 1, 2,
	// but the 1080p60 stream goes first.
	hs := health.NewStore(conn, nil, nil)
	hs.Pictures = store
	r, err := hs.Rank(ctx, 1, []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(r.Order) != "[1 0]" {
		t.Fatalf("order = %v", r.Order)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

package slate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/quality"
)

func exec(t *testing.T, conn *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// newDB: streams 1-5 of provider 1; channel 1 has streams 1 and 2,
// channel 2 stream 3.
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
	exec(t, conn, `INSERT INTO providers (id, name, kind, max_connections, created_at, updated_at) VALUES (1, 'Prov', 'm3u_url', 2, ?, ?)`, now, now)
	for id := 1; id <= 5; id++ {
		exec(t, conn, `INSERT INTO streams (id, provider_id, stream_key, name, fingerprint, first_seen_at, last_seen_at)
			VALUES (?, 1, ?, ?, 'f', ?, ?)`, id, id, fmt.Sprint("Event ", id), now, now)
	}
	exec(t, conn, `INSERT INTO channels (id, name, enabled, created_at, updated_at) VALUES (1, 'One', 1, ?, ?), (2, 'Two', 1, ?, ?)`,
		now, now, now, now)
	exec(t, conn, `INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (1, 1, 0), (1, 2, 1), (2, 3, 0)`)
	return conn
}

type clock struct{ t atomic.Int64 }

func (c *clock) now() time.Time      { return time.Unix(0, c.t.Load()).UTC() }
func (c *clock) add(d time.Duration) { c.t.Add(int64(d)) }
func newClock() *clock {
	c := &clock{}
	c.t.Store(time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func newStore(t *testing.T) (*Store, *sql.DB, *clock) {
	t.Helper()
	conn := newDB(t)
	c := newClock()
	s, err := NewStore(context.Background(), conn, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, conn, c
}

var slateSig = quality.Signature{Codec: "H.264", Width: 1920, Height: 1080, FPS: 30, Audio: true, Kbps: 636}

func TestLearnPicture(t *testing.T) {
	s, _, c := newStore(t)
	still := quality.SlateReport{Still: true, Hashes: []uint64{0xabc}, Sig: slateSig}
	s.Report(1, still)
	s.Flush()
	if s.KnownPicture(0xabc) {
		t.Fatal("learned from one stream")
	}
	c.add(time.Minute)
	s.Report(2, still)
	s.Flush()
	if s.KnownPicture(0xabc) {
		t.Fatal("learned within a minute: could be a live moment seen twice")
	}
	c.add(2 * time.Minute)
	s.Report(1, still)
	s.Flush()
	if !s.KnownPicture(0xabc) {
		t.Fatal("not learned after two streams over three minutes")
	}
	// Moving video never teaches anything.
	s.Report(3, quality.SlateReport{Hashes: []uint64{0xdef}})
	c.add(5 * time.Minute)
	s.Report(4, quality.SlateReport{Hashes: []uint64{0xdef}})
	s.Flush()
	if s.KnownPicture(0xdef) {
		t.Fatal("learned a moving picture")
	}
	// It survives a restart.
	s2, err := NewStore(context.Background(), s.db, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if !s2.KnownPicture(0xabc) {
		t.Fatal("not loaded")
	}
	list, err := s.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Origin != OriginAuto || list[0].Streams != 2 || list[0].Label != "Picture, 1080p30 H.264 + audio, 636 kbps" {
		t.Fatalf("list %+v %v", list, err)
	}
}

func TestLearnSignature(t *testing.T) {
	s, _, c := newStore(t)
	for i, kbps := range []int{636, 640, 900, 630} {
		g := slateSig
		g.Kbps = kbps
		s.Report(int64(i+1), quality.SlateReport{Still: true, Sig: g})
		c.add(time.Minute)
	}
	s.Flush()
	probe := slateSig
	probe.Kbps = 650
	if !s.KnownSignature(probe) {
		t.Fatal("signature not learned from three matching streams")
	}
	probe.Kbps = 900
	if s.KnownSignature(probe) {
		t.Fatal("the odd bitrate matched")
	}
}

func TestStatusAndChannelWaiting(t *testing.T) {
	s, conn, c := newStore(t)
	ctx := context.Background()
	s.Report(1, quality.SlateReport{Waiting: true, Reason: quality.ReasonPicture})
	s.Flush()
	w, err := Waiting(ctx, conn, c.now(), []int64{1, 2})
	if err != nil || !w[1] || w[2] {
		t.Fatalf("waiting %v %v", w, err)
	}
	q := `SELECT ` + ChannelWaitingSQL("1")
	var all bool
	if err := conn.QueryRow(q, c.now()).Scan(&all); err != nil || all {
		t.Fatalf("channel 1 waiting with one live stream: %v %v", all, err)
	}
	s.Report(2, quality.SlateReport{Waiting: true, Reason: quality.ReasonStill})
	s.Flush()
	if err := conn.QueryRow(q, c.now()).Scan(&all); err != nil || !all {
		t.Fatalf("channel 1 not waiting: %v %v", all, err)
	}
	// The status expires unless seen again.
	c.add(Valid + time.Minute)
	if err := conn.QueryRow(q, c.now()).Scan(&all); err != nil || all {
		t.Fatalf("expired status still waiting: %v %v", all, err)
	}
	// Going live clears it.
	s.Report(1, quality.SlateReport{Waiting: true})
	s.Report(1, quality.SlateReport{Waiting: false})
	s.Flush()
	if w, _ := Waiting(ctx, conn, c.now(), []int64{1}); w[1] {
		t.Fatal("live stream still waiting")
	}
}

func TestTeachAndNotWaiting(t *testing.T) {
	s, conn, c := newStore(t)
	ctx := context.Background()
	if _, err := s.Teach(ctx, 1); !errors.Is(err, ErrNothingSeen) {
		t.Fatalf("teach with nothing seen: %v", err)
	}
	s.Report(1, quality.SlateReport{Still: true, Hashes: []uint64{1, 2, 2}, Sig: slateSig})
	n, err := s.Teach(ctx, 1)
	if err != nil || n != 3 {
		t.Fatalf("teach: %d %v", n, err)
	}
	if !s.KnownPicture(1) || !s.KnownPicture(2) || !s.KnownSignature(slateSig) {
		t.Fatal("not known after teaching")
	}
	if w, _ := Waiting(ctx, conn, c.now(), []int64{1}); !w[1] {
		t.Fatal("taught stream not waiting")
	}
	n, err = s.NotWaiting(ctx, 1)
	if err != nil || n != 3 {
		t.Fatalf("not waiting: %d %v", n, err)
	}
	if s.KnownPicture(1) || s.KnownSignature(slateSig) {
		t.Fatal("still known after dismissing")
	}
	if w, _ := Waiting(ctx, conn, c.now(), []int64{1}); w[1] {
		t.Fatal("dismissed stream still waiting")
	}
	// Dismissed pictures are never learned again automatically.
	for i := int64(2); i <= 4; i++ {
		s.Report(i, quality.SlateReport{Still: true, Hashes: []uint64{1}})
		c.add(2 * time.Minute)
	}
	s.Flush()
	if s.KnownPicture(1) {
		t.Fatal("relearned a dismissed picture")
	}
}

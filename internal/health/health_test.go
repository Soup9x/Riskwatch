package health

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
)

func TestScore(t *testing.T) {
	tests := []struct {
		name     string
		c        Counters
		min, max float64
	}{
		{"unrated", Counters{}, Unrated, Unrated},
		{"many clean hours", Counters{Attempts: 20, PlaySeconds: 20 * 3600, Startups: 20, StartupSeconds: 20}, 95, 100},
		{"one failure in a few", Counters{Attempts: 4, Failures: 1, PlaySeconds: 3 * 3600, Startups: 3, StartupSeconds: 3}, 70, 80},
		{"always fails", Counters{Attempts: 10, Failures: 10}, 0, 25},
		{"drops twice an hour", Counters{Attempts: 10, Drops: 10, PlaySeconds: 5 * 3600, Startups: 10, StartupSeconds: 10}, 35, 55},
		{"slow to start", Counters{Attempts: 10, PlaySeconds: 10 * 3600, Startups: 10, StartupSeconds: 10 * 12}, 60, 85},
		{"stalls weigh more than drops", Counters{Attempts: 10, Stalls: 10, PlaySeconds: 5 * 3600, Startups: 10, StartupSeconds: 10}, 25, 45},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.c.Score(); got < tt.min || got > tt.max {
				t.Errorf("Score() = %v, want %v..%v", got, tt.min, tt.max)
			}
		})
	}
}

func TestOrder(t *testing.T) {
	items := []Item{{Score: 75}, {Score: 40}, {Score: 98}, {Score: 71, Pinned: true}, {Score: 92}}
	tests := []struct {
		mode string
		want []int
	}{
		// Pinned first; 98 and 92 share a band, so their listed order stands.
		{OrderHealth, []int{3, 2, 4, 0, 1}},
		{OrderManual, []int{3, 0, 1, 2, 4}},
	}
	for _, tt := range tests {
		if got := Order(tt.mode, items); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Order(%s) = %v, want %v", tt.mode, got, tt.want)
		}
	}
	// A stream playing the wrong game goes last, unless pinned.
	items[2].Wrong, items[3].Wrong = true, true
	if got := Order(OrderHealth, items); !reflect.DeepEqual(got, []int{3, 4, 0, 1, 2}) {
		t.Errorf("Order with wrong = %v", got)
	}
	// A stream on the provider's waiting screen goes after live ones, before
	// the wrong game; in manual mode too.
	items[0].Waiting = true
	if got := Order(OrderHealth, items); !reflect.DeepEqual(got, []int{3, 4, 1, 0, 2}) {
		t.Errorf("Order with waiting = %v", got)
	}
	if got := Order(OrderManual, items); !reflect.DeepEqual(got, []int{3, 1, 4, 0, 2}) {
		t.Errorf("Order(manual) with waiting = %v", got)
	}
}

func TestOrderPicture(t *testing.T) {
	// 98 (720p30) and 92 (1080p60) share a band: the better picture goes
	// first. 75 (1080p60) is a band lower: reliability wins. Manual mode
	// ignores pictures.
	items := []Item{{Score: 98, Picture: 20}, {Score: 75, Picture: 35}, {Score: 92, Picture: 35}, {Score: 95, Picture: 20}}
	if got := Order(OrderHealth, items); !reflect.DeepEqual(got, []int{2, 0, 3, 1}) {
		t.Errorf("Order(health) = %v", got)
	}
	if got := Order(OrderManual, items); !reflect.DeepEqual(got, []int{0, 1, 2, 3}) {
		t.Errorf("Order(manual) = %v", got)
	}
}

func TestOrderBackups(t *testing.T) {
	// Nolan's Dolphins @ Packers channel: the game's own slots (83, 1080p30
	// measured on the pre-game slate) and a CBS station of the Dolphins'
	// market (86, 1080p60) that showed another game. The station stays
	// after the game's feeds; a better backup still leads the backups, and
	// a backup is used once the game's feeds are waiting or wrong.
	items := []Item{{Score: 83, Picture: 30}, {Score: 83, Picture: 30}, {Score: 86, Picture: 35, Backup: true},
		{Score: 72, Picture: 20, Backup: true}}
	if got := Order(OrderHealth, items); !reflect.DeepEqual(got, []int{0, 1, 2, 3}) {
		t.Errorf("Order(health) = %v, want [0 1 2 3]", got)
	}
	items[0].Waiting, items[1].Wrong = true, true
	if got := Order(OrderHealth, items); !reflect.DeepEqual(got, []int{2, 3, 0, 1}) {
		t.Errorf("Order(health) with the feeds waiting/wrong = %v, want [2 3 0 1]", got)
	}
	items[0].Waiting, items[1].Wrong = false, false
	items[3].Pinned = true
	if got := Order(OrderHealth, items); !reflect.DeepEqual(got, []int{3, 0, 1, 2}) {
		t.Errorf("Order(health) with a pinned backup = %v, want [3 0 1 2]", got)
	}
}

func TestRankBackups(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	st := NewStore(conn, time.Now, nil)
	// Stream 1 is a backup that plays well; 2 and 3 are untried own feeds.
	st.Record(Attempt{StreamID: 1, End: Stopped, Startup: time.Second, Played: time.Hour})
	if _, err := conn.Exec(`UPDATE channel_streams SET backup = 1 WHERE stream_id = 1`); err != nil {
		t.Fatal(err)
	}
	r, err := st.Rank(ctx, 1, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Order, []int{1, 2, 0}) {
		t.Errorf("order = %v, want [1 2 0]", r.Order)
	}
}

func newDB(t *testing.T) *sql.DB {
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
	now := time.Now().UTC()
	if _, err := conn.Exec(`INSERT INTO providers (id, name, kind, created_at, updated_at) VALUES (1, 'P', 'm3u_upload', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2, 3} {
		if _, err := conn.Exec(`INSERT INTO streams (id, provider_id, stream_key, name, group_title, fingerprint, first_seen_at, last_seen_at)
			VALUES (?, 1, ?, ?, 'G', 'fp', ?, ?)`, id, "k"+string(rune('0'+id)), "Stream "+string(rune('0'+id)), now, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(`INSERT INTO channels (id, name, created_at, updated_at) VALUES (1, 'C', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	for i, id := range []int64{1, 2, 3} {
		if _, err := conn.Exec(`INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (1, ?, ?)`, id, i); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func TestRecordFlushDecayAndRank(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st := NewStore(conn, clock, nil)

	// Stream 1 keeps failing, stream 2 plays well, stream 3 is untried.
	for range 3 {
		st.Record(Attempt{StreamID: 1, End: Failed})
		st.Record(Attempt{StreamID: 2, End: Stopped, Startup: time.Second, Played: time.Hour})
	}
	// Pending attempts already count before the flush.
	r, err := st.Rank(ctx, 1, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Order, []int{1, 2, 0}) {
		t.Errorf("order before flush = %v, want [1 2 0]", r.Order)
	}
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	sums, err := st.Summaries(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if s := sums[1]; !s.Rated || s.Failures != 3 || s.LastProblem != "failed" || s.Score > 50 {
		t.Errorf("stream 1 = %+v", s)
	}
	if s := sums[2]; s.PlayHours != 3 || s.AvgStartupSeconds == nil || *s.AvgStartupSeconds != 1 || s.Score < 85 {
		t.Errorf("stream 2 = %+v", s)
	}
	if s := sums[3]; s.Rated || s.Score != Unrated {
		t.Errorf("stream 3 = %+v", s)
	}

	// A second flush adds to the stored row.
	st.Record(Attempt{StreamID: 1, End: Failed})
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.Summaries(ctx, []int64{1}); s[1].Failures != 4 {
		t.Errorf("failures after second flush = %v, want 4", s[1].Failures)
	}

	// Three days later, counts are halved and the score drifts back up.
	before := sums[1].Score
	now = now.Add(HalfLife)
	sums, _ = st.Summaries(ctx, []int64{1})
	if s := sums[1]; s.Failures != 2 || s.Score <= before {
		t.Errorf("after a half-life: %+v (score before %v)", s, before)
	}

	// A pin wins over health; manual mode keeps the listed order.
	if _, err := conn.Exec(`INSERT INTO channel_stream_pins (channel_id, stream_id) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`UPDATE channels SET stream_order = 'manual' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	r, _ = st.Rank(ctx, 1, []int64{3, 2, 1})
	if !reflect.DeepEqual(r.Order, []int{2, 0, 1}) || r.Mode != OrderManual {
		t.Errorf("manual + pin order = %v (%s), want [2 0 1]", r.Order, r.Mode)
	}

	list, total, err := st.List(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || list[0].StreamID != 1 || list[0].Channels != 1 || list[0].ProviderName != "P" {
		t.Errorf("list = %+v (total %d)", list, total)
	}
	if err := st.Reset(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.List(ctx, Filter{}); total != 1 {
		t.Errorf("after reset total = %d, want 1", total)
	}
}

func TestFlushSkipsDeletedStreams(t *testing.T) {
	ctx := context.Background()
	conn := newDB(t)
	st := NewStore(conn, nil, nil)
	st.Record(Attempt{StreamID: 2, End: Drop, Played: time.Minute, Startup: time.Second})
	st.Record(Attempt{StreamID: 999, End: Failed})
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM stream_health`).Scan(&n)
	if n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

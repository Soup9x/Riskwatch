package verify

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/captions/captest"
	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

var now0 = time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)

// fakeProber plays a fixed caption stream per stream id.
type fakeProber struct {
	mu      sync.Mutex
	ts      map[int64][]byte
	watched map[int64]bool // streams someone is watching
	used    map[int64]int
	calls   []probeCall
}

type probeCall struct {
	stream int64
	open   bool
}

func (f *fakeProber) Probe(ctx context.Context, id int64, opt stream.ProbeOptions, w io.Writer) (stream.ProbeResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, probeCall{id, opt.Open})
	ts, shared := f.ts[id], f.watched[id]
	f.mu.Unlock()
	if !shared && !opt.Open {
		return stream.ProbeResult{}, stream.ErrNotPlaying
	}
	for len(ts) > 0 && ctx.Err() == nil {
		n := min(len(ts), 188*20)
		_, _ = w.Write(ts[:n])
		ts = ts[n:]
	}
	return stream.ProbeResult{Shared: shared}, nil
}

func (f *fakeProber) Snapshot() ([]stream.ActiveStream, map[int64]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []stream.ActiveStream
	for id := range f.watched {
		out = append(out, stream.ActiveStream{ChannelID: 1, StreamID: id, ProviderID: 1})
	}
	used := map[int64]int{}
	for k, v := range f.used {
		used[k] = v
	}
	return out, used
}

type fixture struct {
	db      *sql.DB
	store   *Store
	checker *Checker
	prober  *fakeProber
	bus     *events.Bus
	now     time.Time
}

func exec(t *testing.T, conn *sql.DB, q string, args ...any) int64 {
	t.Helper()
	res, err := conn.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

// newFixture: provider 1 (limit 1) with streams 1 and 2 on event channel 1
// labelled "Comets at Hawks"; another game, "Heat at Bears", is on too.
func newFixture(t *testing.T) *fixture {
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
	f := &fixture{db: conn, now: now0, prober: &fakeProber{ts: map[int64][]byte{}, watched: map[int64]bool{}, used: map[int64]int{}},
		bus: events.New(50, nil)}
	clock := func() time.Time { return f.now }
	exec(t, conn, `INSERT INTO providers (id, name, kind, max_connections, created_at, updated_at) VALUES (1, 'Prov', 'm3u_url', 1, ?, ?)`, now0, now0)
	for _, id := range []int{1, 2} {
		exec(t, conn, `INSERT INTO streams (id, provider_id, stream_key, name, fingerprint, first_seen_at, last_seen_at)
			VALUES (?, 1, ?, ?, 'f', ?, ?)`, id, id, "NBA 0"+string(rune('0'+id))+": Comets @ Hawks", now0, now0)
	}
	exec(t, conn, `INSERT INTO sports_leagues (id, source, source_key, name, abbreviation, sport, kind, created_at, updated_at)
		VALUES (1, 'espn', 'basketball/nba', 'NBA', 'NBA', 'basketball', 'team', ?, ?)`, now0, now0)
	team := func(id int, name, short, loc string) {
		exec(t, conn, `INSERT INTO sports_teams (id, league_id, ext_id, name, short_name, location, first_seen_at, updated_at)
			VALUES (?, 1, ?, ?, ?, ?, ?, ?)`, id, id, name, short, loc, now0, now0)
	}
	team(1, "Riverton Hawks", "Hawks", "Riverton")
	team(2, "Lakeside Comets", "Comets", "Lakeside")
	team(3, "Port Ellis Bears", "Bears", "Port Ellis")
	team(4, "Dunmore Heat", "Heat", "Dunmore")
	exec(t, conn, `INSERT INTO sports_players (team_id, name) VALUES (3, 'Jalen Whitcombe'), (1, 'Marcus Okafor')`)
	ev := func(id int, name string, home, away int, start time.Time) {
		exec(t, conn, `INSERT INTO sports_events (id, league_id, ext_id, name, start_at, status, home_team_id, away_team_id, first_seen_at, updated_at)
			VALUES (?, 1, ?, ?, ?, 'scheduled', ?, ?, ?, ?)`, id, id, name, start, home, away, now0, now0)
	}
	ev(10, "Lakeside Comets at Riverton Hawks", 1, 2, now0.Add(-30*time.Minute))
	ev(11, "Dunmore Heat at Port Ellis Bears", 3, 4, now0.Add(-20*time.Minute))
	exec(t, conn, `INSERT INTO channels (id, name, enabled, created_at, updated_at) VALUES (1, 'NBA: Comets @ Hawks', 1, ?, ?)`, now0, now0)
	exec(t, conn, `INSERT INTO channel_auto (channel_id, kind, auto_key, event_id, updated_at) VALUES (1, 'event', 'e:10', 10, ?)`, now0)
	exec(t, conn, `INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (1, 1, 0), (1, 2, 1)`)

	f.store, err = NewStore(ctx, conn, clock)
	if err != nil {
		t.Fatal(err)
	}
	f.checker = New(Options{DB: conn, Store: f.store, Prober: f.prober, Rosters: playersOnly{conn}, Events: f.bus, Now: clock})
	t.Cleanup(f.checker.Close)
	return f
}

// playersOnly reads stored players and refreshes nothing.
type playersOnly struct{ db *sql.DB }

func (playersOnly) RefreshRosters(context.Context, []int64) {}

func (p playersOnly) Players(ctx context.Context, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	rows, err := p.db.QueryContext(ctx, `SELECT team_id, name FROM sports_players`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var n string
		_ = rows.Scan(&id, &n)
		out[id] = append(out[id], n)
	}
	return out, nil
}

func (f *fixture) tick(t *testing.T) {
	t.Helper()
	if err := f.checker.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.checker.Wait()
}

func (f *fixture) check(t *testing.T, id int64) Check {
	t.Helper()
	m, err := f.store.Latest(context.Background(), []int64{id})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := m[id]
	if !ok {
		t.Fatalf("stream %d not checked", id)
	}
	return c
}

const (
	rightText = "OKAFOR DRIVES. HAWKS UP FOUR ON THE COMETS. RIVERTON HAWKS TIMEOUT. HAWKS BALL. OKAFOR AGAIN."
	wrongText = "WHITCOMBE STEALS IT. BEARS RUN. PORT ELLIS BEARS LEAD DUNMORE. BEARS TIMEOUT. WHITCOMBE!"
)

func TestTickChecksAndJudges(t *testing.T) {
	f := newFixture(t)
	f.prober.ts[1] = captest.Stream(captest.Options{CC1: rightText})
	f.prober.ts[2] = captest.Stream(captest.Options{CC1: wrongText})
	wrongEvents := func() []events.Event {
		var out []events.Event
		for _, e := range f.bus.Recent(50) {
			if e.Type == EventWrongGame {
				out = append(out, e)
			}
		}
		return out
	}

	// One provider with one connection: one check per tick, opened on its own.
	f.tick(t)
	if len(f.prober.calls) != 1 || f.prober.calls[0] != (probeCall{1, true}) {
		t.Fatalf("calls = %+v", f.prober.calls)
	}
	if c := f.check(t, 1); c.Verdict != Match || !c.Current || c.EventTitle != "Lakeside Comets at Riverton Hawks" || len(c.Heard) == 0 {
		t.Fatalf("stream 1 = %+v", c)
	}
	f.tick(t)
	c := f.check(t, 2)
	if c.Verdict != Wrong || c.DetectedEventID == nil || *c.DetectedEventID != 11 || c.DetectedTitle != "Dunmore Heat at Port Ellis Bears" {
		t.Fatalf("stream 2 = %+v", c)
	}
	if ev := wrongEvents(); len(ev) != 1 || ev[0].Data["stream_id"] != int64(2) || ev[0].Data["detected_event"] != "Dunmore Heat at Port Ellis Bears" {
		t.Fatalf("events = %+v", ev)
	}
	// Nothing is due again until checkEvery passes.
	f.tick(t)
	if len(f.prober.calls) != 2 {
		t.Fatalf("rechecked too soon: %+v", f.prober.calls)
	}
	// A recheck with the same result doesn't alert again.
	f.now = f.now.Add(checkEvery)
	f.tick(t)
	f.tick(t)
	if ev := wrongEvents(); len(ev) != 1 {
		t.Fatalf("alerted again: %+v", ev)
	}

	// Failover tries it last.
	hs := health.NewStore(f.db, func() time.Time { return f.now }, nil)
	rank, err := hs.Rank(context.Background(), 1, []int64{2, 1})
	if err != nil || !rank.Wrong[2] || rank.Wrong[1] || rank.Order[0] != 1 {
		t.Fatalf("rank = %+v %v", rank, err)
	}

	// Dismissed: not current in the Fix list, and survives a recheck.
	if _, err := f.store.SetIgnored(context.Background(), 2, true); err != nil {
		t.Fatal(err)
	}
	if rank, _ := hs.Rank(context.Background(), 1, []int64{2, 1}); rank.Wrong[2] {
		t.Fatal("a dismissed stream is still demoted")
	}
	list, _, err := f.store.List(context.Background(), Filter{Verdict: Wrong, Current: true})
	if err != nil || len(list) != 0 {
		t.Fatalf("current wrong = %+v %v", list, err)
	}
	f.now = f.now.Add(checkEvery)
	f.tick(t)
	f.tick(t)
	if c := f.check(t, 2); !c.Ignored || c.Verdict != Wrong {
		t.Fatalf("after recheck = %+v", c)
	}
}

func TestTickRespectsConnections(t *testing.T) {
	f := newFixture(t)
	f.prober.ts[1] = captest.Stream(captest.Options{CC1: rightText})
	f.prober.ts[2] = captest.Stream(captest.Options{CC1: wrongText})

	// The provider's only connection is in use, playing stream 2: stream
	// 2 is read for free, stream 1 isn't opened.
	f.prober.watched[2] = true
	f.prober.used[1] = 1
	f.tick(t)
	if len(f.prober.calls) != 1 || f.prober.calls[0] != (probeCall{2, false}) {
		t.Fatalf("calls = %+v", f.prober.calls)
	}
	if c := f.check(t, 2); c.Verdict != Wrong || !c.Shared {
		t.Fatalf("stream 2 = %+v", c)
	}

	// Background opening off: nothing opens even with a free connection.
	off := false
	if _, err := f.store.UpdateSettings(context.Background(), SettingsInput{OpenStreams: &off}); err != nil {
		t.Fatal(err)
	}
	f.prober.watched = map[int64]bool{}
	f.prober.used = map[int64]int{}
	f.tick(t)
	if len(f.prober.calls) != 1 {
		t.Fatalf("calls = %+v", f.prober.calls)
	}
	// Disabled: nothing at all.
	en := false
	if _, err := f.store.UpdateSettings(context.Background(), SettingsInput{Enabled: &en, OpenStreams: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	f.tick(t)
	if len(f.prober.calls) != 1 {
		t.Fatalf("calls = %+v", f.prober.calls)
	}
}

func ptr[T any](v T) *T { return &v }

func TestNoCaptionsIsUnknown(t *testing.T) {
	f := newFixture(t)
	f.prober.ts[1] = captest.Stream(captest.Options{Frames: 200})
	f.tick(t)
	if c := f.check(t, 1); c.Verdict != Unknown || c.Reason != ReasonNoCaptions {
		t.Fatalf("stream 1 = %+v", c)
	}
	// A game that hasn't started isn't checked.
	f.now = now0.Add(-2 * time.Hour)
	f.prober.calls = nil
	if err := f.checker.CheckNow(context.Background(), 2); !errors.Is(err, ErrNotChecked) {
		t.Fatalf("CheckNow err = %v", err)
	}
}

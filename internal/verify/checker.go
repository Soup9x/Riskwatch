package verify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/captions"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

// EventWrongGame is published when a check finds a stream showing another
// game (once per stream and detected game, not again on each recheck).
const EventWrongGame = "stream.wrong_game"

// Timing.
const (
	// checkEvery: a stream is checked again after this long.
	checkEvery = 20 * time.Minute
	// retryAfter: a check that couldn't read the stream (provider busy,
	// stream failed) is retried after this long.
	retryAfter = 5 * time.Minute
	// sampleTime bounds one check; sure results stop sooner.
	sampleTime = 90 * time.Second
	// silentAfter: with no video or no captions by then, stop.
	silentAfter = 25 * time.Second
	// judgeEvery: how often a running sample is scored.
	judgeEvery = 3 * time.Second
	// gameAge: games that started up to this long ago are checked (a game
	// still marked live later is checked too).
	gameAge = 6 * time.Hour
	// othersBefore/After: other games that may be on: started up to
	// othersBefore ago or starting within othersAfter.
	othersBefore = 6 * time.Hour
	othersAfter  = time.Hour
	// maxChecks runs at most this many checks at once (one per provider).
	maxChecks = 3
)

// Prober reads streams (stream.Manager).
type Prober interface {
	Probe(ctx context.Context, streamID int64, opt stream.ProbeOptions, w io.Writer) (stream.ProbeResult, error)
	Snapshot() ([]stream.ActiveStream, map[int64]int)
}

// Rosters loads (and refreshes) players of teams (sports.Service).
type Rosters interface {
	RefreshRosters(ctx context.Context, teamIDs []int64)
	Players(ctx context.Context, teamIDs []int64) (map[int64][]string, error)
}

// Options configure a Checker.
type Options struct {
	DB      *sql.DB
	Store   *Store
	Prober  Prober
	Rosters Rosters // nil: team names only
	Events  *events.Bus
	Logger  *slog.Logger
	Now     func() time.Time
}

// Checker runs caption checks: the streams.verify job calls Tick.
type Checker struct {
	opt Options
	log *slog.Logger

	mu        sync.Mutex
	running   map[int64]int64 // stream id -> provider id
	triedAt   map[int64]time.Time
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	sampleFor time.Duration // tests shorten it
	silentFor time.Duration
}

// New returns a Checker. Call Close on shutdown.
func New(opt Options) *Checker {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	log := opt.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Checker{opt: opt, log: log, running: map[int64]int64{}, triedAt: map[int64]time.Time{}, ctx: ctx, cancel: cancel,
		sampleFor: sampleTime, silentFor: silentAfter}
}

// Close stops running checks and waits for them.
func (c *Checker) Close() {
	c.cancel()
	c.wg.Wait()
}

// Wait waits for running checks (tests).
func (c *Checker) Wait() { c.wg.Wait() }

// candidate is a stream of an event channel whose game is on.
type candidate struct {
	streamID, providerID, channelID, eventID int64
	maxConns                                 int
	channel, event                           string
	checkedAt                                *time.Time
	checkedEvent                             int64
}

func (cd candidate) due(now time.Time) bool {
	return cd.checkedAt == nil || cd.checkedEvent != cd.eventID || now.Sub(*cd.checkedAt) >= checkEvery
}

// candidates lists the streams of enabled event channels whose team game
// has started and isn't over, in channel then failover-priority order.
func (c *Checker) candidates(ctx context.Context, streamID int64) ([]candidate, error) {
	now := c.opt.Now().UTC()
	q := `SELECT cs.stream_id, s.provider_id, p.max_connections, ch.id, ch.name, ca.event_id, e.name, sc.checked_at, sc.event_id
		FROM channel_auto ca
		JOIN channels ch ON ch.id = ca.channel_id AND ch.enabled = ?
		JOIN sports_events e ON e.id = ca.event_id
		JOIN channel_streams cs ON cs.channel_id = ch.id
		JOIN streams s ON s.id = cs.stream_id AND s.removed_at IS NULL
		JOIN providers p ON p.id = s.provider_id AND p.enabled = ?
		LEFT JOIN stream_checks sc ON sc.stream_id = cs.stream_id
		WHERE ca.kind = 'event' AND e.removed_at IS NULL AND e.home_team_id IS NOT NULL AND e.away_team_id IS NOT NULL
			AND (e.status = 'live' OR (e.status = 'scheduled' AND e.start_at <= ? AND e.start_at >= ?))`
	args := []any{true, true, now, now.Add(-gameAge)}
	if streamID != 0 {
		q += ` AND cs.stream_id = ?`
		args = append(args, streamID)
	}
	rows, err := c.opt.DB.QueryContext(ctx, q+` ORDER BY ch.id, cs.priority`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []candidate
	seen := map[int64]bool{}
	for rows.Next() {
		var (
			cd     candidate
			at     sql.NullTime
			evPrev sql.NullInt64
		)
		if err := rows.Scan(&cd.streamID, &cd.providerID, &cd.maxConns, &cd.channelID, &cd.channel, &cd.eventID, &cd.event,
			&at, &evPrev); err != nil {
			return nil, err
		}
		if seen[cd.streamID] { // a stream in two event channels: check it once
			continue
		}
		seen[cd.streamID] = true
		if at.Valid {
			t := at.Time
			cd.checkedAt = &t
		}
		cd.checkedEvent = evPrev.Int64
		out = append(out, cd)
	}
	return out, rows.Err()
}

// Tick starts due checks: first streams someone is watching (free), then,
// if allowed, one stream per provider that has a free connection.
func (c *Checker) Tick(ctx context.Context) error {
	set := c.opt.Store.Settings()
	if !set.Enabled {
		return nil
	}
	list, err := c.candidates(ctx, 0)
	if err != nil || len(list) == 0 {
		return err
	}
	now := c.opt.Now().UTC()
	snap, used := c.opt.Prober.Snapshot()
	watched := map[int64]bool{}
	for _, a := range snap {
		if !a.Lingering && a.Preset == "" && a.StreamID != 0 {
			watched[a.StreamID] = true
		}
	}

	c.mu.Lock()
	busy := map[int64]bool{} // providers with a check running
	for _, p := range c.running {
		busy[p] = true
	}
	n := len(c.running)
	ok := func(cd candidate) bool {
		if _, run := c.running[cd.streamID]; run || !cd.due(now) {
			return false
		}
		t, tried := c.triedAt[cd.streamID]
		return !tried || now.Sub(t) >= retryAfter
	}
	var start []candidate
	var open []bool
	// Free checks of what is already playing (they take no connection).
	for _, cd := range list {
		if n >= maxChecks {
			break
		}
		if watched[cd.streamID] && ok(cd) {
			start, open = append(start, cd), append(open, false)
			c.running[cd.streamID] = cd.providerID
			n++
		}
	}
	if set.OpenStreams {
		// Least recently checked first, never-checked before all.
		rest := append([]candidate(nil), list...)
		sort.SliceStable(rest, func(i, j int) bool {
			a, b := rest[i].checkedAt, rest[j].checkedAt
			if a == nil || b == nil {
				return a == nil && b != nil
			}
			return a.Before(*b)
		})
		for _, cd := range rest {
			if n >= maxChecks {
				break
			}
			if busy[cd.providerID] || watched[cd.streamID] || !ok(cd) {
				continue
			}
			if cd.maxConns > 0 && used[cd.providerID] >= cd.maxConns {
				continue
			}
			busy[cd.providerID] = true
			start, open = append(start, cd), append(open, true)
			c.running[cd.streamID] = cd.providerID
			n++
		}
	}
	c.mu.Unlock()
	for i, cd := range start {
		c.launch(cd, open[i])
	}
	return nil
}

// ErrNotChecked is returned for a stream that is not on an event channel whose game is on.
var ErrNotChecked = errors.New("stream is not on an event channel whose game is on now")

// ErrRunning is returned when a check of the stream is already running.
var ErrRunning = errors.New("a check of this stream is already running")

// CheckNow starts a check of one stream in the background (Recheck in the
// UI). It may open the stream on a free connection when settings allow.
func (c *Checker) CheckNow(ctx context.Context, streamID int64) error {
	list, err := c.candidates(ctx, streamID)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotChecked
	}
	c.mu.Lock()
	if _, run := c.running[streamID]; run {
		c.mu.Unlock()
		return ErrRunning
	}
	c.running[streamID] = list[0].providerID
	c.mu.Unlock()
	c.launch(list[0], c.opt.Store.Settings().OpenStreams)
	return nil
}

// Running lists the streams being checked.
func (c *Checker) Running() []int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]int64, 0, len(c.running))
	for id := range c.running {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (c *Checker) launch(cd candidate, open bool) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() {
			c.mu.Lock()
			delete(c.running, cd.streamID)
			c.mu.Unlock()
		}()
		if err := c.check(c.ctx, cd, open); err != nil && c.ctx.Err() == nil {
			c.log.Info("stream check not done", "stream_id", cd.streamID, "channel_id", cd.channelID, "err", err)
		}
	}()
}

// sampler feeds TS to the caption extractor and stops the sample once the
// verdict is sure, or when nothing can be learned.
type sampler struct {
	ex       *captions.Extractor
	judge    func(string) Result
	started  time.Time
	now      func() time.Time
	lastEval time.Time
	silent   time.Duration
	stop     context.CancelFunc
}

func (s *sampler) Write(p []byte) (int, error) {
	n, _ := s.ex.Write(p)
	now := s.now()
	if now.Sub(s.lastEval) < judgeEvery {
		return n, nil
	}
	s.lastEval = now
	st := s.ex.Stats()
	if now.Sub(s.started) >= s.silent && (st.Video == "" || st.CaptionPackets == 0) {
		s.stop()
		return n, nil
	}
	if st.CaptionPackets > 0 && s.judge(s.ex.Text()).Sure() {
		s.stop()
	}
	return n, nil
}

// check samples one stream and stores the verdict.
func (c *Checker) check(ctx context.Context, cd candidate, open bool) error {
	expected, others, err := c.games(ctx, cd.eventID)
	if err != nil {
		return err
	}
	judge := func(text string) Result { return Judge(text, expected, others) }
	sctx, cancel := context.WithTimeout(ctx, c.sampleFor)
	defer cancel()
	sm := &sampler{ex: captions.NewExtractor(), judge: judge, started: c.opt.Now(), now: c.opt.Now, silent: c.silentFor, stop: cancel}
	sm.lastEval = sm.started
	res, err := c.opt.Prober.Probe(sctx, cd.streamID, stream.ProbeOptions{Open: open, Purpose: "wrong-game check"}, sm)
	took := c.opt.Now().Sub(sm.started)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	st := sm.ex.Stats()
	if err != nil || st.Bytes == 0 {
		// Nothing learned (provider busy, stream failed or switched): try
		// again later without recording a verdict.
		c.mu.Lock()
		c.triedAt[cd.streamID] = c.opt.Now()
		c.mu.Unlock()
		if err == nil {
			err = errors.New("no data")
		}
		return err
	}
	r := judge(sm.ex.Text())
	switch {
	case st.Video == "":
		r = Result{Verdict: Unknown, Reason: ReasonNoVideo}
	case st.CaptionPackets == 0:
		r = Result{Verdict: Unknown, Reason: ReasonNoCaptions}
	}
	prev, err := c.opt.Store.save(ctx, record{StreamID: cd.streamID, ChannelID: cd.channelID, EventID: cd.eventID, Result: r,
		Seconds: int(took.Round(time.Second) / time.Second), Shared: res.Shared})
	if err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.triedAt, cd.streamID)
	c.mu.Unlock()
	c.log.Info("stream checked", "stream_id", cd.streamID, "channel_id", cd.channelID, "verdict", r.Verdict, "reason", r.Reason,
		"expected", r.Expected, "detected", r.Detected, "detected_event_id", r.DetectedEvent, "shared", res.Shared)
	if r.Verdict == Wrong && c.opt.Events != nil {
		again := prev != nil && prev.Verdict == Wrong && prev.EventID != nil && *prev.EventID == cd.eventID &&
			prev.DetectedEventID != nil && *prev.DetectedEventID == r.DetectedEvent
		ignored := prev != nil && prev.Ignored && prev.EventID != nil && *prev.EventID == cd.eventID
		if !again && !ignored {
			c.publishWrong(ctx, cd, r)
		}
	}
	return nil
}

func (c *Checker) publishWrong(ctx context.Context, cd candidate, r Result) {
	var streamName, provider string
	_ = c.opt.DB.QueryRowContext(ctx, `SELECT s.name, p.name FROM streams s JOIN providers p ON p.id = s.provider_id WHERE s.id = ?`,
		cd.streamID).Scan(&streamName, &provider)
	heard := r.Heard
	if len(heard) > 5 {
		heard = heard[:5]
	}
	c.opt.Events.Publish(events.Event{Type: EventWrongGame, Level: events.Warn,
		Message: fmt.Sprintf("%s seems to show %s, not %s", cd.channel, r.DetectedTitle, cd.event),
		Data: map[string]any{"channel_id": cd.channelID, "channel": cd.channel, "stream_id": cd.streamID, "stream": streamName,
			"provider": provider, "event_id": cd.eventID, "event": cd.event, "detected_event_id": r.DetectedEvent,
			"detected_event": r.DetectedTitle, "heard": strings.Join(heard, ", ")}})
}

// games loads the expected game and every other team game that may be on
// around now, with players (rosters are refreshed for a few teams first).
func (c *Checker) games(ctx context.Context, eventID int64) (Game, []Game, error) {
	now := c.opt.Now().UTC()
	rows, err := c.opt.DB.QueryContext(ctx, `SELECT e.id, e.name, t.id, t.name, t.short_name, t.location
		FROM sports_events e
		JOIN sports_teams t ON t.id IN (e.home_team_id, e.away_team_id)
		WHERE e.id = ? OR (e.removed_at IS NULL AND e.status IN ('scheduled', 'live', 'final')
			AND e.start_at >= ? AND e.start_at <= ?)
		ORDER BY e.id, t.id`, eventID, now.Add(-othersBefore), now.Add(othersAfter))
	if err != nil {
		return Game{}, nil, err
	}
	var (
		order []int64
		byID  = map[int64]*Game{}
		teams []int64
	)
	for rows.Next() {
		var (
			id    int64
			title string
			t     Team
		)
		if err := rows.Scan(&id, &title, &t.ID, &t.Name, &t.ShortName, &t.Location); err != nil {
			_ = rows.Close()
			return Game{}, nil, err
		}
		g := byID[id]
		if g == nil {
			g = &Game{EventID: id, Title: title}
			byID[id] = g
			order = append(order, id)
		}
		g.Teams = append(g.Teams, t)
		teams = append(teams, t.ID)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return Game{}, nil, err
	}
	exp := byID[eventID]
	if exp == nil || len(exp.Teams) == 0 {
		return Game{}, nil, fmt.Errorf("event %d has no teams", eventID)
	}
	if c.opt.Rosters != nil {
		// The expected game's teams first: RefreshRosters does a few a call.
		ids := make([]int64, 0, len(exp.Teams))
		for _, t := range exp.Teams {
			ids = append(ids, t.ID)
		}
		c.opt.Rosters.RefreshRosters(ctx, ids)
		c.opt.Rosters.RefreshRosters(ctx, teams)
		players, err := c.opt.Rosters.Players(ctx, teams)
		if err != nil {
			return Game{}, nil, err
		}
		for _, g := range byID {
			for i := range g.Teams {
				g.Teams[i].Players = players[g.Teams[i].ID]
			}
		}
	}
	others := make([]Game, 0, len(order))
	for _, id := range order {
		if id != eventID {
			others = append(others, *byID[id])
		}
	}
	return *exp, others, nil
}

package quality

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/stream"
)

const (
	// staleAfter: a measurement is redone after this long (streams that
	// play are remeasured on every connection anyway).
	staleAfter = 7 * 24 * time.Hour
	// staleEvent is shorter for streams of event channels: providers move
	// different feeds through numbered event slots.
	staleEvent = 24 * time.Hour
	// retryAfter waits after a check that learned nothing.
	retryAfter = 6 * time.Hour
	// sampleTime bounds one check.
	sampleTime = 20 * time.Second
	// maxChecks runs at most this many checks at once (one per provider).
	maxChecks = 3
)

// Prober reads streams (stream.Manager).
type Prober interface {
	Probe(ctx context.Context, streamID int64, opt stream.ProbeOptions, w io.Writer) (stream.ProbeResult, error)
	Snapshot() ([]stream.ActiveStream, map[int64]int)
}

// CheckerOptions configure a Checker.
type CheckerOptions struct {
	DB     *sql.DB
	Store  *Store
	Prober Prober
	// Open reports whether background checks may open streams on a free
	// provider connection (verify's open_streams setting). Nil: never.
	Open   func() bool
	Logger *slog.Logger
	Now    func() time.Time
}

// Checker measures streams of enabled channels that nobody has played
// lately, on free provider connections: the streams.quality job calls Tick.
type Checker struct {
	opt CheckerOptions
	log *slog.Logger

	mu      sync.Mutex
	running map[int64]int64 // stream id -> provider id
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	sample  time.Duration
}

// NewChecker returns a Checker. Call Close on shutdown.
func NewChecker(opt CheckerOptions) *Checker {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	log := opt.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Checker{opt: opt, log: log, running: map[int64]int64{}, ctx: ctx, cancel: cancel, sample: sampleTime}
}

// Close stops running checks and waits for them.
func (c *Checker) Close() {
	c.cancel()
	c.wg.Wait()
}

// Wait waits for running checks (tests).
func (c *Checker) Wait() { c.wg.Wait() }

type candidate struct {
	streamID, providerID int64
	maxConns             int
}

// candidates lists streams due for a measurement: streams of event
// channels on air first, then of channels with backups (where the picture
// changes the failover order), then the rest.
func (c *Checker) candidates(ctx context.Context) ([]candidate, error) {
	now := c.opt.Now().UTC()
	rows, err := c.opt.DB.QueryContext(ctx, `SELECT s.id, s.provider_id, p.max_connections, q.measured_at, q.failed_at,
		MAX(CASE WHEN ca.event_id IS NOT NULL THEN 1 ELSE 0 END),
		MAX(CASE WHEN ca.active_from <= ? AND ca.active_until >= ? THEN 1 ELSE 0 END),
		MAX((SELECT COUNT(*) FROM channel_streams x WHERE x.channel_id = cs.channel_id))
		FROM streams s
		JOIN providers p ON p.id = s.provider_id AND p.enabled = ?
		JOIN channel_streams cs ON cs.stream_id = s.id
		JOIN channels ch ON ch.id = cs.channel_id AND ch.enabled = ?
		LEFT JOIN channel_auto ca ON ca.channel_id = ch.id
		LEFT JOIN stream_quality q ON q.stream_id = s.id
		WHERE s.removed_at IS NULL AND (q.failed_at IS NULL OR q.failed_at < ?)
		AND (q.measured_at IS NULL OR q.measured_at < ?)
		GROUP BY s.id, s.provider_id, p.max_connections, q.measured_at, q.failed_at`,
		now, now, true, true, now.Add(-retryAfter), now.Add(-staleEvent))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type row struct {
		candidate
		measured sql.NullTime
		streams  int
	}
	var live, multi, rest []candidate
	for rows.Next() {
		var (
			r         row
			failed    sql.NullTime
			ev, onAir int
		)
		if err := rows.Scan(&r.streamID, &r.providerID, &r.maxConns, &r.measured, &failed, &ev, &onAir, &r.streams); err != nil {
			return nil, err
		}
		if r.measured.Valid && ev == 0 && now.Sub(r.measured.Time) < staleAfter {
			continue
		}
		switch {
		case onAir == 1:
			live = append(live, r.candidate)
		case r.streams > 1:
			multi = append(multi, r.candidate)
		default:
			rest = append(rest, r.candidate)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return append(append(live, multi...), rest...), nil
}

// Tick starts checks: one stream per provider with a free connection.
func (c *Checker) Tick(ctx context.Context) error {
	if c.opt.Open == nil || !c.opt.Open() {
		return nil
	}
	list, err := c.candidates(ctx)
	if err != nil || len(list) == 0 {
		return err
	}
	snap, used := c.opt.Prober.Snapshot()
	playing := map[int64]bool{}
	for _, a := range snap {
		playing[a.StreamID] = true // measured by the proxy as it plays
	}
	c.mu.Lock()
	busy := map[int64]bool{}
	for _, p := range c.running {
		busy[p] = true
	}
	n := len(c.running)
	var start []candidate
	for _, cd := range list {
		if n >= maxChecks {
			break
		}
		if busy[cd.providerID] || playing[cd.streamID] {
			continue
		}
		if _, run := c.running[cd.streamID]; run {
			continue
		}
		if cd.maxConns > 0 && used[cd.providerID] >= cd.maxConns {
			continue
		}
		busy[cd.providerID] = true
		c.running[cd.streamID] = cd.providerID
		start = append(start, cd)
		n++
	}
	c.mu.Unlock()
	for _, cd := range start {
		c.launch(cd)
	}
	return nil
}

func (c *Checker) launch(cd candidate) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() {
			c.mu.Lock()
			delete(c.running, cd.streamID)
			c.mu.Unlock()
		}()
		if err := c.check(c.ctx, cd); err != nil && c.ctx.Err() == nil {
			c.log.Debug("stream picture not measured", "stream_id", cd.streamID, "err", err)
		}
	}()
}

// stopWriter stops the probe once the analyzer has enough.
type stopWriter struct {
	a    *Analyzer
	stop context.CancelFunc
}

func (w *stopWriter) Write(p []byte) (int, error) {
	n, _ := w.a.Write(p)
	if w.a.Done() || w.a.Bytes() >= maxSample {
		w.stop()
	}
	return n, nil
}

// check measures one stream.
func (c *Checker) check(ctx context.Context, cd candidate) error {
	sctx, cancel := context.WithTimeout(ctx, c.sample)
	defer cancel()
	w := &stopWriter{a: NewAnalyzer(), stop: cancel}
	_, err := c.opt.Prober.Probe(sctx, cd.streamID, stream.ProbeOptions{Open: true, Purpose: "picture check"}, w)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	in, ok := w.a.Result()
	if !ok || len(w.a.pts) < 8 {
		if errors.Is(err, stream.ErrProviderLimit) {
			return err // busy: not the stream's fault, try again next tick
		}
		if ferr := c.opt.Store.failed(ctx, cd.streamID); ferr != nil {
			return ferr
		}
		if err == nil {
			err = errors.New("no video found")
		}
		return err
	}
	in.MeasuredAt = c.opt.Now().UTC()
	if err := c.opt.Store.Save(ctx, cd.streamID, in); err != nil {
		return err
	}
	c.log.Info("stream picture measured", "stream_id", cd.streamID, "label", in.Label, "codec", in.Codec, "bitrate_kbps", in.BitrateKbps)
	return nil
}

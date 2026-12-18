package slate

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/stream"
)

const (
	// recheckEvery: a waiting stream of an event channel on air is looked
	// at again this often, to notice when the game comes on.
	recheckEvery = 5 * time.Minute
	// recheckFor: streams that were last seen waiting longer ago than this
	// aren't rechecked (their status has long expired).
	recheckFor = 6 * time.Hour
	// probeTime is how long one look lasts: long enough for a keyframe and
	// one watcher report (every 10 s of video).
	probeTime = 14 * time.Second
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
	Prober Prober
	// Open reports whether background checks may open streams on free
	// provider connections (verify's open_streams setting). Nil: never.
	Open   func() bool
	Logger *slog.Logger
	Now    func() time.Time
}

// Checker looks again at streams of event channels on air that showed a
// waiting screen, on free provider connections, so "Waiting for signal"
// clears when the game comes on without anyone tuning in. The
// streams.slates job calls Tick. The proxy's watcher does the looking.
type Checker struct {
	opt CheckerOptions
	log *slog.Logger

	mu      sync.Mutex
	running map[int64]int64 // stream id -> provider id
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	probe   time.Duration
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
	return &Checker{opt: opt, log: log, running: map[int64]int64{}, ctx: ctx, cancel: cancel, probe: probeTime}
}

// Close stops running checks and waits for them.
func (c *Checker) Close() {
	c.cancel()
	c.wg.Wait()
}

// Wait waits for running checks (tests).
func (c *Checker) Wait() { c.wg.Wait() }

type due struct {
	streamID, providerID int64
	maxConns             int
}

func (c *Checker) due(ctx context.Context) ([]due, error) {
	now := c.opt.Now().UTC()
	rows, err := c.opt.DB.QueryContext(ctx, `SELECT ss.stream_id, s.provider_id, p.max_connections FROM stream_slate ss
		JOIN streams s ON s.id = ss.stream_id AND s.removed_at IS NULL
		JOIN providers p ON p.id = s.provider_id AND p.enabled = ?
		WHERE ss.waiting = ? AND ss.checked_at < ? AND ss.checked_at >= ?
		AND EXISTS (SELECT 1 FROM channel_streams cs JOIN channels ch ON ch.id = cs.channel_id AND ch.enabled = ?
			JOIN channel_auto ca ON ca.channel_id = ch.id
			WHERE cs.stream_id = s.id AND ca.active_from <= ? AND ca.active_until >= ?)
		ORDER BY ss.checked_at`, true, true, now.Add(-recheckEvery), now.Add(-recheckFor), true, now, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.streamID, &d.providerID, &d.maxConns); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Tick starts checks: one stream per provider with a free connection.
func (c *Checker) Tick(ctx context.Context) error {
	if c.opt.Open == nil || !c.opt.Open() {
		return nil
	}
	list, err := c.due(ctx)
	if err != nil || len(list) == 0 {
		return err
	}
	snap, used := c.opt.Prober.Snapshot()
	playing := map[int64]bool{}
	for _, a := range snap {
		playing[a.StreamID] = true // watched as it plays
	}
	c.mu.Lock()
	busy := map[int64]bool{}
	for _, p := range c.running {
		busy[p] = true
	}
	var start []due
	for _, d := range list {
		if len(c.running) >= maxChecks {
			break
		}
		if busy[d.providerID] || playing[d.streamID] {
			continue
		}
		if d.maxConns > 0 && used[d.providerID] >= d.maxConns {
			continue
		}
		busy[d.providerID] = true
		c.running[d.streamID] = d.providerID
		start = append(start, d)
	}
	c.mu.Unlock()
	for _, d := range start {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			defer func() {
				c.mu.Lock()
				delete(c.running, d.streamID)
				c.mu.Unlock()
			}()
			pctx, cancel := context.WithTimeout(c.ctx, c.probe)
			defer cancel()
			if _, err := c.opt.Prober.Probe(pctx, d.streamID, stream.ProbeOptions{Open: true, Purpose: "waiting-screen check"}, io.Discard); err != nil &&
				pctx.Err() == nil && c.ctx.Err() == nil {
				c.log.Debug("waiting screen recheck failed", "stream_id", d.streamID, "err", err)
			}
		}()
	}
	return nil
}

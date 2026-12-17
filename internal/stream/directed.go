package stream

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/splice"
)

// Director runs directed channels (Auto-RedZone): channels without streams
// of their own whose relay plays another channel, chosen moment to moment.
type Director interface {
	// Directed reports whether channelID is a directed channel, and its
	// name.
	Directed(ctx context.Context, channelID int64) (string, bool, error)
	// Target is the channel a directed channel should play now (0: none).
	// It is called every couple of seconds and must be cheap.
	Target(ctx context.Context, channelID int64) int64
	// OnAir tells what a directed relay plays now; 0 when it stops.
	OnAir(channelID, target int64)
	// Failed reports a target that could not be played.
	Failed(channelID, target int64)
	// Preview is what Target would pick, without starting anything (for
	// Plan).
	Preview(ctx context.Context, channelID int64) int64
}

// ErrNoGame is returned when a directed channel has nothing to play.
var ErrNoGame = errors.New("no game to show right now")

// directedPoll is how often a directed relay asks what to play.
const directedPoll = 2 * time.Second

// feed is one target channel a directed relay reads.
type feed struct {
	target int64
	sub    *Subscription
	in     *splice.Input
	data   chan []byte
	done   chan error
	cancel context.CancelFunc
	// left is closed once the feed no longer counts as a viewer of its
	// target's relay.
	left chan struct{}
}

// directedViewer is how a directed relay reads its targets: an internal
// viewer (no user limit, not listed), like a transcoder.
var directedViewer = Viewer{Username: "RedZone", Output: "redzone"}

// openFeed joins target's relay and copies it into a channel. It runs in
// its own goroutine; the result arrives on f.done (nil never: a feed only
// ends with an error) or f.data.
func (r *relay) openFeed(target int64, sp *splice.Splicer) *feed {
	ctx, cancel := context.WithCancel(r.ctx)
	f := &feed{target: target, in: sp.NewInput(), data: make(chan []byte, 64), done: make(chan error, 1), cancel: cancel,
		left: make(chan struct{})}
	go func() {
		m := r.m
		vw, err := m.join(ctx, relayKey{target, ""}, directedViewer, true)
		if err != nil {
			close(f.left)
			f.done <- err
			return
		}
		sub, err := m.subscribe(ctx, vw)
		if err != nil {
			close(f.left)
			f.done <- err
			return
		}
		f.sub = sub
		err = sub.Copy(ctx, chanWriter{ctx: ctx, ch: f.data}, nil)
		sub.Close()
		close(f.left)
		if err == nil {
			err = ErrStopped
		}
		f.done <- err
	}()
	return f
}

func (f *feed) close() {
	if f != nil {
		f.cancel()
	}
}

// closeWait closes f and waits (briefly) until it has left its target's
// relay, so that relay lingers and can hand its provider slot over.
func (f *feed) closeWait() {
	if f == nil {
		return
	}
	f.cancel()
	select {
	case <-f.left:
	case <-time.After(2 * time.Second):
	}
}

// chanWriter hands copies of what it is given to a channel.
type chanWriter struct {
	ctx context.Context
	ch  chan<- []byte
}

func (w chanWriter) Write(p []byte) (int, error) {
	select {
	case w.ch <- append([]byte(nil), p...):
		return len(p), nil
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

// runDirected feeds a directed relay: it plays the channel the Director
// picks and, when the pick changes, opens the new one while the old one
// keeps playing, cutting over at the new one's first keyframe. When the
// provider has no free connection for both, the old one is closed first
// (a short gap). Each target's relay is shared with anyone watching it, so
// failover, health order and provider limits all apply.
func (r *relay) runDirected() error {
	m := r.m
	d := m.opt.Director
	defer d.OnAir(r.channelID, 0)
	sp := splice.New(func(b []byte) {
		for len(b) > 0 {
			n := min(len(b), m.opt.ChunkSize)
			r.append(b[:n:n])
			b = b[n:]
		}
	})
	var cur, next *feed
	defer func() { cur.close(); next.close() }()
	freed := false // the old feed was closed to make room for next
	poll := time.NewTicker(directedPoll)
	defer poll.Stop()

	want := d.Target(r.ctx, r.channelID)
	if want == 0 {
		return ErrNoGame
	}
	start := func(target int64) {
		next.close()
		freed = false
		if cur != nil && !m.fits(r.ctx, target, 0) {
			if !m.fits(r.ctx, target, cur.target) {
				d.Failed(r.channelID, target)
				next = nil
				return
			}
			// Make room: the old feed's relay lingers and hands its slot over
			// (once the feed has left it, so wait for that).
			cur.closeWait()
			cur, freed = nil, true
		}
		next = r.openFeed(target, sp)
	}
	start(want)
	for {
		var curData, nextData <-chan []byte
		var curDone, nextDone <-chan error
		if cur != nil {
			curData, curDone = cur.data, cur.done
		}
		if next != nil {
			nextData, nextDone = next.data, next.done
		}
		select {
		case <-r.ctx.Done():
			return ErrStopped
		case b := <-curData:
			_, _ = cur.in.Write(b)
		case b := <-nextData:
			_, _ = next.in.Write(b)
			if next.in.Ready() && sp.Switch(next.in) {
				cur.close()
				cur, next = next, nil
				m.mu.Lock()
				if cur.sub != nil {
					r.current = cur.sub.r.current
				}
				m.mu.Unlock()
				d.OnAir(r.channelID, cur.target)
				if sp.Cuts > 0 {
					m.log.Info("redzone cut", "channel_id", r.channelID, "to_channel_id", cur.target)
				}
			}
		case err := <-curDone:
			m.log.Warn("redzone feed ended", "channel_id", r.channelID, "target", cur.target, "err", errString(err))
			d.Failed(r.channelID, cur.target)
			cur = nil
			if next == nil {
				if t := d.Target(r.ctx, r.channelID); t != 0 {
					start(t)
				} else {
					return ErrNoGame
				}
			}
		case err := <-nextDone:
			t := next.target
			next = nil
			m.log.Warn("redzone could not open the next game", "channel_id", r.channelID, "target", t, "err", errString(err))
			d.Failed(r.channelID, t)
			if cur == nil {
				if freed || sp.Current() == nil {
					if nt := d.Target(r.ctx, r.channelID); nt != 0 && nt != t {
						start(nt)
						continue
					}
				}
				if sp.Current() == nil {
					return fmt.Errorf("%w: %w", ErrUnavailable, err)
				}
				m.publish(events.Event{Type: events.StreamFailed, Level: events.Warn,
					Message: fmt.Sprintf("%s: no game could be played", r.name),
					Data:    map[string]any{"channel_id": r.channelID, "channel": r.name, "error": errString(err)}})
				return fmt.Errorf("%w: %w", ErrUnavailable, err)
			}
		case <-poll.C:
			t := d.Target(r.ctx, r.channelID)
			switch {
			case t == 0:
			case next != nil && next.target == t:
			case next == nil && cur != nil && cur.target == t:
			case next != nil && cur != nil && cur.target == t:
				// Back to what plays: drop the one warming up.
				next.close()
				next = nil
			default:
				start(t)
			}
		}
	}
}

// fits reports whether target can play now without pushing anyone out,
// optionally after dropping the channel drop (0: none). A target already
// playing costs nothing.
func (m *Manager) fits(ctx context.Context, target, drop int64) bool {
	var dropList []int64
	if drop != 0 {
		dropList = []int64{drop}
	}
	p, err := m.Plan(ctx, 0, 0, []PlanTile{{ID: target}}, dropList)
	return err == nil && p.Fits
}

package stream

import (
	"context"
	"errors"
	"io"
	"time"
)

// Errors returned by Probe.
var (
	// ErrNotPlaying: nobody plays the stream and the probe may not open it.
	ErrNotPlaying = errors.New("stream is not playing")
	// ErrSwitched: the relay a probe read failed over to another stream.
	ErrSwitched = errors.New("relay switched to another stream")
)

// ProbeOptions choose how Probe may read a stream.
type ProbeOptions struct {
	// Open allows opening the stream on its own connection when nobody
	// plays it, but only on a free provider slot: a probe never takes a
	// slot from anyone and gives its own up as soon as a viewer needs it.
	Open bool
	// Purpose names the check on the dashboard ("wrong-game check");
	// default "stream check".
	Purpose string
}

// ProbeResult says how a probe read its stream.
type ProbeResult struct {
	// Shared is true when the probe read a relay someone was already
	// watching (no extra provider connection).
	Shared bool
}

// Probe copies one provider stream (by stream id) into w until ctx ends,
// for background checks. It reads the relay that already plays the stream
// if there is one (free); otherwise, with opt.Open, it opens a single-stream
// relay on a free provider slot. A probe is invisible to viewers: it is not
// counted against user limits, not listed, records no streaming session and
// publishes no events, and any relay it alone reads gives up its provider
// slot to a viewer who needs it. It returns nil when ctx ends.
func (m *Manager) Probe(ctx context.Context, streamID int64, opt ProbeOptions, w io.Writer) (ProbeResult, error) {
	if m.ctx.Err() != nil {
		return ProbeResult{}, ErrStopped
	}
	m.mu.Lock()
	var vw *viewer
	if r := m.playingLocked(streamID); r != nil {
		vw = m.joinProbeLocked(r, opt.Purpose)
	}
	m.mu.Unlock()
	res := ProbeResult{Shared: vw != nil}
	if vw == nil {
		if !opt.Open {
			return res, ErrNotPlaying
		}
		var err error
		if vw, err = m.openProbe(ctx, streamID, opt.Purpose); err != nil {
			return res, err
		}
	}
	r := vw.relay
	sub, err := m.subscribe(ctx, vw)
	if err != nil {
		if ctx.Err() != nil {
			return res, nil
		}
		return res, err
	}
	defer sub.Close()

	// Stop if the relay fails over to another of its channel's streams.
	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-t.C:
				m.mu.Lock()
				switched := r.current != nil && r.current.StreamID != streamID
				m.mu.Unlock()
				if switched {
					cancel(ErrSwitched)
					return
				}
			}
		}
	}()
	err = sub.Copy(cctx, w, nil)
	if c := context.Cause(cctx); errors.Is(c, ErrSwitched) {
		return res, ErrSwitched
	}
	if ctx.Err() != nil {
		return res, nil
	}
	return res, err
}

// playingLocked finds a running original relay whose current upstream is
// streamID.
func (m *Manager) playingLocked(streamID int64) *relay {
	for k, r := range m.relays {
		if k.preset == "" && !r.stopped && r.current != nil && r.current.StreamID == streamID {
			return r
		}
	}
	return nil
}

// openProbe joins the single-stream relay of streamID (key -streamID, as
// the browser's per-feed player uses), starting it only when its provider
// has a free slot.
func (m *Manager) openProbe(ctx context.Context, streamID int64, purpose string) (*viewer, error) {
	key := relayKey{channel: -streamID}
	name, sources, err := m.opt.Resolver.ChannelSources(ctx, -streamID)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, ErrNoSources
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.relays[key]
	if r == nil || r.stopped {
		s := sources[0]
		if s.MaxConnections > 0 && m.used[s.ProviderID] >= s.MaxConnections {
			return nil, ErrProviderLimit
		}
		r = m.newRelayLocked(key, name, sources[:1], true)
	}
	return m.joinProbeLocked(r, purpose), nil
}

// joinProbeLocked adds a probe viewer to r.
func (m *Manager) joinProbeLocked(r *relay, purpose string) *viewer {
	if purpose == "" {
		purpose = "stream check"
	}
	m.nextViewer++
	vw := &viewer{id: m.nextViewer, relay: r, started: m.opt.Now().UTC(), kick: make(chan struct{}), internal: true, probe: true,
		v: Viewer{Username: purpose, Output: "check"}}
	m.viewers[vw.id] = vw
	r.viewers++
	r.probes++
	if r.linger != nil {
		r.linger.Stop()
		r.linger = nil
	}
	return vw
}

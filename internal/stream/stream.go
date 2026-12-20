// Package stream is the shared-connection stream proxy. Every viewer of a
// channel reads from one upstream connection (a relay), which fails over
// along the channel's streams in priority order, respects each provider's
// connection limit and each user's stream limit, and lingers briefly after
// the last viewer leaves so quick reconnects (channel probes, player
// restarts) don't reopen the provider.
//
// Upstream URLs carry provider credentials: they are never logged, put in
// errors or events.
package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/avsync"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/transcode"
)

// Source is one upstream candidate of a channel.
type Source struct {
	StreamID       int64
	StreamName     string
	ProviderID     int64
	ProviderName   string
	MaxConnections int    // 0 means unlimited
	URL            string // secret: never log
	UserAgent      string
	// AVOffsetMs moves the stream's sound against its picture (see package
	// avsync): positive delays the sound, negative the picture.
	AVOffsetMs int
}

// Resolver loads an enabled channel's name and its usable sources in
// failover order. It returns ErrNotFound for a missing or disabled channel.
type Resolver interface {
	ChannelSources(ctx context.Context, channelID int64) (string, []Source, error)
}

// Viewer is who is asking for a stream.
type Viewer struct {
	UserID     int64
	Username   string
	MaxStreams int // 0 means unlimited
	ClientIP   string
	UserAgent  string
	Output     string // which output the request came through (m3u, xtream, hdhr, ui, browser)
	// Preset names an FFmpeg preset (see package transcode); "" plays the
	// original stream.
	Preset string
}

// Errors returned by Open.
var (
	ErrNotFound      = errors.New("channel not found or disabled")
	ErrNoSources     = errors.New("channel has no active streams")
	ErrProviderLimit = errors.New("every provider of this channel is at its connection limit")
	ErrUserLimit     = errors.New("you are already watching as many streams as your account allows")
	ErrUnavailable   = errors.New("no stream of this channel could be opened")
	ErrStopped       = errors.New("stream stopped")

	ErrTranscodeOff   = errors.New("transcoding is not available on this server")
	ErrUnknownPreset  = errors.New("unknown transcoding preset")
	ErrTranscodeLimit = errors.New("the server is already transcoding as many channels as allowed")
)

// Options configure a Manager. Zero durations get defaults.
type Options struct {
	Resolver Resolver
	Events   *events.Bus
	Logger   *slog.Logger
	HTTP     *http.Client
	Now      func() time.Time
	// Linger keeps a relay open after its last viewer leaves.
	Linger time.Duration
	// StartTimeout bounds waiting for the first bytes of a new relay.
	StartTimeout time.Duration
	// StallTimeout fails over when an upstream sends nothing for this long.
	StallTimeout time.Duration
	// ChunkSize and BufferChunks size each relay's ring buffer.
	ChunkSize    int
	BufferChunks int
	// FFmpeg is the detected FFmpeg (zero value: transcoding off).
	FFmpeg transcode.Info
	// MaxTranscodes limits concurrent FFmpeg processes; it is read on every
	// new transcode so settings apply at once. Nil or <= 0 means unlimited.
	MaxTranscodes func() int
	// Health receives every upstream attempt for reliability scores (nil
	// records nothing). Record must not block.
	Health Recorder
	// Sessions receives every viewer that starts and stops (the streaming
	// log). Nil records nothing. Its methods must not block.
	Sessions SessionRecorder
	// Director runs directed channels (Auto-RedZone); nil: none.
	Director Director
	// Pictures measures each upstream connection's picture (resolution,
	// frame rate) from its first seconds; nil measures nothing.
	Pictures PictureMeter
	// Slates watches upstream connections for a provider's waiting screen
	// ("waiting for the live signal"): a stream showing one is left for
	// the next one that might not (package slate). Nil: never.
	Slates SlateDetector
	// Command starts FFmpeg (tests replace it).
	Command func(ctx context.Context, path string, args []string) *exec.Cmd
}

// Recorder receives upstream attempts (see package health).
type Recorder interface{ Record(health.Attempt) }

// PictureMeter measures the picture of upstream connections (quality.Store).
type PictureMeter interface {
	// Meter returns a sampler for a new connection of a stream, or nil.
	Meter(streamID int64) Meter
}

// Meter reads the start of one upstream connection: the relay writes what
// it receives until Done, then calls Finish (also when the connection ends
// first). Writes happen on the relay's goroutine and must be cheap.
type Meter interface {
	io.Writer
	Done() bool
	Finish()
}

// SlateDetector watches upstream connections for waiting screens.
type SlateDetector interface {
	// Watch returns a watcher for a new connection of a stream, or nil.
	Watch(streamID int64) SlateWatch
}

// SlateWatch follows one upstream connection: the relay writes everything
// it receives (on its own goroutine, so writes must be cheap) and asks
// Waiting after each write; Close is called when the connection ends.
type SlateWatch interface {
	io.Writer
	Waiting() bool
	Close()
}

// SlateRetry is how long a stream that showed a waiting screen is passed
// over before a relay tries it again. While every stream of a channel
// shows one, the relay stays on one and looks at the others this often.
const SlateRetry = 3 * time.Minute

// errSlate ends an upstream connection that shows a waiting screen.
var errSlate = errors.New("the stream shows the provider's waiting screen")

// SessionRecorder receives viewers (see package activity).
type SessionRecorder interface {
	StreamStarted(activity.Start)
	StreamEnded(viewerID, bytes int64)
}

// relayKey identifies a relay: a channel, transcoded or not.
type relayKey struct {
	channel int64
	preset  string
}

// Manager owns all relays.
type Manager struct {
	opt Options
	log *slog.Logger

	mu         sync.Mutex
	relays     map[relayKey]*relay
	used       map[int64]int // provider id -> open upstream connections
	viewers    map[int64]*viewer
	nextViewer int64
	// av holds the sound offset of each stream that has played, so a change
	// reaches connections already open (SetAVOffset).
	av map[int64]*atomic.Int64

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager returns a Manager. Call Close on shutdown.
func NewManager(opt Options) *Manager {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Linger <= 0 {
		opt.Linger = 10 * time.Second
	}
	if opt.StartTimeout <= 0 {
		opt.StartTimeout = 20 * time.Second
	}
	if opt.StallTimeout <= 0 {
		opt.StallTimeout = 15 * time.Second
	}
	if opt.ChunkSize <= 0 {
		opt.ChunkSize = 32 * 1024
	}
	if opt.BufferChunks <= 0 {
		// 16 MiB per channel: an HLS source arrives a whole segment at a
		// time (several MB at 1080p), faster than a remote viewer reads it.
		// A smaller ring lapped those viewers, who then skipped data and
		// stuttered.
		opt.BufferChunks = 512
	}
	if opt.HTTP == nil {
		opt.HTTP = NewClient()
	}
	if opt.Command == nil {
		opt.Command = func(ctx context.Context, path string, args []string) *exec.Cmd {
			return exec.CommandContext(ctx, path, args...) //nolint:gosec // FFmpeg found at start-up; args are fixed presets
		}
	}
	log := opt.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{opt: opt, log: log, relays: map[relayKey]*relay{}, used: map[int64]int{}, av: map[int64]*atomic.Int64{},
		viewers: map[int64]*viewer{}, ctx: ctx, cancel: cancel}
}

// Close stops every relay and waits for them.
func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
}

type viewer struct {
	id      int64
	v       Viewer
	relay   *relay
	started time.Time
	bytes   atomic.Int64
	kick    chan struct{}
	kicked  sync.Once
	// internal viewers are transcoders reading a channel's original relay,
	// RedZone feeds and probes.
	internal bool
	// feeds is the relay an internal viewer feeds (a transcode relay or a
	// RedZone channel's directed relay); nil for probes and real viewers.
	feeds *relay
	// recorded is set once the viewer is in the streaming log.
	recorded atomic.Bool
	// probe viewers are background checks (see Probe): they never hold a
	// relay against a real viewer who needs its provider slot.
	probe bool
}

func (vw *viewer) stop() { vw.kicked.Do(func() { close(vw.kick) }) }

// relay is one upstream connection shared by a channel's viewers.
type relay struct {
	m         *Manager
	channelID int64
	preset    string // "" for the original stream
	name      string
	ctx       context.Context
	cancel    context.CancelFunc
	started   time.Time
	bytesIn   atomic.Int64

	// probe is set on relays a background check opened: they publish no
	// events and never take a slot from another relay.
	probe bool

	// Guarded by m.mu.
	viewers   int
	probes    int // viewers that are probes
	linger    *time.Timer
	current   *Source
	holding   int64 // provider id whose slot this relay holds, 0 if none
	failovers int
	stopped   bool

	// Ring buffer, guarded by mu. Chunk seq s lives at chunks[s%len].
	mu       sync.Mutex
	chunks   [][]byte
	next     uint64 // seq of the next chunk to be written
	wake     chan struct{}
	done     bool
	err      error
	ready    chan struct{}
	gotReady bool
}

func (r *relay) key() relayKey { return relayKey{r.channelID, r.preset} }

func (r *relay) first() uint64 {
	n := uint64(len(r.chunks))
	if r.next < n {
		return 0
	}
	return r.next - n
}

func (r *relay) append(b []byte) {
	r.mu.Lock()
	r.chunks[r.next%uint64(len(r.chunks))] = b
	r.next++
	close(r.wake)
	r.wake = make(chan struct{})
	if !r.gotReady {
		r.gotReady = true
		close(r.ready)
	}
	r.mu.Unlock()
}

func (r *relay) finish(err error) {
	r.mu.Lock()
	if !r.done {
		r.done, r.err = true, err
		close(r.wake)
		if !r.gotReady {
			r.gotReady = true
			close(r.ready)
		}
	}
	r.mu.Unlock()
}

// Subscription is one viewer's handle on a relay.
type Subscription struct {
	m      *Manager
	vw     *viewer
	r      *relay
	seq    uint64
	closed sync.Once
}

// ID identifies the viewer (for the dashboard and Kick).
func (s *Subscription) ID() int64 { return s.vw.id }

// Open joins (or starts) the relay of channelID and waits until it has data,
// so callers can still answer with an error status if nothing plays.
func (m *Manager) Open(ctx context.Context, channelID int64, v Viewer) (*Subscription, error) {
	if m.ctx.Err() != nil {
		return nil, ErrStopped
	}
	m.mu.Lock()
	if v.MaxStreams > 0 && m.userStreamsLocked(v.UserID) >= v.MaxStreams {
		m.mu.Unlock()
		m.publish(events.Event{Type: events.LimitUser, Level: events.Warn,
			Message: fmt.Sprintf("%s hit their limit of %d streams", v.Username, v.MaxStreams),
			Data:    map[string]any{"user_id": v.UserID, "username": v.Username, "limit": v.MaxStreams, "channel_id": channelID}})
		return nil, ErrUserLimit
	}
	m.mu.Unlock()
	if v.Preset == transcode.Original {
		v.Preset = ""
	}
	if v.Preset != "" {
		p, ok := transcode.Get(v.Preset)
		if !ok {
			return nil, ErrUnknownPreset
		}
		if !m.opt.FFmpeg.Supports(p) {
			return nil, ErrTranscodeOff
		}
	}

	vw, err := m.join(ctx, relayKey{channelID, v.Preset}, v, nil)
	if err != nil {
		return nil, err
	}
	sub, err := m.subscribe(ctx, vw)
	if err != nil {
		return nil, err
	}
	r := vw.relay
	m.mu.Lock()
	src := r.current
	m.mu.Unlock()
	data := map[string]any{"user_id": v.UserID, "username": v.Username, "channel_id": channelID, "channel": r.name,
		"client_ip": v.ClientIP, "output": v.Output, "viewer_id": vw.id}
	if v.Preset != "" {
		data["preset"] = v.Preset
	}
	if src != nil {
		data["provider_id"], data["provider"], data["stream"] = src.ProviderID, src.ProviderName, src.StreamName
	}
	m.publish(events.Event{Type: events.StreamStarted, Message: fmt.Sprintf("%s started watching %s", v.Username, r.name), Data: data})
	if m.opt.Sessions != nil {
		vw.recorded.Store(true)
		m.opt.Sessions.StreamStarted(activity.Start{ViewerID: vw.id, UserID: v.UserID, Username: v.Username, ChannelID: channelID,
			Channel: r.name, Output: v.Output, Preset: v.Preset, ClientIP: v.ClientIP, UserAgent: v.UserAgent, At: vw.started})
	}
	return sub, nil
}

// subscribe waits until the viewer's relay has data, so callers can still
// answer with an error status if nothing plays.
func (m *Manager) subscribe(ctx context.Context, vw *viewer) (*Subscription, error) {
	r := vw.relay

	timer := time.NewTimer(m.opt.StartTimeout)
	defer timer.Stop()
	select {
	case <-r.ready:
	case <-timer.C:
	case <-ctx.Done():
	}
	r.mu.Lock()
	has, done, rerr := r.next > 0, r.done, r.err
	start := uint64(0)
	if burst := uint64(16); r.next > burst {
		start = max(r.first(), r.next-burst)
	}
	r.mu.Unlock()
	sub := &Subscription{m: m, vw: vw, r: r, seq: start}
	if !has {
		sub.Close()
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case done && rerr != nil:
			return nil, rerr
		}
		return nil, ErrUnavailable
	}
	return sub, nil
}

// join registers a viewer on the channel's relay, starting one if needed.
// feeds is the relay an internal viewer feeds (nil for a real viewer).
func (m *Manager) join(ctx context.Context, key relayKey, v Viewer, feeds *relay) (*viewer, error) {
	internal := feeds != nil
	var (
		name    string
		sources []Source
	)
	for attempt := 0; attempt < 3; attempt++ {
		m.mu.Lock()
		r := m.relays[key]
		if r == nil && sources != nil {
			if key.preset != "" && !m.transcodeSlotLocked() {
				m.mu.Unlock()
				return nil, ErrTranscodeLimit
			}
			r = m.newRelayLocked(key, name, sources, false)
		}
		if r != nil && !r.stopped {
			m.nextViewer++
			vw := &viewer{id: m.nextViewer, v: v, relay: r, started: m.opt.Now().UTC(), kick: make(chan struct{}), internal: internal, feeds: feeds}
			m.viewers[vw.id] = vw
			r.viewers++
			if r.linger != nil {
				r.linger.Stop()
				r.linger = nil
			}
			m.mu.Unlock()
			return vw, nil
		}
		m.mu.Unlock()
		if sources == nil {
			if d := m.opt.Director; d != nil && key.channel > 0 {
				n, ok, err := d.Directed(ctx, key.channel)
				if err != nil {
					return nil, err
				}
				if ok {
					// A directed channel has no sources of its own.
					name, sources = n, []Source{}
					continue
				}
			}
			var err error
			if name, sources, err = m.opt.Resolver.ChannelSources(ctx, key.channel); err != nil {
				return nil, err
			}
			if len(sources) == 0 {
				return nil, ErrNoSources
			}
		}
	}
	return nil, ErrUnavailable
}

func (m *Manager) userStreamsLocked(userID int64) int {
	n := 0
	for _, vw := range m.viewers {
		if vw.v.UserID == userID {
			n++
		}
	}
	return n
}

// transcodeSlotLocked reports whether another FFmpeg may start, stopping a
// lingering transcode without viewers to make room if needed.
func (m *Manager) transcodeSlotLocked() bool {
	limit := 0
	if m.opt.MaxTranscodes != nil {
		limit = m.opt.MaxTranscodes()
	}
	if limit <= 0 {
		return true
	}
	n := 0
	var idle *relay
	for k, r := range m.relays {
		if k.preset != "" {
			n++
			if r.viewers <= 0 {
				idle = r
			}
		}
	}
	if n < limit {
		return true
	}
	if idle != nil {
		m.stopLocked(idle)
		return true
	}
	return false
}

func (m *Manager) newRelayLocked(key relayKey, name string, sources []Source, probe bool) *relay {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &relay{m: m, channelID: key.channel, preset: key.preset, name: name, ctx: ctx, cancel: cancel, started: m.opt.Now().UTC(), probe: probe,
		chunks: make([][]byte, m.opt.BufferChunks), wake: make(chan struct{}), ready: make(chan struct{})}
	m.relays[key] = r
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		var err error
		switch {
		case key.preset != "":
			err = r.runTranscode(sources)
		case len(sources) == 0 && m.opt.Director != nil:
			err = r.runDirected()
		default:
			err = r.run(sources)
		}
		r.finish(err)
		m.mu.Lock()
		m.releaseLocked(r)
		r.stopped = true
		if m.relays[key] == r {
			delete(m.relays, key)
		}
		m.mu.Unlock()
		cancel()
	}()
	return r
}

// stopLocked ends a relay; its goroutine cleans up.
func (m *Manager) stopLocked(r *relay) {
	r.stopped = true
	if k := r.key(); m.relays[k] == r {
		delete(m.relays, k)
	}
	m.releaseLocked(r)
	r.cancel()
}

func (m *Manager) releaseLocked(r *relay) {
	if r.holding != 0 {
		m.used[r.holding]--
		if m.used[r.holding] <= 0 {
			delete(m.used, r.holding)
		}
		r.holding = 0
	}
}

// acquire picks the first source from start (wrapping) whose provider has a
// free connection, taking a slot. When all are full it frees a slot held by
// a lingering relay without viewers, if there is one.
func (m *Manager) acquire(r *relay, sources []Source, start int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.stopped {
		return -1, ErrStopped
	}
	free := func(s Source) bool { return s.MaxConnections == 0 || m.used[s.ProviderID] < s.MaxConnections }
	take := func(j int) int {
		s := sources[j]
		m.used[s.ProviderID]++
		r.holding = s.ProviderID
		r.current = &s
		return j
	}
	for i := range sources {
		if j := (start + i) % len(sources); free(sources[j]) {
			return take(j), nil
		}
	}
	if r.viewers == r.probes {
		// Only background checks want this relay: they never push anyone out.
		return -1, ErrProviderLimit
	}
	for i := range sources {
		j := (start + i) % len(sources)
		for _, o := range m.relays {
			// Lingering relays, and relays only background checks read, give way.
			if o != r && o.viewers == o.probes && o.holding == sources[j].ProviderID {
				m.stopLocked(o)
				if free(sources[j]) {
					return take(j), nil
				}
			}
		}
	}
	return -1, ErrProviderLimit
}

// healthyAfter is how long an upstream must play before a later drop counts
// as a fresh problem rather than part of a failing streak.
const healthyAfter = 30 * time.Second

// run feeds the relay until it is stopped or every source has failed twice
// in a row.
func (r *relay) run(sources []Source) error {
	m := r.m
	idx, failures := 0, 0
	var lastErr error
	// slated: streams that showed a waiting screen, and when.
	slated := map[int64]time.Time{}
	eligible := func(s Source) bool {
		t, ok := slated[s.StreamID]
		return !ok || m.opt.Now().Sub(t) >= SlateRetry
	}
	for {
		if r.ctx.Err() != nil {
			return ErrStopped
		}
		if failures >= 2*len(sources) {
			if !r.probe {
				m.publish(events.Event{Type: events.StreamFailed, Level: events.Error,
					Message: fmt.Sprintf("%s: no stream could be played", r.name),
					Data:    map[string]any{"channel_id": r.channelID, "channel": r.name, "error": errString(lastErr)}})
			}
			if lastErr == nil {
				lastErr = ErrUnavailable
			}
			return fmt.Errorf("%w: %w", ErrUnavailable, lastErr)
		}
		if !eligible(sources[idx]) {
			for i := 1; i < len(sources); i++ {
				if k := (idx + i) % len(sources); eligible(sources[k]) {
					idx = k
					break
				}
			}
		}
		j, err := m.acquire(r, sources, idx)
		if err != nil {
			if errors.Is(err, ErrProviderLimit) && !r.probe {
				m.publish(events.Event{Type: events.LimitProvider, Level: events.Warn,
					Message: fmt.Sprintf("%s: every provider is at its connection limit", r.name),
					Data:    map[string]any{"channel_id": r.channelID, "channel": r.name}})
			}
			return err
		}
		src := sources[j]
		began := m.opt.Now()
		body, err := m.openUpstream(r.ctx, src)
		var p pumped
		if err == nil {
			// Leave a waiting screen only for a stream that might not show one.
			leave := func() bool {
				for _, o := range sources {
					if o.StreamID != src.StreamID && eligible(o) {
						return true
					}
				}
				return false
			}
			p, err = r.pump(body, src.StreamID, m.avOffset(src.StreamID, src.AVOffsetMs), leave)
		}
		m.mu.Lock()
		m.releaseLocked(r)
		m.mu.Unlock()
		ended := m.opt.Now()
		att := health.Attempt{StreamID: src.StreamID, At: ended}
		if p.n > 0 {
			att.Startup, att.Played = p.first.Sub(began), ended.Sub(p.first)
		}
		if r.ctx.Err() != nil {
			att.End = health.Stopped
			m.record(att)
			return ErrStopped
		}
		if p.slate {
			// Not the stream's failure: it plays, just not the game yet.
			att.End = health.Stopped
			m.record(att)
			slated[src.StreamID] = ended
			idx = (j + 1) % len(sources)
			m.log.Info("stream shows a waiting screen; trying another", "channel_id", r.channelID, "stream_id", src.StreamID,
				"provider_id", src.ProviderID)
			if !r.probe {
				next := sources[idx]
				m.publish(events.Event{Type: events.StreamFailover, Level: events.Info,
					Message: fmt.Sprintf("%s: %s shows a waiting screen, trying %s", r.name, src.StreamName, next.StreamName),
					Data: map[string]any{"channel_id": r.channelID, "channel": r.name, "from_provider": src.ProviderName,
						"from_stream": src.StreamName, "to_provider": next.ProviderName, "to_stream": next.StreamName,
						"error": errSlate.Error(), "waiting_screen": true}})
			}
			continue
		}
		switch {
		case p.n == 0:
			att.End = health.Failed
		case p.stalled:
			att.End = health.Stall
		default:
			att.End = health.Drop
		}
		lastErr = err
		if p.n > 0 && ended.Sub(began) >= healthyAfter {
			// It played for a while: reconnect to the same stream first.
			att.Reconnect = true
			m.record(att)
			failures = 0
			m.log.Info("stream upstream ended; reconnecting", "channel_id", r.channelID, "provider_id", src.ProviderID, "err", errString(err))
			continue
		}
		m.record(att)
		failures++
		idx = (j + 1) % len(sources)
		m.log.Warn("stream upstream failed", "channel_id", r.channelID, "stream_id", src.StreamID, "provider_id", src.ProviderID, "err", errString(err))
		if len(sources) > 1 && !r.probe {
			m.mu.Lock()
			r.failovers++
			m.mu.Unlock()
			next := sources[idx]
			m.publish(events.Event{Type: events.StreamFailover, Level: events.Warn,
				Message: fmt.Sprintf("%s: %s failed, trying %s", r.name, src.ProviderName, next.ProviderName),
				Data: map[string]any{"channel_id": r.channelID, "channel": r.name, "from_provider": src.ProviderName,
					"from_stream": src.StreamName, "to_provider": next.ProviderName, "to_stream": next.StreamName, "error": errString(err)}})
		}
	}
}

// avOffset returns the live sound offset of a stream, starting from what
// its source says (the stored setting), so a later SetAVOffset reaches the
// connection being opened. With no offset the shifter only passes packets on.
func (m *Manager) avOffset(streamID int64, ms int) *atomic.Int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.av[streamID]
	if v == nil {
		v = &atomic.Int64{}
		m.av[streamID] = v
	}
	v.Store(int64(ms))
	return v
}

// SetAVOffset changes a stream's sound offset (milliseconds) for
// connections open now; the stored setting covers new ones.
func (m *Manager) SetAVOffset(streamID int64, ms int) {
	m.mu.Lock()
	v := m.av[streamID]
	if v == nil {
		v = &atomic.Int64{}
		m.av[streamID] = v
	}
	m.mu.Unlock()
	v.Store(int64(ms))
}

func (m *Manager) record(a health.Attempt) {
	if m.opt.Health != nil {
		m.opt.Health.Record(a)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// pumped is what one upstream connection delivered.
type pumped struct {
	n       int64
	first   time.Time // when the first byte arrived
	stalled bool      // closed by the stall timer
	slate   bool      // left because it showed a waiting screen
}

// pump copies upstream into the ring until it ends, stalls or is stopped,
// or shows a waiting screen while leave says another stream may not.
// A non-nil av shifts the stream's sound against its picture.
func (r *relay) pump(body io.ReadCloser, streamID int64, av *atomic.Int64, leave func() bool) (pumped, error) {
	var (
		p       pumped
		stalled atomic.Bool
		meter   Meter
		watch   SlateWatch
		shift   *avsync.Shifter
	)
	if av != nil {
		shift = avsync.New(av)
	}
	if r.m.opt.Pictures != nil && streamID > 0 {
		meter = r.m.opt.Pictures.Meter(streamID)
	}
	if r.m.opt.Slates != nil && streamID > 0 {
		watch = r.m.opt.Slates.Watch(streamID)
	}
	defer func() {
		if watch != nil {
			watch.Close()
		}
	}()
	defer func() {
		if meter != nil {
			meter.Finish()
		}
	}()
	stall := time.AfterFunc(r.m.opt.StallTimeout, func() { stalled.Store(true); _ = body.Close() })
	defer stall.Stop()
	defer func() { _ = body.Close() }()
	stop := context.AfterFunc(r.ctx, func() { _ = body.Close() })
	defer stop()
	for {
		buf := make([]byte, r.m.opt.ChunkSize)
		n, err := io.ReadAtLeast(body, buf, min(4096, len(buf)))
		if n > 0 {
			stall.Reset(r.m.opt.StallTimeout)
			if p.n == 0 {
				p.first = r.m.opt.Now()
			}
			p.n += int64(n)
			r.bytesIn.Add(int64(n))
			out := buf[:n]
			if shift != nil {
				out = shift.Process(out)
			}
			if meter != nil {
				_, _ = meter.Write(buf[:n])
				if meter.Done() {
					meter.Finish()
					meter = nil
				}
			}
			if len(out) > 0 {
				r.append(out)
			}
			if watch != nil {
				_, _ = watch.Write(buf[:n])
				if watch.Waiting() && leave != nil && leave() {
					p.slate = true
					return p, errSlate
				}
			}
		}
		if err != nil {
			p.stalled = stalled.Load()
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return p, errors.New("upstream ended")
			}
			return p, err
		}
	}
}

// Copy writes the stream to w until the client goes away, the viewer is
// kicked or the relay ends. flush is called whenever the viewer has caught up.
func (s *Subscription) Copy(ctx context.Context, w io.Writer, flush func() error) error {
	r := s.r
	for {
		r.mu.Lock()
		if f := r.first(); s.seq < f {
			s.seq = f // too slow: skip ahead rather than hold the relay back
		}
		if s.seq < r.next {
			chunk := r.chunks[s.seq%uint64(len(r.chunks))]
			r.mu.Unlock()
			s.seq++
			n, err := w.Write(chunk)
			s.vw.bytes.Add(int64(n))
			if err != nil {
				return err
			}
			continue
		}
		if r.done {
			err := r.err
			r.mu.Unlock()
			if err == nil {
				err = ErrStopped
			}
			return err
		}
		wake := r.wake
		r.mu.Unlock()
		if flush != nil {
			if err := flush(); err != nil {
				return err
			}
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		case <-s.vw.kick:
			return ErrStopped
		}
	}
}

// Close leaves the relay. The last viewer starts the linger timer.
func (s *Subscription) Close() {
	s.closed.Do(func() {
		m, r := s.m, s.r
		m.mu.Lock()
		delete(m.viewers, s.vw.id)
		r.viewers--
		if s.vw.probe {
			r.probes--
		}
		if r.viewers <= 0 && r.probe && !r.stopped {
			// A check's own relay ends with the check: no linger.
			m.stopLocked(r)
		} else if r.viewers <= 0 && !r.stopped {
			r.linger = time.AfterFunc(m.opt.Linger, func() {
				m.mu.Lock()
				if r.viewers <= 0 && !r.stopped {
					m.stopLocked(r)
				}
				m.mu.Unlock()
			})
		}
		m.mu.Unlock()
		if s.vw.recorded.Load() && m.opt.Sessions != nil {
			m.opt.Sessions.StreamEnded(s.vw.id, s.vw.bytes.Load())
		}
		if s.vw.bytes.Load() > 0 && !s.vw.internal {
			v := s.vw.v
			m.publish(events.Event{Type: events.StreamStopped,
				Message: fmt.Sprintf("%s stopped watching %s", v.Username, r.name),
				Data: map[string]any{"user_id": v.UserID, "username": v.Username, "channel_id": r.channelID, "channel": r.name,
					"viewer_id": s.vw.id, "seconds": int(m.opt.Now().Sub(s.vw.started).Seconds()), "bytes": s.vw.bytes.Load()}})
		}
	})
}

// Kick disconnects one viewer. It reports whether the viewer existed.
func (m *Manager) Kick(viewerID int64) bool {
	m.mu.Lock()
	vw := m.viewers[viewerID]
	m.mu.Unlock()
	if vw == nil {
		return false
	}
	vw.stop()
	return true
}

// KickUser disconnects every stream of a user (after they are disabled,
// deleted or their output URLs are revoked).
func (m *Manager) KickUser(userID int64) {
	m.mu.Lock()
	var list []*viewer
	for _, vw := range m.viewers {
		if vw.v.UserID == userID {
			list = append(list, vw)
		}
	}
	m.mu.Unlock()
	for _, vw := range list {
		vw.stop()
	}
}

func (m *Manager) publish(e events.Event) { m.opt.Events.Publish(e) }

// ActiveViewer is one connected client.
type ActiveViewer struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	ClientIP  string `json:"client_ip"`
	UserAgent string `json:"user_agent"`
	// Device is a readable label from the User-Agent ("Chrome on Windows").
	Device    string    `json:"device"`
	Output    string    `json:"output"`
	StartedAt time.Time `json:"started_at"`
	BytesOut  int64     `json:"bytes_out"`
}

// FedRelay is another relay this one feeds: a transcode of the same
// channel or a RedZone channel showing it. Its viewers watch this stream too.
type FedRelay struct {
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	Preset      string `json:"preset"`
	// RedZone: a RedZone channel shows this one now.
	RedZone bool `json:"redzone"`
}

// ActiveStream is one relay.
type ActiveStream struct {
	ChannelID    int64     `json:"channel_id"`
	ChannelName  string    `json:"channel_name"`
	Preset       string    `json:"preset"`
	StreamID     int64     `json:"stream_id"`
	StreamName   string    `json:"stream_name"`
	ProviderID   int64     `json:"provider_id"`
	ProviderName string    `json:"provider_name"`
	StartedAt    time.Time `json:"started_at"`
	BytesIn      int64     `json:"bytes_in"`
	Failovers    int       `json:"failovers"`
	Lingering    bool      `json:"lingering"`
	// Checking: a background check (wrong-game detection) reads it.
	Checking bool `json:"checking"`
	// Checks names the background checks reading it ("wrong-game check").
	Checks  []string       `json:"checks"`
	Feeds   []FedRelay     `json:"feeds"`
	Viewers []ActiveViewer `json:"viewers"`
}

// Snapshot lists active relays and their viewers, and the open upstream
// connections per provider.
func (m *Manager) Snapshot() ([]ActiveStream, map[int64]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	byRelay := map[*relay][]ActiveViewer{}
	checks := map[*relay][]string{}
	feeds := map[*relay][]FedRelay{}
	ids := make([]int64, 0, len(m.viewers))
	for id := range m.viewers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		vw := m.viewers[id]
		switch {
		case vw.probe:
			if !slices.Contains(checks[vw.relay], vw.v.Username) {
				checks[vw.relay] = append(checks[vw.relay], vw.v.Username)
			}
		case vw.feeds != nil:
			f := FedRelay{ChannelID: vw.feeds.channelID, ChannelName: vw.feeds.name, Preset: vw.feeds.preset, RedZone: vw.feeds.preset == "" && vw.v.Output == directedViewer.Output}
			if !slices.Contains(feeds[vw.relay], f) {
				feeds[vw.relay] = append(feeds[vw.relay], f)
			}
		case vw.internal:
		default:
			byRelay[vw.relay] = append(byRelay[vw.relay], ActiveViewer{ID: vw.id, UserID: vw.v.UserID, Username: vw.v.Username,
				ClientIP: vw.v.ClientIP, UserAgent: vw.v.UserAgent, Device: activity.ParseDevice(vw.v.UserAgent).Label,
				Output: vw.v.Output, StartedAt: vw.started, BytesOut: vw.bytes.Load()})
		}
	}
	out := []ActiveStream{}
	for _, r := range m.relays {
		a := ActiveStream{ChannelID: r.channelID, ChannelName: r.name, Preset: r.preset, StartedAt: r.started, BytesIn: r.bytesIn.Load(),
			Failovers: r.failovers, Lingering: r.viewers-r.probes <= 0, Checking: r.probes > 0, Viewers: byRelay[r],
			Checks: checks[r], Feeds: feeds[r]}
		if a.Viewers == nil {
			a.Viewers = []ActiveViewer{}
		}
		if a.Checks == nil {
			a.Checks = []string{}
		}
		if a.Feeds == nil {
			a.Feeds = []FedRelay{}
		}
		if c := r.current; c != nil {
			a.StreamID, a.StreamName, a.ProviderID, a.ProviderName = c.StreamID, c.StreamName, c.ProviderID, c.ProviderName
		}
		out = append(out, a)
	}
	used := make(map[int64]int, len(m.used))
	for k, v := range m.used {
		used[k] = v
	}
	return out, used
}

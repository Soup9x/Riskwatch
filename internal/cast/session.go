package cast

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

// Source is the stream a cast plays: a viewer of the shared proxy.
type Source interface {
	// Copy writes the stream to w until ctx ends or the stream stops.
	Copy(ctx context.Context, w io.Writer, flush func() error) error
	Close()
}

// StartFunc opens a cast's stream when the TV first asks for it.
type StartFunc func(ctx context.Context) (Source, error)

// Options configure a Manager. Zero values get defaults.
type Options struct {
	// Target is the shortest HLS segment.
	Target time.Duration
	// Keep is how many segments stay in memory; the playlist lists all
	// but the oldest two (a TV may still be fetching those).
	Keep int
	// StartWithin drops a cast the TV never opened.
	StartWithin time.Duration
	// Idle stops a cast the TV stopped asking for.
	Idle time.Duration
	// PerUser caps a user's casts; a new one ends the oldest.
	PerUser int
	Now     func() time.Time
}

// Manager holds the casts in progress. They live in memory only: casting
// is live, so a restart simply ends them.
type Manager struct {
	opt    Options
	mu     sync.Mutex
	byTok  map[string]*Session
	byID   map[int64]*Session
	nextID int64
}

// NewManager returns a Manager.
func NewManager(opt Options) *Manager {
	if opt.Target <= 0 {
		opt.Target = 3 * time.Second
	}
	if opt.Keep <= 0 {
		opt.Keep = 8
	}
	if opt.StartWithin <= 0 {
		opt.StartWithin = 10 * time.Minute
	}
	if opt.Idle <= 0 {
		opt.Idle = 45 * time.Second
	}
	if opt.PerUser <= 0 {
		opt.PerUser = 2
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	return &Manager{opt: opt, byTok: map[string]*Session{}, byID: map[int64]*Session{}}
}

// Errors from playlist and segment requests.
var (
	ErrEnded    = errors.New("the cast has ended")
	ErrNotReady = errors.New("the stream has not started yet")
	ErrGone     = errors.New("segment is no longer available")
)

// Session is one cast: a secret token, the stream it plays and the
// segments cut so far.
type Session struct {
	ID     int64
	UserID int64
	Token  string
	Label  string

	m     *Manager
	start StartFunc

	mu       sync.Mutex
	state    string // pending | starting | running | ended
	err      error
	segs     []Segment
	changed  chan struct{} // closed and replaced whenever segs or state change
	timer    *time.Timer
	cancel   context.CancelFunc
	created  time.Time
	lastSeen time.Time
	// device names the TV the server told to play this cast, and onStop
	// tells that TV to stop when the cast ends.
	device string
	onStop func()
	// target is the playlist's EXT-X-TARGETDURATION, fixed once the first
	// playlist is served and only ever raised: Safari stalls a live stream
	// whose target duration moves between reloads.
	target int
}

// Create registers a cast for a user. Its stream opens on the first
// playlist request; until then it costs nothing.
func (m *Manager) Create(userID int64, label string, start StartFunc) (*Session, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	now := m.opt.Now()
	s := &Session{UserID: userID, Token: hex.EncodeToString(b), Label: label, m: m, start: start,
		state: "pending", changed: make(chan struct{}), created: now, lastSeen: now}
	var drop []*Session
	m.mu.Lock()
	m.nextID++
	s.ID = m.nextID
	m.byTok[s.Token], m.byID[s.ID] = s, s
	var mine []*Session
	for _, o := range m.byID {
		if o.UserID == userID && o != s {
			mine = append(mine, o)
		}
	}
	for len(mine) >= m.opt.PerUser {
		// The oldest cast goes, but one nobody opened yet goes first (a
		// browser may prepare an AirPlay URL it never uses).
		old := 0
		for i, o := range mine {
			if p, q := o.State() == "pending", mine[old].State() == "pending"; p != q {
				if p {
					old = i
				}
			} else if o.ID < mine[old].ID {
				old = i
			}
		}
		drop = append(drop, mine[old])
		mine = append(mine[:old], mine[old+1:]...)
	}
	m.mu.Unlock()
	for _, o := range drop {
		o.Stop()
	}
	s.mu.Lock()
	s.timer = time.AfterFunc(m.opt.StartWithin, s.expire)
	s.mu.Unlock()
	return s, nil
}

// Get finds a cast by its token.
func (m *Manager) Get(token string) *Session {
	if len(token) != 32 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byTok[token]
}

// Find returns a user's cast by id, or nil (ended casts are gone).
func (m *Manager) Find(userID, id int64) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.byID[id]; s != nil && s.UserID == userID {
		return s
	}
	return nil
}

// Stop ends a user's cast by id. It reports whether one was found.
func (m *Manager) Stop(userID, id int64) bool {
	m.mu.Lock()
	s := m.byID[id]
	m.mu.Unlock()
	if s == nil || s.UserID != userID {
		return false
	}
	s.Stop()
	return true
}

// StopUser ends every cast of a user (their output URLs were revoked, or
// they were disabled or deleted).
func (m *Manager) StopUser(userID int64) {
	m.mu.Lock()
	var list []*Session
	for _, s := range m.byID {
		if s.UserID == userID {
			list = append(list, s)
		}
	}
	m.mu.Unlock()
	for _, s := range list {
		s.Stop()
	}
}

// Count is how many casts are registered (tests, dashboard).
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.byID)
}

func (m *Manager) remove(s *Session) {
	m.mu.Lock()
	if m.byID[s.ID] == s {
		delete(m.byID, s.ID)
		delete(m.byTok, s.Token)
	}
	m.mu.Unlock()
}

// Stop ends the cast and releases its stream.
func (s *Session) Stop() {
	s.mu.Lock()
	s.endLocked(ErrEnded)
	s.segs = nil // free the memory at once
	if s.timer != nil {
		s.timer.Stop()
	}
	onStop := s.onStop
	s.onStop = nil
	s.mu.Unlock()
	s.m.remove(s)
	if onStop != nil {
		go onStop()
	}
}

// SetDevice records the TV the server told to play this cast; onStop runs
// once (in its own goroutine) when the cast is stopped.
func (s *Session) SetDevice(name string, onStop func()) {
	s.mu.Lock()
	s.device, s.onStop = name, onStop
	s.mu.Unlock()
}

// Device is the name of the TV the server cast to, or "".
func (s *Session) Device() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.device
}

func (s *Session) endLocked(err error) {
	if s.state == "ended" {
		return
	}
	s.state, s.err = "ended", err
	if s.cancel != nil {
		s.cancel()
	}
	close(s.changed)
	s.changed = make(chan struct{})
}

// expire runs from the timer: a cast never opened, or no longer watched.
func (s *Session) expire() {
	s.mu.Lock()
	idle := s.m.opt.Now().Sub(s.lastSeen)
	limit := s.m.opt.Idle
	if s.state == "pending" {
		limit = s.m.opt.StartWithin
	}
	if s.state != "ended" && idle < limit {
		s.timer.Reset(limit - idle)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.Stop()
}

// touch records a request from the TV.
func (s *Session) touch() {
	s.mu.Lock()
	s.lastSeen = s.m.opt.Now()
	s.mu.Unlock()
}

// ensure opens the stream on the first request. A failed open leaves the
// cast pending, so the TV's retry tries again.
func (s *Session) ensure() error {
	s.mu.Lock()
	switch s.state {
	case "ended":
		s.mu.Unlock()
		return ErrEnded
	case "running", "starting":
		s.mu.Unlock()
		return nil
	}
	s.state = "starting"
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.mu.Unlock()

	src, err := s.start(ctx)
	s.mu.Lock()
	if s.state == "ended" {
		s.mu.Unlock()
		if src != nil {
			src.Close()
		}
		cancel()
		return ErrEnded
	}
	if err != nil {
		s.state = "pending"
		s.cancel = nil
		close(s.changed)
		s.changed = make(chan struct{})
		s.mu.Unlock()
		cancel()
		return err
	}
	s.state = "running"
	s.timer.Reset(s.m.opt.Idle)
	s.mu.Unlock()

	seg := NewSegmenter(SegmenterOptions{Target: s.m.opt.Target, Now: s.m.opt.Now, OnSegment: s.add})
	go func() {
		defer src.Close()
		err := src.Copy(ctx, seg, nil)
		seg.Flush()
		if ctx.Err() == nil {
			s.mu.Lock()
			s.endLocked(fmt.Errorf("stream stopped: %w", err))
			s.mu.Unlock()
		}
	}()
	return nil
}

func (s *Session) add(seg Segment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == "ended" {
		return
	}
	s.segs = append(s.segs, seg)
	if over := len(s.segs) - s.m.opt.Keep; over > 0 {
		s.segs = append(s.segs[:0:0], s.segs[over:]...)
	}
	close(s.changed)
	s.changed = make(chan struct{})
}

// minReady is how many segments a new cast waits for before answering its
// first playlist request: players start a few segments from the live edge.
const minReady = 2

// Playlist opens the stream if needed and returns the live HLS media
// playlist, waiting (until ctx ends) for the first segments. segURL names a
// segment by its sequence number.
func (s *Session) Playlist(ctx context.Context, segURL func(seq int64) string) (string, error) {
	s.touch()
	if err := s.ensure(); err != nil && !errors.Is(err, ErrEnded) {
		return "", err
	}
	for {
		s.mu.Lock()
		state, n, ch, err := s.state, len(s.segs), s.changed, s.err
		if n >= minReady || (state == "ended" && n > 0) {
			out := s.renderLocked(segURL)
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
		if state == "pending" {
			return "", ErrNotReady
		}
		if state == "ended" {
			if err == nil {
				err = ErrEnded
			}
			return "", err
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return "", ErrNotReady
		}
	}
}

func (s *Session) renderLocked(segURL func(seq int64) string) string {
	list := s.segs
	// The oldest segments stay fetchable but leave the playlist first, so
	// a TV that is a little behind never asks for one that just went away.
	if hide := len(list) - (s.m.opt.Keep - 2); hide > 0 && len(list)-hide >= minReady {
		list = list[hide:]
	}
	// Segments are cut at the first keyframe after Target, so most last up
	// to Target plus one keyframe interval: start at twice Target so a
	// longer segment rarely raises it.
	if s.target == 0 {
		s.target = int(math.Ceil(2 * s.m.opt.Target.Seconds()))
	}
	for _, g := range s.segs {
		if t := int(math.Ceil(g.Duration.Seconds())); t > s.target {
			s.target = t
		}
	}
	target := s.target
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", target)
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n", list[0].Seq)
	for _, g := range list {
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n%s\n", g.Duration.Seconds(), segURL(g.Seq))
	}
	if s.state == "ended" {
		b.WriteString("#EXT-X-ENDLIST\n")
	}
	return b.String()
}

// Segment returns a segment's bytes.
func (s *Session) Segment(seq int64) ([]byte, error) {
	s.touch()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.segs {
		if g.Seq == seq {
			return g.Data, nil
		}
	}
	if s.state == "ended" {
		return nil, ErrEnded
	}
	return nil, ErrGone
}

// State reports the cast's state: pending (the TV hasn't asked yet),
// starting, running or ended.
func (s *Session) State() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

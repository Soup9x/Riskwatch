// Package events is an in-process bus for things worth telling an admin
// about: streams starting and stopping, limits being hit, failovers, sync
// results and sign-in problems. The dashboard shows the most recent ones and
// M7 notifications will subscribe to it. Nothing is persisted.
package events

import (
	"sync"
	"time"
)

// Event types.
const (
	StreamStarted     = "stream.started"
	StreamStopped     = "stream.stopped"
	StreamFailover    = "stream.failover"
	StreamFailed      = "stream.failed"
	LimitProvider     = "limit.provider"
	LimitUser         = "limit.user"
	ProviderRefreshed = "provider.refreshed"
	GuideRefreshed    = "guide.refreshed"
	SportsRefreshed   = "sports.refreshed"
	LoginFailed       = "auth.login_failed"
	LoginRateLimited  = "auth.rate_limited"
	UserCreated       = "user.created"
	UpdateRequested   = "system.update_requested"
)

// Levels.
const (
	Info  = "info"
	Warn  = "warn"
	Error = "error"
)

// Event is one occurrence. Message is human readable; Data carries the
// details a notifier may format differently. Never put secrets or URLs in it.
type Event struct {
	ID      int64          `json:"id"`
	Type    string         `json:"type"`
	Level   string         `json:"level"`
	Time    time.Time      `json:"time"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
	// Personal events (one user's game reminder) go to subscribers but are
	// not kept in the recent list the admin dashboard shows.
	Personal bool `json:"-"`
}

// Bus fans events out to subscribers and keeps the most recent ones. The
// zero value is not usable; call New. A nil *Bus ignores everything, so
// packages can publish without checking.
type Bus struct {
	mu     sync.Mutex
	now    func() time.Time
	seq    int64
	recent []Event // ring, oldest first once full
	start  int
	keep   int
	subs   map[int]func(Event)
	nextID int
}

// New returns a bus that remembers the last keep events.
func New(keep int, now func() time.Time) *Bus {
	if now == nil {
		now = time.Now
	}
	if keep <= 0 {
		keep = 200
	}
	return &Bus{now: now, keep: keep, subs: map[int]func(Event){}}
}

// Publish records e and calls every subscriber synchronously. Subscribers
// must return quickly (hand slow work to a goroutine).
func (b *Bus) Publish(e Event) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.seq++
	e.ID = b.seq
	if e.Time.IsZero() {
		e.Time = b.now().UTC()
	}
	if e.Level == "" {
		e.Level = Info
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	switch {
	case e.Personal:
	case len(b.recent) < b.keep:
		b.recent = append(b.recent, e)
	default:
		b.recent[b.start] = e
		b.start = (b.start + 1) % b.keep
	}
	subs := make([]func(Event), 0, len(b.subs))
	for _, fn := range b.subs {
		subs = append(subs, fn)
	}
	b.mu.Unlock()
	for _, fn := range subs {
		fn(e)
	}
}

// Subscribe registers fn for every future event and returns a function that
// removes it.
func (b *Bus) Subscribe(fn func(Event)) (unsubscribe func()) {
	if b == nil {
		return func() {}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	b.subs[id] = fn
	return func() {
		b.mu.Lock()
		delete(b.subs, id)
		b.mu.Unlock()
	}
}

// Recent returns up to limit of the latest events, newest first.
func (b *Bus) Recent(limit int) []Event {
	out := []Event{}
	if b == nil {
		return out
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.recent)
	if limit <= 0 || limit > n {
		limit = n
	}
	for i := 0; i < limit; i++ {
		out = append(out, b.recent[(b.start+n-1-i)%n])
	}
	return out
}

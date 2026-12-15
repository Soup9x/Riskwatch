package auth

import (
	"sync"
	"time"
)

// Limiter counts failures per key (a client IP or a username) in fixed
// windows. Once a key has Max failures in its window it is blocked until the
// window ends. It is in memory: a restart clears it, which is acceptable for
// a single-process server.
type Limiter struct {
	Max    int
	Window time.Duration

	mu   sync.Mutex
	now  func() time.Time
	hits map[string]*window
}

type window struct {
	count int
	reset time.Time
}

// NewLimiter returns a limiter allowing max failures per window.
func NewLimiter(maxFailures int, win time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{Max: maxFailures, Window: win, now: now, hits: map[string]*window{}}
}

// Blocked reports whether key is blocked and for how long.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.hits[key]
	now := l.now()
	if w == nil || !now.Before(w.reset) {
		return false, 0
	}
	if w.count >= l.Max {
		return true, w.reset.Sub(now)
	}
	return false, 0
}

// Fail records a failure for key and reports whether it is now blocked.
func (l *Limiter) Fail(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.hits[key]
	if w == nil || !now.Before(w.reset) {
		if len(l.hits) > 10_000 {
			l.sweep(now)
		}
		w = &window{reset: now.Add(l.Window)}
		l.hits[key] = w
	}
	w.count++
	return w.count >= l.Max
}

// Reset forgets key's failures (after a successful sign-in).
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}

func (l *Limiter) sweep(now time.Time) {
	for k, w := range l.hits {
		if !now.Before(w.reset) {
			delete(l.hits, k)
		}
	}
}

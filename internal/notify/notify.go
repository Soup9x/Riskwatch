// Package notify sends admin notifications (Discord, ntfy, Gotify, generic
// webhooks) for events published on the in-process bus. Each destination
// picks the topics it wants; identical notifications are sent once per dedup
// window and each destination is rate limited, with suppressed ones
// summarised instead of dropped silently. Delivery never blocks publishers.
package notify

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/webpush"
)

// Options configure a Service.
type Options struct {
	DB     *sql.DB
	Box    *secrets.Box
	Logger *slog.Logger
	Now    func() time.Time
	// Client overrides the HTTP client (tests).
	Client *http.Client
	// PushSubject is the contact URL sent to push services with Web Push
	// messages (VAPID "sub"). Default: the project's page.
	PushSubject string
	// RetryDelay is the wait before the one retry of a failed send when the
	// service gave no Retry-After. Default 5 s.
	RetryDelay time.Duration
}

// Service owns the destination store and the delivery pipeline.
type Service struct {
	Store *Store

	log    *slog.Logger
	now    func() time.Time
	client *http.Client
	retry  time.Duration
	// push signs Web Push messages; nil without RISKWATCH_SECRET_KEY.
	push *webpush.VAPID

	in     chan events.Event
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	dirty   bool
	dests   []withConfig
	workers map[int64]*worker
	seen    map[string]time.Time // dedup key -> last sent
}

// worker delivers to one destination in order, rate limited.
type worker struct {
	dest       withConfig
	q          chan Message
	tokens     float64
	refilledAt time.Time
	suppressed int
	stop       context.CancelFunc
}

const (
	inboxSize  = 512
	queueSize  = 64
	sendTimout = 15 * time.Second
	maxRetry   = 30 * time.Second
)

// New returns a service. Call Start to subscribe it to a bus and Close to
// stop it.
func New(opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	client := opts.Client
	if client == nil {
		client = newClient()
	}
	retry := opts.RetryDelay
	if retry <= 0 {
		retry = 5 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{Store: NewStore(opts.DB, opts.Box, now), log: log, now: now, client: client, retry: retry,
		in: make(chan events.Event, inboxSize), ctx: ctx, cancel: cancel, dirty: true,
		workers: map[int64]*worker{}, seen: map[string]time.Time{}}
	s.Store.onChange = s.markDirty
	if opts.Box.HasKey() {
		subject := opts.PushSubject
		if subject == "" {
			subject = DefaultPushSubject
		}
		// The key is derived from the secret key, so it never needs storing
		// and browsers stay subscribed across restarts.
		if v, err := webpush.NewVAPID([]byte(opts.Box.MAC("riskwatch/v1/webpush-vapid")), subject); err == nil {
			s.push = v
		} else {
			log.Error("web push key", "err", err)
		}
	}
	return s
}

// DefaultPushSubject is the VAPID contact sent to push services.
const DefaultPushSubject = "https://github.com/Soup9x/Riskwatch"

// PushKey is the public key browsers subscribe with, or "" when push is off
// (no RISKWATCH_SECRET_KEY).
func (s *Service) PushKey() string {
	if s.push == nil {
		return ""
	}
	return s.push.PublicKey()
}

func newClient() *http.Client {
	return &http.Client{
		Timeout: sendTimout,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: sendTimout,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       90 * time.Second,
		},
		// A redirect is reported as an error status instead of being
		// followed with a changed method.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Service) markDirty() {
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
}

// Start subscribes to bus and starts the dispatcher. It returns a function
// that unsubscribes.
func (s *Service) Start(bus *events.Bus) (unsubscribe func()) {
	s.wg.Add(1)
	go s.dispatch()
	return bus.Subscribe(s.Handle)
}

// Handle queues an event without blocking. When the inbox is full (a burst
// far beyond any rate limit) the event is dropped and logged.
func (s *Service) Handle(e events.Event) {
	select {
	case s.in <- e:
	default:
		s.log.Warn("notification inbox full; event dropped", "type", e.Type)
	}
}

// Close stops delivery. Queued notifications are abandoned.
func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *Service) dispatch() {
	defer s.wg.Done()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			s.mu.Lock()
			for id, w := range s.workers {
				w.stop()
				delete(s.workers, id)
			}
			s.mu.Unlock()
			return
		case e := <-s.in:
			s.route(e)
		case <-tick.C:
			s.housekeep()
		}
	}
}

// reload refreshes destinations and workers when the store changed.
func (s *Service) reload() {
	s.mu.Lock()
	dirty := s.dirty
	s.dirty = false
	s.mu.Unlock()
	if !dirty {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	dests, bad, err := s.Store.loadEnabled(ctx)
	if err != nil {
		s.log.Error("load notification destinations", "err", err)
		s.markDirty()
		return
	}
	for id, err := range bad {
		s.log.Error("notification destination cannot be opened (secret key changed?)", "destination_id", id, "err", err)
		_ = s.Store.recordResult(ctx, id, fmt.Errorf("cannot decrypt settings: %w", err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dests = dests
	keep := map[int64]bool{}
	for _, d := range dests {
		keep[d.ID] = true
		w := s.workers[d.ID]
		if w != nil && sameSettings(w.dest, d) {
			continue
		}
		if w != nil {
			w.stop()
		}
		s.workers[d.ID] = s.startWorker(d)
	}
	for id, w := range s.workers {
		if !keep[id] {
			w.stop()
			delete(s.workers, id)
		}
	}
}

func sameSettings(a, b withConfig) bool {
	return a.Kind == b.Kind && a.cfg == b.cfg && a.RatePerMinute == b.RatePerMinute && a.Name == b.Name
}

func (s *Service) startWorker(d withConfig) *worker {
	ctx, cancel := context.WithCancel(s.ctx)
	w := &worker{dest: d, q: make(chan Message, queueSize), tokens: float64(d.RatePerMinute), refilledAt: s.now(), stop: cancel}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-w.q:
				s.deliver(ctx, d, m)
			}
		}
	}()
	return w
}

// deliver sends m, retrying once when the service asks us to.
func (s *Service) deliver(ctx context.Context, d withConfig, m Message) {
	err := send(ctx, s.client, s.push, d, m)
	if retry, after := isRetryable(err); retry && ctx.Err() == nil {
		if after <= 0 {
			after = s.retry
		}
		after = min(after, maxRetry)
		select {
		case <-ctx.Done():
			return
		case <-time.After(after):
		}
		err = send(ctx, s.client, s.push, d, m)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.log.Warn("notification not delivered", "destination_id", d.ID, "kind", d.Kind, "topic", m.Topic, "err", err)
	}
	rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if rerr := s.Store.recordResult(rctx, d.ID, err); rerr != nil {
		s.log.Error("record notification result", "destination_id", d.ID, "err", rerr)
	}
	if isGone(err) {
		// The browser unsubscribed or the app was removed: stop sending.
		if derr := s.Store.disable(rctx, d.ID); derr != nil {
			s.log.Error("disable push destination", "destination_id", d.ID, "err", derr)
		}
	}
}

// route turns an event into messages for each destination that wants it.
func (s *Service) route(e events.Event) {
	s.reload()
	ts := topicsFor(e)
	if len(ts) == 0 {
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.dests {
		for _, t := range ts {
			if !wants(d.Destination, t, e) {
				continue
			}
			if d.DedupMinutes > 0 {
				key := fmt.Sprintf("%d\x00%s", d.ID, t.dedupKey(e))
				if last, ok := s.seen[key]; ok && now.Sub(last) < time.Duration(d.DedupMinutes)*time.Minute {
					continue
				}
				s.seen[key] = now
			}
			if w := s.workers[d.ID]; w != nil {
				s.enqueueLocked(w, newMessage(t, e), now)
			}
			break // one message per destination per event
		}
	}
}

// wants reports whether destination d takes event e of topic t. A user's own
// destination takes only personal topics for that user; a shared one takes
// its topics, and a personal topic only when the user chose it.
func wants(d Destination, t Topic, e events.Event) bool {
	if t.Personal {
		user, _ := e.Data["user_id"].(int64)
		if d.UserID != nil {
			return *d.UserID == user
		}
		chosen, _ := e.Data["destinations"].([]int64)
		return slices.Contains(d.Topics, t.Key) && slices.Contains(chosen, d.ID)
	}
	return d.UserID == nil && slices.Contains(d.Topics, t.Key)
}

// newMessage builds a message. An event may set its own title (Data
// "notify_title") and a link (Data "url", an absolute http(s) URL).
func newMessage(t Topic, e events.Event) Message {
	m := Message{Topic: t.Key, Title: t.Label, Text: e.Message, Level: e.Level, Time: e.Time, Fields: buildFields(e.Data), Event: e}
	if title, _ := e.Data["notify_title"].(string); title != "" {
		m.Title = title
	}
	if u, _ := e.Data["url"].(string); strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		m.URL = u
	}
	return m
}

// enqueueLocked applies the destination's rate limit (a token bucket of
// RatePerMinute refilled continuously). Messages over the limit are counted
// and later summarised in one message.
func (s *Service) enqueueLocked(w *worker, m Message, now time.Time) {
	w.refill(now)
	if w.tokens < 1 {
		w.suppressed++
		return
	}
	if w.suppressed > 0 {
		m.Fields = append(m.Fields, Field{Name: "Suppressed", Value: fmt.Sprintf("%d earlier notifications were not sent (rate limit)", w.suppressed)})
		w.suppressed = 0
	}
	select {
	case w.q <- m:
		w.tokens--
	default:
		w.suppressed++
	}
}

func (w *worker) refill(now time.Time) {
	rate := float64(w.dest.RatePerMinute)
	w.tokens = min(rate, w.tokens+now.Sub(w.refilledAt).Minutes()*rate)
	w.refilledAt = now
}

// housekeep forgets expired dedup keys and sends summaries of suppressed
// notifications once a destination has capacity again.
func (s *Service) housekeep() {
	s.reload()
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.seen {
		if now.Sub(t) > MaxDedupMinutes*time.Minute {
			delete(s.seen, k)
		}
	}
	for _, w := range s.workers {
		if w.suppressed == 0 {
			continue
		}
		w.refill(now)
		if w.tokens < 1 {
			continue
		}
		n := w.suppressed
		w.suppressed = 0
		m := Message{Topic: "summary", Title: "Notifications suppressed", Level: events.Warn, Time: now.UTC(),
			Text: fmt.Sprintf("%d notifications were not sent because more than %d a minute arrived. See the dashboard for recent events.", n, w.dest.RatePerMinute)}
		select {
		case w.q <- m:
			w.tokens--
		default:
			w.suppressed = n
		}
	}
}

// Test sends a test notification to a destination right away, ignoring its
// topics, dedup and rate limit, and records the outcome.
func (s *Service) Test(ctx context.Context, id int64, by string) error {
	return s.TestIn(ctx, s.Store, id, by)
}

// TestIn is Test for a destination of st (a user's own store, Owned).
func (s *Service) TestIn(ctx context.Context, st *Store, id int64, by string) error {
	d, err := st.loadOne(ctx, id)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	text := fmt.Sprintf("Riskwatch can reach %q. Notifications for the selected topics will arrive here.", d.Name)
	if d.UserID != nil {
		text = fmt.Sprintf("Riskwatch can reach %q. Your game reminders will arrive here.", d.Name)
	}
	m := Message{Topic: "test", Title: "Test notification", Level: events.Info, Time: now, Text: text,
		Fields: []Field{{Name: "Sent by", Value: by}}}
	m.Event = events.Event{Type: "notify.test", Level: events.Info, Time: now, Message: m.Text, Data: map[string]any{"username": by}}
	ctx, cancel := context.WithTimeout(ctx, sendTimout)
	defer cancel()
	err = send(ctx, s.client, s.push, d, m)
	if rerr := s.Store.recordResult(context.WithoutCancel(ctx), id, err); rerr != nil {
		s.log.Error("record notification result", "destination_id", id, "err", rerr)
	}
	if isGone(err) {
		if derr := s.Store.disable(context.WithoutCancel(ctx), id); derr != nil {
			s.log.Error("disable push destination", "destination_id", id, "err", derr)
		}
	}
	if err != nil {
		return &DeliveryError{Msg: err.Error()}
	}
	return nil
}

// DeliveryError is a failed test send; Msg is safe to show.
type DeliveryError struct{ Msg string }

func (e *DeliveryError) Error() string { return e.Msg }

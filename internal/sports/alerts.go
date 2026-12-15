package sports

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// Event types published by the Alerter.
const (
	// EventStarting: a followed game or session starts soon; Data lists
	// where to watch it.
	EventStarting = "sports.starting"
	// EventNoStream: a followed game or session starts soon and no channel
	// or provider stream carries it.
	EventNoStream = "sports.no_stream"
)

// DefaultAlertLead is how long before the start a followed event is announced.
const DefaultAlertLead = 15 * time.Minute

// Alerter announces games and sessions that someone follows shortly before
// they start, with where to watch them, or warns when nothing carries them.
// Each event is announced once per process; notifications deduplicate
// across restarts.
type Alerter struct {
	Store *Store
	Bus   *events.Bus
	// Lead is how long before the start to announce (DefaultAlertLead).
	Lead time.Duration
	Now  func() time.Time

	mu   sync.Mutex
	seen map[int64]time.Time
}

// maxAlertsPerTick bounds one run (a busy Saturday of followed leagues).
const maxAlertsPerTick = 25

// Tick is the scheduler job.
func (a *Alerter) Tick(ctx context.Context) error {
	now := time.Now()
	if a.Now != nil {
		now = a.Now()
	}
	lead := a.Lead
	if lead <= 0 {
		lead = DefaultAlertLead
	}
	list, _, err := a.Store.ListEvents(ctx, EventFilter{From: now, To: now.Add(lead), AnyFollower: true,
		Status: StatusScheduled, Limit: 200})
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.seen == nil {
		a.seen = map[int64]time.Time{}
	}
	for id, t := range a.seen {
		if now.Sub(t) > 24*time.Hour {
			delete(a.seen, id)
		}
	}
	var todo []Event
	for _, e := range list {
		if e.TimeTBD || a.seen[e.ID] != (time.Time{}) || len(todo) == maxAlertsPerTick {
			continue
		}
		a.seen[e.ID] = now
		todo = append(todo, e)
	}
	a.mu.Unlock()
	if len(todo) == 0 {
		return nil
	}
	if err := a.Store.WhereToWatch(ctx, todo, true); err != nil {
		return err
	}
	for _, e := range todo {
		a.Bus.Publish(startingEvent(e, now))
	}
	return nil
}

func startingEvent(e Event, now time.Time) events.Event {
	mins := int(e.StartAt.Sub(now).Round(time.Minute) / time.Minute)
	when := "now"
	if mins > 0 {
		when = fmt.Sprintf("in %d min", mins)
	}
	var where []string
	for _, c := range e.Channels {
		name := c.Name
		if c.Number != nil {
			name = fmt.Sprintf("%d %s", *c.Number, c.Name)
		}
		where = append(where, name)
	}
	feeds := 0
	for _, s := range e.Streams {
		if !s.Alternate {
			feeds++
		}
	}
	data := map[string]any{"event_id": e.ID, "league": e.LeagueName, "title": e.Title(),
		"start_at": e.StartAt.Format(time.RFC3339), "channels": strings.Join(where, ", "), "feeds": feeds}
	ev := events.Event{Type: EventStarting, Level: events.Info, Data: data}
	switch {
	case len(where) > 0:
		ev.Message = fmt.Sprintf("%s (%s) starts %s. Watch on %s", e.Title(), e.LeagueName, when, strings.Join(where, ", "))
	case feeds > 0:
		ev.Message = fmt.Sprintf("%s (%s) starts %s. %d provider feed(s) carry it; open it in Riskwatch to watch",
			e.Title(), e.LeagueName, when, feeds)
	default:
		ev.Type, ev.Level = EventNoStream, events.Warn
		ev.Message = fmt.Sprintf("%s (%s) starts %s, but no channel or provider stream carries it yet",
			e.Title(), e.LeagueName, when)
	}
	return ev
}

package notify

import (
	"sort"
	"sync"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// Topic is something an admin can choose to be notified about. Most topics
// are one event type; some split a type by outcome (a sync that worked vs
// one that failed). Later milestones register their own topics (sports
// events: a followed team's game starting, an event name that could not be
// fixed) with Register, publish matching events on the bus, and they become
// selectable per destination with no other change.
type Topic struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Group string `json:"group"`
	// Default topics are preselected for new destinations.
	Default bool `json:"default"`
	// Match reports whether an event belongs to this topic. Nil matches
	// events whose Type equals Key.
	Match func(events.Event) bool `json:"-"`
	// DedupKey identifies "the same notification" for the dedup window. Nil
	// uses the topic key plus the event message.
	DedupKey func(events.Event) string `json:"-"`
	// Personal topics are about one user (a game reminder). Their events
	// carry Data "user_id" (int64) and "destinations" ([]int64, shared
	// destinations that user chose) and go only to that user's own
	// destinations and to the chosen shared ones that have the topic.
	// Users' own destinations get nothing else.
	Personal bool `json:"personal"`
}

func (t Topic) matches(e events.Event) bool {
	if t.Match != nil {
		return t.Match(e)
	}
	return e.Type == t.Key
}

func (t Topic) dedupKey(e events.Event) string {
	if t.DedupKey != nil {
		return t.Key + "\x00" + t.DedupKey(e)
	}
	return t.Key + "\x00" + e.Message
}

var (
	topicsMu sync.RWMutex
	topics   []Topic
)

// Register adds topics to the catalog. A key registered twice replaces the
// earlier topic. Call it at start-up, before events flow.
func Register(ts ...Topic) {
	topicsMu.Lock()
	defer topicsMu.Unlock()
	for _, t := range ts {
		replaced := false
		for i := range topics {
			if topics[i].Key == t.Key {
				topics[i], replaced = t, true
			}
		}
		if !replaced {
			topics = append(topics, t)
		}
	}
}

// Topics returns the catalog in registration order.
func Topics() []Topic {
	topicsMu.RLock()
	defer topicsMu.RUnlock()
	return append([]Topic(nil), topics...)
}

// DefaultTopicKeys returns the keys preselected for a new destination.
func DefaultTopicKeys() []string {
	var out []string
	for _, t := range Topics() {
		if t.Default {
			out = append(out, t.Key)
		}
	}
	sort.Strings(out)
	return out
}

// PersonalTopicKeys returns the keys of personal topics.
func PersonalTopicKeys() []string {
	out := []string{}
	for _, t := range Topics() {
		if t.Personal {
			out = append(out, t.Key)
		}
	}
	sort.Strings(out)
	return out
}

func topicByKey(key string) (Topic, bool) {
	topicsMu.RLock()
	defer topicsMu.RUnlock()
	for _, t := range topics {
		if t.Key == key {
			return t, true
		}
	}
	return Topic{}, false
}

// topicsFor returns the topics an event belongs to.
func topicsFor(e events.Event) []Topic {
	var out []Topic
	for _, t := range Topics() {
		if t.matches(e) {
			out = append(out, t)
		}
	}
	return out
}

func ofType(typ string, ok bool) func(events.Event) bool {
	return func(e events.Event) bool {
		return e.Type == typ && (e.Level == events.Info) == ok
	}
}

func dataKey(keys ...string) func(events.Event) string {
	return func(e events.Event) string {
		s := ""
		for _, k := range keys {
			s += k + "=" + str(e.Data[k]) + "\x00"
		}
		return s
	}
}

// sportsRefreshed is M4's event type; it is named here so the topic exists
// before and after M4 lands.
const sportsRefreshed = "sports.refreshed"

// Event types of other packages, named here so notify needs no import of
// them (auto.EventUnresolved, auto.EventSynced, sports.EventStarting,
// sports.EventNoStream).
const (
	autoUnresolved = "auto.unresolved"
	autoSynced     = "auto.synced"
	sportsStarting = "sports.starting"
	sportsNoStream = "sports.no_stream"
	// Published by the server (auth.new_device) and package activity.
	newDevice        = "auth.new_device"
	sharingSuspected = "security.sharing"
	// verify.EventWrongGame: a caption check found a stream playing
	// another game.
	streamWrongGame = "stream.wrong_game"
	// SportsReminder is sports.EventReminder: a user's game reminder.
	SportsReminder = "sports.reminder"
)

// Built-in topics: the admin events published since M3.
func init() {
	Register(
		Topic{Key: events.StreamStarted, Label: "Stream started (who and what)", Group: "Streams", Default: true,
			DedupKey: dataKey("user_id", "channel_id")},
		Topic{Key: events.StreamStopped, Label: "Stream stopped", Group: "Streams",
			DedupKey: dataKey("user_id", "channel_id")},
		Topic{Key: events.StreamFailover, Label: "Failover to a backup stream", Group: "Streams", Default: true,
			DedupKey: dataKey("channel_id", "from_provider", "to_provider")},
		Topic{Key: events.StreamFailed, Label: "Channel could not be played", Group: "Streams", Default: true,
			DedupKey: dataKey("channel_id")},
		Topic{Key: streamWrongGame, Label: "Stream shows a different game than its label (from captions)", Group: "Streams",
			DedupKey: dataKey("stream_id", "event_id", "detected_event_id")},
		Topic{Key: events.LimitUser, Label: "User hit their stream limit", Group: "Limits", Default: true,
			DedupKey: dataKey("user_id")},
		Topic{Key: events.LimitProvider, Label: "Provider connection limit reached", Group: "Limits", Default: true,
			DedupKey: dataKey("channel_id")},
		Topic{Key: "provider.refresh.ok", Label: "M3U / Xtream sync succeeded", Group: "Sync",
			Match: ofType(events.ProviderRefreshed, true), DedupKey: dataKey("provider_id", "total", "added", "removed", "changed")},
		Topic{Key: "provider.refresh.failed", Label: "M3U / Xtream sync failed or was kept", Group: "Sync", Default: true,
			Match: ofType(events.ProviderRefreshed, false), DedupKey: dataKey("provider_id", "status", "message")},
		Topic{Key: "guide.refresh.ok", Label: "EPG import succeeded", Group: "Sync",
			Match: ofType(events.GuideRefreshed, true), DedupKey: dataKey("source_id", "channels", "programmes")},
		Topic{Key: "guide.refresh.failed", Label: "EPG import failed or was kept", Group: "Sync", Default: true,
			Match: ofType(events.GuideRefreshed, false), DedupKey: dataKey("source_id", "status", "message")},
		// Published by M4's sports schedule refresh.
		Topic{Key: "sports.refresh.ok", Label: "Sports schedule sync succeeded", Group: "Sync",
			Match: ofType(sportsRefreshed, true), DedupKey: dataKey("league_id", "events", "added", "changed", "removed")},
		Topic{Key: "sports.refresh.failed", Label: "Sports schedule sync failed or was kept", Group: "Sync", Default: true,
			Match: ofType(sportsRefreshed, false), DedupKey: dataKey("league_id", "status", "message")},
		// Published by M5 automatic channels and the M6 sports alerter.
		Topic{Key: autoUnresolved, Label: "Event stream could not be named or matched to a schedule", Group: "Sports",
			Default: true, DedupKey: dataKey("kind", "stream_id", "count")},
		Topic{Key: autoSynced, Label: "Automatic channels created or removed", Group: "Sports",
			DedupKey: dataKey("created", "removed", "event_channels", "regular_channels")},
		Topic{Key: sportsStarting, Label: "Followed game or session starting, with where to watch", Group: "Sports",
			DedupKey: dataKey("event_id")},
		Topic{Key: sportsNoStream, Label: "Followed game starting with no channel or stream", Group: "Sports", Default: true,
			DedupKey: dataKey("event_id")},
		Topic{Key: SportsReminder, Label: "Game reminders (each user's followed teams, for users who choose this destination)",
			Group: "Sports", Personal: true, DedupKey: dataKey("user_id", "event_id")},
		Topic{Key: events.LoginFailed, Label: "Failed sign-in", Group: "Security",
			DedupKey: dataKey("username", "client_ip")},
		Topic{Key: events.LoginRateLimited, Label: "Sign-in blocked after repeated failures", Group: "Security", Default: true,
			DedupKey: dataKey("client_ip")},
		Topic{Key: events.UserCreated, Label: "User created", Group: "Security", Default: true},
		Topic{Key: newDevice, Label: "Sign-in from a new device", Group: "Security", Default: true,
			DedupKey: dataKey("user_id", "device")},
		Topic{Key: sharingSuspected, Label: "Account streaming from several places at once (shared account?)", Group: "Security",
			Default: true, DedupKey: dataKey("user_id")},
	)
}

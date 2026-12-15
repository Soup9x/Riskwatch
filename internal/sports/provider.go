package sports

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
)

// ScheduleProvider fetches a league's schedule for a time window.
type ScheduleProvider interface {
	Fetch(ctx context.Context, l League, from, to time.Time) (Schedule, error)
}

// Schedule is what a ScheduleProvider returns. Events outside [From, To)
// are ignored; events of the league inside it that are missing are removed.
type Schedule struct {
	From, To time.Time
	Teams    []TeamData
	Events   []EventData
	// League details found along the way; they fill blanks only.
	LeagueName string
	Sport      string
	LogoURL    string
	// Skipped counts inputs that weren't events (placeholders, no time).
	Skipped int
}

// TeamData is a team as a source describes it.
type TeamData struct {
	ExtID        string
	Name         string
	ShortName    string
	Abbreviation string
	Location     string
	LogoURL      string
	Color        string
}

// EventData is an event as a source describes it.
type EventData struct {
	ExtID        string
	Name         string
	ShortName    string
	Start        time.Time
	End          *time.Time
	TimeTBD      bool
	Status       string
	StatusDetail string
	Home, Away   *TeamData
	Meeting      string
	MeetingExtID string
	Session      Session
	Venue        string
	City         string
	Country      string
	Season       string
	Round        string
	// HomeScore and AwayScore are set once a game has started.
	HomeScore, AwayScore string
	// Streams are the provider streams the event was read from.
	Streams []EventStreamData
}

// EventStreamData links a provider stream to an event.
type EventStreamData struct {
	StreamID int64
	Feed     string
}

// maxResponse bounds one JSON response from a schedule API.
const maxResponse = 32 << 20

// getJSON fetches url and decodes it into v. Errors never contain the URL
// (TheSportsDB's carries the API key).
func getJSON(ctx context.Context, hc *http.Client, url string, v any) error {
	rc, err := fetch.Get(ctx, hc, url, "")
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	if err := json.NewDecoder(io.LimitReader(rc, maxResponse)).Decode(v); err != nil {
		return fmt.Errorf("unexpected response: %w", err)
	}
	return nil
}

// parseAPITime reads the timestamp shapes schedule APIs use, as UTC.
func parseAPITime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05",
		"2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

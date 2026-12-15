package sports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/search"
)

// TeamRef is a team as shown on an event.
type TeamRef struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	ShortName    string `json:"short_name"`
	Abbreviation string `json:"abbreviation"`
	LogoURL      string `json:"logo_url"`
}

// EventStream is a provider stream an event was read from.
type EventStream struct {
	StreamID     int64  `json:"stream_id"`
	Name         string `json:"name"`
	ProviderID   int64  `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	Feed         string `json:"feed"`
	// Alternate feeds are driver cams, trackers and other broadcasters'
	// views, as the event matcher classified them.
	Alternate bool `json:"alternate"`
}

// Event is a scheduled event as shown in the API.
type Event struct {
	ID                 int64      `json:"id"`
	LeagueID           int64      `json:"league_id"`
	LeagueName         string     `json:"league_name"`
	LeagueAbbreviation string     `json:"league_abbreviation"`
	Sport              string     `json:"sport"`
	Source             Source     `json:"source"`
	Kind               Kind       `json:"kind"`
	Name               string     `json:"name"`
	ShortName          string     `json:"short_name"`
	StartAt            time.Time  `json:"start_at"`
	EndAt              *time.Time `json:"end_at"`
	TimeTBD            bool       `json:"time_tbd"`
	Status             string     `json:"status"`
	StatusDetail       string     `json:"status_detail"`
	Home               *TeamRef   `json:"home"`
	Away               *TeamRef   `json:"away"`
	Meeting            string     `json:"meeting"`
	Session            Session    `json:"session"`
	SessionLabel       string     `json:"session_label"`
	Venue              string     `json:"venue"`
	City               string     `json:"city"`
	Country            string     `json:"country"`
	Season             string     `json:"season"`
	Round              string     `json:"round"`
	Removed            bool       `json:"removed"`
	// Scores are empty until a game starts. Clients hide them in
	// spoiler-free mode.
	HomeScore string `json:"home_score"`
	AwayScore string `json:"away_score"`
	// EstimatedEnd is EndAt, or the start plus a typical length for the
	// sport or session, so clients can tell what is on now.
	EstimatedEnd time.Time     `json:"estimated_end"`
	Streams      []EventStream `json:"streams"`
	// Channels are where to watch: automatic event channels and channels
	// whose guide shows the event.
	Channels []WatchChannel `json:"channels"`
}

// EventFilter narrows ListEvents.
type EventFilter struct {
	From, To       time.Time
	LeagueID       int64
	TeamID         int64
	Query          string
	Status         string
	IncludeRemoved bool
	// FollowedBy keeps events of the teams and leagues this user follows.
	FollowedBy int64
	// AnyFollower keeps events that at least one user follows.
	AnyFollower bool
	// MeetingOf keeps the sessions of this event's meeting (race weekend).
	MeetingOf int64
	// Order "relevance" (with Query and Now) lists live and upcoming events
	// first, then past ones newest first; the default is by start time.
	Order         string
	Now           time.Time
	Limit, Offset int
}

// Event list limits.
const (
	DefaultEventLimit = 200
	MaxEventLimit     = 1000
)

const eventCols = `e.id, e.league_id, l.name, l.abbreviation, l.sport, l.source, l.kind, e.name, e.short_name,
	e.start_at, e.end_at, e.time_tbd, e.status, e.status_detail, e.meeting, e.session, e.venue, e.city, e.country,
	e.season, e.round, e.removed_at, e.home_score, e.away_score,
	h.id, COALESCE(h.name, ''), COALESCE(h.short_name, ''), COALESCE(h.abbreviation, ''), COALESCE(h.logo_url, ''),
	a.id, COALESCE(a.name, ''), COALESCE(a.short_name, ''), COALESCE(a.abbreviation, ''), COALESCE(a.logo_url, '')`

const eventFrom = ` FROM sports_events e JOIN sports_leagues l ON l.id = e.league_id
	LEFT JOIN sports_teams h ON h.id = e.home_team_id LEFT JOIN sports_teams a ON a.id = e.away_team_id`

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var (
		e            Event
		end, removed sql.NullTime
		hID, aID     sql.NullInt64
		home, away   TeamRef
	)
	err := row.Scan(&e.ID, &e.LeagueID, &e.LeagueName, &e.LeagueAbbreviation, &e.Sport, &e.Source, &e.Kind, &e.Name,
		&e.ShortName, &e.StartAt, &end, &e.TimeTBD, &e.Status, &e.StatusDetail, &e.Meeting, &e.Session, &e.Venue,
		&e.City, &e.Country, &e.Season, &e.Round, &removed, &e.HomeScore, &e.AwayScore,
		&hID, &home.Name, &home.ShortName, &home.Abbreviation, &home.LogoURL,
		&aID, &away.Name, &away.ShortName, &away.Abbreviation, &away.LogoURL)
	if err != nil {
		return e, err
	}
	e.StartAt = e.StartAt.UTC()
	e.EndAt = timePtr(end)
	e.Removed = removed.Valid
	e.SessionLabel = e.Session.Label()
	e.EstimatedEnd = e.StartAt.Add(TypicalLength(e.Kind, e.Sport, e.Session))
	if e.EndAt != nil && e.EndAt.After(e.StartAt) {
		e.EstimatedEnd = *e.EndAt
	}
	if hID.Valid {
		home.ID = hID.Int64
		e.Home = &home
	}
	if aID.Valid {
		away.ID = aID.Int64
		e.Away = &away
	}
	e.Streams = []EventStream{}
	e.Channels = []WatchChannel{}
	return e, nil
}

// ListEvents returns a page of events ordered by start time, and the total.
func (st *Store) ListEvents(ctx context.Context, f EventFilter) ([]Event, int, error) {
	where := []string{"e.start_at >= ?", "e.start_at < ?"}
	args := []any{f.From.UTC(), f.To.UTC()}
	if !f.IncludeRemoved {
		where = append(where, "e.removed_at IS NULL")
	}
	if f.LeagueID > 0 {
		where = append(where, "e.league_id = ?")
		args = append(args, f.LeagueID)
	}
	if f.TeamID > 0 {
		where = append(where, "(e.home_team_id = ? OR e.away_team_id = ?)")
		args = append(args, f.TeamID, f.TeamID)
	}
	if f.Status != "" {
		where = append(where, "e.status = ?")
		args = append(args, f.Status)
	}
	if f.FollowedBy > 0 {
		where = append(where, `(e.league_id IN (SELECT league_id FROM user_followed_leagues WHERE user_id = ?)
			OR e.home_team_id IN (SELECT team_id FROM user_followed_teams WHERE user_id = ?)
			OR e.away_team_id IN (SELECT team_id FROM user_followed_teams WHERE user_id = ?))`)
		args = append(args, f.FollowedBy, f.FollowedBy, f.FollowedBy)
	}
	if f.AnyFollower {
		where = append(where, `(e.league_id IN (SELECT league_id FROM user_followed_leagues)
			OR e.home_team_id IN (SELECT team_id FROM user_followed_teams)
			OR e.away_team_id IN (SELECT team_id FROM user_followed_teams))`)
	}
	if f.MeetingOf > 0 {
		where = append(where, `EXISTS (SELECT 1 FROM sports_events m WHERE m.id = ? AND m.meeting_ext_id <> ''
			AND m.league_id = e.league_id AND m.meeting_ext_id = e.meeting_ext_id)`)
		args = append(args, f.MeetingOf)
	}
	if c, cargs := search.Clause(Query(f.Query), eventSearchFields...); c != "" {
		where = append(where, c)
		args = append(args, cargs...)
	}
	cond := " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+eventFrom+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultEventLimit
	}
	limit = min(limit, MaxEventLimit)
	//nolint:gosec // G202: only fixed SQL and "?" placeholders are joined in
	query := `SELECT ` + eventCols + eventFrom + cond + ` ORDER BY e.start_at, l.name, e.id LIMIT ? OFFSET ?`
	if f.Query != "" && f.Order == "relevance" {
		// Live and upcoming events first, then the most recent past ones.
		recent := f.Now.Add(-4 * time.Hour).UTC()
		//nolint:gosec // G202: only fixed SQL and "?" placeholders are joined in
		query = `SELECT ` + eventCols + eventFrom + cond + ` ORDER BY CASE WHEN e.start_at >= ? THEN 0 ELSE 1 END,
			CASE WHEN e.start_at >= ? THEN e.start_at END, e.start_at DESC, e.id LIMIT ? OFFSET ?`
		args = append(args, recent, recent)
	}
	rows, err := st.db.QueryContext(ctx, query, append(args, limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	list := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return list, total, st.attachStreams(ctx, list)
}

// GetEvent returns one event.
func (st *Store) GetEvent(ctx context.Context, id int64) (Event, error) {
	e, err := scanEvent(st.db.QueryRowContext(ctx, `SELECT `+eventCols+eventFrom+` WHERE e.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("event %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return e, err
	}
	list := []Event{e}
	err = st.attachStreams(ctx, list)
	return list[0], err
}

// attachStreams loads the provider streams of events: those a provider
// league read the event from, and those the event matcher (M5) linked.
func (st *Store) attachStreams(ctx context.Context, list []Event) error {
	idx := map[int64]int{}
	var ids []any
	for i, e := range list {
		idx[e.ID] = i
		ids = append(ids, e.ID)
	}
	seen := map[[2]int64]bool{}
	for len(ids) > 0 {
		batch := ids[:min(len(ids), 400)]
		ids = ids[len(batch):]
		in := `(?` + strings.Repeat(", ?", len(batch)-1) + `)`
		//nolint:gosec // G202: only fixed SQL and "?" placeholders are joined in
		query := `SELECT es.event_id, s.id, s.name, p.id, p.name, es.feed, COALESCE(x.alternate, ?)
			FROM sports_event_streams es JOIN streams s ON s.id = es.stream_id JOIN providers p ON p.id = s.provider_id
			LEFT JOIN event_stream_links x ON x.stream_id = s.id AND x.mode <> 'ignored'
			WHERE es.event_id IN ` + in + ` AND s.removed_at IS NULL
			UNION ALL SELECT l.event_id, s.id, s.name, p.id, p.name, l.feed, l.alternate
			FROM event_stream_links l JOIN streams s ON s.id = l.stream_id JOIN providers p ON p.id = s.provider_id
			WHERE l.mode <> 'ignored' AND l.event_id IN ` + in + ` AND s.removed_at IS NULL
			ORDER BY 1, 7, 6, 3`
		rows, err := st.db.QueryContext(ctx, query, append(append([]any{false}, batch...), batch...)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				eventID int64
				s       EventStream
			)
			if err := rows.Scan(&eventID, &s.StreamID, &s.Name, &s.ProviderID, &s.ProviderName, &s.Feed,
				&s.Alternate); err != nil {
				_ = rows.Close()
				return err
			}
			k := [2]int64{eventID, s.StreamID}
			if seen[k] {
				continue
			}
			seen[k] = true
			i := idx[eventID]
			list[i].Streams = append(list[i].Streams, s)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Team is a team as listed in the API.
type Team struct {
	ID           int64  `json:"id"`
	LeagueID     int64  `json:"league_id"`
	LeagueName   string `json:"league_name"`
	Name         string `json:"name"`
	ShortName    string `json:"short_name"`
	Abbreviation string `json:"abbreviation"`
	Location     string `json:"location"`
	LogoURL      string `json:"logo_url"`
	Color        string `json:"color"`
}

// ListTeams returns teams, optionally of one league and matching q.
func (st *Store) ListTeams(ctx context.Context, leagueID int64, q string, limit int) ([]Team, error) {
	where := []string{"1 = 1"}
	var args []any
	if leagueID > 0 {
		where = append(where, "t.league_id = ?")
		args = append(args, leagueID)
	}
	if c, cargs := search.Clause(q, "LOWER(t.name) LIKE ?", "LOWER(t.short_name) LIKE ?",
		"LOWER(t.abbreviation) LIKE ?", "LOWER(t.location) LIKE ?"); c != "" {
		where = append(where, c)
		args = append(args, cargs...)
	}
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	//nolint:gosec // G202: only fixed SQL and "?" placeholders are joined in
	query := `SELECT t.id, t.league_id, l.name, t.name, t.short_name, t.abbreviation,
		t.location, t.logo_url, t.color FROM sports_teams t JOIN sports_leagues l ON l.id = t.league_id
		WHERE ` + strings.Join(where, " AND ") + ` ORDER BY LOWER(t.name), t.id LIMIT ?`
	rows, err := st.db.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Team{}
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.LeagueID, &t.LeagueName, &t.Name, &t.ShortName, &t.Abbreviation, &t.Location,
			&t.LogoURL, &t.Color); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

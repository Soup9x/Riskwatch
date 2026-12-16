// Package auto is automatic channel management (M5). Managed sources hand
// provider groups to Riskwatch, which sorts their streams into empty slots,
// event feeds, alternate feeds and regular channels; links event feeds to
// scheduled events (the event matcher); keeps event channels that exist only
// around game time, named from the schedule; and merges regular channels
// across providers with their name, logo and guide taken from XMLTV. What it
// can't resolve becomes an issue on the Fix screen and one alert.
package auto

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Errors returned to API callers.
var (
	ErrNotFound = errors.New("not found")
)

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Group modes of a source.
const (
	GroupNone   = "none"
	GroupFixed  = "fixed"
	GroupLeague = "league"
	GroupSource = "source"
)

// DefaultTimeZone is the zone of times in stream names (Nolan's provider
// uses US Eastern).
const DefaultTimeZone = "America/New_York"

// Source is a set of provider streams managed automatically.
type Source struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	SortOrder    int    `json:"sort_order"`
	ProviderID   *int64 `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	GroupInclude string `json:"group_include"`
	GroupExclude string `json:"group_exclude"`
	NameInclude  string `json:"name_include"`
	NameExclude  string `json:"name_exclude"`
	// Leagues keeps only games of these leagues (and leagues of the same
	// name from another data source). Other event listings get no channel
	// and raise no issue. Empty: any game.
	Leagues         []int64   `json:"leagues"`
	TimeZone        string    `json:"time_zone"`
	RegularChannels bool      `json:"regular_channels"`
	EventChannels   bool      `json:"event_channels"`
	AlternateFeeds  bool      `json:"alternate_feeds"`
	GroupMode       string    `json:"group_mode"`
	TargetGroupID   *int64    `json:"target_group_id"`
	NumberStart     *int      `json:"number_start"`
	ChannelCount    int       `json:"channel_count"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SourceInput creates or updates a source. Nil fields are unchanged on
// update. ProviderID, TargetGroupID and NumberStart use 0 for "none".
type SourceInput struct {
	Name            *string  `json:"name"`
	Enabled         *bool    `json:"enabled"`
	SortOrder       *int     `json:"sort_order"`
	ProviderID      *int64   `json:"provider_id"`
	GroupInclude    *string  `json:"group_include"`
	GroupExclude    *string  `json:"group_exclude"`
	NameInclude     *string  `json:"name_include"`
	NameExclude     *string  `json:"name_exclude"`
	Leagues         *[]int64 `json:"leagues"`
	TimeZone        *string  `json:"time_zone"`
	RegularChannels *bool    `json:"regular_channels"`
	EventChannels   *bool    `json:"event_channels"`
	AlternateFeeds  *bool    `json:"alternate_feeds"`
	GroupMode       *string  `json:"group_mode"`
	TargetGroupID   *int64   `json:"target_group_id"`
	NumberStart     *int     `json:"number_start"`
}

// Store is the repository for sources, settings, links and issues.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store.
func NewStore(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

const sourceCols = `a.id, a.name, a.enabled, a.sort_order, a.provider_id, COALESCE(p.name, ''), a.group_include,
	a.group_exclude, a.name_include, a.name_exclude, a.league_ids, a.time_zone, a.regular_channels, a.event_channels, a.alternate_feeds, a.group_mode,
	a.target_group_id, a.number_start, a.created_at, a.updated_at,
	(SELECT COUNT(*) FROM channel_auto ca WHERE ca.source_id = a.id)`

const sourceFrom = ` FROM auto_sources a LEFT JOIN providers p ON p.id = a.provider_id`

func scanSource(row interface{ Scan(...any) error }) (Source, error) {
	var (
		s                   Source
		prov, target, start sql.NullInt64
		leagues             string
	)
	err := row.Scan(&s.ID, &s.Name, &s.Enabled, &s.SortOrder, &prov, &s.ProviderName, &s.GroupInclude, &s.GroupExclude,
		&s.NameInclude, &s.NameExclude, &leagues, &s.TimeZone, &s.RegularChannels, &s.EventChannels, &s.AlternateFeeds, &s.GroupMode, &target, &start,
		&s.CreatedAt, &s.UpdatedAt, &s.ChannelCount)
	s.Leagues = parseIDs(leagues)
	if prov.Valid {
		s.ProviderID = &prov.Int64
	}
	if target.Valid {
		s.TargetGroupID = &target.Int64
	}
	if start.Valid {
		n := int(start.Int64)
		s.NumberStart = &n
	}
	return s, err
}

// ListSources returns sources in the order they claim streams.
func (st *Store) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+sourceCols+sourceFrom+` ORDER BY a.sort_order, a.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Source{}
	for rows.Next() {
		s, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetSource returns one source.
func (st *Store) GetSource(ctx context.Context, id int64) (Source, error) {
	s, err := scanSource(st.db.QueryRowContext(ctx, `SELECT `+sourceCols+sourceFrom+` WHERE a.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("source %d: %w", id, ErrNotFound)
	}
	return s, err
}

// CreateSource validates and inserts a source.
func (st *Store) CreateSource(ctx context.Context, in SourceInput) (Source, error) {
	s := Source{Enabled: true, TimeZone: DefaultTimeZone, RegularChannels: true, EventChannels: true, GroupMode: GroupLeague}
	if err := st.applyInput(ctx, &s, in); err != nil {
		return s, err
	}
	now := st.now().UTC()
	res, err := st.db.ExecContext(ctx, `INSERT INTO auto_sources (name, enabled, sort_order, provider_id, group_include,
		group_exclude, name_include, name_exclude, league_ids, time_zone, regular_channels, event_channels, alternate_feeds, group_mode,
		target_group_id, number_start, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.Enabled, s.SortOrder, s.ProviderID, s.GroupInclude, s.GroupExclude, s.NameInclude, s.NameExclude, joinIDs(s.Leagues), s.TimeZone,
		s.RegularChannels, s.EventChannels, s.AlternateFeeds, s.GroupMode, s.TargetGroupID, s.NumberStart, now, now)
	if err != nil {
		return s, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return s, err
	}
	return st.GetSource(ctx, id)
}

// UpdateSource applies a partial update.
func (st *Store) UpdateSource(ctx context.Context, id int64, in SourceInput) (Source, error) {
	s, err := st.GetSource(ctx, id)
	if err != nil {
		return s, err
	}
	if err := st.applyInput(ctx, &s, in); err != nil {
		return s, err
	}
	_, err = st.db.ExecContext(ctx, `UPDATE auto_sources SET name = ?, enabled = ?, sort_order = ?, provider_id = ?,
		group_include = ?, group_exclude = ?, name_include = ?, name_exclude = ?, league_ids = ?, time_zone = ?, regular_channels = ?,
		event_channels = ?, alternate_feeds = ?, group_mode = ?, target_group_id = ?, number_start = ?, updated_at = ? WHERE id = ?`,
		s.Name, s.Enabled, s.SortOrder, s.ProviderID, s.GroupInclude, s.GroupExclude, s.NameInclude, s.NameExclude,
		joinIDs(s.Leagues), s.TimeZone, s.RegularChannels, s.EventChannels, s.AlternateFeeds, s.GroupMode, s.TargetGroupID, s.NumberStart,
		st.now().UTC(), id)
	if err != nil {
		return s, err
	}
	return st.GetSource(ctx, id)
}

// DeleteSource removes a source. Its channels stay, as ordinary channels
// that are no longer managed.
func (st *Store) DeleteSource(ctx context.Context, id int64) error {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Its channels go with it, except ones the user edited.
	if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id IN
		(SELECT channel_id FROM channel_auto WHERE source_id = ? AND locked = '')`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM auto_sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %d: %w", id, ErrNotFound)
	}
	// Edited channels whose source is gone are handed over to the user.
	if _, err := tx.ExecContext(ctx, `DELETE FROM channel_auto WHERE source_id IS NULL`); err != nil {
		return err
	}
	return tx.Commit()
}

func (st *Store) applyInput(ctx context.Context, s *Source, in SourceInput) error {
	if in.Name != nil {
		s.Name = strings.TrimSpace(*in.Name)
	}
	if s.Name == "" || len(s.Name) > 100 {
		return invalid("name is required (at most 100 characters)")
	}
	if in.Enabled != nil {
		s.Enabled = *in.Enabled
	}
	if in.SortOrder != nil {
		s.SortOrder = *in.SortOrder
	}
	if in.ProviderID != nil {
		if *in.ProviderID == 0 {
			s.ProviderID = nil
		} else {
			var n int
			if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM providers WHERE id = ?`, *in.ProviderID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return invalid("provider %d does not exist", *in.ProviderID)
			}
			p := *in.ProviderID
			s.ProviderID = &p
		}
	}
	for _, f := range []struct {
		name string
		in   *string
		out  *string
	}{{"group_include", in.GroupInclude, &s.GroupInclude}, {"group_exclude", in.GroupExclude, &s.GroupExclude},
		{"name_include", in.NameInclude, &s.NameInclude}, {"name_exclude", in.NameExclude, &s.NameExclude}} {
		if f.in == nil {
			continue
		}
		v := strings.TrimSpace(*f.in)
		if len(v) > 500 {
			return invalid("%s is too long (at most 500 characters)", f.name)
		}
		if _, err := regexp.Compile("(?i)" + v); err != nil {
			return invalid("%s is not a valid pattern: %v", f.name, err)
		}
		*f.out = v
	}
	if in.Leagues != nil {
		ids := []int64{}
		seen := map[int64]bool{}
		for _, id := range *in.Leagues {
			if seen[id] {
				continue
			}
			seen[id] = true
			var n int
			if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sports_leagues WHERE id = ?`, id).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return invalid("league %d does not exist", id)
			}
			ids = append(ids, id)
		}
		if len(ids) > 50 {
			return invalid("at most 50 leagues")
		}
		s.Leagues = ids
	}
	if in.TimeZone != nil {
		tz := strings.TrimSpace(*in.TimeZone)
		if tz == "" {
			tz = DefaultTimeZone
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return invalid("time_zone %q is not a known IANA zone", tz)
		}
		s.TimeZone = tz
	}
	if in.RegularChannels != nil {
		s.RegularChannels = *in.RegularChannels
	}
	if in.EventChannels != nil {
		s.EventChannels = *in.EventChannels
	}
	if in.AlternateFeeds != nil {
		s.AlternateFeeds = *in.AlternateFeeds
	}
	if in.GroupMode != nil {
		switch *in.GroupMode {
		case GroupNone, GroupFixed, GroupLeague, GroupSource:
			s.GroupMode = *in.GroupMode
		default:
			return invalid("group_mode must be none, fixed, league or source")
		}
	}
	if in.TargetGroupID != nil {
		if *in.TargetGroupID == 0 {
			s.TargetGroupID = nil
		} else {
			var n int
			if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM channel_groups WHERE id = ?`, *in.TargetGroupID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return invalid("group %d does not exist", *in.TargetGroupID)
			}
			g := *in.TargetGroupID
			s.TargetGroupID = &g
		}
	}
	if s.GroupMode == GroupFixed && s.TargetGroupID == nil {
		return invalid("group_mode fixed needs target_group_id")
	}
	if in.NumberStart != nil {
		switch n := *in.NumberStart; {
		case n == 0:
			s.NumberStart = nil
		case n < 1 || n > 99999:
			return invalid("number_start must be 1-99999 (or 0 for none)")
		default:
			s.NumberStart = &n
		}
	}
	return nil
}

// Settings are the automatic channel options stored in the settings table.
type Settings struct {
	// EventLeadMinutes: an event channel appears this long before the start.
	EventLeadMinutes int `json:"event_lead_minutes"`
	// EventLagMinutes: it stays this long after the end.
	EventLagMinutes int `json:"event_lag_minutes"`
	// EventNumberStart is the first number of event channels.
	EventNumberStart int `json:"event_number_start"`
	// MatchThreshold is the confidence an event match needs to apply.
	MatchThreshold float64 `json:"match_threshold"`
	// KeepEndedHours: ended event channels are deleted after this long.
	KeepEndedHours int `json:"keep_ended_hours"`
}

// SettingsInput is a partial settings update.
type SettingsInput struct {
	EventLeadMinutes *int     `json:"event_lead_minutes"`
	EventLagMinutes  *int     `json:"event_lag_minutes"`
	EventNumberStart *int     `json:"event_number_start"`
	MatchThreshold   *float64 `json:"match_threshold"`
	KeepEndedHours   *int     `json:"keep_ended_hours"`
}

// DefaultSettings are used for keys that were never set.
var DefaultSettings = Settings{EventLeadMinutes: 180, EventLagMinutes: 60, EventNumberStart: 9000,
	MatchThreshold: 0.75, KeepEndedHours: 24}

const (
	keyLead      = "auto.event_lead_minutes"
	keyLag       = "auto.event_lag_minutes"
	keyNumber    = "auto.event_number_start"
	keyThreshold = "auto.match_threshold"
	keyKeep      = "auto.keep_ended_hours"
)

// Settings returns the settings, with defaults for unset keys.
func (st *Store) Settings(ctx context.Context) (Settings, error) {
	s := DefaultSettings
	rows, err := st.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key IN (?, ?, ?, ?, ?)`,
		keyLead, keyLag, keyNumber, keyThreshold, keyKeep)
	if err != nil {
		return s, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return s, err
		}
		n, nerr := strconv.Atoi(v)
		switch k {
		case keyLead:
			if nerr == nil {
				s.EventLeadMinutes = n
			}
		case keyLag:
			if nerr == nil {
				s.EventLagMinutes = n
			}
		case keyNumber:
			if nerr == nil {
				s.EventNumberStart = n
			}
		case keyKeep:
			if nerr == nil {
				s.KeepEndedHours = n
			}
		case keyThreshold:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				s.MatchThreshold = f
			}
		}
	}
	return s, rows.Err()
}

// UpdateSettings validates and stores a partial update.
func (st *Store) UpdateSettings(ctx context.Context, in SettingsInput) (Settings, error) {
	kv := map[string]string{}
	intIn := func(key, name string, v *int, lo, hi int) error {
		if v == nil {
			return nil
		}
		if *v < lo || *v > hi {
			return invalid("%s must be %d-%d", name, lo, hi)
		}
		kv[key] = strconv.Itoa(*v)
		return nil
	}
	for _, f := range []error{
		intIn(keyLead, "event_lead_minutes", in.EventLeadMinutes, 0, 24*60),
		intIn(keyLag, "event_lag_minutes", in.EventLagMinutes, 0, 12*60),
		intIn(keyNumber, "event_number_start", in.EventNumberStart, 1, 99000),
		intIn(keyKeep, "keep_ended_hours", in.KeepEndedHours, 0, 7*24),
	} {
		if f != nil {
			return Settings{}, f
		}
	}
	if in.MatchThreshold != nil {
		if *in.MatchThreshold < 0.5 || *in.MatchThreshold > 1 {
			return Settings{}, invalid("match_threshold must be between 0.5 and 1")
		}
		kv[keyThreshold] = strconv.FormatFloat(*in.MatchThreshold, 'f', 2, 64)
	}
	now := st.now().UTC()
	for k, v := range kv {
		if _, err := st.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, now); err != nil {
			return Settings{}, err
		}
	}
	return st.Settings(ctx)
}

// parseIDs reads a comma-separated id list; bad entries are skipped.
func parseIDs(s string) []int64 {
	out := []int64{}
	for _, f := range strings.Split(s, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

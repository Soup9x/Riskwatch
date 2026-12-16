// Package sports keeps sports schedules: leagues to follow, their teams and
// scheduled events (games, and motorsport sessions grouped by meeting).
// Schedules come from ScheduleProviders: ESPN's public JSON, TheSportsDB, or
// event names parsed from the user's own provider streams. M5 matches these
// events to provider streams and channels.
package sports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Source is where a league's schedule comes from.
type Source string

// Sources.
const (
	SourceESPN        Source = "espn"
	SourceTheSportsDB Source = "thesportsdb"
	SourceProvider    Source = "provider"
)

// Valid reports whether s is a known source.
func (s Source) Valid() bool {
	return s == SourceESPN || s == SourceTheSportsDB || s == SourceProvider
}

// Kind says how a league's events are shaped.
type Kind string

// Kinds: team games (home v away), motorsport (meetings with sessions) or
// anything else (golf, tennis, fights: one named event).
const (
	KindTeam       Kind = "team"
	KindMotorsport Kind = "motorsport"
	KindOther      Kind = "other"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool { return k == KindTeam || k == KindMotorsport || k == KindOther }

// Event statuses.
const (
	StatusScheduled = "scheduled"
	StatusLive      = "live"
	StatusFinal     = "final"
	StatusPostponed = "postponed"
	StatusCanceled  = "canceled"
)

// Errors returned to API callers.
var (
	ErrNotFound          = errors.New("not found")
	ErrAlreadyRefreshing = errors.New("a refresh of this league is already running")
	ErrConflict          = errors.New("that league is already added")
)

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// League limits.
const (
	MinRefreshMinutes     = 15
	MaxRefreshMinutes     = 7 * 24 * 60
	DefaultRefreshMinutes = 60
	MaxDaysBack           = 14
	MaxDaysAhead          = 30
	DefaultTimeZone       = "America/New_York"
)

// League is a league or series whose schedule is kept.
type League struct {
	ID                     int64      `json:"id"`
	Source                 Source     `json:"source"`
	SourceKey              string     `json:"source_key"`
	Name                   string     `json:"name"`
	Abbreviation           string     `json:"abbreviation"`
	Sport                  string     `json:"sport"`
	Kind                   Kind       `json:"kind"`
	Enabled                bool       `json:"enabled"`
	ProviderID             *int64     `json:"provider_id"`
	ProviderName           string     `json:"provider_name"`
	GroupFilter            string     `json:"group_filter"`
	NameFilter             string     `json:"name_filter"`
	TimeZone               string     `json:"time_zone"`
	DaysBack               int        `json:"days_back"`
	DaysAhead              int        `json:"days_ahead"`
	RefreshIntervalMinutes int        `json:"refresh_interval_minutes"`
	LogoURL                string     `json:"logo_url"`
	TeamCount              int        `json:"team_count"`
	EventCount             int        `json:"event_count"`
	LastRefreshAt          *time.Time `json:"last_refresh_at"`
	LastSuccessAt          *time.Time `json:"last_success_at"`
	LastError              string     `json:"last_error"`
	Refreshing             bool       `json:"refreshing"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// LeagueInput creates or updates a league. Nil fields are unchanged on
// update (and take defaults on create). Source and SourceKey can't change.
type LeagueInput struct {
	Source                 *Source `json:"source"`
	SourceKey              *string `json:"source_key"`
	Name                   *string `json:"name"`
	Abbreviation           *string `json:"abbreviation"`
	Sport                  *string `json:"sport"`
	Kind                   *Kind   `json:"kind"`
	Enabled                *bool   `json:"enabled"`
	ProviderID             *int64  `json:"provider_id"`
	GroupFilter            *string `json:"group_filter"`
	NameFilter             *string `json:"name_filter"`
	TimeZone               *string `json:"time_zone"`
	DaysBack               *int    `json:"days_back"`
	DaysAhead              *int    `json:"days_ahead"`
	RefreshIntervalMinutes *int    `json:"refresh_interval_minutes"`
}

// Store is the sports repository.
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

const leagueCols = `l.id, l.source, l.source_key, l.name, l.abbreviation, l.sport, l.kind, l.enabled, l.provider_id,
	COALESCE(p.name, ''), l.group_filter, l.name_filter, l.time_zone, l.days_back, l.days_ahead,
	l.refresh_interval_minutes, l.logo_url, l.team_count, l.event_count, l.last_refresh_at, l.last_success_at,
	l.last_error, l.created_at, l.updated_at`

const leagueFrom = ` FROM sports_leagues l LEFT JOIN providers p ON p.id = l.provider_id`

func scanLeague(row interface{ Scan(...any) error }) (League, error) {
	var (
		l            League
		provID       sql.NullInt64
		lastR, lastS sql.NullTime
	)
	err := row.Scan(&l.ID, &l.Source, &l.SourceKey, &l.Name, &l.Abbreviation, &l.Sport, &l.Kind, &l.Enabled, &provID,
		&l.ProviderName, &l.GroupFilter, &l.NameFilter, &l.TimeZone, &l.DaysBack, &l.DaysAhead,
		&l.RefreshIntervalMinutes, &l.LogoURL, &l.TeamCount, &l.EventCount, &lastR, &lastS, &l.LastError,
		&l.CreatedAt, &l.UpdatedAt)
	if provID.Valid {
		l.ProviderID = &provID.Int64
	}
	l.LastRefreshAt, l.LastSuccessAt = timePtr(lastR), timePtr(lastS)
	return l, err
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

// ListLeagues returns every league, by name.
func (st *Store) ListLeagues(ctx context.Context) ([]League, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+leagueCols+leagueFrom+` ORDER BY LOWER(l.name), l.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []League{}
	for rows.Next() {
		l, err := scanLeague(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

// GetLeague returns one league.
func (st *Store) GetLeague(ctx context.Context, id int64) (League, error) {
	l, err := scanLeague(st.db.QueryRowContext(ctx, `SELECT `+leagueCols+leagueFrom+` WHERE l.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("league %d: %w", id, ErrNotFound)
	}
	return l, err
}

var (
	espnKeyRe = regexp.MustCompile(`^[a-z0-9-]+/[a-z0-9._\-]+$`)
	tsdbKeyRe = regexp.MustCompile(`^[0-9]{1,9}$`)
)

// CreateLeague validates and stores a new league. ESPN and TheSportsDB
// leagues missing a name or kind take them from the built-in catalog.
func (st *Store) CreateLeague(ctx context.Context, in LeagueInput) (League, error) {
	if in.Source == nil || !in.Source.Valid() {
		return League{}, invalid("source must be espn, thesportsdb or provider")
	}
	l := League{Source: *in.Source, Enabled: true, DaysBack: 1, DaysAhead: 7,
		RefreshIntervalMinutes: DefaultRefreshMinutes}
	if in.SourceKey != nil {
		l.SourceKey = strings.ToLower(strings.Trim(strings.TrimSpace(*in.SourceKey), "/"))
	}
	switch l.Source {
	case SourceESPN:
		if !espnKeyRe.MatchString(l.SourceKey) {
			return l, invalid("an ESPN league is <sport>/<league>, e.g. basketball/nba or racing/f1")
		}
		if c, ok := CatalogEntry(l.Source, l.SourceKey); ok {
			l.Name, l.Abbreviation, l.Sport, l.Kind = c.Name, c.Abbreviation, c.Sport, c.Kind
		} else {
			l.Sport, l.Kind = espnSport(l.SourceKey)
		}
	case SourceTheSportsDB:
		if !tsdbKeyRe.MatchString(l.SourceKey) {
			return l, invalid("a TheSportsDB league is its numeric id, e.g. 4370")
		}
		if c, ok := CatalogEntry(l.Source, l.SourceKey); ok {
			l.Name, l.Abbreviation, l.Sport, l.Kind = c.Name, c.Abbreviation, c.Sport, c.Kind
		}
	case SourceProvider:
		l.SourceKey, l.Kind, l.TimeZone = "", KindOther, DefaultTimeZone
	}
	if l.Kind == "" {
		l.Kind = KindTeam
	}
	if l.Source != SourceProvider {
		var n int
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sports_leagues WHERE source = ? AND source_key = ?`,
			l.Source, l.SourceKey).Scan(&n); err != nil {
			return l, err
		}
		if n > 0 {
			return l, ErrConflict
		}
	}
	if err := applyLeagueInput(&l, in); err != nil {
		return l, err
	}
	if l.Name == "" {
		if l.Source == SourceTheSportsDB {
			l.Name = "TheSportsDB league " + l.SourceKey // replaced by the real name on refresh
		} else {
			return l, invalid("name is required")
		}
	}
	if err := st.checkProvider(ctx, l.ProviderID); err != nil {
		return l, err
	}
	now := st.now().UTC()
	res, err := st.db.ExecContext(ctx, `INSERT INTO sports_leagues (source, source_key, name, abbreviation, sport, kind,
		enabled, provider_id, group_filter, name_filter, time_zone, days_back, days_ahead, refresh_interval_minutes,
		created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Source, l.SourceKey, l.Name, l.Abbreviation, l.Sport, l.Kind, l.Enabled, l.ProviderID, l.GroupFilter,
		l.NameFilter, l.TimeZone, l.DaysBack, l.DaysAhead, l.RefreshIntervalMinutes, now, now)
	if err != nil {
		return l, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return l, err
	}
	return st.GetLeague(ctx, id)
}

// UpdateLeague changes a league's settings.
func (st *Store) UpdateLeague(ctx context.Context, id int64, in LeagueInput) (League, error) {
	l, err := st.GetLeague(ctx, id)
	if err != nil {
		return l, err
	}
	if in.Source != nil && *in.Source != l.Source {
		return l, invalid("a league's source can't change; add a new league instead")
	}
	if in.SourceKey != nil && !strings.EqualFold(strings.Trim(strings.TrimSpace(*in.SourceKey), "/"), l.SourceKey) {
		return l, invalid("a league's source key can't change; add a new league instead")
	}
	if err := applyLeagueInput(&l, in); err != nil {
		return l, err
	}
	if l.Name == "" {
		return l, invalid("name is required")
	}
	if err := st.checkProvider(ctx, l.ProviderID); err != nil {
		return l, err
	}
	_, err = st.db.ExecContext(ctx, `UPDATE sports_leagues SET name = ?, abbreviation = ?, sport = ?, kind = ?,
		enabled = ?, provider_id = ?, group_filter = ?, name_filter = ?, time_zone = ?, days_back = ?, days_ahead = ?,
		refresh_interval_minutes = ?, updated_at = ? WHERE id = ?`,
		l.Name, l.Abbreviation, l.Sport, l.Kind, l.Enabled, l.ProviderID, l.GroupFilter, l.NameFilter, l.TimeZone,
		l.DaysBack, l.DaysAhead, l.RefreshIntervalMinutes, st.now().UTC(), id)
	if err != nil {
		return l, err
	}
	return st.GetLeague(ctx, id)
}

func applyLeagueInput(l *League, in LeagueInput) error {
	if in.Name != nil {
		l.Name = strings.TrimSpace(*in.Name)
	}
	if in.Abbreviation != nil {
		l.Abbreviation = strings.TrimSpace(*in.Abbreviation)
	}
	if in.Sport != nil {
		l.Sport = strings.TrimSpace(*in.Sport)
	}
	if in.Kind != nil {
		if !in.Kind.Valid() {
			return invalid("kind must be team, motorsport or other")
		}
		l.Kind = *in.Kind
	}
	if in.Enabled != nil {
		l.Enabled = *in.Enabled
	}
	if in.DaysBack != nil {
		if *in.DaysBack < 0 || *in.DaysBack > MaxDaysBack {
			return invalid("days_back must be 0-%d", MaxDaysBack)
		}
		l.DaysBack = *in.DaysBack
	}
	if in.DaysAhead != nil {
		if *in.DaysAhead < 1 || *in.DaysAhead > MaxDaysAhead {
			return invalid("days_ahead must be 1-%d", MaxDaysAhead)
		}
		l.DaysAhead = *in.DaysAhead
	}
	if in.RefreshIntervalMinutes != nil {
		v := *in.RefreshIntervalMinutes
		if v != 0 && (v < MinRefreshMinutes || v > MaxRefreshMinutes) {
			return invalid("refresh_interval_minutes must be 0 (manual) or %d-%d", MinRefreshMinutes, MaxRefreshMinutes)
		}
		l.RefreshIntervalMinutes = v
	}
	providerOnly := in.ProviderID != nil || in.GroupFilter != nil || in.NameFilter != nil || in.TimeZone != nil
	if providerOnly && l.Source != SourceProvider {
		return invalid("provider_id, group_filter, name_filter and time_zone only apply to provider leagues")
	}
	if in.ProviderID != nil {
		if *in.ProviderID == 0 {
			l.ProviderID = nil
		} else {
			v := *in.ProviderID
			l.ProviderID = &v
		}
	}
	for _, f := range []struct {
		in  *string
		dst *string
		lbl string
	}{{in.GroupFilter, &l.GroupFilter, "group_filter"}, {in.NameFilter, &l.NameFilter, "name_filter"}} {
		if f.in == nil {
			continue
		}
		v := strings.TrimSpace(*f.in)
		if _, err := regexp.Compile("(?i)" + v); err != nil {
			return invalid("%s is not a valid regular expression: %v", f.lbl, err)
		}
		*f.dst = v
	}
	if in.TimeZone != nil {
		tz := strings.TrimSpace(*in.TimeZone)
		if tz == "" {
			tz = "UTC"
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return invalid("time_zone %q is not a known IANA zone (e.g. America/New_York, Europe/London, UTC)", tz)
		}
		l.TimeZone = tz
	}
	if l.Source == SourceProvider && l.GroupFilter == "" && l.NameFilter == "" {
		return invalid("a provider league needs a group_filter or name_filter, so it reads only event streams")
	}
	return nil
}

func (st *Store) checkProvider(ctx context.Context, id *int64) error {
	if id == nil {
		return nil
	}
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM providers WHERE id = ?`, *id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("provider %d does not exist", *id)
	}
	return nil
}

// DeleteLeague removes a league with its teams and events.
func (st *Store) DeleteLeague(ctx context.Context, id int64) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM sports_leagues WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("league %d: %w", id, ErrNotFound)
	}
	return nil
}

// espnSport guesses sport and kind from an ESPN slug outside the catalog.
func espnSport(key string) (string, Kind) {
	sport, _, _ := strings.Cut(key, "/")
	switch sport {
	case "racing":
		return "Motorsport", KindMotorsport
	case "golf", "tennis", "mma", "boxing", "cycling":
		return titleCase(sport), KindOther
	}
	return titleCase(sport), KindTeam
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

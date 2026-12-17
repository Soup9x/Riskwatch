// Package redzone runs Auto-RedZone channels: virtual channels that cut to
// whichever game is most exciting right now, rated from ESPN's live game
// state (score, time left, red zone, power play, runners in scoring
// position). The channel is an ordinary channel (so it is in the HDHomeRun,
// M3U and Xtream outputs and the TV apps); its relay plays the chosen
// game's event channel and the splice package joins the cuts into one
// continuous stream.
package redzone

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/channels"
)

// ErrNotFound is returned for a channel id that is no RedZone channel.
var ErrNotFound = errors.New("RedZone channel not found")

// ValidationError is a bad input.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Defaults and bounds of the dwell time.
const (
	DefaultDwell = 120
	minDwell     = 30
	maxDwell     = 1800
)

// Config is a RedZone channel's settings, with its channel's basics.
type Config struct {
	ChannelID int64  `json:"channel_id"`
	Name      string `json:"name"`
	Number    *int   `json:"number"`
	Enabled   bool   `json:"enabled"`
	LogoURL   string `json:"logo_url"`
	// LeagueIDs limits it to these leagues' games (empty: every league).
	LeagueIDs []int64 `json:"league_ids"`
	// SourceIDs limits it to event channels of these automatic channel
	// sources (empty: any).
	SourceIDs []int64 `json:"source_ids"`
	// FollowedOnly keeps games of teams or leagues someone follows.
	FollowedOnly bool `json:"followed_only"`
	// MinDwellSeconds is how long a game stays on before a calmer switch.
	MinDwellSeconds int       `json:"min_dwell_seconds"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Input creates or updates a RedZone channel. Nil fields are unchanged on
// update and take defaults on create.
type Input struct {
	Name            *string  `json:"name"`
	Number          *int     `json:"number"`
	LeagueIDs       *[]int64 `json:"league_ids"`
	SourceIDs       *[]int64 `json:"source_ids"`
	FollowedOnly    *bool    `json:"followed_only"`
	MinDwellSeconds *int     `json:"min_dwell_seconds"`
}

// Store keeps RedZone channels.
type Store struct {
	db       *sql.DB
	channels *channels.Store
	now      func() time.Time
}

// NewStore returns a Store. chans creates and renames the channels.
func NewStore(db *sql.DB, chans *channels.Store, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, channels: chans, now: now}
}

const selectConfig = `SELECT r.channel_id, c.name, c.number, c.enabled, c.logo_url, r.league_ids, r.source_ids, r.followed_only,
	r.min_dwell_seconds, r.created_at, r.updated_at FROM redzone_channels r JOIN channels c ON c.id = r.channel_id`

func scanConfig(sc interface{ Scan(...any) error }) (Config, error) {
	var (
		c        Config
		num      sql.NullInt64
		lg, srcs string
	)
	if err := sc.Scan(&c.ChannelID, &c.Name, &num, &c.Enabled, &c.LogoURL, &lg, &srcs, &c.FollowedOnly, &c.MinDwellSeconds,
		&c.CreatedAt, &c.UpdatedAt); err != nil {
		return c, err
	}
	if num.Valid {
		n := int(num.Int64)
		c.Number = &n
	}
	c.LeagueIDs, c.SourceIDs = parseIDs(lg), parseIDs(srcs)
	return c, nil
}

// List returns every RedZone channel in number order.
func (st *Store) List(ctx context.Context) ([]Config, error) {
	rows, err := st.db.QueryContext(ctx, selectConfig+` ORDER BY CASE WHEN c.number IS NULL THEN 1 ELSE 0 END, c.number, c.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Config{}
	for rows.Next() {
		c, err := scanConfig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get returns one RedZone channel.
func (st *Store) Get(ctx context.Context, channelID int64) (Config, error) {
	c, err := scanConfig(st.db.QueryRowContext(ctx, selectConfig+` WHERE r.channel_id = ?`, channelID))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// Create makes the channel and its settings.
func (st *Store) Create(ctx context.Context, in Input) (Config, error) {
	name := "RedZone"
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	}
	if name == "" {
		return Config{}, &ValidationError{"name is required"}
	}
	cfg := Config{MinDwellSeconds: DefaultDwell, LeagueIDs: []int64{}, SourceIDs: []int64{}}
	if err := st.apply(ctx, &cfg, in); err != nil {
		return Config{}, err
	}
	ch, err := st.channels.Create(ctx, channels.Input{Name: &name, Number: in.Number})
	if err != nil {
		return Config{}, err
	}
	now := st.now().UTC()
	if _, err := st.db.ExecContext(ctx, `INSERT INTO redzone_channels (channel_id, league_ids, source_ids, followed_only,
		min_dwell_seconds, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, ch.ID, joinIDs(cfg.LeagueIDs),
		joinIDs(cfg.SourceIDs), cfg.FollowedOnly, cfg.MinDwellSeconds, now, now); err != nil {
		_ = st.channels.Delete(ctx, ch.ID)
		return Config{}, err
	}
	return st.Get(ctx, ch.ID)
}

// Update changes settings (and the channel's name and number).
func (st *Store) Update(ctx context.Context, channelID int64, in Input) (Config, error) {
	cfg, err := st.Get(ctx, channelID)
	if err != nil {
		return cfg, err
	}
	if err := st.apply(ctx, &cfg, in); err != nil {
		return cfg, err
	}
	if in.Name != nil || in.Number != nil {
		ci := channels.Input{Number: in.Number}
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" {
				return cfg, &ValidationError{"name is required"}
			}
			ci.Name = &n
		}
		if _, err := st.channels.Update(ctx, channelID, ci); err != nil {
			return cfg, err
		}
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE redzone_channels SET league_ids = ?, source_ids = ?, followed_only = ?,
		min_dwell_seconds = ?, updated_at = ? WHERE channel_id = ?`, joinIDs(cfg.LeagueIDs), joinIDs(cfg.SourceIDs),
		cfg.FollowedOnly, cfg.MinDwellSeconds, st.now().UTC(), channelID); err != nil {
		return cfg, err
	}
	return st.Get(ctx, channelID)
}

// Delete removes the channel.
func (st *Store) Delete(ctx context.Context, channelID int64) error {
	if _, err := st.Get(ctx, channelID); err != nil {
		return err
	}
	return st.channels.Delete(ctx, channelID)
}

func (st *Store) apply(ctx context.Context, cfg *Config, in Input) error {
	if in.LeagueIDs != nil {
		ids, err := st.existing(ctx, "sports_leagues", *in.LeagueIDs)
		if err != nil {
			return err
		}
		cfg.LeagueIDs = ids
	}
	if in.SourceIDs != nil {
		ids, err := st.existing(ctx, "auto_sources", *in.SourceIDs)
		if err != nil {
			return err
		}
		cfg.SourceIDs = ids
	}
	if in.FollowedOnly != nil {
		cfg.FollowedOnly = *in.FollowedOnly
	}
	if in.MinDwellSeconds != nil {
		d := *in.MinDwellSeconds
		if d < minDwell || d > maxDwell {
			return &ValidationError{fmt.Sprintf("min_dwell_seconds must be %d-%d", minDwell, maxDwell)}
		}
		cfg.MinDwellSeconds = d
	}
	return nil
}

// existing checks that every id names a row of table (a constant).
func (st *Store) existing(ctx context.Context, table string, ids []int64) ([]int64, error) {
	out := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var one int
		//nolint:gosec // G202: table is one of two constants
		err := st.db.QueryRowContext(ctx, `SELECT 1 FROM `+table+` WHERE id = ?`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			what := "league"
			if table == "auto_sources" {
				what = "automatic channel source"
			}
			return nil, &ValidationError{fmt.Sprintf("no %s with id %d", what, id)}
		}
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// IsRedZone reports whether a channel is a RedZone channel and its name.
func (st *Store) IsRedZone(ctx context.Context, channelID int64) (string, bool, error) {
	var name string
	err := st.db.QueryRowContext(ctx, `SELECT c.name FROM redzone_channels r JOIN channels c ON c.id = r.channel_id
		WHERE r.channel_id = ? AND c.enabled = ?`, channelID, true).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

// Channels returns the ids of every RedZone channel.
func (st *Store) Channels(ctx context.Context) (map[int64]bool, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT channel_id FROM redzone_channels`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func parseIDs(s string) []int64 {
	out := []int64{}
	for _, p := range strings.Split(s, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && id > 0 {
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

// placeholders returns "?, ?, ?" and the ids as arguments.
func placeholders(ids []int64) (string, []any) {
	q := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		q[i], args[i] = "?", id
	}
	return strings.Join(q, ", "), args
}

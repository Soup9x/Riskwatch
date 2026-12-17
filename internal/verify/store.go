package verify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Settings are the admin's choices, kept in the settings table.
type Settings struct {
	// Enabled turns caption checks on.
	Enabled bool `json:"enabled"`
	// OpenStreams lets background checks open a stream on a free provider
	// connection. Off, only streams someone is already watching are read.
	OpenStreams bool `json:"open_streams"`
}

// SettingsInput is a partial update.
type SettingsInput struct {
	Enabled     *bool `json:"enabled"`
	OpenStreams *bool `json:"open_streams"`
}

const (
	keyEnabled     = "verify.enabled"
	keyOpenStreams = "verify.open_streams"
)

// ErrNotFound is returned for a missing check.
var ErrNotFound = errors.New("not found")

// Check is the latest check of a stream.
type Check struct {
	StreamID     int64  `json:"stream_id"`
	StreamName   string `json:"stream_name"`
	ProviderName string `json:"provider_name"`
	ChannelID    *int64 `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	// EventID is the game the stream is labelled with.
	EventID    *int64    `json:"event_id"`
	EventTitle string    `json:"event_title"`
	CheckedAt  time.Time `json:"checked_at"`
	Verdict    string    `json:"verdict"`
	Reason     string    `json:"reason"`
	// DetectedEventID is the game the stream seems to show (wrong, or
	// the runner-up of an unknown "mixed" result).
	DetectedEventID *int64   `json:"detected_event_id"`
	DetectedTitle   string   `json:"detected_title"`
	ExpectedScore   float64  `json:"expected_score"`
	DetectedScore   float64  `json:"detected_score"`
	Heard           []string `json:"heard"`
	Seconds         int      `json:"seconds"`
	// Shared: the sample came from a stream someone was watching.
	Shared  bool `json:"shared"`
	Ignored bool `json:"ignored"`
	// Current is false once the stream is labelled with another game or
	// the check is older than wrongValid: the verdict no longer applies.
	Current bool `json:"current"`
}

// wrongValid is how long a wrong verdict demotes a stream without a
// recheck (rechecks come every checkEvery while the game is on).
const wrongValid = time.Hour

// Store reads and writes checks and settings.
type Store struct {
	db  *sql.DB
	now func() time.Time

	mu    sync.RWMutex
	cache Settings
}

// NewStore loads settings from db.
func NewStore(ctx context.Context, db *sql.DB, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	st := &Store{db: db, now: now}
	s, err := st.load(ctx)
	if err != nil {
		return nil, err
	}
	st.cache = s
	return st, nil
}

// Settings returns the cached settings.
func (st *Store) Settings() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cache
}

func (st *Store) load(ctx context.Context) (Settings, error) {
	s := Settings{Enabled: true, OpenStreams: true}
	rows, err := st.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key IN (?, ?)`, keyEnabled, keyOpenStreams)
	if err != nil {
		return s, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return s, err
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			continue
		}
		switch k {
		case keyEnabled:
			s.Enabled = b
		case keyOpenStreams:
			s.OpenStreams = b
		}
	}
	return s, rows.Err()
}

// UpdateSettings stores a partial update.
func (st *Store) UpdateSettings(ctx context.Context, in SettingsInput) (Settings, error) {
	kv := map[string]bool{}
	if in.Enabled != nil {
		kv[keyEnabled] = *in.Enabled
	}
	if in.OpenStreams != nil {
		kv[keyOpenStreams] = *in.OpenStreams
	}
	now := st.now().UTC()
	for k, v := range kv {
		if _, err := st.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, strconv.FormatBool(v), now); err != nil {
			return Settings{}, err
		}
	}
	s, err := st.load(ctx)
	if err != nil {
		return s, err
	}
	st.mu.Lock()
	st.cache = s
	st.mu.Unlock()
	return s, nil
}

// record is what a finished check stores.
type record struct {
	StreamID, ChannelID, EventID int64
	Result                       Result
	Seconds                      int
	Shared                       bool
}

// save upserts a stream's latest check and returns the previous one (nil
// if none). A dismissal survives rechecks against the same game.
func (st *Store) save(ctx context.Context, rec record) (*Check, error) {
	prev, err := st.get(ctx, rec.StreamID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	r := rec.Result
	var detected any
	if r.DetectedEvent != 0 {
		detected = r.DetectedEvent
	}
	heard := strings.Join(r.Heard, "\n")
	if len(heard) > 500 {
		heard = heard[:500]
		if i := strings.LastIndexByte(heard, '\n'); i > 0 {
			heard = heard[:i]
		}
	}
	_, err = st.db.ExecContext(ctx, `INSERT INTO stream_checks (stream_id, channel_id, event_id, checked_at, verdict, reason,
		detected_event_id, expected_score, detected_score, heard, seconds, shared, ignored)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (stream_id) DO UPDATE SET channel_id = excluded.channel_id, event_id = excluded.event_id,
			checked_at = excluded.checked_at, verdict = excluded.verdict, reason = excluded.reason,
			detected_event_id = excluded.detected_event_id, expected_score = excluded.expected_score,
			detected_score = excluded.detected_score, heard = excluded.heard, seconds = excluded.seconds,
			shared = excluded.shared,
			ignored = CASE WHEN stream_checks.event_id = excluded.event_id THEN stream_checks.ignored ELSE excluded.ignored END`,
		rec.StreamID, rec.ChannelID, rec.EventID, st.now().UTC(), r.Verdict, r.Reason, detected, r.Expected, r.Detected,
		heard, rec.Seconds, rec.Shared, false)
	return prev, err
}

// SetIgnored dismisses (or restores) a stream's wrong verdict.
func (st *Store) SetIgnored(ctx context.Context, streamID int64, ignored bool) (Check, error) {
	res, err := st.db.ExecContext(ctx, `UPDATE stream_checks SET ignored = ? WHERE stream_id = ?`, ignored, streamID)
	if err != nil {
		return Check{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Check{}, fmt.Errorf("check of stream %d: %w", streamID, ErrNotFound)
	}
	c, err := st.get(ctx, streamID)
	if err != nil {
		return Check{}, err
	}
	return *c, nil
}

const checkCols = `sc.stream_id, s.name, p.name, sc.channel_id, COALESCE(c.name, ''), sc.event_id, COALESCE(e.name, ''),
	sc.checked_at, sc.verdict, sc.reason, sc.detected_event_id, COALESCE(d.name, ''), sc.expected_score, sc.detected_score,
	sc.heard, sc.seconds, sc.shared, sc.ignored, ca.event_id`

const checkFrom = ` FROM stream_checks sc
	JOIN streams s ON s.id = sc.stream_id
	JOIN providers p ON p.id = s.provider_id
	LEFT JOIN channels c ON c.id = sc.channel_id
	LEFT JOIN channel_auto ca ON ca.channel_id = sc.channel_id
	LEFT JOIN sports_events e ON e.id = sc.event_id
	LEFT JOIN sports_events d ON d.id = sc.detected_event_id`

func (st *Store) scan(row interface{ Scan(...any) error }) (Check, error) {
	var (
		c                      Check
		chID, evID, det, curEv sql.NullInt64
		heard                  string
	)
	err := row.Scan(&c.StreamID, &c.StreamName, &c.ProviderName, &chID, &c.ChannelName, &evID, &c.EventTitle, &c.CheckedAt,
		&c.Verdict, &c.Reason, &det, &c.DetectedTitle, &c.ExpectedScore, &c.DetectedScore, &heard, &c.Seconds, &c.Shared,
		&c.Ignored, &curEv)
	if err != nil {
		return c, err
	}
	if chID.Valid {
		c.ChannelID = &chID.Int64
	}
	if evID.Valid {
		c.EventID = &evID.Int64
	}
	if det.Valid {
		c.DetectedEventID = &det.Int64
	}
	c.Heard = []string{}
	if heard != "" {
		c.Heard = strings.Split(heard, "\n")
	}
	c.Current = evID.Valid && curEv.Valid && evID.Int64 == curEv.Int64 && st.now().Sub(c.CheckedAt) < wrongValid
	return c, nil
}

func (st *Store) get(ctx context.Context, streamID int64) (*Check, error) {
	c, err := st.scan(st.db.QueryRowContext(ctx, `SELECT `+checkCols+checkFrom+` WHERE sc.stream_id = ?`, streamID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("check of stream %d: %w", streamID, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Filter narrows List.
type Filter struct {
	// Verdict keeps one verdict; "" keeps all.
	Verdict string
	// Current keeps checks that still apply (see Check.Current), and for
	// wrong ones, those not dismissed.
	Current       bool
	Limit, Offset int
}

// List returns checks, wrong ones first, newest first.
func (st *Store) List(ctx context.Context, f Filter) ([]Check, int, error) {
	where := []string{"1 = 1"}
	var args []any
	if f.Verdict != "" {
		where = append(where, "sc.verdict = ?")
		args = append(args, f.Verdict)
	}
	if f.Current {
		where = append(where, "sc.event_id = ca.event_id", "sc.checked_at >= ?", "NOT sc.ignored")
		args = append(args, st.now().UTC().Add(-wrongValid))
	}
	w := " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+checkFrom+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	//nolint:gosec // G202: w is fixed clauses with ? placeholders
	rows, err := st.db.QueryContext(ctx, `SELECT `+checkCols+checkFrom+w+`
		ORDER BY CASE sc.verdict WHEN 'wrong' THEN 0 WHEN 'unknown' THEN 1 ELSE 2 END, sc.checked_at DESC, sc.stream_id
		LIMIT ? OFFSET ?`, append(args, f.Limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Check{}
	for rows.Next() {
		c, err := st.scan(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// Latest returns the checks of streams, by stream id.
func (st *Store) Latest(ctx context.Context, ids []int64) (map[int64]Check, error) {
	out := map[int64]Check{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	//nolint:gosec // G202: only "?" placeholders are joined into the query
	rows, err := st.db.QueryContext(ctx, `SELECT `+checkCols+checkFrom+` WHERE sc.stream_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		c, err := st.scan(rows)
		if err != nil {
			return nil, err
		}
		out[c.StreamID] = c
	}
	return out, rows.Err()
}

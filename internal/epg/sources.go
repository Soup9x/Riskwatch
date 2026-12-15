// Package epg is the electronic programme guide: XMLTV sources and their
// streaming import, matching guide channels to Riskwatch channels with a
// confidence score, manual overrides, dummy (placeholder) programmes and the
// guide grid queries.
package epg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/secrets"
)

// Kind is the type of guide source.
type Kind string

// Source kinds.
const (
	KindURL      Kind = "xmltv_url"
	KindUpload   Kind = "xmltv_upload"
	KindProvider Kind = "provider"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool { return k == KindURL || k == KindUpload || k == KindProvider }

// Errors returned to API callers.
var (
	ErrNotFound          = errors.New("not found")
	ErrAlreadyRefreshing = errors.New("a refresh of this guide source is already running")
)

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Source limits.
const (
	MinRefreshMinutes     = 30
	MaxRefreshMinutes     = 7 * 24 * 60
	DefaultRefreshMinutes = 360
	maxOffsetMinutes      = 24 * 60
)

// Source is a guide source as shown to admins. It never carries the URL.
type Source struct {
	ID                     int64      `json:"id"`
	Name                   string     `json:"name"`
	Kind                   Kind       `json:"kind"`
	Enabled                bool       `json:"enabled"`
	SourceHost             string     `json:"source_host"`
	ProviderID             *int64     `json:"provider_id"`
	ProviderName           string     `json:"provider_name"`
	Priority               int        `json:"priority"`
	TimeOffsetMinutes      int        `json:"time_offset_minutes"`
	RefreshIntervalMinutes int        `json:"refresh_interval_minutes"`
	ChannelCount           int        `json:"channel_count"`
	ProgrammeCount         int        `json:"programme_count"`
	GuideStart             *time.Time `json:"guide_start"`
	GuideEnd               *time.Time `json:"guide_end"`
	LastRefreshAt          *time.Time `json:"last_refresh_at"`
	LastSuccessAt          *time.Time `json:"last_success_at"`
	LastError              string     `json:"last_error"`
	Refreshing             bool       `json:"refreshing"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// SourceInput creates or updates a source. Nil fields are unchanged on
// update. URL is write-only: nil or empty on update keeps the stored one.
type SourceInput struct {
	Name                   *string `json:"name"`
	Kind                   *Kind   `json:"kind"`
	Enabled                *bool   `json:"enabled"`
	URL                    *string `json:"url"`
	ProviderID             *int64  `json:"provider_id"`
	Priority               *int    `json:"priority"`
	TimeOffsetMinutes      *int    `json:"time_offset_minutes"`
	RefreshIntervalMinutes *int    `json:"refresh_interval_minutes"`
}

// Store is the EPG repository.
type Store struct {
	db  *sql.DB
	box *secrets.Box
	now func() time.Time
}

// NewStore returns a Store.
func NewStore(db *sql.DB, box *secrets.Box, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, box: box, now: now}
}

const sourceCols = `s.id, s.name, s.kind, s.enabled, s.url_enc, s.provider_id, COALESCE(p.name, ''), s.priority,
	s.time_offset_minutes, s.refresh_interval_minutes, s.channel_count, s.programme_count, s.guide_start, s.guide_end,
	s.last_refresh_at, s.last_success_at, s.last_error, s.created_at, s.updated_at`

const sourceFrom = ` FROM epg_sources s LEFT JOIN providers p ON p.id = s.provider_id`

func (st *Store) scanSource(row interface{ Scan(...any) error }) (Source, error) {
	var (
		s                          Source
		urlEnc                     string
		provID                     sql.NullInt64
		gStart, gEnd, lastR, lastS sql.NullTime
	)
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Enabled, &urlEnc, &provID, &s.ProviderName, &s.Priority,
		&s.TimeOffsetMinutes, &s.RefreshIntervalMinutes, &s.ChannelCount, &s.ProgrammeCount, &gStart, &gEnd,
		&lastR, &lastS, &s.LastError, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	if provID.Valid {
		s.ProviderID = &provID.Int64
	}
	s.GuideStart, s.GuideEnd = timePtr(gStart), timePtr(gEnd)
	s.LastRefreshAt, s.LastSuccessAt = timePtr(lastR), timePtr(lastS)
	if urlEnc != "" {
		if raw, err := st.box.Open(urlEnc); err == nil {
			if u, err := url.Parse(raw); err == nil {
				s.SourceHost = u.Host
			}
		}
	}
	return s, nil
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

// ListSources returns all sources by priority, then name.
func (st *Store) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+sourceCols+sourceFrom+` ORDER BY s.priority, LOWER(s.name), s.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Source{}
	for rows.Next() {
		s, err := st.scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetSource returns one source.
func (st *Store) GetSource(ctx context.Context, id int64) (Source, error) {
	s, err := st.scanSource(st.db.QueryRowContext(ctx, `SELECT `+sourceCols+sourceFrom+` WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// CreateSource validates in and inserts a source.
func (st *Store) CreateSource(ctx context.Context, in SourceInput) (Source, error) {
	if in.Kind == nil || !in.Kind.Valid() {
		return Source{}, invalid("kind must be xmltv_url, xmltv_upload or provider")
	}
	s := Source{Kind: *in.Kind, Enabled: true, RefreshIntervalMinutes: DefaultRefreshMinutes}
	rawURL, err := st.applyInput(ctx, &s, in, true)
	if err != nil {
		return Source{}, err
	}
	urlEnc := ""
	if rawURL != "" {
		if urlEnc, err = st.box.Seal(rawURL); err != nil {
			return Source{}, err
		}
	}
	now := st.now().UTC()
	res, err := st.db.ExecContext(ctx, `INSERT INTO epg_sources
		(name, kind, enabled, url_enc, provider_id, priority, time_offset_minutes, refresh_interval_minutes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.Kind, s.Enabled, urlEnc, s.ProviderID, s.Priority, s.TimeOffsetMinutes, s.RefreshIntervalMinutes, now, now)
	if err != nil {
		return Source{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Source{}, err
	}
	return st.GetSource(ctx, id)
}

// UpdateSource applies a partial update.
func (st *Store) UpdateSource(ctx context.Context, id int64, in SourceInput) (Source, error) {
	s, err := st.GetSource(ctx, id)
	if err != nil {
		return s, err
	}
	if in.Kind != nil && *in.Kind != s.Kind {
		return s, invalid("a guide source's kind cannot be changed; add a new source instead")
	}
	if in.ProviderID != nil && (s.ProviderID == nil || *in.ProviderID != *s.ProviderID) {
		return s, invalid("a guide source's provider cannot be changed; add a new source instead")
	}
	rawURL, err := st.applyInput(ctx, &s, in, false)
	if err != nil {
		return s, err
	}
	if rawURL != "" {
		enc, err := st.box.Seal(rawURL)
		if err != nil {
			return s, err
		}
		if _, err := st.db.ExecContext(ctx, `UPDATE epg_sources SET url_enc = ? WHERE id = ?`, enc, id); err != nil {
			return s, err
		}
	}
	_, err = st.db.ExecContext(ctx, `UPDATE epg_sources SET name = ?, enabled = ?, priority = ?, time_offset_minutes = ?,
		refresh_interval_minutes = ?, updated_at = ? WHERE id = ?`,
		s.Name, s.Enabled, s.Priority, s.TimeOffsetMinutes, s.RefreshIntervalMinutes, st.now().UTC(), id)
	if err != nil {
		return s, err
	}
	return st.GetSource(ctx, id)
}

// applyInput validates in onto s and returns a new URL to seal, if any.
func (st *Store) applyInput(ctx context.Context, s *Source, in SourceInput, create bool) (string, error) {
	if in.Name != nil {
		s.Name = strings.TrimSpace(*in.Name)
	}
	if s.Name == "" || len(s.Name) > 100 {
		return "", invalid("name is required (at most 100 characters)")
	}
	if in.Enabled != nil {
		s.Enabled = *in.Enabled
	}
	if in.Priority != nil {
		if *in.Priority < 0 || *in.Priority > 1000 {
			return "", invalid("priority must be between 0 and 1000")
		}
		s.Priority = *in.Priority
	}
	if in.TimeOffsetMinutes != nil {
		if *in.TimeOffsetMinutes < -maxOffsetMinutes || *in.TimeOffsetMinutes > maxOffsetMinutes {
			return "", invalid("time offset must be within ±24 hours")
		}
		s.TimeOffsetMinutes = *in.TimeOffsetMinutes
	}
	if in.RefreshIntervalMinutes != nil {
		n := *in.RefreshIntervalMinutes
		if n != 0 && (n < MinRefreshMinutes || n > MaxRefreshMinutes) {
			return "", invalid("refresh interval must be 0 (manual) or between %d minutes and 7 days", MinRefreshMinutes)
		}
		s.RefreshIntervalMinutes = n
	}

	var rawURL string
	switch s.Kind {
	case KindURL:
		if in.URL != nil && strings.TrimSpace(*in.URL) != "" {
			u, err := url.Parse(strings.TrimSpace(*in.URL))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return "", invalid("url must be an http(s) URL")
			}
			rawURL = u.String()
		} else if create {
			return "", invalid("url is required")
		}
		if rawURL != "" && !st.box.HasKey() {
			return "", secrets.ErrNoKey
		}
	case KindProvider:
		if create {
			if in.ProviderID == nil {
				return "", invalid("provider_id is required")
			}
			var kind string
			err := st.db.QueryRowContext(ctx, `SELECT kind FROM providers WHERE id = ?`, *in.ProviderID).Scan(&kind)
			if errors.Is(err, sql.ErrNoRows) {
				return "", invalid("provider %d does not exist", *in.ProviderID)
			}
			if err != nil {
				return "", err
			}
			if kind != "xtream" {
				return "", invalid("only Xtream Codes providers publish a guide; add the playlist's XMLTV URL as its own source")
			}
			s.ProviderID = in.ProviderID
		}
		if in.URL != nil && *in.URL != "" {
			return "", invalid("a provider guide uses the provider's own credentials; url must be empty")
		}
	case KindUpload:
		if in.URL != nil && *in.URL != "" {
			return "", invalid("an uploaded guide has no url")
		}
		if create {
			s.RefreshIntervalMinutes = 0
		}
	}
	return rawURL, nil
}

// DeleteSource deletes a source with its channels and programmes. Channels
// mapped to its guide channels fall back to auto matching.
func (st *Store) DeleteSource(ctx context.Context, id int64) error {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM channel_epg WHERE mode IN ('auto', 'manual') AND epg_channel_id IN
		(SELECT id FROM epg_channels WHERE source_id = ?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM epg_sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// sourceURL returns the URL to download and the user agent to send.
func (st *Store) sourceURL(ctx context.Context, id int64, guideURL func(context.Context, int64) (string, string, error)) (Kind, string, string, error) {
	var (
		kind   Kind
		urlEnc string
		provID sql.NullInt64
	)
	err := st.db.QueryRowContext(ctx, `SELECT kind, url_enc, provider_id FROM epg_sources WHERE id = ?`, id).Scan(&kind, &urlEnc, &provID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", ErrNotFound
	}
	if err != nil {
		return "", "", "", err
	}
	switch kind {
	case KindURL:
		raw, err := st.box.Open(urlEnc)
		return kind, raw, "", err
	case KindProvider:
		if !provID.Valid || guideURL == nil {
			return kind, "", "", errors.New("the provider of this guide source no longer exists")
		}
		u, ua, err := guideURL(ctx, provID.Int64)
		return kind, u, ua, err
	}
	return kind, "", "", nil
}

// Refresh is one refresh attempt of a source.
type Refresh struct {
	ID         int64     `json:"id"`
	SourceID   int64     `json:"source_id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Status     string    `json:"status"`
	Channels   int       `json:"channels"`
	Programmes int       `json:"programmes"`
	Skipped    int       `json:"skipped"`
	Message    string    `json:"message"`
}

// Refreshes lists a source's recent refreshes, newest first.
func (st *Store) Refreshes(ctx context.Context, id int64) ([]Refresh, error) {
	if _, err := st.GetSource(ctx, id); err != nil {
		return nil, err
	}
	rows, err := st.db.QueryContext(ctx, `SELECT id, source_id, started_at, finished_at, status, channels, programmes, skipped, message
		FROM epg_refreshes WHERE source_id = ? ORDER BY id DESC LIMIT 20`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Refresh{}
	for rows.Next() {
		var r Refresh
		if err := rows.Scan(&r.ID, &r.SourceID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Channels, &r.Programmes, &r.Skipped, &r.Message); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

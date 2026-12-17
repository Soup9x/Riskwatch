package auto

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type userLink struct {
	mode    string
	eventID int64
}

// userLinks returns the manual and ignored stream links.
func (st *Store) userLinks(ctx context.Context) (map[int64]userLink, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT stream_id, mode, COALESCE(event_id, 0) FROM event_stream_links
		WHERE mode IN ('manual', 'ignored')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]userLink{}
	for rows.Next() {
		var (
			id int64
			l  userLink
		)
		if err := rows.Scan(&id, &l.mode, &l.eventID); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

// LinkInput is the user's decision for one stream: link it to an event
// (mode manual), say it is not an event (mode ignored), or hand it back to
// the matcher (mode auto).
type LinkInput struct {
	Mode    string `json:"mode"`
	EventID *int64 `json:"event_id"`
}

// SetLink stores the user's decision for a stream.
func (st *Store) SetLink(ctx context.Context, streamID int64, in LinkInput) error {
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM streams WHERE id = ?`, streamID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("stream %d: %w", streamID, ErrNotFound)
	}
	now := st.now().UTC()
	switch in.Mode {
	case "auto":
		if in.EventID != nil {
			return invalid("event_id is only allowed with mode manual")
		}
		_, err := st.db.ExecContext(ctx, `DELETE FROM event_stream_links WHERE stream_id = ?`, streamID)
		return err
	case "ignored":
		if in.EventID != nil {
			return invalid("event_id is only allowed with mode manual")
		}
		_, err := st.db.ExecContext(ctx, `INSERT INTO event_stream_links (stream_id, event_id, mode, confidence, reason, updated_at)
			VALUES (?, NULL, 'ignored', 0, 'not an event (set by you)', ?)
			ON CONFLICT (stream_id) DO UPDATE SET event_id = NULL, mode = 'ignored', confidence = 0,
			reason = excluded.reason, updated_at = excluded.updated_at`, streamID, now)
		return err
	case "manual":
		if in.EventID == nil {
			return invalid("event_id is required with mode manual")
		}
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sports_events WHERE id = ? AND removed_at IS NULL`,
			*in.EventID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("event %d does not exist", *in.EventID)
		}
		_, err := st.db.ExecContext(ctx, `INSERT INTO event_stream_links (stream_id, event_id, mode, confidence, reason, updated_at)
			VALUES (?, ?, 'manual', 1, 'linked by you', ?)
			ON CONFLICT (stream_id) DO UPDATE SET event_id = excluded.event_id, mode = 'manual', confidence = 1,
			reason = excluded.reason, updated_at = excluded.updated_at`, streamID, *in.EventID, now)
		return err
	}
	return invalid("mode must be auto, manual or ignored")
}

// Issue is a problem automatic management could not solve.
type Issue struct {
	ID           int64      `json:"id"`
	Kind         string     `json:"kind"`
	Message      string     `json:"message"`
	StreamID     *int64     `json:"stream_id"`
	StreamName   string     `json:"stream_name"`
	ProviderName string     `json:"provider_name"`
	ChannelID    *int64     `json:"channel_id"`
	ChannelName  string     `json:"channel_name"`
	Dismissed    bool       `json:"dismissed"`
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`
	AlertedAt    *time.Time `json:"alerted_at"`
	// StreamGroup is the provider's group of the stream, if any.
	StreamGroup string `json:"stream_group"`
	// League is the series the stream name (or its group, or its best
	// candidate) points to, such as "NFL" or "NCAAF"; empty when unknown.
	// The Fix screen groups issues by it.
	League string `json:"league"`
	// Candidates are the closest scheduled events (stream issues only).
	Candidates []Match `json:"candidates"`
}

// IssueSummary counts open issues per kind.
type IssueSummary struct {
	Total         int `json:"total"`
	Unmatched     int `json:"unmatched_event"`
	LowConfidence int `json:"low_confidence"`
	NoGuide       int `json:"no_guide"`
	Dismissed     int `json:"dismissed"`
}

// ListIssues returns open issues (dismissed ones too when asked), newest
// first, and counts.
func (st *Store) ListIssues(ctx context.Context, kind string, withDismissed bool) ([]Issue, IssueSummary, error) {
	var sum IssueSummary
	if err := st.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN NOT dismissed THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN NOT dismissed AND kind = 'unmatched_event' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN NOT dismissed AND kind = 'low_confidence' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN NOT dismissed AND kind = 'no_guide' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN dismissed THEN 1 ELSE 0 END), 0) FROM auto_issues`).
		Scan(&sum.Total, &sum.Unmatched, &sum.LowConfidence, &sum.NoGuide, &sum.Dismissed); err != nil {
		return nil, sum, err
	}
	q := `SELECT i.id, i.kind, i.message, i.stream_id, COALESCE(s.name, ''), COALESCE(p.name, ''), i.channel_id,
		COALESCE(c.name, ''), i.dismissed, i.first_seen_at, i.last_seen_at, i.alerted_at, COALESCE(s.group_title, '')
		FROM auto_issues i LEFT JOIN streams s ON s.id = i.stream_id LEFT JOIN providers p ON p.id = s.provider_id
		LEFT JOIN channels c ON c.id = i.channel_id WHERE 1 = 1`
	var args []any
	if !withDismissed {
		q += ` AND NOT i.dismissed`
	}
	switch kind {
	case "":
	case IssueUnmatched, IssueLowConfidence, IssueNoGuide:
		q += ` AND i.kind = ?`
		args = append(args, kind)
	default:
		return nil, sum, invalid("kind must be unmatched_event, low_confidence or no_guide")
	}
	rows, err := st.db.QueryContext(ctx, q+` ORDER BY i.first_seen_at DESC, i.id DESC LIMIT 500`, args...)
	if err != nil {
		return nil, sum, err
	}
	defer func() { _ = rows.Close() }()
	out := []Issue{}
	for rows.Next() {
		var (
			is               Issue
			streamID, chanID sql.NullInt64
			alerted          sql.NullTime
		)
		if err := rows.Scan(&is.ID, &is.Kind, &is.Message, &streamID, &is.StreamName, &is.ProviderName, &chanID,
			&is.ChannelName, &is.Dismissed, &is.FirstSeenAt, &is.LastSeenAt, &alerted, &is.StreamGroup); err != nil {
			return nil, sum, err
		}
		if streamID.Valid {
			is.StreamID = &streamID.Int64
		}
		if chanID.Valid {
			is.ChannelID = &chanID.Int64
		}
		if alerted.Valid {
			t := alerted.Time.UTC()
			is.AlertedAt = &t
		}
		is.FirstSeenAt, is.LastSeenAt = is.FirstSeenAt.UTC(), is.LastSeenAt.UTC()
		is.Candidates = []Match{}
		out = append(out, is)
	}
	return out, sum, rows.Err()
}

// DismissIssue hides an issue (or shows it again) until it goes away.
func (st *Store) DismissIssue(ctx context.Context, id int64, dismissed bool) error {
	res, err := st.db.ExecContext(ctx, `UPDATE auto_issues SET dismissed = ? WHERE id = ?`, dismissed, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("issue %d: %w", id, ErrNotFound)
	}
	return nil
}

// streamParse returns a stream's name and the time zone of the source that
// claims it, for candidate lookups.
func (st *Store) streamName(ctx context.Context, id int64) (string, error) {
	var name string
	err := st.db.QueryRowContext(ctx, `SELECT name FROM streams WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("stream %d: %w", id, ErrNotFound)
	}
	return name, err
}

// Ignored is an automatic channel the user deleted.
type Ignored struct {
	Key       string    `json:"key"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	// Listed: a source still produces this channel (as of the last run).
	// Otherwise the entry clears itself an hour after deletion.
	Listed bool `json:"listed"`
}

// ListIgnored returns deleted automatic channels, newest first.
func (st *Store) ListIgnored(ctx context.Context) ([]Ignored, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT auto_key, name, created_at, listed FROM auto_ignores ORDER BY created_at DESC, auto_key LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Ignored{}
	for rows.Next() {
		var i Ignored
		if err := rows.Scan(&i.Key, &i.Name, &i.CreatedAt, &i.Listed); err != nil {
			return nil, err
		}
		i.CreatedAt = i.CreatedAt.UTC()
		out = append(out, i)
	}
	return out, rows.Err()
}

// RestoreAllIgnored lets automatic management create every deleted channel
// again. It returns how many there were.
func (st *Store) RestoreAllIgnored(ctx context.Context) (int64, error) {
	res, err := st.db.ExecContext(ctx, `DELETE FROM auto_ignores`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ClearFinishedIgnored drops entries no source produces any more, without
// waiting for the hour's grace. It returns how many there were.
func (st *Store) ClearFinishedIgnored(ctx context.Context) (int64, error) {
	res, err := st.db.ExecContext(ctx, `DELETE FROM auto_ignores WHERE listed = ?`, false)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RestoreIgnored lets automatic management create a deleted channel again.
func (st *Store) RestoreIgnored(ctx context.Context, key string) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM auto_ignores WHERE auto_key = ?`, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("ignored channel %q: %w", key, ErrNotFound)
	}
	return nil
}

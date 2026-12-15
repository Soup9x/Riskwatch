package providers

import (
	"context"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/search"
)

// Stream is a provider stream as shown in the API. The URL is never exposed.
type Stream struct {
	ID           int64      `json:"id"`
	ProviderID   int64      `json:"provider_id"`
	ProviderName string     `json:"provider_name"`
	Name         string     `json:"name"`
	GroupTitle   string     `json:"group_title"`
	TvgID        string     `json:"tvg_id"`
	TvgName      string     `json:"tvg_name"`
	TvgLogo      string     `json:"tvg_logo"`
	TvgChno      string     `json:"tvg_chno"`
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	RemovedAt    *time.Time `json:"removed_at"`
	ChannelCount int        `json:"channel_count"`
}

// StreamFilter narrows ListStreams.
type StreamFilter struct {
	ProviderID     int64
	Group          *string
	Query          string
	Unassigned     bool
	IncludeRemoved bool
	Limit, Offset  int
}

// StreamColumns is the SELECT list matching ScanStream, for other packages
// that join streams (aliased s, providers aliased p).
const StreamColumns = `s.id, s.provider_id, p.name, s.name, s.group_title, s.tvg_id, s.tvg_name, s.tvg_logo, s.tvg_chno,
	s.first_seen_at, s.removed_at, (SELECT COUNT(*) FROM channel_streams cs WHERE cs.stream_id = s.id)`

// ScanStream scans a row selected with StreamColumns.
func ScanStream(row interface{ Scan(...any) error }) (Stream, error) {
	var (
		s       Stream
		removed nullTime
	)
	err := row.Scan(&s.ID, &s.ProviderID, &s.ProviderName, &s.Name, &s.GroupTitle, &s.TvgID, &s.TvgName, &s.TvgLogo,
		&s.TvgChno, &s.FirstSeenAt, &removed, &s.ChannelCount)
	s.RemovedAt = removed.ptr()
	return s, err
}

// ListStreams returns a page of streams and the total matching count.
func (st *Store) ListStreams(ctx context.Context, f StreamFilter) ([]Stream, int, error) {
	var (
		where []string
		args  []any
	)
	if f.ProviderID != 0 {
		where = append(where, "s.provider_id = ?")
		args = append(args, f.ProviderID)
	}
	if f.Group != nil {
		where = append(where, "s.group_title = ?")
		args = append(args, *f.Group)
	}
	if cond, a := search.Clause(f.Query, "LOWER(s.name) LIKE ?", "LOWER(s.group_title) LIKE ?",
		"LOWER(s.tvg_id) LIKE ?", "LOWER(s.tvg_name) LIKE ?", "LOWER(p.name) LIKE ?"); cond != "" {
		where = append(where, cond)
		args = append(args, a...)
	}
	if !f.IncludeRemoved {
		where = append(where, "s.removed_at IS NULL")
	}
	if f.Unassigned {
		where = append(where, "NOT EXISTS (SELECT 1 FROM channel_streams cs WHERE cs.stream_id = s.id)")
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	from := ` FROM streams s JOIN providers p ON p.id = s.provider_id` + cond

	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := max(f.Offset, 0)
	rows, err := st.db.QueryContext(ctx, `SELECT `+StreamColumns+from+` ORDER BY LOWER(s.name), s.id LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Stream{}
	for rows.Next() {
		s, err := ScanStream(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

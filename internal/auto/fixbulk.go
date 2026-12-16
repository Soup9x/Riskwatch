package auto

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

// issueLeague names the series an issue belongs to, for grouping on the Fix
// screen: the series in the stream's name, else in its provider group, else
// the league of its best candidate. Channel issues use the channel's name.
func issueLeague(is Issue, now time.Time) string {
	name := is.StreamName
	if name == "" {
		name = is.ChannelName
	}
	if name != "" {
		if s := sports.ParseName(name, nil, now).Series; s != "" {
			return s
		}
	}
	if s := sports.SeriesOf(is.StreamGroup); s != "" {
		return s
	}
	if len(is.Candidates) > 0 {
		return is.Candidates[0].LeagueName
	}
	return ""
}

// Bulk actions on Fix screen issues.
const (
	BulkDismiss  = "dismiss"
	BulkRestore  = "restore"
	BulkNotEvent = "not_event"
)

// BulkResult says what BulkIssues changed.
type BulkResult struct {
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

// BulkIssues dismisses issues, shows them again, or marks their streams as
// not an event (as "Not an event" does for one), then runs automatic
// channels once. Unknown ids are skipped; so are issues without a stream
// for not_event.
func (s *Service) BulkIssues(ctx context.Context, ids []int64, action string) (BulkResult, error) {
	var res BulkResult
	switch action {
	case BulkDismiss, BulkRestore, BulkNotEvent:
	default:
		return res, invalid("action must be dismiss, restore or not_event")
	}
	if len(ids) == 0 {
		return res, invalid("ids is required")
	}
	if len(ids) > 1000 {
		return res, invalid("at most 1000 ids at once")
	}
	for _, id := range ids {
		var (
			streamID sql.NullInt64
			kind     string
		)
		err := s.db.QueryRowContext(ctx, `SELECT stream_id, kind FROM auto_issues WHERE id = ?`, id).Scan(&streamID, &kind)
		if errors.Is(err, sql.ErrNoRows) {
			res.Skipped++
			continue
		}
		if err != nil {
			return res, err
		}
		switch action {
		case BulkDismiss, BulkRestore:
			if err := s.Store.DismissIssue(ctx, id, action == BulkDismiss); err != nil {
				return res, err
			}
		case BulkNotEvent:
			if !streamID.Valid || kind == IssueNoGuide {
				res.Skipped++
				continue
			}
			if err := s.Store.SetLink(ctx, streamID.Int64, LinkInput{Mode: "ignored"}); err != nil {
				return res, err
			}
		}
		res.Updated++
	}
	if action == BulkNotEvent && res.Updated > 0 {
		if _, err := s.Run(ctx); err != nil {
			return res, err
		}
	}
	return res, nil
}

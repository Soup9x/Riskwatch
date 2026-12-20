package providers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Soup9x/Riskwatch/internal/avsync"
)

// ErrStreamNotFound is returned for a stream id that doesn't exist.
var ErrStreamNotFound = errors.New("stream not found")

// AVSync is a stream's sound offset: positive milliseconds delay the sound
// (it ran ahead of the picture), negative ones delay the picture. Group is
// the provider group the stream is listed in, and GroupStreams how many
// active streams that group holds and how many of them share this offset.
type AVSync struct {
	StreamID     int64  `json:"stream_id"`
	StreamName   string `json:"stream_name"`
	ProviderID   int64  `json:"provider_id"`
	Group        string `json:"group"`
	OffsetMs     int    `json:"offset_ms"`
	GroupStreams int    `json:"group_streams"`
	GroupSame    int    `json:"group_same"`
}

// AVSyncOf returns a stream's sound offset (0 when none is set).
func (st *Store) AVSyncOf(ctx context.Context, streamID int64) (AVSync, error) {
	a := AVSync{StreamID: streamID}
	err := st.db.QueryRowContext(ctx, `SELECT s.name, s.provider_id, s.group_title, COALESCE(av.offset_ms, 0)
		FROM streams s LEFT JOIN stream_av_sync av ON av.stream_id = s.id WHERE s.id = ?`, streamID).
		Scan(&a.StreamName, &a.ProviderID, &a.Group, &a.OffsetMs)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrStreamNotFound
	}
	if err != nil {
		return a, err
	}
	err = st.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN COALESCE(av.offset_ms, 0) = ? THEN 1 ELSE 0 END), 0)
		FROM streams s LEFT JOIN stream_av_sync av ON av.stream_id = s.id
		WHERE s.provider_id = ? AND s.group_title = ? AND s.removed_at IS NULL`, a.OffsetMs, a.ProviderID, a.Group).
		Scan(&a.GroupStreams, &a.GroupSame)
	return a, err
}

// SetAVSync stores a stream's sound offset, or with group the offset of
// every active stream in its provider group (slots of one streaming service
// tend to share it). It returns the ids it changed. 0 removes the offset.
func (st *Store) SetAVSync(ctx context.Context, streamID int64, offsetMs int, group bool) ([]int64, error) {
	if offsetMs < -avsync.Limit || offsetMs > avsync.Limit {
		return nil, &ValidationError{Msg: fmt.Sprintf("offset_ms must be between %d and %d", -avsync.Limit, avsync.Limit)}
	}
	cur, err := st.AVSyncOf(ctx, streamID)
	if err != nil {
		return nil, err
	}
	ids := []int64{streamID}
	if group {
		rows, err := st.db.QueryContext(ctx, `SELECT id FROM streams WHERE provider_id = ? AND group_title = ? AND removed_at IS NULL AND id <> ?`,
			cur.ProviderID, cur.Group, streamID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			ids = append(ids, id)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := st.now().UTC()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM stream_av_sync WHERE stream_id = ?`, id); err != nil {
			return nil, err
		}
		if offsetMs != 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO stream_av_sync (stream_id, offset_ms, updated_at) VALUES (?, ?, ?)`,
				id, offsetMs, now); err != nil {
				return nil, err
			}
		}
	}
	return ids, tx.Commit()
}

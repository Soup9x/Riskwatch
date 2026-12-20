package health

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store records attempts and reads scores. Attempts wait in memory until
// Flush; reads include them, so a stream that just failed ranks lower on
// the next tune.
type Store struct {
	db  *sql.DB
	now func() time.Time
	log *slog.Logger

	mu      sync.Mutex
	pending map[int64]*stats

	// Pictures ranks streams' measured pictures (quality.Store); nil
	// leaves pictures out of the order.
	Pictures PictureRanker
}

// PictureRanker ranks streams by picture (quality.Store.Ranks).
type PictureRanker interface {
	Ranks(ctx context.Context, ids []int64) (map[int64]int, error)
}

// NewStore returns a Store. Run Flush every minute and on shutdown.
func NewStore(db *sql.DB, now func() time.Time, log *slog.Logger) *Store {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Store{db: db, now: now, log: log, pending: map[int64]*stats{}}
}

// Record adds an attempt. It never blocks on the database.
func (s *Store) Record(a Attempt) {
	if s == nil || a.StreamID <= 0 {
		return
	}
	at := a.At
	if at.IsZero() {
		at = s.now()
	}
	at = at.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending[a.StreamID]
	if p == nil {
		p = &stats{UpdatedAt: at}
		s.pending[a.StreamID] = p
	}
	*p = p.at(at)
	add := stats{Counters: a.counters()}
	if prob := a.End.Problem(); prob != "" {
		add.LastProblem, add.LastProblemAt = prob, &at
	}
	if a.Played > 0 {
		add.LastPlayedAt = &at
	}
	p.merge(add)
}

// Flush writes pending attempts in one transaction. On failure they are
// kept for the next flush.
func (s *Store) Flush(ctx context.Context) error {
	s.mu.Lock()
	batch := s.pending
	s.pending = map[int64]*stats{}
	s.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	err := s.write(ctx, batch)
	if err != nil {
		s.mu.Lock()
		for id, p := range batch {
			if cur := s.pending[id]; cur != nil {
				merged := p.at(cur.UpdatedAt)
				merged.merge(*cur)
				*cur = merged
			} else {
				s.pending[id] = p
			}
		}
		s.mu.Unlock()
	}
	return err
}

func (s *Store) write(ctx context.Context, batch map[int64]*stats) error {
	now := s.now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for id, p := range batch {
		cur, ok, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ok {
			cur = stats{UpdatedAt: now}
		}
		cur = cur.at(now)
		cur.merge(p.at(now))
		// The stream may have been deleted meanwhile: write only if it exists.
		_, err = tx.ExecContext(ctx, `INSERT INTO stream_health (stream_id, attempts, failures, stalls, drops, reconnects, play_seconds,
			startup_seconds, startups, last_problem, last_problem_at, last_played_at, updated_at)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM streams WHERE id = ?)
			ON CONFLICT (stream_id) DO UPDATE SET attempts = excluded.attempts, failures = excluded.failures, stalls = excluded.stalls,
			drops = excluded.drops, reconnects = excluded.reconnects, play_seconds = excluded.play_seconds,
			startup_seconds = excluded.startup_seconds, startups = excluded.startups, last_problem = excluded.last_problem,
			last_problem_at = excluded.last_problem_at, last_played_at = excluded.last_played_at, updated_at = excluded.updated_at`,
			id, cur.Attempts, cur.Failures, cur.Stalls, cur.Drops, cur.Reconnects, cur.PlaySeconds, cur.StartupSeconds, cur.Startups,
			cur.LastProblem, cur.LastProblemAt, cur.LastPlayedAt, now, id)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

const statCols = `attempts, failures, stalls, drops, reconnects, play_seconds, startup_seconds, startups,
	last_problem, last_problem_at, last_played_at, updated_at`

type scanner interface{ Scan(...any) error }

func scanStats(row scanner, extra ...any) (stats, error) {
	var (
		s            stats
		prob, played sql.NullTime
	)
	dest := append(append([]any(nil), extra...), &s.Attempts, &s.Failures, &s.Stalls, &s.Drops, &s.Reconnects, &s.PlaySeconds, &s.StartupSeconds,
		&s.Startups, &s.LastProblem, &prob, &played, &s.UpdatedAt)
	if err := row.Scan(dest...); err != nil {
		return s, err
	}
	if prob.Valid {
		t := prob.Time.UTC()
		s.LastProblemAt = &t
	}
	if played.Valid {
		t := played.Time.UTC()
		s.LastPlayedAt = &t
	}
	return s, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func load(ctx context.Context, q queryer, id int64) (stats, bool, error) {
	s, err := scanStats(q.QueryRowContext(ctx, `SELECT `+statCols+` FROM stream_health WHERE stream_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

// current returns stored plus pending stats of ids, aged to now.
func (s *Store) current(ctx context.Context, ids []int64) (map[int64]stats, error) {
	now := s.now().UTC()
	out := make(map[int64]stats, len(ids))
	if len(ids) > 0 {
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		//nolint:gosec // G202: only "?" placeholders are joined into the query
		rows, err := s.db.QueryContext(ctx, `SELECT stream_id, `+statCols+` FROM stream_health WHERE stream_id IN (`+
			strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id int64
			st, err := scanStats(rows, &id)
			if err != nil {
				return nil, err
			}
			out[id] = st.at(now)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	for _, id := range ids {
		if p := s.pending[id]; p != nil {
			st, ok := out[id]
			if !ok {
				st = stats{UpdatedAt: now}
			}
			st.merge(p.at(now))
			out[id] = st
		}
	}
	s.mu.Unlock()
	return out, nil
}

// Summaries returns the health of streams (unrated ones included).
func (s *Store) Summaries(ctx context.Context, ids []int64) (map[int64]Summary, error) {
	cur, err := s.current(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Summary, len(ids))
	for _, id := range ids {
		out[id] = cur[id].summary()
	}
	return out, nil
}

// Ranking is a channel's failover order and what it is based on.
type Ranking struct {
	Mode   string
	Pinned map[int64]bool
	Health map[int64]Summary
	// Wrong streams were found playing another game than the channel's
	// (package verify); they go after the others.
	Wrong map[int64]bool
	// Waiting streams show the provider's waiting screen ("waiting for the
	// live signal", package slate); they go after the others too.
	Waiting map[int64]bool
	// Picture ranks of the streams (empty without a PictureRanker).
	Picture map[int64]int
	// Order holds indices into the stream ids passed to Rank.
	Order []int
}

// Rank orders a channel's streams (ids in listed order) for failover.
func (s *Store) Rank(ctx context.Context, channelID int64, ids []int64) (Ranking, error) {
	r := Ranking{Mode: OrderHealth, Pinned: map[int64]bool{}, Wrong: map[int64]bool{}}
	err := s.db.QueryRowContext(ctx, `SELECT stream_order FROM channels WHERE id = ?`, channelID).Scan(&r.Mode)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT stream_id FROM channel_stream_pins WHERE channel_id = ?`, channelID)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return r, err
		}
		r.Pinned[id] = true
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return r, err
	}
	if r.Health, err = s.Summaries(ctx, ids); err != nil {
		return r, err
	}
	if r.Wrong, err = s.wrongGame(ctx, channelID); err != nil {
		return r, err
	}
	if r.Waiting, err = s.waiting(ctx, ids); err != nil {
		return r, err
	}
	backups, err := s.backups(ctx, channelID)
	if err != nil {
		return r, err
	}
	r.Picture = map[int64]int{}
	if s.Pictures != nil {
		if r.Picture, err = s.Pictures.Ranks(ctx, ids); err != nil {
			return r, err
		}
	}
	items := make([]Item, len(ids))
	for i, id := range ids {
		items[i] = Item{Pinned: r.Pinned[id], Wrong: r.Wrong[id], Waiting: r.Waiting[id], Backup: backups[id], Score: r.Health[id].Score, Picture: r.Picture[id]}
	}
	r.Order = Order(r.Mode, items)
	return r, nil
}

// backups returns a channel's streams marked as backups (an automatic
// channel's team stations).
func (s *Store) backups(ctx context.Context, channelID int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT stream_id FROM channel_streams WHERE channel_id = ? AND backup = ?`, channelID, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// waiting returns the streams that show a waiting screen now (table
// stream_slate, written by package slate).
func (s *Store) waiting(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := []any{s.now().UTC()}
	for _, id := range ids {
		args = append(args, id)
	}
	//nolint:gosec // G202: only "?" placeholders are joined in
	rows, err := s.db.QueryContext(ctx, `SELECT stream_id FROM stream_slate WHERE waiting_until > ? AND stream_id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// WrongValid is how long a wrong-game verdict demotes a stream without a
// recheck (verify rechecks every 20 minutes while the game is on).
const WrongValid = time.Hour

// wrongGame returns the streams of a channel whose latest caption check
// (package verify) found another game than the channel's, and that the
// user didn't dismiss.
func (s *Store) wrongGame(ctx context.Context, channelID int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT sc.stream_id FROM stream_checks sc
		JOIN channel_auto ca ON ca.channel_id = ? AND ca.event_id = sc.event_id
		JOIN channel_streams cs ON cs.channel_id = ca.channel_id AND cs.stream_id = sc.stream_id
		WHERE sc.verdict = 'wrong' AND NOT sc.ignored AND sc.checked_at >= ?`, channelID, s.now().UTC().Add(-WrongValid))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// StreamHealth is one rated stream for the health page.
type StreamHealth struct {
	StreamID     int64  `json:"stream_id"`
	StreamName   string `json:"stream_name"`
	GroupTitle   string `json:"group_title"`
	ProviderID   int64  `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	Removed      bool   `json:"removed"`
	// Channels counts channels that list the stream.
	Channels int     `json:"channels"`
	Health   Summary `json:"health"`
}

// Filter narrows List.
type Filter struct {
	ProviderID int64
	// Sort is "worst" (default) or "best".
	Sort          string
	Limit, Offset int
}

// List returns streams with a history, worst first. Only streams that have
// played are rated, so the list stays small; it is sorted in memory.
func (s *Store) List(ctx context.Context, f Filter) ([]StreamHealth, int, error) {
	// Persist pending attempts first so new streams appear at once.
	if err := s.Flush(ctx); err != nil {
		return nil, 0, err
	}
	//nolint:gosec // G202: only constant column names are joined into the query
	q := `SELECT s.id, s.name, s.group_title, p.id, p.name, s.removed_at IS NOT NULL,
		(SELECT COUNT(*) FROM channel_streams cs WHERE cs.stream_id = s.id), ` + prefixed(statCols, "h.") + `
		FROM stream_health h JOIN streams s ON s.id = h.stream_id JOIN providers p ON p.id = s.provider_id`
	var args []any
	if f.ProviderID > 0 {
		q += ` WHERE p.id = ?`
		args = append(args, f.ProviderID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	now := s.now().UTC()
	out := []StreamHealth{}
	for rows.Next() {
		var h StreamHealth
		st, err := scanStats(rows, &h.StreamID, &h.StreamName, &h.GroupTitle, &h.ProviderID, &h.ProviderName, &h.Removed, &h.Channels)
		if err != nil {
			return nil, 0, err
		}
		h.Health = st.at(now).summary()
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	best := f.Sort == "best"
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Health.Score, out[j].Health.Score
		if a != b {
			return (a > b) == best
		}
		return out[i].StreamID < out[j].StreamID
	})
	total := len(out)
	if f.Offset > 0 {
		out = out[min(f.Offset, len(out)):]
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, total, nil
}

func prefixed(cols, p string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// Reset forgets a stream's history (after the provider fixed it, say).
func (s *Store) Reset(ctx context.Context, streamID int64) error {
	s.mu.Lock()
	delete(s.pending, streamID)
	s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM stream_health WHERE stream_id = ?`, streamID)
	return err
}

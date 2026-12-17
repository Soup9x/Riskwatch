package quality

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/stream"
)

// Store keeps measurements. Observations from the proxy are queued and
// written by one goroutine, so the proxy never waits on the database.
type Store struct {
	db  *sql.DB
	now func() time.Time
	log *slog.Logger

	queue chan observation
	wg    sync.WaitGroup
	once  sync.Once
}

type observation struct {
	streamID int64
	info     Info
}

// NewStore returns a Store. Call Close on shutdown.
func NewStore(db *sql.DB, now func() time.Time, log *slog.Logger) *Store {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Store{db: db, now: now, log: log, queue: make(chan observation, 256)}
	s.wg.Add(1)
	go s.writer()
	return s
}

// Close writes what is queued and stops.
func (s *Store) Close() {
	s.once.Do(func() { close(s.queue) })
	s.wg.Wait()
}

func (s *Store) writer() {
	defer s.wg.Done()
	for o := range s.queue {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := s.Save(ctx, o.streamID, o.info); err != nil {
			s.log.Warn("stream quality not saved", "stream_id", o.streamID, "err", err)
		}
		cancel()
	}
}

// Observe queues a measurement; it never blocks (a full queue drops it).
func (s *Store) Observe(streamID int64, in Info) {
	if s == nil || streamID <= 0 {
		return
	}
	defer func() { _ = recover() }() // closed on shutdown
	select {
	case s.queue <- observation{streamID, in}:
	default:
	}
}

// Save writes a measurement now.
func (s *Store) Save(ctx context.Context, streamID int64, in Info) error {
	at := in.MeasuredAt
	if at.IsZero() {
		at = s.now()
	}
	// The stream may have been deleted meanwhile: write only if it exists.
	_, err := s.db.ExecContext(ctx, `INSERT INTO stream_quality (stream_id, codec, width, height, fps, interlaced, bitrate_kbps, audio,
		measured_at, failed_at) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL WHERE EXISTS (SELECT 1 FROM streams WHERE id = ?)
		ON CONFLICT (stream_id) DO UPDATE SET codec = excluded.codec, width = excluded.width, height = excluded.height, fps = excluded.fps,
		interlaced = excluded.interlaced, bitrate_kbps = excluded.bitrate_kbps, audio = excluded.audio, measured_at = excluded.measured_at,
		failed_at = NULL`,
		streamID, in.Codec, in.Width, in.Height, in.FPS, in.Interlaced, in.BitrateKbps, strings.Join(in.Audio, ","), at.UTC(), streamID)
	return err
}

// failed records a background check that learned nothing.
func (s *Store) failed(ctx context.Context, streamID int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO stream_quality (stream_id, failed_at) SELECT ?, ? WHERE EXISTS (SELECT 1 FROM streams WHERE id = ?)
		ON CONFLICT (stream_id) DO UPDATE SET failed_at = excluded.failed_at`, streamID, s.now().UTC(), streamID)
	return err
}

// Get returns the measured pictures of streams (unmeasured ones are left out).
func (s *Store) Get(ctx context.Context, ids []int64) (map[int64]Info, error) {
	out := map[int64]Info{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		//nolint:gosec // G202: only "?" placeholders are joined into the query
		rows, err := s.db.QueryContext(ctx, `SELECT stream_id, codec, width, height, fps, interlaced, bitrate_kbps, audio, measured_at
			FROM stream_quality WHERE measured_at IS NOT NULL AND stream_id IN (`+strings.TrimSuffix(strings.Repeat("?,", n), ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				id    int64
				in    Info
				audio string
			)
			if err := rows.Scan(&id, &in.Codec, &in.Width, &in.Height, &in.FPS, &in.Interlaced, &in.BitrateKbps, &audio, &in.MeasuredAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			in.Audio = []string{}
			if audio != "" {
				in.Audio = strings.Split(audio, ",")
			}
			in.MeasuredAt = in.MeasuredAt.UTC()
			in.Label = in.label()
			out[id] = in
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}

// Ranks returns the picture rank (Info.Rank) of streams; unmeasured
// streams get Unknown.
func (s *Store) Ranks(ctx context.Context, ids []int64) (map[int64]int, error) {
	got, err := s.Get(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(ids))
	for _, id := range ids {
		out[id] = Unknown
		if in, ok := got[id]; ok {
			out[id] = in.Rank()
		}
	}
	return out, nil
}

// maxSample bounds how much of an upstream connection is read for a
// measurement when it never completes (no video, no timestamps).
const maxSample = 24 << 20

// Meter returns a sampler for the start of an upstream connection of a
// stream: the proxy feeds it until Done, then calls Finish.
func (s *Store) Meter(streamID int64) stream.Meter {
	if s == nil || streamID <= 0 {
		return nil
	}
	return &Sampler{a: NewAnalyzer(), store: s, streamID: streamID}
}

// Sampler measures one upstream connection.
type Sampler struct {
	a        *Analyzer
	store    *Store
	streamID int64
	done     bool
}

var _ stream.Meter = (*Sampler)(nil)

// Write feeds bytes.
func (m *Sampler) Write(p []byte) (int, error) { return m.a.Write(p) }

// Done reports whether the sampler wants no more bytes.
func (m *Sampler) Done() bool { return m.done || m.a.Done() || m.a.Bytes() >= maxSample }

// Finish stores the result, if any. Later calls do nothing.
func (m *Sampler) Finish() {
	if m.done {
		return
	}
	m.done = true
	if in, ok := m.a.Result(); ok && len(m.a.pts) >= 8 {
		in.MeasuredAt = m.store.now().UTC()
		m.store.Observe(m.streamID, in)
	}
}

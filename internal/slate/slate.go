// Package slate learns providers' waiting screens ("Channel temporarily
// unavailable, waiting for the live signal") and keeps which streams show
// one. The proxy runs a quality.Watcher on every upstream connection; the
// watcher asks the Store whether a keyframe or a still picture's shape is a
// learned waiting screen and reports what it sees. The Store learns:
//
//   - a keyframe's coded picture once it was seen during still video on two
//     or more streams at least LearnSpan apart (a looped slate repeats the
//     same picture on many streams; two live games never share one);
//   - a still picture's shape (codec, size, frame rate, audio, bitrate)
//     once three or more streams showed it, at least LearnSpan apart;
//   - whatever an admin marks with Teach (the player's "Waiting screen"
//     button).
//
// Stream status lives in stream_slate, read with plain SQL by failover
// ranking (package health), RedZone and where-to-watch: a stream counts as
// waiting while waiting_until is in the future.
package slate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Soup9x/Riskwatch/internal/quality"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

const (
	// LearnSpan is how far apart sightings of a picture must be, so a moment
	// of live video caught twice at once never becomes a waiting screen.
	LearnSpan = 2 * time.Minute
	// pictureStreams and signatureStreams: distinct streams needed.
	pictureStreams   = 2
	signatureStreams = 3
	// Valid is how long a waiting status holds without being seen again.
	Valid = 15 * time.Minute
	// forgetAfter drops candidates not seen for this long.
	forgetAfter = 6 * time.Hour
	// maxCandidates bounds the candidate pictures kept in memory.
	maxCandidates = 5000
	// recentFor: what a stream showed is kept this long for Teach.
	recentFor = 10 * time.Minute
	// keepRecent bounds the keyframe hashes kept per stream.
	keepRecent = 16
	// statusEvery: a stream's unchanged status is rewritten at most this
	// often.
	statusEvery = time.Minute
)

// Picture is a learned waiting screen.
type Picture struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"` // picture | signature
	Label      string     `json:"label"`
	Origin     string     `json:"origin"` // auto | manual
	Streams    int        `json:"streams"`
	Example    string     `json:"example"`
	Ignored    bool       `json:"ignored"`
	LearnedAt  time.Time  `json:"learned_at"`
	LastSeenAt *time.Time `json:"last_seen_at"`
}

// Kinds and origins of a Picture.
const (
	KindPicture   = "picture"
	KindSignature = "signature"
	OriginAuto    = "auto"
	OriginManual  = "manual"
)

// Errors.
var (
	ErrNothingSeen = errors.New("nothing was seen on this stream in the last few minutes: play it first")
	ErrNotFound    = errors.New("not found")
)

type sighting struct {
	at   time.Time
	kbps int
}

type candidate struct {
	first, last time.Time
	streams     map[int64]time.Time
	sig         quality.Signature
}

type sigCandidate struct {
	sig     quality.Signature
	streams map[int64]sighting
}

type seen struct {
	at     time.Time
	hashes []uint64
	sig    quality.Signature
	still  bool
}

type status struct {
	waiting bool
	reason  string
	since   time.Time
	written time.Time
}

type report struct {
	streamID int64
	at       time.Time
	r        quality.SlateReport
}

type sigEntry struct {
	id  int64
	sig quality.Signature
}

// Store is the learned waiting screens and stream status.
type Store struct {
	db  *sql.DB
	now func() time.Time
	log *slog.Logger

	mu       sync.RWMutex
	pictures map[uint64]int64 // learned, not ignored
	ignored  map[uint64]bool
	sigs     []sigEntry // learned, not ignored
	ignSigs  []quality.Signature

	// Owned by the worker goroutine (and Teach/Forget, under lmu).
	lmu     sync.Mutex
	cands   map[uint64]*candidate
	sigCand map[string]*sigCandidate
	recent  map[int64]*seen
	status  map[int64]*status

	queue   chan report
	pending atomic.Int64 // reports queued and not yet handled
	wg      sync.WaitGroup
	once    sync.Once
}

// NewStore loads the learned pictures and starts the worker. Call Close on
// shutdown.
func NewStore(ctx context.Context, db *sql.DB, now func() time.Time, log *slog.Logger) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Store{db: db, now: now, log: log, cands: map[uint64]*candidate{}, sigCand: map[string]*sigCandidate{},
		recent: map[int64]*seen{}, status: map[int64]*status{}, queue: make(chan report, 1024)}
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	s.wg.Add(1)
	go s.worker() //nolint:gosec // G118: the worker outlives the start-up context; Close stops it
	return s, nil
}

// Close handles what is queued and stops.
func (s *Store) Close() {
	s.once.Do(func() { close(s.queue) })
	s.wg.Wait()
}

func (s *Store) load(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, key, ignored FROM slate_pictures`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	pics, ign := map[uint64]int64{}, map[uint64]bool{}
	var sigs []sigEntry
	var ignSigs []quality.Signature
	for rows.Next() {
		var (
			id      int64
			kind    string
			key     string
			ignored bool
		)
		if err := rows.Scan(&id, &kind, &key, &ignored); err != nil {
			return err
		}
		switch kind {
		case KindPicture:
			h, err := strconv.ParseUint(key, 16, 64)
			if err != nil {
				continue
			}
			if ignored {
				ign[h] = true
			} else {
				pics[h] = id
			}
		case KindSignature:
			sig, ok := parseSig(key)
			if !ok {
				continue
			}
			if ignored {
				ignSigs = append(ignSigs, sig)
			} else {
				sigs = append(sigs, sigEntry{id, sig})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.pictures, s.ignored, s.sigs, s.ignSigs = pics, ign, sigs, ignSigs
	s.mu.Unlock()
	return nil
}

// sigKey stores a signature: "codec|w|h|fps|audio|kbps".
func sigKey(g quality.Signature) string {
	a := "0"
	if g.Audio {
		a = "1"
	}
	return fmt.Sprintf("%s|%d|%d|%d|%s|%d", g.Codec, g.Width, g.Height, g.FPS, a, g.Kbps)
}

func parseSig(k string) (quality.Signature, bool) {
	var (
		g quality.Signature
		a int
	)
	parts := strings.SplitN(k, "|", 6)
	if len(parts) != 6 {
		return g, false
	}
	g.Codec = parts[0]
	var err error
	ints := []*int{&g.Width, &g.Height, &g.FPS, &a, &g.Kbps}
	for i, p := range parts[1:] {
		if *ints[i], err = strconv.Atoi(p); err != nil {
			return g, false
		}
	}
	g.Audio = a == 1
	return g, true
}

// sigLabel is how a signature reads in the UI: "1080p30 H.264 + audio, 636 kbps".
func sigLabel(g quality.Signature) string {
	in := quality.Info{Width: g.Width, Height: g.Height, FPS: float64(g.FPS)}
	l := in.Name() + " " + g.Codec
	if g.Audio {
		l += " + audio"
	} else {
		l += ", no audio"
	}
	if g.Kbps > 0 {
		l += fmt.Sprintf(", %d kbps", g.Kbps)
	}
	return l
}

// ---- quality.SlateBook (called on relay goroutines) ----

// KnownPicture reports whether a keyframe is a learned waiting screen.
func (s *Store) KnownPicture(h uint64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.pictures[h]
	return ok
}

// KnownSignature reports whether a still picture's shape is a learned
// waiting screen's.
func (s *Store) KnownSignature(g quality.Signature) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.sigs {
		if e.sig.Matches(g) {
			return true
		}
	}
	return false
}

// Report queues what a watcher saw; it never blocks (a full queue drops it).
func (s *Store) Report(streamID int64, r quality.SlateReport) {
	if streamID <= 0 {
		return
	}
	defer func() { _ = recover() }() // closed on shutdown
	s.pending.Add(1)
	select {
	case s.queue <- report{streamID: streamID, at: s.now().UTC(), r: r}:
	default:
		s.pending.Add(-1)
	}
}

// Watch returns a watcher for a new upstream connection (stream.SlateDetector).
func (s *Store) Watch(streamID int64) stream.SlateWatch {
	if s == nil || streamID <= 0 {
		return nil
	}
	return quality.NewWatcher(s, streamID)
}

var _ stream.SlateDetector = (*Store)(nil)

// ---- worker ----

func (s *Store) worker() {
	defer s.wg.Done()
	n := 0
	for rep := range s.queue {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := s.handle(ctx, rep); err != nil {
			s.log.Warn("waiting screen report not saved", "stream_id", rep.streamID, "err", err)
		}
		cancel()
		s.pending.Add(-1)
		if n++; n%200 == 0 {
			s.prune(rep.at)
		}
	}
}

// Flush waits (up to 5 s) until queued reports are handled, so Teach sees
// what the player just showed.
func (s *Store) Flush() {
	for i := 0; i < 1000 && s.pending.Load() > 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *Store) handle(ctx context.Context, rep report) error {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	r, at, id := rep.r, rep.at, rep.streamID
	rc := s.recent[id]
	if rc == nil || at.Sub(rc.at) > recentFor {
		rc = &seen{}
		s.recent[id] = rc
	}
	rc.at, rc.still = at, r.Still
	rc.hashes = append(rc.hashes, r.Hashes...)
	if len(rc.hashes) > keepRecent {
		rc.hashes = append([]uint64(nil), rc.hashes[len(rc.hashes)-keepRecent:]...)
	}
	if r.Sig.Width > 0 {
		rc.sig = r.Sig
	}
	if err := s.setStatus(ctx, id, r.Waiting, r.Reason, at); err != nil {
		return err
	}
	if !r.Still {
		return nil
	}
	for _, h := range r.Hashes {
		if err := s.seePicture(ctx, id, h, r.Sig, at); err != nil {
			return err
		}
	}
	if r.Sig.Width > 0 {
		return s.seeSignature(ctx, id, r.Sig, at)
	}
	return nil
}

func (s *Store) setStatus(ctx context.Context, id int64, waiting bool, reason string, at time.Time) error {
	st := s.status[id]
	if st != nil && st.waiting == waiting && (!waiting || at.Sub(st.written) < statusEvery) {
		return nil // unchanged; a waiting status is renewed every minute
	}
	if st == nil {
		if !waiting {
			// Most streams never show a waiting screen: no row for them,
			// unless one is stored from before.
			var n int
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM stream_slate WHERE stream_id = ? AND waiting = ?`, id, true).
				Scan(&n); err != nil {
				return err
			}
			s.status[id] = &status{waiting: false, written: at}
			if n == 0 {
				return nil
			}
		}
		st = &status{waiting: !waiting}
	}
	if st.waiting != waiting {
		st.since = at
	}
	st.waiting, st.reason, st.written = waiting, reason, at
	s.status[id] = st
	var until any
	if waiting {
		until = at.Add(Valid)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO stream_slate (stream_id, waiting, reason, since, checked_at, waiting_until)
		SELECT ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM streams WHERE id = ?)
		ON CONFLICT (stream_id) DO UPDATE SET waiting = excluded.waiting, reason = excluded.reason,
		since = CASE WHEN stream_slate.waiting = excluded.waiting THEN stream_slate.since ELSE excluded.since END,
		checked_at = excluded.checked_at, waiting_until = excluded.waiting_until`,
		id, waiting, reason, st.since, at, until, id)
	return err
}

func (s *Store) seePicture(ctx context.Context, id int64, h uint64, sig quality.Signature, at time.Time) error {
	s.mu.RLock()
	pid, known := s.pictures[h]
	ign := s.ignored[h]
	s.mu.RUnlock()
	if ign {
		return nil
	}
	if known {
		_, err := s.db.ExecContext(ctx, `UPDATE slate_pictures SET last_seen_at = ? WHERE id = ? AND (last_seen_at IS NULL OR last_seen_at < ?)`,
			at, pid, at.Add(-statusEvery))
		return err
	}
	c := s.cands[h]
	if c == nil {
		if len(s.cands) >= maxCandidates {
			return nil
		}
		c = &candidate{first: at, streams: map[int64]time.Time{}}
		s.cands[h] = c
	}
	c.last = at
	if sig.Width > 0 {
		c.sig = sig
	}
	if _, ok := c.streams[id]; !ok {
		c.streams[id] = at
	}
	if len(c.streams) < pictureStreams || c.last.Sub(c.first) < LearnSpan {
		return nil
	}
	delete(s.cands, h)
	label := "Picture"
	if c.sig.Width > 0 {
		label = "Picture, " + sigLabel(c.sig)
	}
	if _, err := s.addPicture(ctx, KindPicture, fmt.Sprintf("%016x", h), label, OriginAuto, len(c.streams), id, at); err != nil {
		return err
	}
	s.log.Info("learned a provider waiting screen", "kind", KindPicture, "streams", len(c.streams))
	return nil
}

func (s *Store) seeSignature(ctx context.Context, id int64, g quality.Signature, at time.Time) error {
	if s.KnownSignature(g) || s.ignoredSig(g) {
		return nil
	}
	k := g.Key()
	c := s.sigCand[k]
	if c == nil {
		c = &sigCandidate{sig: g, streams: map[int64]sighting{}}
		s.sigCand[k] = c
	}
	if old, ok := c.streams[id]; ok {
		c.streams[id] = sighting{at: old.at, kbps: g.Kbps}
	} else {
		c.streams[id] = sighting{at: at, kbps: g.Kbps}
	}
	// Streams whose bitrate agrees with this one's.
	var (
		match       int
		first, last time.Time
		rates       []int
	)
	for _, v := range c.streams {
		o := g
		o.Kbps = v.kbps
		if !g.Matches(o) {
			continue
		}
		match++
		rates = append(rates, v.kbps)
		if first.IsZero() || v.at.Before(first) {
			first = v.at
		}
		if v.at.After(last) {
			last = v.at
		}
	}
	if last.Before(at) {
		last = at
	}
	if match < signatureStreams || last.Sub(first) < LearnSpan {
		return nil
	}
	sort.Ints(rates)
	g.Kbps = rates[len(rates)/2]
	delete(s.sigCand, k)
	if _, err := s.addPicture(ctx, KindSignature, sigKey(g), sigLabel(g), OriginAuto, match, id, at); err != nil {
		return err
	}
	s.log.Info("learned a provider waiting screen", "kind", KindSignature, "label", sigLabel(g), "streams", match)
	return nil
}

func (s *Store) ignoredSig(g quality.Signature) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, o := range s.ignSigs {
		if o.Matches(g) {
			return true
		}
	}
	return false
}

// addPicture stores a learned picture and makes it known.
func (s *Store) addPicture(ctx context.Context, kind, key, label, origin string, streams int, exampleStream int64,
	at time.Time) (int64, error) {
	var example string
	_ = s.db.QueryRowContext(ctx, `SELECT name FROM streams WHERE id = ?`, exampleStream).Scan(&example)
	var id int64
	err := s.db.QueryRowContext(ctx, `INSERT INTO slate_pictures (kind, key, label, origin, streams, example, ignored, learned_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET ignored = excluded.ignored, origin = excluded.origin, last_seen_at = excluded.last_seen_at
		RETURNING id`, kind, key, label, origin, streams, example, false, at, at).Scan(&id)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case KindPicture:
		h, _ := strconv.ParseUint(key, 16, 64)
		s.pictures[h] = id
		delete(s.ignored, h)
	case KindSignature:
		g, _ := parseSig(key)
		s.sigs = append(s.sigs, sigEntry{id, g})
		kept := s.ignSigs[:0]
		for _, o := range s.ignSigs {
			if !o.Matches(g) {
				kept = append(kept, o)
			}
		}
		s.ignSigs = kept
	}
	return id, nil
}

func (s *Store) prune(now time.Time) {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	for h, c := range s.cands {
		if now.Sub(c.last) > forgetAfter {
			delete(s.cands, h)
		}
	}
	for k, c := range s.sigCand {
		for id, v := range c.streams {
			if now.Sub(v.at) > forgetAfter {
				delete(c.streams, id)
			}
		}
		if len(c.streams) == 0 {
			delete(s.sigCand, k)
		}
	}
	for id, r := range s.recent {
		if now.Sub(r.at) > recentFor {
			delete(s.recent, id)
		}
	}
	for id, st := range s.status {
		if now.Sub(st.written) > forgetAfter {
			delete(s.status, id)
		}
	}
}

// ---- admin actions ----

// Teach marks what a stream showed in the last few minutes as a waiting
// screen: its keyframes, and its picture's shape if it was still. It
// returns how many pictures were learned.
func (s *Store) Teach(ctx context.Context, streamID int64) (int, error) {
	s.Flush()
	s.lmu.Lock()
	defer s.lmu.Unlock()
	now := s.now().UTC()
	rc := s.recent[streamID]
	if rc == nil || now.Sub(rc.at) > recentFor || (len(rc.hashes) == 0 && rc.sig.Width == 0) {
		return 0, ErrNothingSeen
	}
	n := 0
	seenKeys := map[uint64]bool{}
	for _, h := range rc.hashes {
		if seenKeys[h] {
			continue
		}
		seenKeys[h] = true
		label := "Picture (marked by hand)"
		if rc.sig.Width > 0 {
			label = "Picture, " + sigLabel(rc.sig) + " (marked by hand)"
		}
		if _, err := s.addPicture(ctx, KindPicture, fmt.Sprintf("%016x", h), label, OriginManual, 1, streamID, now); err != nil {
			return n, err
		}
		delete(s.cands, h)
		n++
	}
	if rc.sig.Width > 0 && rc.still && !s.KnownSignature(rc.sig) {
		if _, err := s.addPicture(ctx, KindSignature, sigKey(rc.sig), sigLabel(rc.sig)+" (marked by hand)", OriginManual, 1,
			streamID, now); err != nil {
			return n, err
		}
		n++
	}
	if err := s.setStatus(ctx, streamID, true, "taught", now); err != nil {
		return n, err
	}
	return n, nil
}

// NotWaiting says a stream isn't showing a waiting screen: the learned
// pictures it matches are ignored from now on and its status is cleared.
// It returns how many pictures were dismissed.
func (s *Store) NotWaiting(ctx context.Context, streamID int64) (int, error) {
	s.Flush()
	s.lmu.Lock()
	defer s.lmu.Unlock()
	now := s.now().UTC()
	var ids []int64
	if rc := s.recent[streamID]; rc != nil && now.Sub(rc.at) <= recentFor {
		s.mu.RLock()
		for _, h := range rc.hashes {
			if id, ok := s.pictures[h]; ok {
				ids = append(ids, id)
			}
		}
		for _, e := range s.sigs {
			if e.sig.Matches(rc.sig) {
				ids = append(ids, e.id)
			}
		}
		s.mu.RUnlock()
	}
	done := map[int64]bool{}
	for _, id := range ids {
		if done[id] {
			continue
		}
		done[id] = true
		if err := s.setIgnored(ctx, id, true); err != nil {
			return 0, err
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM stream_slate WHERE stream_id = ?`, streamID); err != nil {
		return 0, err
	}
	s.status[streamID] = &status{waiting: false, written: now}
	return len(done), nil
}

// List returns the learned pictures, newest first.
func (s *Store) List(ctx context.Context) ([]Picture, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, label, origin, streams, example, ignored, learned_at, last_seen_at
		FROM slate_pictures ORDER BY ignored, COALESCE(last_seen_at, learned_at) DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Picture{}
	for rows.Next() {
		var (
			p    Picture
			last sql.NullTime
		)
		if err := rows.Scan(&p.ID, &p.Kind, &p.Label, &p.Origin, &p.Streams, &p.Example, &p.Ignored, &p.LearnedAt, &last); err != nil {
			return nil, err
		}
		p.LearnedAt = p.LearnedAt.UTC()
		if last.Valid {
			t := last.Time.UTC()
			p.LastSeenAt = &t
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Delete forgets a learned picture (it may be learned again).
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM slate_pictures WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return s.load(ctx)
}

// SetIgnored dismisses (or restores) a learned picture.
func (s *Store) SetIgnored(ctx context.Context, id int64, ignored bool) error {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	return s.setIgnored(ctx, id, ignored)
}

func (s *Store) setIgnored(ctx context.Context, id int64, ignored bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE slate_pictures SET ignored = ? WHERE id = ?`, ignored, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return s.load(ctx)
}

// Waiting returns which of the streams show a waiting screen now.
func Waiting(ctx context.Context, db *sql.DB, now time.Time, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		args := []any{now.UTC()}
		q := `SELECT stream_id FROM stream_slate WHERE waiting_until > ? AND stream_id IN (?`
		args = append(args, ids[0])
		for _, id := range ids[1:n] {
			q += `, ?`
			args = append(args, id)
		}
		rows, err := db.QueryContext(ctx, q+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = true
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}

// ChannelWaitingSQL is an SQL condition, true when every stream of the
// channel (column expression ch) shows a waiting screen now. It takes one
// argument: the current time (UTC).
func ChannelWaitingSQL(ch string) string {
	return `(EXISTS (SELECT 1 FROM channel_streams cw JOIN streams sw ON sw.id = cw.stream_id
			WHERE cw.channel_id = ` + ch + ` AND sw.removed_at IS NULL)
		AND NOT EXISTS (SELECT 1 FROM channel_streams cw JOIN streams sw ON sw.id = cw.stream_id
			LEFT JOIN stream_slate ssw ON ssw.stream_id = cw.stream_id
			WHERE cw.channel_id = ` + ch + ` AND sw.removed_at IS NULL AND (ssw.waiting_until IS NULL OR ssw.waiting_until <= ?)))`
}

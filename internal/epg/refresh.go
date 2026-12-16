package epg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
	"github.com/Soup9x/Riskwatch/internal/xmltv"
)

// Import guards and window.
const (
	// PastWindow and FutureWindow bound which programmes are stored, so a
	// guide with months of data doesn't bloat the database.
	PastWindow   = 12 * time.Hour
	FutureWindow = 14 * 24 * time.Hour
	// MaxChannels and MaxProgrammes cap one source to protect the database.
	MaxChannels   = 100_000
	MaxProgrammes = 3_000_000
	// shrinkGuardMin and shrinkGuardRatio reject an import that drops a source
	// from at least shrinkGuardMin programmes to under 1/shrinkGuardRatio.
	shrinkGuardMin   = 1000
	shrinkGuardRatio = 10
	refreshTimeout   = 20 * time.Minute
	// batchSize rows are written per transaction so a large import never
	// holds SQLite's write lock for long.
	batchSize = 5000
	// holdMax bounds how long an import keeps a write transaction open while
	// it parses, and stallWait how long it waits for more of a slow download
	// before committing, so other writers (provider refreshes, automatic
	// channels) are never kept waiting behind a guide download.
	holdMax   = time.Second
	stallWait = 100 * time.Millisecond
	// defaultLength is used for a programme with no stop time and no later
	// programme on its channel.
	defaultLength = time.Hour
	maxGapFill    = 6 * time.Hour
)

// Refresh statuses.
const (
	StatusOK     = "ok"
	StatusKept   = "kept"
	StatusFailed = "failed"
)

// Service imports guide sources and keeps channel matches current. It owns
// the goroutines started by StartRefresh; call Close on shutdown.
type Service struct {
	Store *Store
	log   *slog.Logger
	http  *http.Client
	now   func() time.Time
	// GuideURL resolves a provider-kind source's URL (providers.Store.GuideURL).
	GuideURL func(ctx context.Context, providerID int64) (string, string, error)
	// OnRefreshed, if set, is told about every recorded import (for events).
	OnRefreshed func(Refresh)

	dirty   atomic.Bool
	matchMu sync.Mutex
	mu      sync.Mutex
	running map[int64]bool
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
}

// NewService returns a Service.
func NewService(store *Store, log *slog.Logger, hc *http.Client) *Service {
	if hc == nil {
		hc = fetch.NewClient()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{Store: store, log: log, http: hc, now: store.now, running: map[int64]bool{}, ctx: ctx, cancel: cancel}
}

// Close cancels background refreshes and waits for them.
func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
}

// IsRefreshing reports whether a refresh of id is running.
func (s *Service) IsRefreshing(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id]
}

func (s *Service) claim(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return false
	}
	s.running[id] = true
	return true
}

func (s *Service) release(id int64) {
	s.mu.Lock()
	delete(s.running, id)
	s.mu.Unlock()
}

// MarkDirty asks the next scheduled tick to re-run auto matching, e.g. after
// channels were created or renamed.
func (s *Service) MarkDirty() { s.dirty.Store(true) }

// Match re-runs auto matching now.
func (s *Service) Match(ctx context.Context) (MatchResult, error) {
	s.matchMu.Lock()
	defer s.matchMu.Unlock()
	s.dirty.Store(false)
	res, err := s.Store.AutoMatch(ctx)
	if err == nil && res.Changed > 0 {
		s.log.Info("guide channels matched", "matched", res.Matched, "unmatched", res.Unmatched, "changed", res.Changed)
	}
	return res, err
}

// StartRefresh refreshes a source in the background. force skips the shrink
// guard (but never the empty-guide guard).
func (s *Service) StartRefresh(id int64, force bool) error {
	src, err := s.Store.GetSource(s.ctx, id)
	if err != nil {
		return err
	}
	if src.Kind == KindUpload {
		return invalid("an uploaded guide is refreshed by uploading it again")
	}
	if !s.claim(id) {
		return ErrAlreadyRefreshing
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.release(id)
		if _, err := s.refresh(s.ctx, id, force, nil); err != nil {
			s.log.Warn("guide refresh failed", "source_id", id, "err", err)
		}
	}()
	return nil
}

// Upload imports an uploaded XMLTV file (plain or gzip) into an upload source.
func (s *Service) Upload(ctx context.Context, id int64, r io.Reader, force bool) (Refresh, error) {
	src, err := s.Store.GetSource(ctx, id)
	if err != nil {
		return Refresh{}, err
	}
	if src.Kind != KindUpload {
		return Refresh{}, invalid("only xmltv_upload sources accept uploads")
	}
	if !s.claim(id) {
		return Refresh{}, ErrAlreadyRefreshing
	}
	defer s.release(id)
	return s.refresh(ctx, id, force, r)
}

// RefreshNow refreshes a source synchronously.
func (s *Service) RefreshNow(ctx context.Context, id int64, force bool) (Refresh, error) {
	if !s.claim(id) {
		return Refresh{}, ErrAlreadyRefreshing
	}
	defer s.release(id)
	return s.refresh(ctx, id, force, nil)
}

// Tick is the body of the scheduled EPG job: it refreshes due sources and
// re-runs matching when something changed.
func (s *Service) Tick(ctx context.Context) error {
	list, err := s.Store.ListSources(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, src := range list {
		if !src.Enabled || src.Kind == KindUpload || src.RefreshIntervalMinutes == 0 {
			continue
		}
		if src.LastRefreshAt != nil && now.Sub(*src.LastRefreshAt) < time.Duration(src.RefreshIntervalMinutes)*time.Minute {
			continue
		}
		if !s.claim(src.ID) {
			continue
		}
		_, err := s.refresh(ctx, src.ID, false, nil)
		s.release(src.ID)
		if err != nil {
			s.log.Warn("scheduled guide refresh failed", "source_id", src.ID, "source", src.Name, "err", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if s.dirty.Load() {
		if _, err := s.Match(ctx); err != nil {
			return err
		}
	}
	return nil
}

// refresh downloads (or reads an upload), imports and records one source.
// The caller holds the claim.
func (s *Service) refresh(ctx context.Context, id int64, force bool, upload io.Reader) (Refresh, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	rec := Refresh{SourceID: id, StartedAt: s.now().UTC()}

	kind, rawURL, ua, err := s.Store.sourceURL(ctx, id, s.GuideURL)
	if err != nil {
		var ve *ValidationError
		if errors.Is(err, ErrNotFound) || errors.As(err, &ve) {
			return rec, err
		}
		rec.Status, rec.Message = StatusFailed, fetch.Redact(err).Error()
		return rec, s.finish(ctx, &rec)
	}

	var body io.Reader
	switch {
	case upload != nil:
		body = upload
	case kind == KindUpload:
		return rec, invalid("no guide file uploaded yet")
	default:
		rc, err := fetch.Get(ctx, s.http, rawURL, ua)
		if err != nil {
			rec.Status, rec.Message = StatusFailed, err.Error()
			return rec, s.finish(ctx, &rec)
		}
		defer func() { _ = rc.Close() }()
		body = rc
	}

	if err := s.importGuide(ctx, id, body, force, &rec); err != nil {
		rec.Status, rec.Message = StatusFailed, fetch.Redact(err).Error()
	}
	return rec, s.finish(ctx, &rec)
}

// finish records the attempt and, on success, re-runs matching.
func (s *Service) finish(ctx context.Context, rec *Refresh) error {
	rec.FinishedAt = s.now().UTC()
	if err := s.Store.record(ctx, rec); err != nil {
		return err
	}
	if s.OnRefreshed != nil {
		s.OnRefreshed(*rec)
	}
	s.log.Info("guide refreshed", "source_id", rec.SourceID, "status", rec.Status, "channels", rec.Channels,
		"programmes", rec.Programmes, "skipped", rec.Skipped, "duration", rec.FinishedAt.Sub(rec.StartedAt))
	if rec.Status != StatusOK {
		return errors.New(rec.Message)
	}
	if _, err := s.Match(ctx); err != nil {
		s.log.Warn("guide matching failed", "err", err)
	}
	return nil
}

// importGuide streams the XMLTV document into a new generation of the
// source's programmes and switches to it only if the import is acceptable.
func (s *Service) importGuide(ctx context.Context, id int64, r io.Reader, force bool, rec *Refresh) error {
	st := s.Store
	var (
		cur, prev int
		offset    int
	)
	if err := st.db.QueryRowContext(ctx, `SELECT generation, programme_count, time_offset_minutes FROM epg_sources WHERE id = ?`, id).
		Scan(&cur, &prev, &offset); err != nil {
		return err
	}
	// Drop leftovers of an interrupted import before starting a new one.
	if err := st.deleteOtherGenerations(ctx, id, cur); err != nil {
		return err
	}
	now := s.now().UTC()
	imp := &importer{
		ctx: ctx, db: st.db, sourceID: id, gen: cur + 1, now: now,
		offset: time.Duration(offset) * time.Minute,
		from:   now.Add(-PastWindow), to: now.Add(FutureWindow),
		chanIDs: map[string]int64{}, counts: map[int64]int{}, pending: map[int64]xmltv.Programme{},
	}
	sr := newStallReader(r, stallWait, imp.commit)
	defer sr.close()
	stats, err := xmltv.Parse(sr, xmltv.Handler{Channel: imp.channel, Programme: imp.programme})
	if err == nil {
		err = imp.flush()
	}
	imp.close()
	rec.Channels, rec.Programmes, rec.Skipped = len(imp.chanIDs), imp.programmes, stats.Skipped
	discard := func() error { return st.deleteOtherGenerations(context.WithoutCancel(ctx), id, cur) }
	if err != nil {
		_ = discard()
		if errors.Is(err, xmltv.ErrNotXMLTV) {
			return errors.New("the source did not return an XMLTV guide")
		}
		return err
	}
	switch {
	case imp.programmes == 0:
		rec.Status = StatusKept
		rec.Message = "the guide has no programmes between 12 hours ago and 14 days ahead; kept the last known good guide"
	case !force && prev >= shrinkGuardMin && imp.programmes*shrinkGuardRatio < prev:
		rec.Status = StatusKept
		rec.Message = fmt.Sprintf("the guide has %d programmes, down from %d; kept the last known good guide (refresh with force to accept)", imp.programmes, prev)
	default:
		rec.Status = StatusOK
	}
	if rec.Status != StatusOK {
		return discard()
	}
	if err := imp.activate(); err != nil {
		_ = discard()
		return err
	}
	return st.deleteOtherGenerations(ctx, id, imp.gen)
}

// deleteOtherGenerations removes programmes of id not in generation keep,
// in batches.
func (st *Store) deleteOtherGenerations(ctx context.Context, id int64, keep int) error {
	for {
		res, err := st.db.ExecContext(ctx, `DELETE FROM epg_programmes WHERE id IN
			(SELECT id FROM epg_programmes WHERE source_id = ? AND generation <> ? LIMIT ?)`, id, keep, batchSize)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n < batchSize {
			return nil
		}
	}
}

type importer struct {
	ctx      context.Context
	db       *sql.DB
	sourceID int64
	gen      int
	now      time.Time
	offset   time.Duration
	from, to time.Time

	tx          *sql.Tx
	upsChan     *sql.Stmt
	insProg     *sql.Stmt
	inTx        int
	began       time.Time
	chanIDs     map[string]int64
	counts      map[int64]int
	pending     map[int64]xmltv.Programme
	programmes  int
	first, last time.Time
}

func (im *importer) begin() error {
	if im.tx != nil {
		return nil
	}
	tx, err := im.db.BeginTx(im.ctx, nil)
	if err != nil {
		return err
	}
	ups, err := tx.PrepareContext(im.ctx, `INSERT INTO epg_channels
		(source_id, xmltv_id, name, alt_names, icon_url, seen_generation, first_seen_at, removed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (source_id, xmltv_id) DO UPDATE SET name = excluded.name, alt_names = excluded.alt_names,
			icon_url = excluded.icon_url, seen_generation = excluded.seen_generation
		RETURNING id`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	ins, err := tx.PrepareContext(im.ctx, `INSERT INTO epg_programmes
		(source_id, generation, epg_channel_id, start_at, stop_at, title, sub_title, description, categories, episode, icon_url, is_new, is_live)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = ups.Close()
		_ = tx.Rollback()
		return err
	}
	im.tx, im.upsChan, im.insProg, im.inTx, im.began = tx, ups, ins, 0, time.Now()
	return nil
}

// step commits the current batch once it is full or has been open holdMax.
func (im *importer) step() error {
	im.inTx++
	if im.inTx < batchSize && time.Since(im.began) < holdMax {
		return nil
	}
	return im.commit()
}

// expire commits an open batch that has been open holdMax, even when the
// rows parsed since then were all skipped (outside the stored window).
func (im *importer) expire() error {
	if im.tx == nil || time.Since(im.began) < holdMax {
		return nil
	}
	return im.commit()
}

func (im *importer) commit() error {
	if im.tx == nil {
		return nil
	}
	_ = im.upsChan.Close()
	_ = im.insProg.Close()
	err := im.tx.Commit()
	im.tx = nil
	return err
}

func (im *importer) close() {
	if im.tx != nil {
		_ = im.upsChan.Close()
		_ = im.insProg.Close()
		_ = im.tx.Rollback()
		im.tx = nil
	}
}

func (im *importer) upsertChannel(c xmltv.Channel) (int64, error) {
	if err := im.begin(); err != nil {
		return 0, err
	}
	if _, ok := im.chanIDs[c.ID]; !ok && len(im.chanIDs) >= MaxChannels {
		return 0, fmt.Errorf("guide has more than %d channels", MaxChannels)
	}
	name, alt := c.ID, ""
	if len(c.DisplayNames) > 0 {
		name = c.DisplayNames[0]
		alt = strings.Join(c.DisplayNames[1:], "\n")
	}
	var id int64
	err := im.upsChan.QueryRowContext(im.ctx, im.sourceID, c.ID, name, alt, c.Icon, im.gen, im.now, im.now).Scan(&id)
	if err != nil {
		return 0, err
	}
	im.chanIDs[c.ID] = id
	return id, im.step()
}

func (im *importer) channel(c xmltv.Channel) error {
	_, err := im.upsertChannel(c)
	return err
}

func (im *importer) programme(p xmltv.Programme) error {
	if err := im.ctx.Err(); err != nil {
		return err
	}
	if err := im.expire(); err != nil {
		return err
	}
	id, ok := im.chanIDs[p.Channel]
	if !ok {
		// Programme for a channel the file never declared: keep it, named
		// by its id, so it can still be matched.
		var err error
		if id, err = im.upsertChannel(xmltv.Channel{ID: p.Channel}); err != nil {
			return err
		}
	}
	p.Start = p.Start.Add(im.offset)
	if !p.Stop.IsZero() {
		p.Stop = p.Stop.Add(im.offset)
	}
	// A programme without a stop time ends when the channel's next one starts.
	if prev, ok := im.pending[id]; ok {
		delete(im.pending, id)
		if gap := p.Start.Sub(prev.Start); gap > 0 && gap <= maxGapFill {
			prev.Stop = p.Start
		} else {
			prev.Stop = prev.Start.Add(defaultLength)
		}
		if err := im.insert(id, prev); err != nil {
			return err
		}
	}
	if p.Stop.IsZero() {
		im.pending[id] = p
		return nil
	}
	return im.insert(id, p)
}

func (im *importer) insert(chanID int64, p xmltv.Programme) error {
	if !p.Stop.After(im.from) || !p.Start.Before(im.to) {
		return nil
	}
	if im.programmes >= MaxProgrammes {
		return fmt.Errorf("guide has more than %d programmes in the next 14 days", MaxProgrammes)
	}
	if err := im.begin(); err != nil {
		return err
	}
	_, err := im.insProg.ExecContext(im.ctx, im.sourceID, im.gen, chanID, p.Start, p.Stop, p.Title, p.SubTitle,
		p.Description, strings.Join(p.Categories, "\n"), p.Episode, p.Icon, p.New, p.Live)
	if err != nil {
		return err
	}
	im.programmes++
	im.counts[chanID]++
	if im.first.IsZero() || p.Start.Before(im.first) {
		im.first = p.Start
	}
	if p.Stop.After(im.last) {
		im.last = p.Stop
	}
	return im.step()
}

// flush writes programmes still waiting for a stop time and commits.
func (im *importer) flush() error {
	for id, p := range im.pending {
		p.Stop = p.Start.Add(defaultLength)
		if err := im.insert(id, p); err != nil {
			return err
		}
	}
	im.pending = map[int64]xmltv.Programme{}
	return im.commit()
}

// activate switches the source to the new generation in one transaction.
func (im *importer) activate() error {
	tx, err := im.db.BeginTx(im.ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(im.ctx, `UPDATE epg_sources SET generation = ?, channel_count = ?, programme_count = ?,
		guide_start = ?, guide_end = ? WHERE id = ?`,
		im.gen, len(im.chanIDs), im.programmes, im.first, im.last, im.sourceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(im.ctx, `UPDATE epg_channels SET removed_at = NULL, programme_count = 0
		WHERE source_id = ? AND seen_generation = ?`, im.sourceID, im.gen); err != nil {
		return err
	}
	if _, err := tx.ExecContext(im.ctx, `UPDATE epg_channels SET removed_at = ?, programme_count = 0
		WHERE source_id = ? AND seen_generation <> ? AND removed_at IS NULL`, im.now, im.sourceID, im.gen); err != nil {
		return err
	}
	upd, err := tx.PrepareContext(im.ctx, `UPDATE epg_channels SET programme_count = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer func() { _ = upd.Close() }()
	for id, n := range im.counts {
		if _, err := upd.ExecContext(im.ctx, n, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// record stores the refresh row and updates the source's status fields.
func (st *Store) record(ctx context.Context, rec *Refresh) error {
	// Use a fresh context so a cancelled refresh is still recorded.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO epg_refreshes
		(source_id, started_at, finished_at, status, channels, programmes, skipped, message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.SourceID, rec.StartedAt, rec.FinishedAt, rec.Status, rec.Channels, rec.Programmes, rec.Skipped, rec.Message)
	if err != nil {
		return err
	}
	if rec.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	if rec.Status == StatusOK {
		_, err = tx.ExecContext(ctx, `UPDATE epg_sources SET last_refresh_at = ?, last_success_at = ?, last_error = '' WHERE id = ?`,
			rec.FinishedAt, rec.FinishedAt, rec.SourceID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE epg_sources SET last_refresh_at = ?, last_error = ? WHERE id = ?`,
			rec.FinishedAt, rec.Message, rec.SourceID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM epg_refreshes WHERE source_id = ? AND id NOT IN
		(SELECT id FROM epg_refreshes WHERE source_id = ? ORDER BY id DESC LIMIT 20)`, rec.SourceID, rec.SourceID); err != nil {
		return err
	}
	return tx.Commit()
}

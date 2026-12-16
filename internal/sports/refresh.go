package sports

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
)

// Refresh statuses.
const (
	StatusOK     = "ok"
	StatusKept   = "kept"
	StatusFailed = "failed"
)

const (
	refreshTimeout = 5 * time.Minute
	// Retention: events that started longer ago than this are deleted.
	retention = 30 * 24 * time.Hour
	// maxEvents caps one league's schedule to protect the database.
	maxEvents = 20_000
)

// Refresh is one recorded schedule refresh.
type Refresh struct {
	ID         int64     `json:"id"`
	LeagueID   int64     `json:"league_id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Status     string    `json:"status"`
	Teams      int       `json:"teams"`
	Events     int       `json:"events"`
	Added      int       `json:"added"`
	Changed    int       `json:"changed"`
	Removed    int       `json:"removed"`
	Message    string    `json:"message"`
}

// Options configure a Service.
type Options struct {
	DB     *sql.DB
	Logger *slog.Logger
	HTTP   *http.Client
	Now    func() time.Time
	// ESPNBaseURL and TheSportsDBBaseURL override the API locations (tests).
	ESPNBaseURL        string
	TheSportsDBBaseURL string
	// TheSportsDBKey is the API key; empty uses the free test key.
	TheSportsDBKey string
}

// Service refreshes league schedules. It owns the goroutines started by
// StartRefresh; call Close on shutdown.
type Service struct {
	Store     *Store
	Providers map[Source]ScheduleProvider
	// OnRefreshed, if set, is told about every recorded refresh (for events).
	OnRefreshed func(Refresh)

	log          *slog.Logger
	now          func() time.Time
	streamsDirty atomic.Bool
	mu           sync.Mutex
	running      map[int64]bool
	lastLive     map[int64]time.Time // league -> last live status check
	wg           sync.WaitGroup
	ctx          context.Context
	cancel       context.CancelFunc
}

// NewService returns a Service with the ESPN, TheSportsDB and provider-derived
// schedule providers.
func NewService(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HTTP == nil {
		opts.HTTP = fetch.NewClient()
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.ESPNBaseURL == "" {
		opts.ESPNBaseURL = ESPNBaseURL
	}
	if opts.TheSportsDBBaseURL == "" {
		opts.TheSportsDBBaseURL = TheSportsDBBaseURL
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		Store: NewStore(opts.DB, opts.Now),
		Providers: map[Source]ScheduleProvider{
			SourceESPN:        &ESPN{BaseURL: opts.ESPNBaseURL, HTTP: opts.HTTP},
			SourceTheSportsDB: &TheSportsDB{BaseURL: opts.TheSportsDBBaseURL, APIKey: opts.TheSportsDBKey, HTTP: opts.HTTP},
			SourceProvider:    &Derived{DB: opts.DB, Now: opts.Now},
		},
		log: opts.Logger, now: opts.Now, running: map[int64]bool{}, lastLive: map[int64]time.Time{}, ctx: ctx, cancel: cancel,
	}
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

// StreamsChanged asks the next tick to re-read provider-derived leagues,
// e.g. after a provider refresh.
func (s *Service) StreamsChanged() { s.streamsDirty.Store(true) }

// StartRefresh refreshes a league in the background. force accepts an
// empty schedule that would otherwise keep the last good one.
func (s *Service) StartRefresh(id int64, force bool) error {
	if _, err := s.Store.GetLeague(s.ctx, id); err != nil {
		return err
	}
	if !s.claim(id) {
		return ErrAlreadyRefreshing
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.release(id)
		if _, err := s.refresh(s.ctx, id, force); err != nil {
			s.log.Warn("sports refresh failed", "league_id", id, "err", err)
		}
	}()
	return nil
}

// RefreshNow refreshes a league synchronously.
func (s *Service) RefreshNow(ctx context.Context, id int64, force bool) (Refresh, error) {
	if !s.claim(id) {
		return Refresh{}, ErrAlreadyRefreshing
	}
	defer s.release(id)
	return s.refresh(ctx, id, force)
}

// Tick is the body of the scheduled sports job: it refreshes due leagues,
// and provider-derived leagues whenever provider streams changed.
func (s *Service) Tick(ctx context.Context) error {
	list, err := s.Store.ListLeagues(ctx)
	if err != nil {
		return err
	}
	streamsDirty := s.streamsDirty.Swap(false)
	now := s.now()
	for _, l := range list {
		if !l.Enabled {
			continue
		}
		due := l.LastRefreshAt == nil ||
			(l.RefreshIntervalMinutes > 0 && now.Sub(*l.LastRefreshAt) >= time.Duration(l.RefreshIntervalMinutes)*time.Minute)
		if !due && (!streamsDirty || l.Source != SourceProvider) {
			continue
		}
		if !s.claim(l.ID) {
			continue
		}
		_, err := s.refresh(ctx, l.ID, false)
		s.release(l.ID)
		if err != nil {
			s.log.Warn("scheduled sports refresh failed", "league_id", l.ID, "league", l.Name, "err", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	for _, l := range list {
		if !l.Enabled || s.Providers[l.Source] == nil {
			continue
		}
		if err := s.liveCheck(ctx, l, now); err != nil {
			s.log.Warn("live status check failed", "league_id", l.ID, "league", l.Name, "err", fetch.Redact(err))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// LiveProvider is a ScheduleProvider that can fetch the current state of
// games on given days cheaply (ESPN's scoreboard), so games in progress
// turn final within minutes rather than at the next full refresh.
type LiveProvider interface {
	Live(ctx context.Context, l League, days []time.Time) ([]EventData, error)
}

const (
	// liveEvery is how often a league with a game in progress is checked.
	liveEvery = 2 * time.Minute
	// liveBack: games that started longer ago than this are not checked.
	liveBack = 12 * time.Hour
)

// liveCheck updates status and scores of a league's games in progress:
// started (by the clock) within liveBack and not final, postponed or
// canceled. It runs at most every liveEvery per league and records no
// refresh.
func (s *Service) liveCheck(ctx context.Context, l League, now time.Time) error {
	lp, ok := s.Providers[l.Source].(LiveProvider)
	if !ok {
		return nil
	}
	s.mu.Lock()
	last, busy := s.lastLive[l.ID], s.running[l.ID]
	s.mu.Unlock()
	if busy || (!last.IsZero() && now.Sub(last) < liveEvery) {
		return nil
	}
	rows, err := s.Store.db.QueryContext(ctx, `SELECT start_at FROM sports_events WHERE league_id = ? AND removed_at IS NULL
		AND status IN (?, ?) AND start_at <= ? AND start_at >= ?`, l.ID, StatusScheduled, StatusLive, now.UTC(), now.Add(-liveBack).UTC())
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var days []time.Time
	for rows.Next() {
		var start time.Time
		if err := rows.Scan(&start); err != nil {
			_ = rows.Close()
			return err
		}
		d := start.In(espnZone)
		d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, espnZone)
		if k := d.Format("20060102"); !seen[k] {
			seen[k] = true
			days = append(days, d)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(days) == 0 {
		return nil
	}
	s.mu.Lock()
	s.lastLive[l.ID] = now
	s.mu.Unlock()
	evs, err := lp.Live(ctx, l, days)
	if err != nil {
		return err
	}
	return s.Store.updateLive(ctx, l.ID, evs)
}

// updateLive writes status, detail and scores of known events; nothing else
// changes (names, times and teams wait for the full refresh).
func (st *Store) updateLive(ctx context.Context, leagueID int64, evs []EventData) error {
	now := st.now().UTC()
	for _, e := range evs {
		if e.ExtID == "" || e.Status == "" {
			continue
		}
		if _, err := st.db.ExecContext(ctx, `UPDATE sports_events SET status = ?, status_detail = ?, home_score = ?,
			away_score = ?, updated_at = ? WHERE league_id = ? AND ext_id = ? AND removed_at IS NULL
			AND (status <> ? OR status_detail <> ? OR home_score <> ? OR away_score <> ?)`,
			e.Status, e.StatusDetail, e.HomeScore, e.AwayScore, now, leagueID, e.ExtID,
			e.Status, e.StatusDetail, e.HomeScore, e.AwayScore); err != nil {
			return err
		}
	}
	return nil
}

// refresh fetches and applies one league's schedule. The caller holds the
// claim.
func (s *Service) refresh(ctx context.Context, id int64, force bool) (Refresh, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	rec := Refresh{LeagueID: id, StartedAt: s.now().UTC()}
	l, err := s.Store.GetLeague(ctx, id)
	if err != nil {
		return rec, err
	}
	p := s.Providers[l.Source]
	if p == nil {
		rec.Status, rec.Message = StatusFailed, "no schedule provider for "+string(l.Source)
		return rec, s.finish(ctx, &rec)
	}
	now := s.now().UTC()
	from := now.Add(-time.Duration(l.DaysBack) * 24 * time.Hour)
	to := now.Add(time.Duration(l.DaysAhead) * 24 * time.Hour)
	sch, err := p.Fetch(ctx, l, from, to)
	if err != nil {
		rec.Status, rec.Message = StatusFailed, fetch.Redact(err).Error()
		return rec, s.finish(ctx, &rec)
	}
	if l.Kind == KindMotorsport {
		numberPractices(sch.Events)
	}
	if err := s.Store.apply(ctx, l, sch, force, &rec); err != nil {
		rec.Status, rec.Message = StatusFailed, err.Error()
	}
	return rec, s.finish(ctx, &rec)
}

func (s *Service) finish(ctx context.Context, rec *Refresh) error {
	rec.FinishedAt = s.now().UTC()
	if err := s.Store.record(ctx, rec); err != nil {
		return err
	}
	if s.OnRefreshed != nil {
		s.OnRefreshed(*rec)
	}
	s.log.Info("sports schedule refreshed", "league_id", rec.LeagueID, "status", rec.Status, "events", rec.Events,
		"added", rec.Added, "changed", rec.Changed, "removed", rec.Removed, "duration", rec.FinishedAt.Sub(rec.StartedAt))
	if rec.Status != StatusOK {
		return errors.New(rec.Message)
	}
	return nil
}

// record stores a refresh, updates the league's status and keeps the last
// 20 refreshes.
func (st *Store) record(ctx context.Context, rec *Refresh) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO sports_refreshes (league_id, started_at, finished_at, status, teams,
		events, added, changed, removed, message) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.LeagueID, rec.StartedAt, rec.FinishedAt, rec.Status, rec.Teams, rec.Events, rec.Added, rec.Changed,
		rec.Removed, rec.Message)
	if err != nil {
		return err
	}
	if rec.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	switch rec.Status {
	case StatusOK:
		_, err = tx.ExecContext(ctx, `UPDATE sports_leagues SET last_refresh_at = ?, last_success_at = ?, last_error = ''
			WHERE id = ?`, rec.FinishedAt, rec.FinishedAt, rec.LeagueID)
	default:
		_, err = tx.ExecContext(ctx, `UPDATE sports_leagues SET last_refresh_at = ?, last_error = ? WHERE id = ?`,
			rec.FinishedAt, rec.Message, rec.LeagueID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sports_refreshes WHERE league_id = ? AND id NOT IN
		(SELECT id FROM sports_refreshes WHERE league_id = ? ORDER BY id DESC LIMIT 20)`, rec.LeagueID, rec.LeagueID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListRefreshes returns a league's recent refreshes, newest first.
func (st *Store) ListRefreshes(ctx context.Context, leagueID int64) ([]Refresh, error) {
	if _, err := st.GetLeague(ctx, leagueID); err != nil {
		return nil, err
	}
	rows, err := st.db.QueryContext(ctx, `SELECT id, league_id, started_at, finished_at, status, teams, events, added,
		changed, removed, message FROM sports_refreshes WHERE league_id = ? ORDER BY id DESC`, leagueID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Refresh{}
	for rows.Next() {
		var r Refresh
		if err := rows.Scan(&r.ID, &r.LeagueID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Teams, &r.Events, &r.Added,
			&r.Changed, &r.Removed, &r.Message); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

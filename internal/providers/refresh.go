package providers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
	"github.com/Soup9x/Riskwatch/internal/m3u"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/xtream"
)

// Refresh guards.
const (
	// MaxStreams caps one provider's playlist to protect the database.
	MaxStreams = 250_000
	// shrinkGuardMin and shrinkGuardRatio reject a refresh that would drop a
	// provider from at least shrinkGuardMin streams to under 1/shrinkGuardRatio
	// of them, which almost always means a broken response.
	shrinkGuardMin   = 100
	shrinkGuardRatio = 10
	// refreshTimeout bounds one refresh, including download and apply.
	refreshTimeout = 10 * time.Minute
	sampleSize     = 20
)

// Refresh statuses.
const (
	StatusOK     = "ok"
	StatusKept   = "kept"
	StatusFailed = "failed"
)

// Refresh is one refresh attempt and its diff.
type Refresh struct {
	ID         int64      `json:"id"`
	ProviderID int64      `json:"provider_id"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt time.Time  `json:"finished_at"`
	Status     string     `json:"status"`
	Total      int        `json:"total"`
	Added      int        `json:"added"`
	Removed    int        `json:"removed"`
	Changed    int        `json:"changed"`
	Message    string     `json:"message"`
	Sample     DiffSample `json:"sample"`
}

// DiffSample lists up to 20 names per change type.
type DiffSample struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// incoming is a stream as parsed from a provider response.
type incoming struct {
	Key, RemoteID, Name, Group, TvgID, TvgName, Logo, Chno, URL string
}

// Service refreshes providers. It owns the background goroutines started by
// StartRefresh; call Close on shutdown.
type Service struct {
	Store *Store
	log   *slog.Logger
	box   *secrets.Box
	http  *http.Client
	now   func() time.Time
	// OnChanged runs after a refresh changes a provider's streams (used to
	// re-apply channel sync rules). Errors are logged.
	OnChanged func(ctx context.Context, providerID int64) error
	// OnRefreshed, if set, is told about every recorded refresh (for events).
	OnRefreshed func(Refresh)

	mu      sync.Mutex
	running map[int64]bool
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
}

// Options configure a Service.
type Options struct {
	DB     *sql.DB
	Box    *secrets.Box
	Logger *slog.Logger
	HTTP   *http.Client
	Now    func() time.Time
}

// NewService returns a Service.
func NewService(opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	hc := opts.HTTP
	if hc == nil {
		hc = fetch.NewClient()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		Store: NewStore(opts.DB, opts.Box, now), log: opts.Logger, box: opts.Box, http: hc, now: now,
		running: map[int64]bool{}, ctx: ctx, cancel: cancel,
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

// StartRefresh refreshes a provider in the background. force skips the
// shrink guard (but never the empty-response guard).
func (s *Service) StartRefresh(id int64, force bool) error {
	kind, _, _, err := s.Store.loadCreds(s.ctx, id)
	if err != nil {
		return err
	}
	if kind == KindM3UUpload {
		return invalid("an uploaded playlist is refreshed by uploading it again")
	}
	if !s.claim(id) {
		return ErrAlreadyRefreshing
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.release(id)
		if _, err := s.refresh(s.ctx, id, force, nil); err != nil {
			s.log.Warn("provider refresh failed", "provider_id", id, "err", err)
		}
	}()
	return nil
}

// RefreshNow refreshes a provider synchronously.
func (s *Service) RefreshNow(ctx context.Context, id int64, force bool) (Refresh, error) {
	if !s.claim(id) {
		return Refresh{}, ErrAlreadyRefreshing
	}
	defer s.release(id)
	return s.refresh(ctx, id, force, nil)
}

// Upload replaces an m3u_upload provider's playlist with the one read from r.
func (s *Service) Upload(ctx context.Context, id int64, r io.Reader, force bool) (Refresh, error) {
	kind, _, _, err := s.Store.loadCreds(ctx, id)
	if err != nil {
		return Refresh{}, err
	}
	if kind != KindM3UUpload {
		return Refresh{}, invalid("only m3u_upload providers accept uploads")
	}
	if !s.claim(id) {
		return Refresh{}, ErrAlreadyRefreshing
	}
	defer s.release(id)
	return s.refresh(ctx, id, force, r)
}

// LiveRefreshInterval is how often a provider is re-read while one of its
// streams feeds an event channel inside its window. Providers reuse numbered
// event slots ("NBA 03: ...") and move games between them during the day, so
// names read hours earlier can point at another game's stream.
const LiveRefreshInterval = 10 * time.Minute

// RefreshDue refreshes every enabled provider whose interval has elapsed
// (LiveRefreshInterval at most while it carries a current event channel). It
// is the body of the scheduled providers job.
func (s *Service) RefreshDue(ctx context.Context) error {
	list, err := s.Store.List(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	live, err := s.Store.liveProviders(ctx, now)
	if err != nil {
		return err
	}
	for _, p := range list {
		if !p.Enabled || p.Kind == KindM3UUpload || p.RefreshIntervalMinutes == 0 {
			continue
		}
		every := time.Duration(p.RefreshIntervalMinutes) * time.Minute
		if live[p.ID] {
			every = min(every, LiveRefreshInterval)
		}
		if p.LastRefreshAt != nil && now.Sub(*p.LastRefreshAt) < every {
			continue
		}
		if !s.claim(p.ID) {
			continue
		}
		_, err := s.refresh(ctx, p.ID, false, nil)
		s.release(p.ID)
		if err != nil {
			s.log.Warn("scheduled provider refresh failed", "provider_id", p.ID, "provider", p.Name, "err", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// refresh fetches (or reads upload), validates and applies one provider's
// streams, always recording the attempt. The caller holds the claim.
func (s *Service) refresh(ctx context.Context, id int64, force bool, upload io.Reader) (Refresh, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	started := s.now().UTC()
	rec := Refresh{ProviderID: id, StartedAt: started}

	kind, ua, creds, err := s.Store.loadCreds(ctx, id)
	if err != nil {
		return rec, err
	}

	var (
		items []incoming
		info  *xtream.UserInfo
	)
	switch {
	case upload != nil:
		items, err = s.parseM3U(upload)
	case kind == KindM3UURL:
		items, err = s.fetchM3U(ctx, creds.URL, ua)
	case kind == KindXtream:
		info, items, err = s.fetchXtream(ctx, creds.account(), ua)
	default:
		err = errors.New("no playlist uploaded yet")
	}

	if err != nil {
		rec.Status, rec.Message = StatusFailed, err.Error()
	} else {
		prev, cerr := s.activeCount(ctx, id)
		if cerr != nil {
			return rec, cerr
		}
		switch {
		case len(items) == 0:
			rec.Status = StatusKept
			rec.Message = "provider returned no streams; kept the last known good list"
		case !force && prev >= shrinkGuardMin && len(items)*shrinkGuardRatio < prev:
			rec.Status = StatusKept
			rec.Message = fmt.Sprintf("provider returned %d streams, down from %d; kept the last known good list (refresh with force to accept)", len(items), prev)
		default:
			rec.Status = StatusOK
		}
	}
	rec.Total = len(items)

	if rec.Status == StatusOK {
		if err := s.apply(ctx, id, items, &rec); err != nil {
			rec.Status, rec.Message = StatusFailed, "saving streams failed: "+err.Error()
		}
	}
	rec.FinishedAt = s.now().UTC()
	if err := s.record(ctx, &rec, info); err != nil {
		return rec, err
	}
	if s.OnRefreshed != nil {
		s.OnRefreshed(rec)
	}
	s.log.Info("provider refreshed", "provider_id", id, "status", rec.Status, "total", rec.Total,
		"added", rec.Added, "removed", rec.Removed, "changed", rec.Changed, "duration", rec.FinishedAt.Sub(started))

	if rec.Status == StatusOK && (rec.Added+rec.Removed+rec.Changed > 0) && s.OnChanged != nil {
		if err := s.OnChanged(ctx, id); err != nil {
			s.log.Warn("applying channel sync rules failed", "provider_id", id, "err", err)
		}
	}
	if rec.Status != StatusOK {
		return rec, errors.New(rec.Message)
	}
	return rec, nil
}

func (s *Service) activeCount(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.Store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM streams WHERE provider_id = ? AND removed_at IS NULL`, id).Scan(&n)
	return n, err
}

func (s *Service) fetchM3U(ctx context.Context, rawURL, ua string) ([]incoming, error) {
	body, err := fetch.Get(ctx, s.http, rawURL, ua)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return s.parseM3U(body)
}

var errTooMany = fmt.Errorf("playlist has more than %d streams", MaxStreams)

func (s *Service) parseM3U(r io.Reader) ([]incoming, error) {
	var items []incoming
	seen := map[string]int{}
	err := m3u.Parse(r, func(e m3u.Entry) error {
		if len(items) >= MaxStreams {
			return errTooMany
		}
		key, remote := s.m3uKey(e.URL)
		items = append(items, incoming{
			Key: dedupe(seen, key), RemoteID: remote, Name: e.Name, Group: e.GroupTitle,
			TvgID: e.TvgID, TvgName: e.TvgName, Logo: e.TvgLogo, Chno: e.TvgChno, URL: e.URL,
		})
		return nil
	})
	if err != nil {
		return nil, fetch.Redact(err)
	}
	return items, nil
}

// xtreamPath matches Xtream-style stream URLs: /[live/]user/pass/123[.ext].
var xtreamPath = regexp.MustCompile(`/(?:live/)?[^/]+/[^/]+/(\d+)(?:\.[A-Za-z0-9]+)?$`)

// m3uKey derives a stable identity. Xtream-style URLs use the stream id so a
// password change doesn't look like every stream was replaced.
func (s *Service) m3uKey(u string) (key, remote string) {
	path := u
	if i := indexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	if m := xtreamPath.FindStringSubmatch(path); m != nil {
		return "x:" + m[1], m[1]
	}
	return "u:" + s.box.MAC(u)[:32], ""
}

func indexAny(s, chars string) int {
	for i := range len(s) {
		for j := range len(chars) {
			if s[i] == chars[j] {
				return i
			}
		}
	}
	return -1
}

func dedupe(seen map[string]int, key string) string {
	seen[key]++
	if n := seen[key]; n > 1 {
		return key + "#" + strconv.Itoa(n)
	}
	return key
}

func (s *Service) fetchXtream(ctx context.Context, a xtream.Account, ua string) (*xtream.UserInfo, []incoming, error) {
	c := &xtream.Client{HTTP: s.http, UserAgent: ua}
	info, err := c.Login(ctx, a)
	if err != nil {
		return nil, nil, err
	}
	cats, err := c.LiveCategories(ctx, a)
	if err != nil {
		return &info, nil, err
	}
	var items []incoming
	seen := map[string]int{}
	err = c.LiveStreams(ctx, a, func(ls xtream.LiveStream) error {
		if len(items) >= MaxStreams {
			return errTooMany
		}
		items = append(items, incoming{
			Key: dedupe(seen, "x:"+ls.StreamID), RemoteID: ls.StreamID, Name: ls.Name, Group: cats[ls.CategoryID],
			TvgID: ls.EPGChannelID, TvgName: ls.Name, Logo: ls.Icon, Chno: ls.Num,
		})
		return nil
	})
	return &info, items, err
}

type existing struct {
	id          int64
	fingerprint string
	removed     bool
	name        string
}

// apply writes the diff between items and the stored snapshot in one
// transaction. Streams missing from items are soft-removed.
func (s *Service) apply(ctx context.Context, providerID int64, items []incoming, rec *Refresh) error {
	tx, err := s.Store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	old := map[string]existing{}
	rows, err := tx.QueryContext(ctx, `SELECT id, stream_key, fingerprint, removed_at IS NOT NULL, name FROM streams WHERE provider_id = ?`, providerID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			e   existing
			key string
		)
		if err := rows.Scan(&e.id, &key, &e.fingerprint, &e.removed, &e.name); err != nil {
			_ = rows.Close()
			return err
		}
		old[key] = e
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	now := s.now().UTC()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO streams
		(provider_id, stream_key, remote_id, name, group_title, tvg_id, tvg_name, tvg_logo, tvg_chno, url_enc, fingerprint, first_seen_at, last_seen_at, name_since)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = ins.Close() }()
	upd, err := tx.PrepareContext(ctx, `UPDATE streams SET remote_id = ?, name = ?, group_title = ?, tvg_id = ?, tvg_name = ?,
		tvg_logo = ?, tvg_chno = ?, url_enc = ?, fingerprint = ?, removed_at = NULL,
		name_since = CASE WHEN ? THEN ? ELSE name_since END WHERE id = ?`)
	if err != nil {
		return err
	}
	defer func() { _ = upd.Close() }()

	sample := DiffSample{Added: []string{}, Removed: []string{}, Changed: []string{}}
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		seen[it.Key] = true
		fp := s.box.MAC(it.RemoteID, it.Name, it.Group, it.TvgID, it.TvgName, it.Logo, it.Chno, it.URL)
		e, ok := old[it.Key]
		if ok && !e.removed && e.fingerprint == fp {
			continue
		}
		urlEnc := ""
		if it.URL != "" {
			if urlEnc, err = s.box.Seal(it.URL); err != nil {
				return err
			}
		}
		switch {
		case !ok:
			_, err = ins.ExecContext(ctx, providerID, it.Key, it.RemoteID, it.Name, it.Group, it.TvgID, it.TvgName,
				it.Logo, it.Chno, urlEnc, fp, now, now, now)
			rec.Added++
			sample.Added = appendSample(sample.Added, it.Name)
		default:
			// A new name (or a revived stream) is a new listing.
			renamed := e.removed || e.name != it.Name
			_, err = upd.ExecContext(ctx, it.RemoteID, it.Name, it.Group, it.TvgID, it.TvgName, it.Logo, it.Chno, urlEnc, fp,
				renamed, now, e.id)
			if e.removed {
				rec.Added++
				sample.Added = appendSample(sample.Added, it.Name)
			} else {
				rec.Changed++
				sample.Changed = appendSample(sample.Changed, it.Name)
			}
		}
		if err != nil {
			return err
		}
	}

	rm, err := tx.PrepareContext(ctx, `UPDATE streams SET removed_at = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer func() { _ = rm.Close() }()
	for key, e := range old {
		if seen[key] || e.removed {
			continue
		}
		if _, err := rm.ExecContext(ctx, now, e.id); err != nil {
			return err
		}
		rec.Removed++
		sample.Removed = appendSample(sample.Removed, e.name)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE streams SET last_seen_at = ? WHERE provider_id = ? AND removed_at IS NULL`, now, providerID); err != nil {
		return err
	}
	rec.Sample = sample
	return tx.Commit()
}

func appendSample(list []string, name string) []string {
	if len(list) < sampleSize {
		return append(list, name)
	}
	return list
}

// record stores the refresh row and updates the provider's status fields.
func (s *Service) record(ctx context.Context, rec *Refresh, info *xtream.UserInfo) error {
	if rec.Sample.Added == nil {
		rec.Sample = DiffSample{Added: []string{}, Removed: []string{}, Changed: []string{}}
	}
	sample, err := json.Marshal(rec.Sample)
	if err != nil {
		return err
	}
	// Use a fresh context so a cancelled refresh is still recorded.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	tx, err := s.Store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO provider_refreshes
		(provider_id, started_at, finished_at, status, total, added, removed, changed, message, sample)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ProviderID, rec.StartedAt, rec.FinishedAt, rec.Status, rec.Total, rec.Added, rec.Removed, rec.Changed, rec.Message, string(sample))
	if err != nil {
		return err
	}
	if rec.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	lastErr := ""
	if rec.Status != StatusOK {
		lastErr = rec.Message
	}
	if rec.Status == StatusOK {
		_, err = tx.ExecContext(ctx, `UPDATE providers SET last_refresh_at = ?, last_success_at = ?, last_error = '' WHERE id = ?`,
			rec.FinishedAt, rec.FinishedAt, rec.ProviderID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE providers SET last_refresh_at = ?, last_error = ? WHERE id = ?`,
			rec.FinishedAt, lastErr, rec.ProviderID)
	}
	if err != nil {
		return err
	}
	if info != nil {
		var maxConns any
		if info.MaxConnections != nil {
			maxConns = *info.MaxConnections
		}
		var exp any
		if info.ExpiresAt != nil {
			exp = *info.ExpiresAt
		}
		if _, err := tx.ExecContext(ctx, `UPDATE providers SET account_status = ?, account_expires_at = ?, account_max_connections = ? WHERE id = ?`,
			info.Status, exp, maxConns, rec.ProviderID); err != nil {
			return err
		}
	}
	// Keep the last 50 refreshes per provider.
	if _, err := tx.ExecContext(ctx, `DELETE FROM provider_refreshes WHERE provider_id = ? AND id NOT IN
		(SELECT id FROM provider_refreshes WHERE provider_id = ? ORDER BY id DESC LIMIT 50)`, rec.ProviderID, rec.ProviderID); err != nil {
		return err
	}
	return tx.Commit()
}

// Refreshes lists a provider's recent refreshes, newest first.
func (st *Store) Refreshes(ctx context.Context, id int64, limit int) ([]Refresh, error) {
	if _, err := st.Get(ctx, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := st.db.QueryContext(ctx, `SELECT id, provider_id, started_at, finished_at, status, total, added, removed, changed, message, sample
		FROM provider_refreshes WHERE provider_id = ? ORDER BY id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Refresh{}
	for rows.Next() {
		var (
			r      Refresh
			sample string
		)
		if err := rows.Scan(&r.ID, &r.ProviderID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Total, &r.Added, &r.Removed, &r.Changed, &r.Message, &sample); err != nil {
			return nil, err
		}
		r.Sample = DiffSample{Added: []string{}, Removed: []string{}, Changed: []string{}}
		_ = json.Unmarshal([]byte(sample), &r.Sample)
		out = append(out, r)
	}
	return out, rows.Err()
}

// liveProviders returns the providers with a stream linked to an event
// channel whose window covers now.
func (st *Store) liveProviders(ctx context.Context, now time.Time) (map[int64]bool, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT DISTINCT s.provider_id
		FROM channel_auto a JOIN channel_streams cs ON cs.channel_id = a.channel_id JOIN streams s ON s.id = cs.stream_id
		WHERE a.kind = 'event' AND a.active_from <= ? AND a.active_until > ? AND s.removed_at IS NULL`, now.UTC(), now.UTC())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

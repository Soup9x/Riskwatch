package auto

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

// Event types published on the bus.
const (
	// EventUnresolved: something automatic management could not fix.
	EventUnresolved = "auto.unresolved"
	// EventSynced: automatic channels were created or removed.
	EventSynced = "auto.synced"
)

// Options configure a Service.
type Options struct {
	DB     *sql.DB
	Logger *slog.Logger
	Events *events.Bus
	// Guide matches regular channels to XMLTV and reads programmes for
	// stale event names. Nil disables both.
	Guide *epg.Store
	Now   func() time.Time
}

// Service runs automatic channel management.
type Service struct {
	Store *Store
	db    *sql.DB
	log   *slog.Logger
	bus   *events.Bus
	guide *epg.Store
	now   func() time.Time
	// OnChanged runs after a run that changed channels (the guide matcher
	// should look again).
	OnChanged func()

	mu      sync.Mutex
	dirty   atomic.Bool
	lastRun time.Time
	last    *Result
}

// NewService returns a Service.
func NewService(o Options) *Service {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	log := o.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Service{Store: NewStore(o.DB, now), db: o.DB, log: log, bus: o.Events, guide: o.Guide, now: now}
	s.dirty.Store(true)
	return s
}

// MarkDirty asks for a full run on the next tick (streams, schedules or the
// guide changed).
func (s *Service) MarkDirty() { s.dirty.Store(true) }

// fullEvery: without changes, a run still happens this often so event
// channels appear and expire on time.
const fullEvery = 5 * time.Minute

// Tick is the scheduler job: run when something changed or every few
// minutes.
func (s *Service) Tick(ctx context.Context) error {
	s.mu.Lock()
	due := s.dirty.Load() || s.now().Sub(s.lastRun) >= fullEvery
	s.mu.Unlock()
	if !due {
		return nil
	}
	_, err := s.Run(ctx)
	return err
}

// Result summarises a run.
type Result struct {
	RanAt           time.Time `json:"ran_at"`
	Streams         int       `json:"streams"`
	Placeholders    int       `json:"placeholders"`
	EventFeeds      int       `json:"event_feeds"`
	AlternateFeeds  int       `json:"alternate_feeds"`
	Regular         int       `json:"regular"`
	Matched         int       `json:"matched"`
	ChannelsCreated int       `json:"channels_created"`
	ChannelsUpdated int       `json:"channels_updated"`
	ChannelsRemoved int       `json:"channels_removed"`
	EventChannels   int       `json:"event_channels"`
	RegularChannels int       `json:"regular_channels"`
	Issues          int       `json:"issues"`
}

// LastResult returns the last run's result, nil before the first run.
func (s *Service) LastResult() *Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Run plans and applies automatic channels once.
func (s *Service) Run(ctx context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirty.Store(false)
	pl, err := s.buildPlan(ctx)
	if err != nil {
		s.dirty.Store(true)
		return Result{}, err
	}
	pl.sortStreams()
	res, alerts, err := s.apply(ctx, pl)
	if err != nil {
		s.dirty.Store(true)
		return res, err
	}
	s.lastRun = pl.now
	s.last = &res
	s.publish(res, alerts)
	if (res.ChannelsCreated > 0 || res.ChannelsUpdated > 0 || res.ChannelsRemoved > 0) && s.OnChanged != nil {
		s.OnChanged()
	}
	return res, nil
}

// maxSingleAlerts: up to this many new problems in a run are sent one by
// one; more are sent as one summary.
const maxSingleAlerts = 3

func (s *Service) publish(res Result, alerts []issue) {
	if res.ChannelsCreated > 0 || res.ChannelsRemoved > 0 {
		s.bus.Publish(events.Event{Type: EventSynced, Level: events.Info,
			Message: fmt.Sprintf("Automatic channels: %d created, %d removed (%d event, %d regular in total)",
				res.ChannelsCreated, res.ChannelsRemoved, res.EventChannels, res.RegularChannels),
			Data: map[string]any{"created": res.ChannelsCreated, "updated": res.ChannelsUpdated,
				"removed": res.ChannelsRemoved, "event_channels": res.EventChannels, "regular_channels": res.RegularChannels}})
	}
	if len(alerts) > maxSingleAlerts {
		// Many at once (a new source, a schedule that isn't loaded yet):
		// one summary rather than a flood.
		var names []string
		for _, a := range alerts {
			if a.streamName != "" && len(names) < 5 {
				names = append(names, a.streamName)
			}
		}
		msg := fmt.Sprintf("%d event streams could not be matched to a schedule; see the Fix screen", len(alerts))
		if len(names) > 0 {
			msg += ". For example: " + strings.Join(names, "; ")
		}
		s.bus.Publish(events.Event{Type: EventUnresolved, Level: events.Warn, Message: msg,
			Data: map[string]any{"kind": IssueUnmatched, "count": len(alerts)}})
		return
	}
	for _, a := range alerts {
		data := map[string]any{"kind": a.kind}
		if a.streamID != nil {
			data["stream_id"] = *a.streamID
		}
		s.bus.Publish(events.Event{Type: EventUnresolved, Level: events.Warn, Message: a.message, Data: data})
	}
}

type existingChannel struct {
	id                int64
	kind              string
	key               string
	locked            map[string]bool
	until             sql.NullTime
	name, logo, tvgID string
	groupID           sql.NullInt64
	sourceID          sql.NullInt64
	seen, created     bool
	updated           bool
}

// Lockable fields: a user edit to one of these stops automatic changes to it.
const (
	LockName    = "name"
	LockNumber  = "number"
	LockGroup   = "group"
	LockLogo    = "logo"
	LockStreams = "streams"
	LockTvgID   = "tvg_id"
)

// ParseLocks reads the locked column.
func ParseLocks(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			m[f] = true
		}
	}
	return m
}

// FormatLocks writes the locked column.
func FormatLocks(m map[string]bool) string {
	var l []string
	for k, v := range m {
		if v {
			l = append(l, k)
		}
	}
	sort.Strings(l)
	return strings.Join(l, ",")
}

func (s *Service) apply(ctx context.Context, pl *plan) (Result, []issue, error) {
	res := Result{RanAt: pl.now, Streams: len(pl.items)}
	for _, it := range pl.items {
		switch it.kind {
		case KindPlaceholder:
			res.Placeholders++
		case KindEvent, KindTeam:
			res.EventFeeds++
		case KindAlternate, KindCamera:
			res.AlternateFeeds++
		case KindRegular:
			res.Regular++
		}
		if it.match != nil {
			res.Matched++
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	existing := map[string]*existingChannel{}
	rows, err := tx.QueryContext(ctx, `SELECT c.id, ca.kind, ca.auto_key, ca.locked, ca.active_until, c.name, c.logo_url,
		c.tvg_id, c.group_id, ca.source_id FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id`)
	if err != nil {
		return res, nil, err
	}
	for rows.Next() {
		var (
			e      existingChannel
			locked string
		)
		if err := rows.Scan(&e.id, &e.kind, &e.key, &locked, &e.until, &e.name, &e.logo, &e.tvgID, &e.groupID,
			&e.sourceID); err != nil {
			_ = rows.Close()
			return res, nil, err
		}
		e.locked = ParseLocks(locked)
		existing[e.key] = &e
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return res, nil, err
	}
	ignored := map[string]bool{}
	if err := scanStrings(ctx, tx, `SELECT auto_key FROM auto_ignores`, func(k string) { ignored[k] = true }); err != nil {
		return res, nil, err
	}
	groups := map[string]int64{}
	if err := scanPairs(ctx, tx, `SELECT id, name FROM channel_groups`, func(id int64, name string) {
		groups[strings.ToLower(name)] = id
	}); err != nil {
		return res, nil, err
	}
	used := map[int]bool{}
	if err := scanPairs(ctx, tx, `SELECT number, '' FROM channels WHERE number IS NOT NULL`, func(n int64, _ string) {
		used[int(n)] = true
	}); err != nil {
		return res, nil, err
	}

	// Events first, by start time, so event numbers follow the schedule.
	targets := make([]*target, 0, len(pl.targets))
	for _, t := range pl.targets {
		targets = append(targets, t)
	}
	sort.Slice(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.kind != b.kind {
			return a.kind == "event"
		}
		if a.starts != nil && b.starts != nil && !a.starts.Equal(*b.starts) {
			return a.starts.Before(*b.starts)
		}
		if a.name != b.name {
			return strings.ToLower(a.name) < strings.ToLower(b.name)
		}
		return a.key < b.key
	})

	// Deleted channels no source produces any more (an event long over,
	// a feed that is gone or now handled differently) leave the list.
	produced := map[string]bool{}
	for _, t := range targets {
		produced[t.key] = true
	}
	for k := range ignored {
		if _, err := tx.ExecContext(ctx, `UPDATE auto_ignores SET listed = ? WHERE auto_key = ? AND listed <> ?`,
			produced[k], k, produced[k]); err != nil {
			return res, nil, err
		}
		if produced[k] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM auto_ignores WHERE auto_key = ? AND created_at < ?`,
			k, pl.now.Add(-ignoreGrace)); err != nil {
			return res, nil, err
		}
	}

	claimed := map[int64]int64{} // stream id -> channel id it is now in
	now := pl.now
	keep := time.Duration(pl.set.KeepEndedHours) * time.Hour
	for _, t := range targets {
		if ignored[t.key] {
			continue
		}
		if ex := existing[t.key]; t.kind == "event" && t.until != nil && now.After(t.until.Add(keep)) {
			// Long over: the channel goes, even though feeds still name it.
			if ex != nil {
				if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, ex.id); err != nil {
					return res, nil, err
				}
				ex.seen = true
				res.ChannelsRemoved++
			}
			continue
		}
		groupID, err := s.groupFor(ctx, tx, t, groups, now)
		if err != nil {
			return res, nil, err
		}
		ex := existing[t.key]
		if ex == nil {
			if t.kind == "event" && t.until != nil && !now.Before(*t.until) {
				continue // already over
			}
			start := pl.set.EventNumberStart
			if t.kind == "regular" {
				start = 1
				if t.src.NumberStart != nil {
					start = *t.src.NumberStart
				}
			}
			n := max(start, 1)
			for used[n] {
				n++
			}
			used[n] = true
			r, err := tx.ExecContext(ctx, `INSERT INTO channels (name, number, group_id, logo_url, tvg_id, enabled,
				created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, clip(t.name, 200), n, groupID, t.logo, t.tvgID,
				true, now, now)
			if err != nil {
				return res, nil, err
			}
			id, err := r.LastInsertId()
			if err != nil {
				return res, nil, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO channel_auto (channel_id, kind, source_id, auto_key, event_id, feed,
				title, description, category, starts_at, ends_at, active_from, active_until, locked, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)`, id, t.kind, t.src.ID, t.key, t.eventID, t.feed,
				t.title, t.description, t.category, t.starts, t.ends, t.from, t.until, now); err != nil {
				return res, nil, err
			}
			ex = &existingChannel{id: id, kind: t.kind, key: t.key, locked: map[string]bool{}, created: true}
			existing[t.key] = ex
			res.ChannelsCreated++
		} else {
			changed := false
			set := func(field, col string, next any, differs bool) error {
				if ex.locked[field] || !differs {
					return nil
				}
				changed = true
				//nolint:gosec // G202: col is one of the fixed column names below
				_, err := tx.ExecContext(ctx, `UPDATE channels SET `+col+` = ?, updated_at = ? WHERE id = ?`, next, now, ex.id)
				return err
			}
			gcur := sql.NullInt64{}
			if groupID != nil {
				gcur = sql.NullInt64{Int64: *groupID, Valid: true}
			}
			for _, f := range []error{
				set(LockName, "name", clip(t.name, 200), ex.name != clip(t.name, 200)),
				set(LockLogo, "logo_url", t.logo, t.logo != "" && ex.logo != t.logo),
				set(LockTvgID, "tvg_id", t.tvgID, t.kind == "regular" && ex.tvgID != t.tvgID),
				set(LockGroup, "group_id", groupID, gcur != ex.groupID),
			} {
				if f != nil {
					return res, nil, f
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE channel_auto SET kind = ?, source_id = ?, event_id = ?, feed = ?, title = ?,
				description = ?, category = ?, starts_at = ?, ends_at = ?, active_from = ?, active_until = ?, updated_at = ?
				WHERE channel_id = ?`, t.kind, t.src.ID, t.eventID, t.feed, t.title, t.description, t.category, t.starts,
				t.ends, t.from, t.until, now, ex.id); err != nil {
				return res, nil, err
			}
			if changed {
				res.ChannelsUpdated++
				ex.updated = true
			}
		}
		ex.seen = true
		if !ex.locked[LockStreams] {
			links := make([]link, len(t.streams))
			for i, it := range t.streams {
				links[i] = link{ID: it.ID, Backup: it.kind == KindTeam}
			}
			ch, err := setLinks(ctx, tx, ex.id, links)
			if err != nil {
				return res, nil, err
			}
			if ch && !ex.updated && !ex.created {
				res.ChannelsUpdated++
			}
		}
		for _, it := range t.streams {
			claimed[it.ID] = ex.id
		}
		if t.kind == "regular" && !t.guided && pl.hasGuide {
			id := ex.id
			k := fmt.Sprintf("noguide:%d", id)
			pl.issues[k] = issue{key: k, kind: IssueNoGuide, channelID: &id,
				message: fmt.Sprintf("Channel %s has no guide data: no guide channel matches its streams", quoteName(t.name))}
		}
	}

	// Managed channels nothing produced this time.
	for _, ex := range existing {
		if ex.seen {
			continue
		}
		if ex.kind == "event" {
			if ex.until.Valid && now.After(ex.until.Time.Add(keep)) {
				if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, ex.id); err != nil {
					return res, nil, err
				}
				res.ChannelsRemoved++
				continue
			}
		}
		if len(ex.locked) == 0 {
			// No source produces it any more (its streams went, or a
			// source's filters or settings changed): it goes, unless that
			// is only because a provider is switched off.
			paused, err := pausedOrphan(ctx, tx, ex, pl.sources)
			if err != nil {
				return res, nil, err
			}
			if !paused {
				if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, ex.id); err != nil {
					return res, nil, err
				}
				res.ChannelsRemoved++
				continue
			}
		}
		if ex.locked[LockStreams] {
			continue
		}
		// Streams that moved to another automatic channel leave this one.
		if err := unlinkClaimed(ctx, tx, ex.id, claimed); err != nil {
			return res, nil, err
		}
	}

	// Event links: the matcher's picks are rewritten, the user's kept.
	if _, err := tx.ExecContext(ctx, `DELETE FROM event_stream_links WHERE mode = 'auto'`); err != nil {
		return res, nil, err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO event_stream_links (stream_id, event_id, mode, feed, alternate,
		confidence, reason, updated_at) VALUES (?, ?, 'auto', ?, ?, ?, ?, ?) ON CONFLICT (stream_id) DO NOTHING`)
	if err != nil {
		return res, nil, err
	}
	for _, it := range pl.items {
		if it.match == nil || it.manual {
			continue
		}
		if _, err := ins.ExecContext(ctx, it.ID, it.match.EventID, it.feed, it.alternate, it.match.Confidence,
			clip(it.match.Reason, 300), now); err != nil {
			_ = ins.Close()
			return res, nil, err
		}
	}
	_ = ins.Close()
	for _, it := range pl.items {
		if it.manual {
			if _, err := tx.ExecContext(ctx, `UPDATE event_stream_links SET feed = ?, alternate = ? WHERE stream_id = ?`,
				it.feed, it.alternate, it.ID); err != nil {
				return res, nil, err
			}
		}
	}

	alerts, err := syncIssues(ctx, tx, pl.issues, now)
	if err != nil {
		return res, nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN kind = 'event' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN kind = 'regular' THEN 1 ELSE 0 END), 0) FROM channel_auto`).
		Scan(&res.EventChannels, &res.RegularChannels); err != nil {
		return res, nil, err
	}
	res.Issues = len(pl.issues)
	if err := tx.Commit(); err != nil {
		return res, nil, err
	}
	return res, alerts, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	for len(string(r)) > n {
		r = r[:len(r)-1]
	}
	return string(r)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func scanStrings(ctx context.Context, q queryer, query string, fn func(string)) error {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return err
		}
		fn(v)
	}
	return rows.Err()
}

func scanPairs(ctx context.Context, q queryer, query string, fn func(int64, string)) error {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id int64
			v  string
		)
		if err := rows.Scan(&id, &v); err != nil {
			return err
		}
		fn(id, v)
	}
	return rows.Err()
}

// groupFor returns the channel group a target goes in, creating it if needed.
func (s *Service) groupFor(ctx context.Context, q queryer, t *target, groups map[string]int64, now time.Time) (*int64, error) {
	var name string
	switch t.src.GroupMode {
	case GroupFixed:
		return t.src.TargetGroupID, nil
	case GroupLeague:
		name = t.groupLabel
		if name == "" {
			name = t.providerGrp
		}
		if t.kind == "event" && name != "" {
			name += " events"
		}
	case GroupSource:
		name = t.providerGrp
	default:
		return nil, nil
	}
	name = clip(strings.TrimSpace(name), 100)
	if name == "" {
		return nil, nil
	}
	if id, ok := groups[strings.ToLower(name)]; ok {
		return &id, nil
	}
	r, err := q.ExecContext(ctx, `INSERT INTO channel_groups (name, sort_order, created_at) VALUES (?, 0, ?)`, name, now)
	if err != nil {
		return nil, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return nil, err
	}
	groups[strings.ToLower(name)] = id
	return &id, nil
}

// link is a stream of a channel. Backup marks a team's channel or local
// station standing in for the game's own feeds (channel_streams.backup).
type link struct {
	ID     int64
	Backup bool
}

// setLinks makes a channel's streams exactly links, in order. It reports
// whether anything changed.
func setLinks(ctx context.Context, tx *sql.Tx, channelID int64, links []link) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT stream_id, backup FROM channel_streams WHERE channel_id = ? ORDER BY priority, stream_id`,
		channelID)
	if err != nil {
		return false, err
	}
	var cur []link
	for rows.Next() {
		var l link
		if err := rows.Scan(&l.ID, &l.Backup); err != nil {
			_ = rows.Close()
			return false, err
		}
		cur = append(cur, l)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	if slices.Equal(cur, links) {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM channel_streams WHERE channel_id = ?`, channelID); err != nil {
		return false, err
	}
	for i, l := range links {
		if _, err := tx.ExecContext(ctx, `INSERT INTO channel_streams (channel_id, stream_id, priority, backup) VALUES (?, ?, ?, ?)`,
			channelID, l.ID, i, l.Backup); err != nil {
			return false, err
		}
	}
	return true, nil
}

// pausedOrphan reports whether a managed channel nothing produced this run
// is only missing because one of its streams' providers is switched off:
// those channels are kept for when it is back. A disabled or deleted source
// takes its channels with it. Channels the user edited are never passed
// here; they are kept as they are.
func pausedOrphan(ctx context.Context, tx *sql.Tx, ex *existingChannel, enabled []*Source) (bool, error) {
	if !ex.sourceID.Valid {
		return false, nil // its source was deleted
	}
	on := false
	for _, s := range enabled {
		if s.ID == ex.sourceID.Int64 {
			on = true
		}
	}
	if !on {
		return false, nil
	}
	var off int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
		JOIN providers p ON p.id = s.provider_id WHERE cs.channel_id = ? AND s.removed_at IS NULL AND p.enabled = ?`,
		ex.id, false).Scan(&off)
	return off > 0, err
}

func unlinkClaimed(ctx context.Context, tx *sql.Tx, channelID int64, claimed map[int64]int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT stream_id FROM channel_streams WHERE channel_id = ?`, channelID)
	if err != nil {
		return err
	}
	var drop []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		if other, ok := claimed[id]; ok && other != channelID {
			drop = append(drop, id)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range drop {
		if _, err := tx.ExecContext(ctx, `DELETE FROM channel_streams WHERE channel_id = ? AND stream_id = ?`, channelID, id); err != nil {
			return err
		}
	}
	return nil
}

// syncIssues stores the current issues: new ones are inserted, gone ones
// deleted. It returns the new unmatched-event issues to alert about.
func syncIssues(ctx context.Context, tx *sql.Tx, issues map[string]issue, now time.Time) ([]issue, error) {
	have := map[string]bool{}
	if err := scanStrings(ctx, tx, `SELECT issue_key FROM auto_issues`, func(k string) { have[k] = true }); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(issues))
	for k := range issues {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var alerts []issue
	for _, k := range keys {
		is := issues[k]
		if have[k] {
			delete(have, k)
			if _, err := tx.ExecContext(ctx, `UPDATE auto_issues SET message = ?, last_seen_at = ? WHERE issue_key = ?`,
				clip(is.message, 500), now, k); err != nil {
				return nil, err
			}
			continue
		}
		var alerted any
		if is.kind == IssueUnmatched {
			alerted = now
			alerts = append(alerts, is)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO auto_issues (issue_key, kind, stream_id, channel_id, message,
			dismissed, first_seen_at, last_seen_at, alerted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			k, is.kind, is.streamID, is.channelID, clip(is.message, 500), false, now, now, alerted); err != nil {
			return nil, err
		}
	}
	for k := range have {
		if _, err := tx.ExecContext(ctx, `DELETE FROM auto_issues WHERE issue_key = ?`, k); err != nil {
			return nil, err
		}
	}
	return alerts, nil
}

// ClaimedStreams returns the streams enabled sources manage, so sync rules
// leave them alone.
func (s *Service) ClaimedStreams(ctx context.Context) (map[int64]bool, error) {
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	items, err := loadItems(ctx, s.db, enabledSources(all))
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(items))
	for _, it := range items {
		out[it.ID] = true
	}
	return out, nil
}

// PreviewItem is one stream of a source and what automatic management
// does with it.
type PreviewItem struct {
	StreamID    int64             `json:"stream_id"`
	Name        string            `json:"name"`
	Group       string            `json:"group"`
	Kind        Kind              `json:"kind"`
	Parsed      sports.ParsedName `json:"parsed"`
	Channel     string            `json:"channel"`
	ChannelKind string            `json:"channel_kind"`
	Match       *Match            `json:"match"`
	Note        string            `json:"note"`
	ActiveFrom  *time.Time        `json:"active_from"`
	ActiveUntil *time.Time        `json:"active_until"`
}

// Preview is a dry run of a source.
type Preview struct {
	Counts   map[Kind]int  `json:"counts"`
	Channels int           `json:"channels"`
	Total    int           `json:"total"`
	Items    []PreviewItem `json:"items"`
}

// Preview dry-runs automatic management and returns what happens to the
// streams of one source (kind filters, "" for all), up to limit.
func (s *Service) Preview(ctx context.Context, sourceID int64, kind string, limit int) (Preview, error) {
	if _, err := s.Store.GetSource(ctx, sourceID); err != nil {
		return Preview{}, err
	}
	s.mu.Lock()
	pl, err := s.buildPlan(ctx)
	s.mu.Unlock()
	if err != nil {
		return Preview{}, err
	}
	return previewOf(pl, sourceID, kind, limit), nil
}

// draftSourceID stands for an unsaved source in a draft preview.
const draftSourceID = -1

// PreviewDraft previews unsaved settings: a new source (sourceID 0) or an
// edit of a saved one, planned with every other source as it is, and
// treated as enabled. Nothing is written.
func (s *Service) PreviewDraft(ctx context.Context, sourceID int64, in SourceInput, kind string, limit int) (Preview, error) {
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return Preview{}, err
	}
	var draft Source
	rest := make([]Source, 0, len(all)+1)
	if sourceID != 0 {
		found := false
		for _, src := range all {
			if src.ID == sourceID {
				draft, found = src, true
				continue
			}
			rest = append(rest, src)
		}
		if !found {
			return Preview{}, fmt.Errorf("source %d: %w", sourceID, ErrNotFound)
		}
	} else {
		draft = Source{TimeZone: DefaultTimeZone, RegularChannels: true, EventChannels: true, GroupMode: GroupLeague}
		rest = append(rest, all...)
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		// A preview doesn't need a name yet.
		name := draft.Name
		if name == "" {
			name = "Preview"
		}
		in.Name = &name
	}
	if err := s.Store.applyInput(ctx, &draft, in); err != nil {
		return Preview{}, err
	}
	if sourceID == 0 {
		draft.ID = draftSourceID
	}
	draft.Enabled = true
	// Keep claim order: sort order, then id (a new source would come last
	// among equal sort orders).
	pos := len(rest)
	for i, src := range rest {
		if src.SortOrder > draft.SortOrder || (src.SortOrder == draft.SortOrder && sourceID != 0 && src.ID > sourceID) {
			pos = i
			break
		}
	}
	list := slices.Insert(rest, pos, draft)
	s.mu.Lock()
	pl, err := s.buildPlanFor(ctx, list)
	s.mu.Unlock()
	if err != nil {
		return Preview{}, err
	}
	return previewOf(pl, draft.ID, kind, limit), nil
}

// previewOf lists what a plan does with one source's streams.
func previewOf(pl *plan, sourceID int64, kind string, limit int) Preview {
	pl.sortStreams()
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	out := Preview{Counts: map[Kind]int{}, Items: []PreviewItem{}}
	chans := map[*target]bool{}
	for _, it := range pl.items {
		if it.src.ID != sourceID {
			continue
		}
		k := it.kind
		if it.ignored {
			k = "ignored"
		}
		out.Counts[k]++
		if it.target != nil {
			chans[it.target] = true
		}
		if kind != "" && string(k) != kind {
			continue
		}
		out.Total++
		if len(out.Items) >= limit {
			continue
		}
		pi := PreviewItem{StreamID: it.ID, Name: it.Name, Group: it.Group, Kind: k, Parsed: it.p, Match: it.match, Note: it.note}
		if it.target != nil {
			pi.Channel, pi.ChannelKind = it.target.name, it.target.kind
			pi.ActiveFrom, pi.ActiveUntil = it.target.from, it.target.until
		}
		out.Items = append(out.Items, pi)
	}
	out.Channels = len(chans)
	return out
}

// Candidates returns the scheduled events closest to a stream's name, for
// the Fix screen.
func (s *Service) Candidates(ctx context.Context, streamID int64, limit int) ([]Match, error) {
	now := s.now().UTC()
	m, err := loadMatcher(ctx, s.db, now)
	if err != nil {
		return nil, err
	}
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	return s.candidatesWith(ctx, m, enabledSources(all), streamID, limit)
}

func (s *Service) candidatesWith(ctx context.Context, m *matcher, sources []*Source, streamID int64, limit int) ([]Match, error) {
	name, err := s.Store.streamName(ctx, streamID)
	if err != nil {
		return nil, err
	}
	loc, _ := time.LoadLocation(DefaultTimeZone)
	var providerID int64
	var group string
	if err := s.db.QueryRowContext(ctx, `SELECT provider_id, group_title FROM streams WHERE id = ?`, streamID).
		Scan(&providerID, &group); err != nil {
		return nil, err
	}
	for _, src := range sources {
		if c := compileSource(src); c.matches(providerID, group, name) {
			loc = c.loc
			break
		}
	}
	out := m.candidates(sports.ParseName(name, loc, m.now), limit)
	if out == nil {
		out = []Match{}
	}
	return out, nil
}

// MinSuggested is the default lowest confidence "Link all suggested" accepts.
const MinSuggested = 0.6

// LinkResult says what LinkSuggested did.
type LinkResult struct {
	Linked  int `json:"linked"`
	Skipped int `json:"skipped"`
}

// LinkSuggested links every open stream issue (no matching event, weak
// match) to its top suggestion when that reaches minConf, as if the user had
// picked it on the Fix screen, then runs automatic channels once.
func (s *Service) LinkSuggested(ctx context.Context, minConf float64) (LinkResult, error) {
	var res LinkResult
	if minConf <= 0 || minConf > 1 {
		minConf = MinSuggested
	}
	list, _, err := s.Store.ListIssues(ctx, "", false)
	if err != nil {
		return res, err
	}
	m, err := loadMatcher(ctx, s.db, s.now().UTC())
	if err != nil {
		return res, err
	}
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return res, err
	}
	sources := enabledSources(all)
	for _, is := range list {
		if is.StreamID == nil || is.Kind == IssueNoGuide {
			continue
		}
		c, err := s.candidatesWith(ctx, m, sources, *is.StreamID, 1)
		if err != nil {
			return res, err
		}
		if len(c) == 0 || c[0].Confidence < minConf {
			res.Skipped++
			continue
		}
		id := c[0].EventID
		if err := s.Store.SetLink(ctx, *is.StreamID, LinkInput{Mode: "manual", EventID: &id}); err != nil {
			return res, err
		}
		res.Linked++
	}
	if res.Linked > 0 {
		if _, err := s.Run(ctx); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Issues lists issues with candidates for stream issues.
func (s *Service) Issues(ctx context.Context, kind string, withDismissed bool) ([]Issue, IssueSummary, error) {
	list, sum, err := s.Store.ListIssues(ctx, kind, withDismissed)
	if err != nil {
		return list, sum, err
	}
	m, err := loadMatcher(ctx, s.db, s.now().UTC())
	if err != nil {
		return list, sum, err
	}
	all, err := s.Store.ListSources(ctx)
	if err != nil {
		return list, sum, err
	}
	sources := enabledSources(all)
	for i := range list {
		if list[i].StreamID != nil && list[i].Kind != IssueNoGuide && i < 100 {
			if c, err := s.candidatesWith(ctx, m, sources, *list[i].StreamID, 3); err == nil {
				list[i].Candidates = c
			}
		}
		list[i].League = issueLeague(list[i], m.now)
	}
	return list, sum, nil
}

// ignoreGrace keeps a deleted channel's entry for a while even when nothing
// produces it, so a source switched off and on again right away doesn't
// bring it back.
const ignoreGrace = time.Hour

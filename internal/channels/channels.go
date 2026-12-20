// Package channels is the channel manager: channel groups, channels with
// several prioritised streams, numbering, bulk edits and auto-sync rules
// that turn provider streams into channels on every refresh.
package channels

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/quality"
	"github.com/Soup9x/Riskwatch/internal/search"
	"github.com/Soup9x/Riskwatch/internal/sports"
	"github.com/Soup9x/Riskwatch/internal/verify"
)

// Errors returned to API callers.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// ConflictError explains a uniqueness conflict.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// Is makes errors.Is(err, ErrConflict) true.
func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

// Channel is a channel as served by the API.
type Channel struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	Number            *int   `json:"number"`
	GroupID           *int64 `json:"group_id"`
	GroupName         string `json:"group_name"`
	LogoURL           string `json:"logo_url"`
	TvgID             string `json:"tvg_id"`
	Enabled           bool   `json:"enabled"`
	RuleID            *int64 `json:"rule_id"`
	StreamCount       int    `json:"stream_count"`
	ActiveStreamCount int    `json:"active_stream_count"`
	// StreamOrder is how failover orders the streams: health (pinned, then
	// most reliable first) or manual (pinned, then as listed).
	StreamOrder string    `json:"stream_order"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// RedZone: an Auto-RedZone channel, which plays other channels' games
	// (no streams of its own).
	RedZone bool `json:"redzone"`
	// Auto is set when automatic management (M5) owns the channel.
	Auto    *AutoInfo       `json:"auto"`
	Streams []ChannelStream `json:"streams,omitempty"`
}

// AutoInfo describes an automatically managed channel.
type AutoInfo struct {
	// Kind is regular or event.
	Kind string `json:"kind"`
	// Locked lists fields the user edited; automatic management leaves them.
	Locked      []string   `json:"locked"`
	EventID     *int64     `json:"event_id"`
	Feed        string     `json:"feed"`
	StartsAt    *time.Time `json:"starts_at"`
	ActiveFrom  *time.Time `json:"active_from"`
	ActiveUntil *time.Time `json:"active_until"`
	// Active is false for an event channel outside its window: outputs
	// don't list it.
	Active bool `json:"active"`
	// League is an event channel's league (abbreviation, else name), or
	// the series its name starts with when it has no scheduled event.
	League string `json:"league"`
}

// ChannelStream is a stream linked to a channel, in priority order.
type ChannelStream struct {
	providers.Stream
	Priority int `json:"priority"`
	// Pinned streams are tried before all others, in listed order.
	Pinned bool `json:"pinned"`
	// FailoverRank is the 1-based position the proxy tries this stream in
	// (0 when health scores are not available).
	FailoverRank int             `json:"failover_rank"`
	Health       *health.Summary `json:"health"`
	// WrongGame is set when a caption check found this stream playing
	// another game than the channel's; failover tries it last.
	WrongGame bool `json:"wrong_game"`
	// Waiting: the stream shows the provider's waiting screen ("waiting
	// for the live signal"); failover tries it after live ones.
	Waiting bool `json:"waiting"`
	// Check is the stream's latest caption check (event channels only).
	Check *verify.Check `json:"check"`
	// Quality is the stream's measured picture (nil until measured).
	Quality *quality.Info `json:"quality"`
}

// Input creates or updates a channel. Nil fields are unchanged on update.
// Number 0 clears the number; GroupID 0 removes the group.
type Input struct {
	Name      *string  `json:"name"`
	Number    *int     `json:"number"`
	GroupID   *int64   `json:"group_id"`
	LogoURL   *string  `json:"logo_url"`
	TvgID     *string  `json:"tvg_id"`
	Enabled   *bool    `json:"enabled"`
	StreamIDs *[]int64 `json:"stream_ids"`
	// StreamOrder is health or manual.
	StreamOrder *string `json:"stream_order"`
	// PinnedStreamIDs replaces the pinned streams (each must be linked).
	// Pins and the order mode don't lock an automatic channel's streams.
	PinnedStreamIDs *[]int64 `json:"pinned_stream_ids"`
	// Unlock hands fields of an automatic channel back to automatic
	// management (name, number, group, logo, streams, tvg_id).
	Unlock *[]string `json:"unlock"`
}

// Filter narrows List.
type Filter struct {
	GroupID   int64
	Ungrouped bool
	Query     string
	// States keeps channels in any of these states (empty keeps all):
	// live, upcoming and ended event channels, and regular (every channel
	// that isn't an automatic event channel).
	States        []string
	Limit, Offset int
}

// Channel states for Filter.States. An event channel is live from its
// event's start (starts_at, else the window's start) until its window ends;
// before the start it is upcoming, even while already listed in outputs
// during the lead time.
const (
	StateLive     = "live"
	StateUpcoming = "upcoming"
	StateEnded    = "ended"
	StateRegular  = "regular"
)

// StateCounts counts channels per state (for the filter chips).
type StateCounts struct {
	Live     int `json:"live"`
	Upcoming int `json:"upcoming"`
	Ended    int `json:"ended"`
	Regular  int `json:"regular"`
}

// stateCond is the SQL condition for a state; now is bound once per "?".
func stateCond(state string) (string, int, error) {
	switch state {
	case StateLive:
		return `(ca.kind = 'event' AND (COALESCE(ca.starts_at, ca.active_from) IS NULL OR COALESCE(ca.starts_at, ca.active_from) <= ?) AND (ca.active_until IS NULL OR ca.active_until > ?))`, 2, nil
	case StateUpcoming:
		return `(ca.kind = 'event' AND COALESCE(ca.starts_at, ca.active_from) > ?)`, 1, nil
	case StateEnded:
		return `(ca.kind = 'event' AND ca.active_until <= ?)`, 1, nil
	case StateRegular:
		return `(ca.kind IS NULL OR ca.kind <> 'event')`, 0, nil
	}
	return "", 0, invalid("state must be live, upcoming, ended or regular")
}

// Store is the channel manager repository.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// SkipStreams returns streams sync rules must leave alone because
	// automatic management (M5) owns them. Nil skips nothing.
	SkipStreams func(context.Context) (map[int64]bool, error)
	// Health adds reliability scores and the failover order to Get. Nil
	// leaves them out.
	Health *health.Store
	// Checks adds the streams' wrong-game checks to Get. Nil leaves them
	// out.
	Checks *verify.Store
	// Pictures adds the streams' measured pictures (1080p60, ...) to Get.
	// Nil leaves them out.
	Pictures *quality.Store
}

// NewStore returns a Store.
func NewStore(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

const channelCols = `c.id, c.name, c.number, c.group_id, COALESCE(g.name, ''), c.logo_url, c.tvg_id, c.enabled, c.rule_id,
	c.created_at, c.updated_at,
	(SELECT COUNT(*) FROM channel_streams cs WHERE cs.channel_id = c.id),
	(SELECT COUNT(*) FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id WHERE cs.channel_id = c.id AND s.removed_at IS NULL),
	ca.kind, COALESCE(ca.locked, ''), ca.event_id, COALESCE(ca.feed, ''), ca.starts_at, ca.active_from, ca.active_until,
	COALESCE((SELECT CASE WHEN l.abbreviation <> '' THEN l.abbreviation ELSE l.name END
		FROM sports_events e JOIN sports_leagues l ON l.id = e.league_id WHERE e.id = ca.event_id), ''),
	c.stream_order, EXISTS (SELECT 1 FROM redzone_channels rz WHERE rz.channel_id = c.id)`

const channelFrom = ` FROM channels c LEFT JOIN channel_groups g ON g.id = c.group_id
	LEFT JOIN channel_auto ca ON ca.channel_id = c.id`

func scanChannel(row interface{ Scan(...any) error }) (Channel, error) {
	var (
		c        Channel
		num      sql.NullInt64
		groupID  sql.NullInt64
		ruleID   sql.NullInt64
		autoKind sql.NullString
		locked   string
		eventID  sql.NullInt64
		feed     string
		times    [3]sql.NullTime
		league   string
	)
	err := row.Scan(&c.ID, &c.Name, &num, &groupID, &c.GroupName, &c.LogoURL, &c.TvgID, &c.Enabled, &ruleID,
		&c.CreatedAt, &c.UpdatedAt, &c.StreamCount, &c.ActiveStreamCount,
		&autoKind, &locked, &eventID, &feed, &times[0], &times[1], &times[2], &league, &c.StreamOrder, &c.RedZone)
	if autoKind.Valid {
		a := &AutoInfo{Kind: autoKind.String, Locked: splitLocks(locked), EventID: int64Ptr(eventID), Feed: feed,
			StartsAt: timePtr(times[0]), ActiveFrom: timePtr(times[1]), ActiveUntil: timePtr(times[2]), Active: true, League: league}
		if a.Kind == "event" && a.League == "" {
			a.League = sports.SeriesOf(c.Name)
		}
		c.Auto = a
	}
	if num.Valid {
		n := int(num.Int64)
		c.Number = &n
	}
	c.GroupID = int64Ptr(groupID)
	c.RuleID = int64Ptr(ruleID)
	return c, err
}

func timePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time.UTC()
	return &t
}

// splitLocks reads channel_auto.locked ("group,name").
func splitLocks(s string) []string {
	out := []string{}
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Lockable fields of automatic channels.
var lockable = map[string]bool{"name": true, "number": true, "group": true, "logo": true, "streams": true, "tvg_id": true}

// setActive fills Auto.Active from the window.
func (st *Store) setActive(c *Channel) {
	if c.Auto == nil {
		return
	}
	now := st.now()
	a := c.Auto
	a.Active = (a.ActiveFrom == nil || !now.Before(*a.ActiveFrom)) && (a.ActiveUntil == nil || now.Before(*a.ActiveUntil))
}

// lockFields records user edits of an automatic channel so automatic
// management stops changing those fields, and drops the locks in unlock.
func lockFields(ctx context.Context, tx *sql.Tx, id int64, fields []string, unlock []string) error {
	var cur string
	err := tx.QueryRowContext(ctx, `SELECT locked FROM channel_auto WHERE channel_id = ?`, id).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		if len(unlock) > 0 {
			return invalid("only automatic channels have locked fields")
		}
		return nil
	}
	if err != nil {
		return err
	}
	set := map[string]bool{}
	for _, f := range splitLocks(cur) {
		set[f] = true
	}
	for _, f := range fields {
		set[f] = true
	}
	for _, f := range unlock {
		if !lockable[f] {
			return invalid("unlock: %q is not a lockable field (name, number, group, logo, streams, tvg_id)", f)
		}
		delete(set, f)
	}
	var l []string
	for f := range set {
		l = append(l, f)
	}
	sort.Strings(l)
	if next := strings.Join(l, ","); next != cur {
		_, err = tx.ExecContext(ctx, `UPDATE channel_auto SET locked = ? WHERE channel_id = ?`, next, id)
	}
	return err
}

func int64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

// baseWhere is List's filter without states: group and search.
func baseWhere(f Filter) ([]string, []any) {
	var (
		where []string
		args  []any
	)
	switch {
	case f.Ungrouped:
		where = append(where, "c.group_id IS NULL")
	case f.GroupID != 0:
		where = append(where, "c.group_id = ?")
		args = append(args, f.GroupID)
	}
	// Search the channel's own fields and the raw provider names of its
	// streams, so a renamed channel is still found by what the provider calls it.
	if cond, a := search.Clause(f.Query, "LOWER(c.name) LIKE ?", "LOWER(c.tvg_id) LIKE ?",
		"LOWER(COALESCE(g.name, '')) LIKE ?", "CAST(c.number AS TEXT) LIKE ?",
		`EXISTS (SELECT 1 FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
			WHERE cs.channel_id = c.id AND (LOWER(s.name) LIKE ? OR LOWER(s.group_title) LIKE ?))`); cond != "" {
		where = append(where, cond)
		args = append(args, a...)
	}
	return where, args
}

// CountStates counts the channels List would return for each state, with
// the same group and search.
func (st *Store) CountStates(ctx context.Context, f Filter) (StateCounts, error) {
	var out StateCounts
	where, args := baseWhere(f)
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	now := st.now().UTC()
	live, _, _ := stateCond(StateLive)
	up, _, _ := stateCond(StateUpcoming)
	ended, _, _ := stateCond(StateEnded)
	reg, _, _ := stateCond(StateRegular)
	q := `SELECT COALESCE(SUM(CASE WHEN ` + live + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ` + up + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ` + ended + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ` + reg + ` THEN 1 ELSE 0 END), 0)` + channelFrom + cond
	all := append([]any{now, now, now, now}, args...)
	err := st.db.QueryRowContext(ctx, q, all...).Scan(&out.Live, &out.Upcoming, &out.Ended, &out.Regular)
	return out, err
}

// List returns a page of channels ordered by number, then name.
func (st *Store) List(ctx context.Context, f Filter) ([]Channel, int, error) {
	where, args := baseWhere(f)
	if len(f.States) > 0 {
		now := st.now().UTC()
		var ors []string
		for _, state := range f.States {
			c, n, err := stateCond(state)
			if err != nil {
				return nil, 0, err
			}
			ors = append(ors, c)
			for range n {
				args = append(args, now)
			}
		}
		where = append(where, "("+strings.Join(ors, " OR ")+")")
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+channelFrom+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := st.db.QueryContext(ctx, `SELECT `+channelCols+channelFrom+cond+
		` ORDER BY CASE WHEN c.number IS NULL THEN 1 ELSE 0 END, c.number, LOWER(c.name), c.id LIMIT ? OFFSET ?`,
		append(args, limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Channel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, 0, err
		}
		st.setActive(&c)
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// Get returns a channel with its streams in priority order.
func (st *Store) Get(ctx context.Context, id int64) (Channel, error) {
	c, err := scanChannel(st.db.QueryRowContext(ctx, `SELECT `+channelCols+channelFrom+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	st.setActive(&c)
	rows, err := st.db.QueryContext(ctx, `SELECT `+providers.StreamColumns+`, cs.priority
		FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id JOIN providers p ON p.id = s.provider_id
		WHERE cs.channel_id = ? ORDER BY cs.priority, s.id`, id)
	if err != nil {
		return c, err
	}
	defer func() { _ = rows.Close() }()
	c.Streams = []ChannelStream{}
	for rows.Next() {
		var cs ChannelStream
		var s providers.Stream
		var prio int
		if err := scanStreamWithPriority(rows, &s, &prio); err != nil {
			return c, err
		}
		cs.Stream, cs.Priority = s, prio
		c.Streams = append(c.Streams, cs)
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	_ = rows.Close()
	if st.Health != nil && len(c.Streams) > 0 {
		ids := make([]int64, len(c.Streams))
		for i, cs := range c.Streams {
			ids[i] = cs.ID
		}
		rank, err := st.Health.Rank(ctx, id, ids)
		if err != nil {
			return c, err
		}
		for pos, i := range rank.Order {
			cs := &c.Streams[i]
			h := rank.Health[cs.ID]
			cs.Pinned, cs.FailoverRank, cs.Health, cs.WrongGame = rank.Pinned[cs.ID], pos+1, &h, rank.Wrong[cs.ID]
			cs.Waiting = rank.Waiting[cs.ID]
		}
	} else if len(c.Streams) > 0 {
		pins, err := pinnedStreams(ctx, st.db, id)
		if err != nil {
			return c, err
		}
		for i := range c.Streams {
			c.Streams[i].Pinned = pins[c.Streams[i].ID]
		}
	}
	if st.Pictures != nil && len(c.Streams) > 0 {
		ids := make([]int64, len(c.Streams))
		for i, cs := range c.Streams {
			ids[i] = cs.ID
		}
		pics, err := st.Pictures.Get(ctx, ids)
		if err != nil {
			return c, err
		}
		for i := range c.Streams {
			if in, ok := pics[c.Streams[i].ID]; ok {
				c.Streams[i].Quality = &in
			}
		}
	}
	if st.Checks != nil && len(c.Streams) > 0 {
		ids := make([]int64, len(c.Streams))
		for i, cs := range c.Streams {
			ids[i] = cs.ID
		}
		checks, err := st.Checks.Latest(ctx, ids)
		if err != nil {
			return c, err
		}
		for i := range c.Streams {
			if ck, ok := checks[c.Streams[i].ID]; ok && ck.ChannelID != nil && *ck.ChannelID == id {
				c.Streams[i].Check = &ck
			}
		}
	}
	return c, nil
}

func pinnedStreams(ctx context.Context, q queryer, channelID int64) (map[int64]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT stream_id FROM channel_stream_pins WHERE channel_id = ?`, channelID)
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

// setPins replaces a channel's pinned streams; each must be linked to it.
func setPins(ctx context.Context, tx *sql.Tx, channelID int64, ids []int64) error {
	seen := map[int64]bool{}
	for _, sid := range ids {
		if seen[sid] {
			return invalid("pinned stream %d is listed twice", sid)
		}
		seen[sid] = true
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM channel_streams WHERE channel_id = ? AND stream_id = ?`,
			channelID, sid).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("pinned stream %d is not one of this channel's streams", sid)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM channel_stream_pins WHERE channel_id = ?`, channelID); err != nil {
		return err
	}
	for _, sid := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO channel_stream_pins (channel_id, stream_id) VALUES (?, ?)`, channelID, sid); err != nil {
			return err
		}
	}
	return nil
}

// scanStreamWithPriority scans providers.StreamColumns plus a priority.
func scanStreamWithPriority(rows *sql.Rows, s *providers.Stream, prio *int) error {
	var extra int
	out, err := providers.ScanStream(rowWithExtra{rows, &extra})
	*s, *prio = out, extra
	return err
}

type rowWithExtra struct {
	rows  *sql.Rows
	extra *int
}

func (r rowWithExtra) Scan(dest ...any) error { return r.rows.Scan(append(dest, r.extra)...) }

// Create inserts a channel. Without a number it gets the next free one.
func (st *Store) Create(ctx context.Context, in Input) (Channel, error) {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return Channel{}, err
	}
	defer func() { _ = tx.Rollback() }()

	c := Channel{Enabled: true, StreamOrder: health.OrderHealth}
	if err := applyInput(&c, in); err != nil {
		return Channel{}, err
	}
	if err := checkGroup(ctx, tx, c.GroupID); err != nil {
		return Channel{}, err
	}
	if c.Number == nil {
		n, err := nextFreeNumber(ctx, tx, 1)
		if err != nil {
			return Channel{}, err
		}
		c.Number = &n
	} else if err := checkNumberFree(ctx, tx, *c.Number, 0); err != nil {
		return Channel{}, err
	}
	now := st.now().UTC()
	res, err := tx.ExecContext(ctx, `INSERT INTO channels (name, number, group_id, logo_url, tvg_id, enabled, stream_order, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.Name, c.Number, c.GroupID, c.LogoURL, c.TvgID, c.Enabled, c.StreamOrder, now, now)
	if err != nil {
		return Channel{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Channel{}, err
	}
	if in.StreamIDs != nil {
		if err := setStreams(ctx, tx, id, nil, *in.StreamIDs); err != nil {
			return Channel{}, err
		}
	}
	if in.PinnedStreamIDs != nil {
		if err := setPins(ctx, tx, id, *in.PinnedStreamIDs); err != nil {
			return Channel{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Channel{}, err
	}
	return st.Get(ctx, id)
}

// Update applies a partial update.
func (st *Store) Update(ctx context.Context, id int64, in Input) (Channel, error) {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return Channel{}, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := scanChannel(tx.QueryRowContext(ctx, `SELECT `+channelCols+channelFrom+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	before := c
	if err := applyInput(&c, in); err != nil {
		return c, err
	}
	if err := checkGroup(ctx, tx, c.GroupID); err != nil {
		return c, err
	}
	var edited []string
	if c.Name != before.Name {
		edited = append(edited, "name")
	}
	if !sameInt(c.Number, before.Number) {
		edited = append(edited, "number")
	}
	if !sameInt64(c.GroupID, before.GroupID) {
		edited = append(edited, "group")
	}
	if c.LogoURL != before.LogoURL {
		edited = append(edited, "logo")
	}
	if c.TvgID != before.TvgID {
		edited = append(edited, "tvg_id")
	}
	if in.StreamIDs != nil {
		edited = append(edited, "streams")
	}
	var unlock []string
	if in.Unlock != nil {
		unlock = *in.Unlock
	}
	if err := lockFields(ctx, tx, id, edited, unlock); err != nil {
		return c, err
	}
	if c.Number != nil {
		if err := checkNumberFree(ctx, tx, *c.Number, id); err != nil {
			return c, err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE channels SET name = ?, number = ?, group_id = ?, logo_url = ?, tvg_id = ?, enabled = ?,
		stream_order = ?, updated_at = ? WHERE id = ?`, c.Name, c.Number, c.GroupID, c.LogoURL, c.TvgID, c.Enabled, c.StreamOrder,
		st.now().UTC(), id)
	if err != nil {
		return c, err
	}
	if in.StreamIDs != nil {
		if err := setStreams(ctx, tx, id, c.RuleID, *in.StreamIDs); err != nil {
			return c, err
		}
	}
	if in.PinnedStreamIDs != nil {
		if err := setPins(ctx, tx, id, *in.PinnedStreamIDs); err != nil {
			return c, err
		}
	}
	if err := tx.Commit(); err != nil {
		return c, err
	}
	return st.Get(ctx, id)
}

// SetStreams replaces a channel's streams with ids, in priority order.
func (st *Store) SetStreams(ctx context.Context, id int64, ids []int64) (Channel, error) {
	return st.Update(ctx, id, Input{StreamIDs: &ids})
}

func sameInt(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameInt64(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func applyInput(c *Channel, in Input) error {
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if c.Name == "" || len(c.Name) > 200 {
		return invalid("name is required (at most 200 characters)")
	}
	if in.Number != nil {
		switch n := *in.Number; {
		case n == 0:
			c.Number = nil
		case n < 0 || n > 99999:
			return invalid("number must be 1-99999 (or 0 for none)")
		default:
			c.Number = &n
		}
	}
	if in.GroupID != nil {
		if *in.GroupID == 0 {
			c.GroupID = nil
		} else {
			g := *in.GroupID
			c.GroupID = &g
		}
	}
	if in.LogoURL != nil {
		c.LogoURL = strings.TrimSpace(*in.LogoURL)
		if c.LogoURL != "" && !strings.HasPrefix(c.LogoURL, "http://") && !strings.HasPrefix(c.LogoURL, "https://") {
			return invalid("logo_url must be an http(s) URL")
		}
	}
	if in.TvgID != nil {
		c.TvgID = strings.TrimSpace(*in.TvgID)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.StreamOrder != nil {
		if o := *in.StreamOrder; o != health.OrderHealth && o != health.OrderManual {
			return invalid("stream_order must be health or manual")
		}
		c.StreamOrder = *in.StreamOrder
	}
	return nil
}

func checkGroup(ctx context.Context, q queryer, id *int64) error {
	if id == nil {
		return nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM channel_groups WHERE id = ?`, *id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("group %d does not exist", *id)
	}
	return nil
}

func checkNumberFree(ctx context.Context, q queryer, number int, self int64) error {
	var (
		id   int64
		name string
	)
	err := q.QueryRowContext(ctx, `SELECT id, name FROM channels WHERE number = ? AND id <> ?`, number, self).Scan(&id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &ConflictError{Msg: fmt.Sprintf("number %d is already used by %q", number, name)}
}

// nextFreeNumber returns the lowest unused channel number >= start.
func nextFreeNumber(ctx context.Context, q queryer, start int) (int, error) {
	used, err := usedNumbers(ctx, q)
	if err != nil {
		return 0, err
	}
	return nextFree(used, start), nil
}

func usedNumbers(ctx context.Context, q queryer) (map[int]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT number FROM channels WHERE number IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	used := map[int]bool{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		used[n] = true
	}
	return used, rows.Err()
}

func nextFree(used map[int]bool, start int) int {
	n := max(start, 1)
	for used[n] {
		n++
	}
	return n
}

// setStreams replaces a channel's links. For rule-created channels, streams
// the user removes are remembered so the rule won't link them again.
func setStreams(ctx context.Context, tx *sql.Tx, channelID int64, ruleID *int64, ids []int64) error {
	if len(ids) > 500 {
		return invalid("a channel can have at most 500 streams")
	}
	want := make(map[int64]bool, len(ids))
	for _, sid := range ids {
		if want[sid] {
			return invalid("stream %d is listed twice", sid)
		}
		want[sid] = true
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM streams WHERE id = ?`, sid).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("stream %d does not exist", sid)
		}
	}
	if ruleID != nil {
		rows, err := tx.QueryContext(ctx, `SELECT stream_id FROM channel_streams WHERE channel_id = ?`, channelID)
		if err != nil {
			return err
		}
		var dropped []int64
		for rows.Next() {
			var sid int64
			if err := rows.Scan(&sid); err != nil {
				_ = rows.Close()
				return err
			}
			if !want[sid] {
				dropped = append(dropped, sid)
			}
		}
		_ = rows.Close()
		for _, sid := range dropped {
			if _, err := tx.ExecContext(ctx, `INSERT INTO channel_stream_exclusions (channel_id, stream_id) VALUES (?, ?)
				ON CONFLICT DO NOTHING`, channelID, sid); err != nil {
				return err
			}
		}
	}
	// Streams an automatic channel added as backups (a team's station) stay
	// backups when the list is edited.
	backups := map[int64]bool{}
	brows, err := tx.QueryContext(ctx, `SELECT stream_id FROM channel_streams WHERE channel_id = ? AND backup = ?`, channelID, true)
	if err != nil {
		return err
	}
	for brows.Next() {
		var sid int64
		if err := brows.Scan(&sid); err != nil {
			_ = brows.Close()
			return err
		}
		backups[sid] = true
	}
	_ = brows.Close()
	if err := brows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM channel_streams WHERE channel_id = ?`, channelID); err != nil {
		return err
	}
	// Pins of streams the user removed go with them.
	pins, err := pinnedStreams(ctx, tx, channelID)
	if err != nil {
		return err
	}
	for sid := range pins {
		if !want[sid] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM channel_stream_pins WHERE channel_id = ? AND stream_id = ?`, channelID, sid); err != nil {
				return err
			}
		}
	}
	for i, sid := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO channel_streams (channel_id, stream_id, priority, backup) VALUES (?, ?, ?, ?)`,
			channelID, sid, i, backups[sid]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM channel_stream_exclusions WHERE channel_id = ? AND stream_id = ?`, channelID, sid); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a channel. A rule-created channel is remembered so the rule
// doesn't recreate it.
func (st *Store) Delete(ctx context.Context, id int64) error {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := deleteChannel(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteChannel(ctx context.Context, tx *sql.Tx, id int64) error {
	var (
		ruleID  sql.NullInt64
		ruleKey string
	)
	err := tx.QueryRowContext(ctx, `SELECT rule_id, rule_key FROM channels WHERE id = ?`, id).Scan(&ruleID, &ruleKey)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ruleID.Valid {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_rule_ignores (rule_id, rule_key) VALUES (?, ?) ON CONFLICT DO NOTHING`,
			ruleID.Int64, ruleKey); err != nil {
			return err
		}
	}
	// An automatic channel the user deletes is not created again.
	if _, err := tx.ExecContext(ctx, `INSERT INTO auto_ignores (auto_key, name, created_at)
		SELECT ca.auto_key, c.name, ? FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id
		WHERE ca.channel_id = ? ON CONFLICT (auto_key) DO NOTHING`, time.Now().UTC(), id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, id)
	return err
}

// BulkAction is a bulk edit request.
type BulkAction struct {
	IDs    []int64 `json:"ids"`
	Action string  `json:"action"` // update | delete | renumber
	Set    Input   `json:"set"`
	Start  int     `json:"start"`
}

// BulkResult reports how many channels changed.
type BulkResult struct {
	Affected int `json:"affected"`
}

// Bulk applies one action to many channels in a single transaction.
func (st *Store) Bulk(ctx context.Context, b BulkAction) (BulkResult, error) {
	if len(b.IDs) == 0 {
		return BulkResult{}, invalid("ids is required")
	}
	if len(b.IDs) > 10000 {
		return BulkResult{}, invalid("at most 10000 channels per bulk action")
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return BulkResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := st.now().UTC()

	switch b.Action {
	case "delete":
		for _, id := range b.IDs {
			if err := deleteChannel(ctx, tx, id); err != nil && !errors.Is(err, ErrNotFound) {
				return BulkResult{}, err
			}
		}
	case "update":
		s := b.Set
		if s.Name != nil || s.Number != nil || s.TvgID != nil || s.StreamIDs != nil || s.Unlock != nil ||
			s.StreamOrder != nil || s.PinnedStreamIDs != nil {
			return BulkResult{}, invalid("bulk update can only set group_id, logo_url and enabled")
		}
		if s.GroupID == nil && s.LogoURL == nil && s.Enabled == nil {
			return BulkResult{}, invalid("set at least one of group_id, logo_url or enabled")
		}
		var groupID *int64
		if s.GroupID != nil && *s.GroupID != 0 {
			groupID = s.GroupID
			if err := checkGroup(ctx, tx, groupID); err != nil {
				return BulkResult{}, err
			}
		}
		if s.LogoURL != nil {
			probe := Channel{Name: "x"}
			if err := applyInput(&probe, Input{LogoURL: s.LogoURL}); err != nil {
				return BulkResult{}, err
			}
		}
		for _, id := range b.IDs {
			if s.GroupID != nil {
				if _, err := tx.ExecContext(ctx, `UPDATE channels SET group_id = ?, updated_at = ? WHERE id = ?`, groupID, now, id); err != nil {
					return BulkResult{}, err
				}
				if err := lockFields(ctx, tx, id, []string{"group"}, nil); err != nil {
					return BulkResult{}, err
				}
			}
			if s.LogoURL != nil {
				if _, err := tx.ExecContext(ctx, `UPDATE channels SET logo_url = ?, updated_at = ? WHERE id = ?`, strings.TrimSpace(*s.LogoURL), now, id); err != nil {
					return BulkResult{}, err
				}
				if err := lockFields(ctx, tx, id, []string{"logo"}, nil); err != nil {
					return BulkResult{}, err
				}
			}
			if s.Enabled != nil {
				if _, err := tx.ExecContext(ctx, `UPDATE channels SET enabled = ?, updated_at = ? WHERE id = ?`, *s.Enabled, now, id); err != nil {
					return BulkResult{}, err
				}
			}
		}
	case "renumber":
		if b.Start < 1 || b.Start > 99999 {
			return BulkResult{}, invalid("start must be 1-99999")
		}
		// Free the selection's numbers first, then hand out the next free
		// numbers from start in the given order, skipping numbers used by
		// channels outside the selection.
		for _, id := range b.IDs {
			if _, err := tx.ExecContext(ctx, `UPDATE channels SET number = NULL WHERE id = ?`, id); err != nil {
				return BulkResult{}, err
			}
		}
		used, err := usedNumbers(ctx, tx)
		if err != nil {
			return BulkResult{}, err
		}
		n := b.Start
		for _, id := range b.IDs {
			n = nextFree(used, n)
			if n > 99999 {
				return BulkResult{}, invalid("ran out of channel numbers")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE channels SET number = ?, updated_at = ? WHERE id = ?`, n, now, id); err != nil {
				return BulkResult{}, err
			}
			if err := lockFields(ctx, tx, id, []string{"number"}, nil); err != nil {
				return BulkResult{}, err
			}
			used[n] = true
		}
	default:
		return BulkResult{}, invalid("action must be update, delete or renumber")
	}
	if err := tx.Commit(); err != nil {
		return BulkResult{}, err
	}
	return BulkResult{Affected: len(b.IDs)}, nil
}

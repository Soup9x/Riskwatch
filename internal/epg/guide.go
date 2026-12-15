package epg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/search"
)

// GuideChannel is a channel listed by a guide source.
type GuideChannel struct {
	ID             int64    `json:"id"`
	SourceID       int64    `json:"source_id"`
	SourceName     string   `json:"source_name"`
	XMLTVID        string   `json:"xmltv_id"`
	Name           string   `json:"name"`
	AltNames       []string `json:"alt_names"`
	IconURL        string   `json:"icon_url"`
	ProgrammeCount int      `json:"programme_count"`
	Removed        bool     `json:"removed"`
}

const guideChannelCols = `e.id, e.source_id, s.name, e.xmltv_id, e.name, e.alt_names, e.icon_url, e.programme_count, e.removed_at IS NOT NULL`

const guideChannelFrom = ` FROM epg_channels e JOIN epg_sources s ON s.id = e.source_id`

func scanGuideChannel(row interface{ Scan(...any) error }, c *GuideChannel) error {
	var alt string
	if err := row.Scan(&c.ID, &c.SourceID, &c.SourceName, &c.XMLTVID, &c.Name, &alt, &c.IconURL, &c.ProgrammeCount, &c.Removed); err != nil {
		return err
	}
	c.AltNames = splitLines(alt)
	return nil
}

func splitLines(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "\n")
}

// GuideChannelFilter narrows ListGuideChannels.
type GuideChannelFilter struct {
	SourceID      int64
	Query         string
	Limit, Offset int
}

func clampPage(limit, offset, def, maxLimit int) (int, int) {
	if limit <= 0 {
		limit = def
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// ListGuideChannels returns a page of active guide channels.
func (st *Store) ListGuideChannels(ctx context.Context, f GuideChannelFilter) ([]GuideChannel, int, error) {
	where := []string{"e.removed_at IS NULL"}
	var args []any
	if f.SourceID != 0 {
		where = append(where, "e.source_id = ?")
		args = append(args, f.SourceID)
	}
	if c, a := search.Clause(f.Query, "LOWER(e.name) LIKE ?", "LOWER(e.alt_names) LIKE ?", "LOWER(e.xmltv_id) LIKE ?"); c != "" {
		where = append(where, c)
		args = append(args, a...)
	}
	w := " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+guideChannelFrom+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := clampPage(f.Limit, f.Offset, 50, 500)
	// Only constant fragments and "?" placeholders are concatenated.
	q := `SELECT ` + guideChannelCols + guideChannelFrom + w + ` ORDER BY LOWER(e.name), s.priority, e.id LIMIT ? OFFSET ?` //nolint:gosec // G202: constant fragments only
	rows, err := st.db.QueryContext(ctx, q, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []GuideChannel{}
	for rows.Next() {
		var c GuideChannel
		if err := scanGuideChannel(rows, &c); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// ---- Settings ----

// Settings are the EPG options stored in the settings table.
type Settings struct {
	// MatchThreshold is the confidence (0.5–1) an auto match needs to apply.
	MatchThreshold float64 `json:"match_threshold"`
	// DummyUnmatched gives channels without guide data placeholder blocks.
	DummyUnmatched bool `json:"dummy_unmatched"`
	// DummyMinutes is the length of a placeholder block.
	DummyMinutes int `json:"dummy_minutes"`
}

// SettingsInput is a partial settings update.
type SettingsInput struct {
	MatchThreshold *float64 `json:"match_threshold"`
	DummyUnmatched *bool    `json:"dummy_unmatched"`
	DummyMinutes   *int     `json:"dummy_minutes"`
}

const (
	keyThreshold    = "epg.match_threshold"
	keyDummy        = "epg.dummy_unmatched"
	keyDummyMinutes = "epg.dummy_minutes"
)

// Settings returns the EPG settings, with defaults for unset keys.
func (st *Store) Settings(ctx context.Context) (Settings, error) {
	s := Settings{MatchThreshold: defaultThreshold, DummyUnmatched: true, DummyMinutes: 60}
	rows, err := st.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key IN (?, ?, ?)`, keyThreshold, keyDummy, keyDummyMinutes)
	if err != nil {
		return s, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return s, err
		}
		switch k {
		case keyThreshold:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				s.MatchThreshold = f
			}
		case keyDummy:
			s.DummyUnmatched = v == "true"
		case keyDummyMinutes:
			if n, err := strconv.Atoi(v); err == nil {
				s.DummyMinutes = n
			}
		}
	}
	return s, rows.Err()
}

// UpdateSettings validates and stores a partial update.
func (st *Store) UpdateSettings(ctx context.Context, in SettingsInput) (Settings, error) {
	kv := map[string]string{}
	if in.MatchThreshold != nil {
		if *in.MatchThreshold < 0.5 || *in.MatchThreshold > 1 {
			return Settings{}, invalid("match_threshold must be between 0.5 and 1")
		}
		kv[keyThreshold] = strconv.FormatFloat(*in.MatchThreshold, 'f', 2, 64)
	}
	if in.DummyUnmatched != nil {
		kv[keyDummy] = strconv.FormatBool(*in.DummyUnmatched)
	}
	if in.DummyMinutes != nil {
		switch *in.DummyMinutes {
		case 30, 60, 90, 120, 180, 240, 360:
		default:
			return Settings{}, invalid("dummy_minutes must be one of 30, 60, 90, 120, 180, 240 or 360")
		}
		kv[keyDummyMinutes] = strconv.Itoa(*in.DummyMinutes)
	}
	now := st.now().UTC()
	for k, v := range kv {
		if _, err := st.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, now); err != nil {
			return Settings{}, err
		}
	}
	return st.Settings(ctx)
}

// ---- Mappings ----

// Channel guide modes.
const (
	ModeAuto   = "auto"
	ModeManual = "manual"
	ModeDummy  = "dummy"
	ModeNone   = "none"
)

// What a channel's guide effectively shows.
const (
	EffectiveGuide = "guide"
	EffectiveDummy = "dummy"
	EffectiveNone  = "none"
	// EffectiveEvent: an automatic event channel (M5) whose guide is made
	// from the event's schedule.
	EffectiveEvent = "event"
)

// Mapping is how one channel gets its guide.
type Mapping struct {
	ChannelID    int64         `json:"channel_id"`
	ChannelName  string        `json:"channel_name"`
	Number       *int          `json:"number"`
	GroupName    string        `json:"group_name"`
	LogoURL      string        `json:"logo_url"`
	Enabled      bool          `json:"enabled"`
	Mode         string        `json:"mode"`
	GuideChannel *GuideChannel `json:"guide_channel"`
	Confidence   float64       `json:"confidence"`
	Reason       string        `json:"reason"`
	ShiftMinutes int           `json:"shift_minutes"`
	Effective    string        `json:"effective"`
	// Event is set for automatic event channels.
	Event *EventGuide `json:"event"`
}

// EventGuide is what the guide shows for an automatic event channel.
type EventGuide struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Category    string     `json:"category"`
	StartsAt    *time.Time `json:"starts_at"`
	EndsAt      *time.Time `json:"ends_at"`
	ActiveFrom  *time.Time `json:"active_from"`
	ActiveUntil *time.Time `json:"active_until"`
}

// MappingFilter narrows ListMappings. Status is one of "", matched, review,
// unmatched, manual, dummy or none.
type MappingFilter struct {
	Status        string
	GroupID       int64
	Query         string
	Limit, Offset int
}

// MappingSummary counts channels per status.
type MappingSummary struct {
	Total     int `json:"total"`
	Matched   int `json:"matched"`
	Review    int `json:"review"`
	Unmatched int `json:"unmatched"`
	Manual    int `json:"manual"`
	Dummy     int `json:"dummy"`
	None      int `json:"none"`
}

// reviewBelow flags auto matches under this confidence for a second look.
const reviewBelow = 0.9

const mappingFrom = ` FROM channels c
	LEFT JOIN channel_groups g ON g.id = c.group_id
	LEFT JOIN channel_epg m ON m.channel_id = c.id
	LEFT JOIN epg_channels e ON e.id = m.epg_channel_id
	LEFT JOIN epg_sources s ON s.id = e.source_id
	LEFT JOIN channel_auto ca ON ca.channel_id = c.id AND ca.kind = 'event'`

const (
	condAuto      = `COALESCE(m.mode, 'auto') = 'auto'`
	condHasGuide  = `(e.id IS NOT NULL AND e.removed_at IS NULL AND s.enabled = ?)`
	condNoGuide   = `(e.id IS NULL OR e.removed_at IS NOT NULL OR s.enabled = ?)`
	condConfident = `m.confidence >= ?`
)

func statusCond(status string) (string, []any, error) {
	switch status {
	case "":
		return "", nil, nil
	case "matched":
		return condAuto + ` AND ` + condHasGuide, []any{true}, nil
	case "review":
		return condAuto + ` AND ` + condHasGuide + ` AND NOT ` + condConfident, []any{true, reviewBelow}, nil
	case "unmatched":
		return condAuto + ` AND ` + condNoGuide, []any{false}, nil
	case ModeManual, ModeDummy, ModeNone:
		return `m.mode = ?`, []any{status}, nil
	}
	return "", nil, invalid("status must be matched, review, unmatched, manual, dummy or none")
}

// ListMappings returns a page of channels with their guide mapping, and
// counts per status over all channels.
func (st *Store) ListMappings(ctx context.Context, f MappingFilter) ([]Mapping, int, MappingSummary, error) {
	var sum MappingSummary
	set, err := st.Settings(ctx)
	if err != nil {
		return nil, 0, sum, err
	}
	err = st.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN `+condAuto+` AND `+condHasGuide+` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN `+condAuto+` AND `+condHasGuide+` AND NOT `+condConfident+` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN m.mode = 'manual' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN m.mode = 'dummy' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN m.mode = 'none' THEN 1 ELSE 0 END), 0)`+mappingFrom,
		true, true, reviewBelow).Scan(&sum.Total, &sum.Matched, &sum.Review, &sum.Manual, &sum.Dummy, &sum.None)
	if err != nil {
		return nil, 0, sum, err
	}
	sum.Unmatched = sum.Total - sum.Matched - sum.Manual - sum.Dummy - sum.None

	var (
		where []string
		args  []any
	)
	cond, cargs, err := statusCond(f.Status)
	if err != nil {
		return nil, 0, sum, err
	}
	if cond != "" {
		where = append(where, cond)
		args = append(args, cargs...)
	}
	if f.GroupID != 0 {
		where = append(where, "c.group_id = ?")
		args = append(args, f.GroupID)
	}
	if c, a := search.Clause(f.Query, "LOWER(c.name) LIKE ?", "LOWER(COALESCE(e.name, '')) LIKE ?"); c != "" {
		where = append(where, c)
		args = append(args, a...)
	}
	w := ""
	if len(where) > 0 {
		w = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+mappingFrom+w, args...).Scan(&total); err != nil {
		return nil, 0, sum, err
	}
	limit, offset := clampPage(f.Limit, f.Offset, 100, 500)
	items, err := st.queryMappings(ctx, set, w+` ORDER BY CASE WHEN c.number IS NULL THEN 1 ELSE 0 END, c.number, LOWER(c.name), c.id LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	return items, total, sum, err
}

// GetMapping returns one channel's mapping.
func (st *Store) GetMapping(ctx context.Context, channelID int64) (Mapping, error) {
	set, err := st.Settings(ctx)
	if err != nil {
		return Mapping{}, err
	}
	items, err := st.queryMappings(ctx, set, ` WHERE c.id = ?`, channelID)
	if err != nil {
		return Mapping{}, err
	}
	if len(items) == 0 {
		return Mapping{}, ErrNotFound
	}
	return items[0], nil
}

func (st *Store) queryMappings(ctx context.Context, set Settings, tail string, args ...any) ([]Mapping, error) {
	//nolint:gosec // G202: tail is built from constant fragments and placeholders
	q := `SELECT c.id, c.name, c.number, COALESCE(g.name, ''), c.logo_url, c.enabled,
		COALESCE(m.mode, 'auto'), COALESCE(m.confidence, 0), COALESCE(m.reason, ''), COALESCE(m.shift_minutes, 0),
		e.id, COALESCE(e.source_id, 0), COALESCE(s.name, ''), COALESCE(e.xmltv_id, ''), COALESCE(e.name, ''),
		COALESCE(e.alt_names, ''), COALESCE(e.icon_url, ''), COALESCE(e.programme_count, 0), e.removed_at IS NOT NULL,
		COALESCE(s.enabled, ?), ca.channel_id, COALESCE(ca.title, ''), COALESCE(ca.description, ''),
		COALESCE(ca.category, ''), ca.starts_at, ca.ends_at, ca.active_from, ca.active_until` + mappingFrom + tail
	rows, err := st.db.QueryContext(ctx, q, append([]any{true}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Mapping{}
	for rows.Next() {
		var (
			m         Mapping
			num       sql.NullInt64
			eid       sql.NullInt64
			gc        GuideChannel
			alt       string
			removed   sql.NullBool
			srcEnable bool
			evID      sql.NullInt64
			ev        EventGuide
			evTimes   [4]sql.NullTime
		)
		if err := rows.Scan(&m.ChannelID, &m.ChannelName, &num, &m.GroupName, &m.LogoURL, &m.Enabled,
			&m.Mode, &m.Confidence, &m.Reason, &m.ShiftMinutes,
			&eid, &gc.SourceID, &gc.SourceName, &gc.XMLTVID, &gc.Name, &alt, &gc.IconURL, &gc.ProgrammeCount, &removed, &srcEnable,
			&evID, &ev.Title, &ev.Description, &ev.Category, &evTimes[0], &evTimes[1], &evTimes[2], &evTimes[3]); err != nil {
			return nil, err
		}
		if num.Valid {
			n := int(num.Int64)
			m.Number = &n
		}
		if eid.Valid {
			gc.ID = eid.Int64
			gc.AltNames = splitLines(alt)
			gc.Removed = removed.Bool
			m.GuideChannel = &gc
		}
		m.Effective = effective(m.Mode, m.GuideChannel != nil && !gc.Removed && srcEnable, set.DummyUnmatched)
		if evID.Valid {
			ev.StartsAt, ev.EndsAt = nullTimePtr(evTimes[0]), nullTimePtr(evTimes[1])
			ev.ActiveFrom, ev.ActiveUntil = nullTimePtr(evTimes[2]), nullTimePtr(evTimes[3])
			m.Event = &ev
			if m.Mode == ModeAuto && ev.StartsAt != nil {
				m.Effective = EffectiveEvent
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func effective(mode string, hasGuide, dummyUnmatched bool) string {
	switch {
	case mode == ModeNone:
		return EffectiveNone
	case mode == ModeDummy:
		return EffectiveDummy
	case hasGuide:
		return EffectiveGuide
	case dummyUnmatched:
		return EffectiveDummy
	}
	return EffectiveNone
}

// MappingInput sets how a channel gets its guide.
type MappingInput struct {
	Mode           string `json:"mode"`
	GuideChannelID *int64 `json:"guide_channel_id"`
	ShiftMinutes   *int   `json:"shift_minutes"`
}

// SetMapping stores a channel's guide mode. Mode auto clears any override
// and re-matches the channel.
func (st *Store) SetMapping(ctx context.Context, channelID int64, in MappingInput) (Mapping, error) {
	cur, err := st.GetMapping(ctx, channelID)
	if err != nil {
		return cur, err
	}
	shift := cur.ShiftMinutes
	if in.ShiftMinutes != nil {
		if *in.ShiftMinutes < -maxOffsetMinutes || *in.ShiftMinutes > maxOffsetMinutes {
			return cur, invalid("shift_minutes must be within ±24 hours")
		}
		shift = *in.ShiftMinutes
	}
	var (
		epgID      any
		confidence float64
		reason     string
	)
	switch in.Mode {
	case ModeAuto, ModeDummy, ModeNone:
		if in.GuideChannelID != nil {
			return cur, invalid("guide_channel_id is only allowed with mode manual")
		}
	case ModeManual:
		if in.GuideChannelID == nil {
			return cur, invalid("guide_channel_id is required with mode manual")
		}
		var name string
		err := st.db.QueryRowContext(ctx, `SELECT name FROM epg_channels WHERE id = ? AND removed_at IS NULL`, *in.GuideChannelID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return cur, invalid("guide channel %d does not exist", *in.GuideChannelID)
		}
		if err != nil {
			return cur, err
		}
		epgID, confidence, reason = *in.GuideChannelID, 1, "chosen manually"
	default:
		return cur, invalid("mode must be auto, manual, dummy or none")
	}
	_, err = st.db.ExecContext(ctx, `INSERT INTO channel_epg (channel_id, mode, epg_channel_id, confidence, reason, shift_minutes, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (channel_id) DO UPDATE SET mode = excluded.mode, epg_channel_id = excluded.epg_channel_id,
			confidence = excluded.confidence, reason = excluded.reason, shift_minutes = excluded.shift_minutes, updated_at = excluded.updated_at`,
		channelID, in.Mode, epgID, confidence, reason, shift, st.now().UTC())
	if err != nil {
		return cur, err
	}
	if in.Mode == ModeAuto {
		if _, err := st.autoMatch(ctx, channelID); err != nil {
			return cur, err
		}
	}
	return st.GetMapping(ctx, channelID)
}

// ---- Guide grid ----

// Programme is one guide entry. Dummy entries are generated placeholders
// (ID 0) for channels without guide data.
type Programme struct {
	ID          int64     `json:"id"`
	Start       time.Time `json:"start"`
	Stop        time.Time `json:"stop"`
	Title       string    `json:"title"`
	SubTitle    string    `json:"sub_title"`
	Description string    `json:"description"`
	Categories  []string  `json:"categories"`
	Episode     string    `json:"episode"`
	IconURL     string    `json:"icon_url"`
	New         bool      `json:"is_new"`
	Live        bool      `json:"is_live"`
	Dummy       bool      `json:"dummy"`
}

// GuideRow is one channel of the guide grid.
type GuideRow struct {
	ChannelID        int64       `json:"channel_id"`
	Name             string      `json:"name"`
	Number           *int        `json:"number"`
	LogoURL          string      `json:"logo_url"`
	GroupName        string      `json:"group_name"`
	Effective        string      `json:"effective"`
	GuideChannelName string      `json:"guide_channel_name"`
	Programmes       []Programme `json:"programmes"`
}

// Guide is a window of the guide grid.
type Guide struct {
	Start    time.Time  `json:"start"`
	End      time.Time  `json:"end"`
	Total    int        `json:"total"`
	Channels []GuideRow `json:"channels"`
}

// GuideFilter selects the window and channels of the guide.
type GuideFilter struct {
	Start         time.Time
	Hours         int
	GroupID       int64
	Query         string
	Limit, Offset int
}

// MaxGuideHours bounds one guide request.
const MaxGuideHours = 24

// Guide returns enabled channels in number order with their programmes
// overlapping [start, start+hours).
func (st *Store) Guide(ctx context.Context, f GuideFilter) (Guide, error) {
	if f.Hours <= 0 {
		f.Hours = 6
	}
	if f.Hours > MaxGuideHours {
		return Guide{}, invalid("hours must be at most %d", MaxGuideHours)
	}
	if f.Start.IsZero() {
		f.Start = st.now().UTC().Truncate(30 * time.Minute)
	}
	g := Guide{Start: f.Start.UTC(), End: f.Start.UTC().Add(time.Duration(f.Hours) * time.Hour), Channels: []GuideRow{}}
	set, err := st.Settings(ctx)
	if err != nil {
		return g, err
	}

	where := []string{"c.enabled = ?"}
	args := []any{true}
	if f.GroupID != 0 {
		where = append(where, "c.group_id = ?")
		args = append(args, f.GroupID)
	}
	if c, a := search.Clause(f.Query, "LOWER(c.name) LIKE ?", "LOWER(COALESCE(e.name, '')) LIKE ?"); c != "" {
		where = append(where, c)
		args = append(args, a...)
	}
	w := " WHERE " + strings.Join(where, " AND ")
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*)`+mappingFrom+w, args...).Scan(&g.Total); err != nil {
		return g, err
	}
	limit, offset := clampPage(f.Limit, f.Offset, 50, 200)
	maps, err := st.queryMappings(ctx, set, w+` ORDER BY CASE WHEN c.number IS NULL THEN 1 ELSE 0 END, c.number, LOWER(c.name), c.id LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return g, err
	}

	// Group guide channels by shift so each group is one query.
	byShift := map[time.Duration]map[int64][]int{}
	for i, m := range maps {
		row := GuideRow{ChannelID: m.ChannelID, Name: m.ChannelName, Number: m.Number, LogoURL: m.LogoURL,
			GroupName: m.GroupName, Effective: m.Effective, Programmes: []Programme{}}
		if m.Effective == EffectiveGuide {
			row.GuideChannelName = m.GuideChannel.Name
			if row.LogoURL == "" {
				row.LogoURL = m.GuideChannel.IconURL
			}
			sh := time.Duration(m.ShiftMinutes) * time.Minute
			if byShift[sh] == nil {
				byShift[sh] = map[int64][]int{}
			}
			byShift[sh][m.GuideChannel.ID] = append(byShift[sh][m.GuideChannel.ID], i)
		}
		g.Channels = append(g.Channels, row)
	}
	for sh, ids := range byShift {
		progs, err := st.programmes(ctx, ids, g.Start.Add(-sh), g.End.Add(-sh))
		if err != nil {
			return g, err
		}
		for epgID, list := range progs {
			for _, row := range ids[epgID] {
				out := make([]Programme, 0, len(list))
				for _, p := range list {
					p.Start, p.Stop = p.Start.Add(sh), p.Stop.Add(sh)
					out = append(out, p)
				}
				g.Channels[row].Programmes = out
			}
		}
	}
	for i := range g.Channels {
		switch g.Channels[i].Effective {
		case EffectiveDummy:
			g.Channels[i].Programmes = dummy(g.Channels[i].Name, g.Start, g.End, time.Duration(set.DummyMinutes)*time.Minute)
		case EffectiveEvent:
			g.Channels[i].Programmes = eventProgrammes(maps[i].Event, g.Start, g.End)
		}
	}
	return g, nil
}

// programmes returns the current-generation programmes of the given guide
// channels overlapping [from, to), ordered and with overlaps trimmed.
func (st *Store) programmes(ctx context.Context, ids map[int64][]int, from, to time.Time) (map[int64][]Programme, error) {
	out := map[int64][]Programme{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids)+2)
	for id := range ids {
		ph = append(ph, "?")
		args = append(args, id)
	}
	args = append(args, from.UTC(), to.UTC())
	//nolint:gosec // G202: only "?" placeholders are joined in
	q := `SELECT p.id, p.epg_channel_id, p.start_at, p.stop_at, p.title, p.sub_title, p.description,
		p.categories, p.episode, p.icon_url, p.is_new, p.is_live
		FROM epg_programmes p JOIN epg_sources s ON s.id = p.source_id AND s.generation = p.generation
		WHERE p.epg_channel_id IN (` + strings.Join(ph, ", ") + `) AND p.stop_at > ? AND p.start_at < ?
		ORDER BY p.epg_channel_id, p.start_at, p.id`
	rows, err := st.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			p    Programme
			chID int64
			cats string
		)
		if err := rows.Scan(&p.ID, &chID, &p.Start, &p.Stop, &p.Title, &p.SubTitle, &p.Description, &cats, &p.Episode,
			&p.IconURL, &p.New, &p.Live); err != nil {
			return nil, err
		}
		p.Start, p.Stop = p.Start.UTC(), p.Stop.UTC()
		p.Categories = splitLines(cats)
		list := out[chID]
		if n := len(list); n > 0 && p.Start.Before(list[n-1].Stop) {
			// Overlapping entries: the later one starts when the earlier ends.
			p.Start = list[n-1].Stop
			if !p.Stop.After(p.Start) {
				continue
			}
		}
		out[chID] = append(list, p)
	}
	return out, rows.Err()
}

// dummy generates placeholder blocks titled after the channel, aligned to
// the block length, covering [from, to).
func dummy(title string, from, to time.Time, block time.Duration) []Programme {
	if block <= 0 {
		block = time.Hour
	}
	out := []Programme{}
	for t := from.Truncate(block); t.Before(to); t = t.Add(block) {
		out = append(out, Programme{Start: t, Stop: t.Add(block), Title: title, Categories: []string{}, Dummy: true})
	}
	return out
}

// String makes MatchResult readable in logs.
func (r MatchResult) String() string {
	return fmt.Sprintf("matched=%d unmatched=%d changed=%d manual=%d", r.Matched, r.Unmatched, r.Changed, r.Manual)
}

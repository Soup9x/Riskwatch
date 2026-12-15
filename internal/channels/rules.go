package channels

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Rule is an auto-sync rule. Matching is case-insensitive.
type Rule struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Enabled       bool      `json:"enabled"`
	SortOrder     int       `json:"sort_order"`
	ProviderID    *int64    `json:"provider_id"`
	GroupInclude  string    `json:"group_include"`
	GroupExclude  string    `json:"group_exclude"`
	NameInclude   string    `json:"name_include"`
	NameExclude   string    `json:"name_exclude"`
	NameStrip     string    `json:"name_strip"`
	GroupMode     string    `json:"group_mode"`
	TargetGroupID *int64    `json:"target_group_id"`
	NumberStart   *int      `json:"number_start"`
	MergeByName   bool      `json:"merge_by_name"`
	ChannelCount  int       `json:"channel_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// RuleInput creates or updates a rule. Nil fields are unchanged on update.
// ProviderID, TargetGroupID and NumberStart use 0 for "none".
type RuleInput struct {
	Name          *string `json:"name"`
	Enabled       *bool   `json:"enabled"`
	SortOrder     *int    `json:"sort_order"`
	ProviderID    *int64  `json:"provider_id"`
	GroupInclude  *string `json:"group_include"`
	GroupExclude  *string `json:"group_exclude"`
	NameInclude   *string `json:"name_include"`
	NameExclude   *string `json:"name_exclude"`
	NameStrip     *string `json:"name_strip"`
	GroupMode     *string `json:"group_mode"`
	TargetGroupID *int64  `json:"target_group_id"`
	NumberStart   *int    `json:"number_start"`
	MergeByName   *bool   `json:"merge_by_name"`
}

const ruleCols = `r.id, r.name, r.enabled, r.sort_order, r.provider_id, r.group_include, r.group_exclude, r.name_include,
	r.name_exclude, r.name_strip, r.group_mode, r.target_group_id, r.number_start, r.merge_by_name, r.created_at, r.updated_at,
	(SELECT COUNT(*) FROM channels c WHERE c.rule_id = r.id)`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var (
		r                   Rule
		prov, target, start sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.Name, &r.Enabled, &r.SortOrder, &prov, &r.GroupInclude, &r.GroupExclude, &r.NameInclude,
		&r.NameExclude, &r.NameStrip, &r.GroupMode, &target, &start, &r.MergeByName, &r.CreatedAt, &r.UpdatedAt, &r.ChannelCount)
	r.ProviderID = int64Ptr(prov)
	r.TargetGroupID = int64Ptr(target)
	if start.Valid {
		n := int(start.Int64)
		r.NumberStart = &n
	}
	return r, err
}

// ListRules returns rules in the order they are applied.
func (st *Store) ListRules(ctx context.Context) ([]Rule, error) {
	return st.listRules(ctx, st.db, false)
}

func (st *Store) listRules(ctx context.Context, q queryer, enabledOnly bool) ([]Rule, error) {
	where := ""
	if enabledOnly {
		where = " WHERE r.enabled"
	}
	rows, err := q.QueryContext(ctx, `SELECT `+ruleCols+` FROM sync_rules r`+where+` ORDER BY r.sort_order, r.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRule returns one rule.
func (st *Store) GetRule(ctx context.Context, id int64) (Rule, error) {
	r, err := scanRule(st.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM sync_rules r WHERE r.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// CreateRule validates and inserts a rule. It does not apply it.
func (st *Store) CreateRule(ctx context.Context, in RuleInput) (Rule, error) {
	r := Rule{Enabled: true, GroupMode: "none"}
	if err := st.applyRuleInput(ctx, &r, in); err != nil {
		return r, err
	}
	now := st.now().UTC()
	res, err := st.db.ExecContext(ctx, `INSERT INTO sync_rules (name, enabled, sort_order, provider_id, group_include, group_exclude,
		name_include, name_exclude, name_strip, group_mode, target_group_id, number_start, merge_by_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Name, r.Enabled, r.SortOrder, r.ProviderID, r.GroupInclude, r.GroupExclude, r.NameInclude, r.NameExclude, r.NameStrip,
		r.GroupMode, r.TargetGroupID, r.NumberStart, r.MergeByName, now, now)
	if err != nil {
		return r, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return r, err
	}
	return st.GetRule(ctx, id)
}

// UpdateRule applies a partial update. It does not apply the rule.
func (st *Store) UpdateRule(ctx context.Context, id int64, in RuleInput) (Rule, error) {
	r, err := st.GetRule(ctx, id)
	if err != nil {
		return r, err
	}
	if err := st.applyRuleInput(ctx, &r, in); err != nil {
		return r, err
	}
	_, err = st.db.ExecContext(ctx, `UPDATE sync_rules SET name = ?, enabled = ?, sort_order = ?, provider_id = ?, group_include = ?,
		group_exclude = ?, name_include = ?, name_exclude = ?, name_strip = ?, group_mode = ?, target_group_id = ?, number_start = ?,
		merge_by_name = ?, updated_at = ? WHERE id = ?`,
		r.Name, r.Enabled, r.SortOrder, r.ProviderID, r.GroupInclude, r.GroupExclude, r.NameInclude, r.NameExclude, r.NameStrip,
		r.GroupMode, r.TargetGroupID, r.NumberStart, r.MergeByName, st.now().UTC(), id)
	if err != nil {
		return r, err
	}
	return st.GetRule(ctx, id)
}

// DeleteRule removes a rule. Channels it created are kept as manual channels.
func (st *Store) DeleteRule(ctx context.Context, id int64) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM sync_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (st *Store) applyRuleInput(ctx context.Context, r *Rule, in RuleInput) error {
	setStr := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	setStr(&r.Name, in.Name)
	setStr(&r.GroupInclude, in.GroupInclude)
	setStr(&r.GroupExclude, in.GroupExclude)
	setStr(&r.NameInclude, in.NameInclude)
	setStr(&r.NameExclude, in.NameExclude)
	setStr(&r.NameStrip, in.NameStrip)
	setStr(&r.GroupMode, in.GroupMode)
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.SortOrder != nil {
		r.SortOrder = *in.SortOrder
	}
	if in.MergeByName != nil {
		r.MergeByName = *in.MergeByName
	}
	if in.ProviderID != nil {
		r.ProviderID = nil
		if *in.ProviderID != 0 {
			v := *in.ProviderID
			r.ProviderID = &v
		}
	}
	if in.TargetGroupID != nil {
		r.TargetGroupID = nil
		if *in.TargetGroupID != 0 {
			v := *in.TargetGroupID
			r.TargetGroupID = &v
		}
	}
	if in.NumberStart != nil {
		r.NumberStart = nil
		if *in.NumberStart != 0 {
			v := *in.NumberStart
			r.NumberStart = &v
		}
	}

	if r.Name == "" || len(r.Name) > 100 {
		return invalid("rule name is required (at most 100 characters)")
	}
	if _, err := compileRule(*r); err != nil {
		return err
	}
	switch r.GroupMode {
	case "none", "source":
	case "fixed":
		if r.TargetGroupID == nil {
			return invalid("group_mode fixed needs target_group_id")
		}
	default:
		return invalid("group_mode must be none, fixed or source")
	}
	if err := checkGroup(ctx, st.db, r.TargetGroupID); err != nil {
		return err
	}
	if r.ProviderID != nil {
		var n int
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM providers WHERE id = ?`, *r.ProviderID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("provider %d does not exist", *r.ProviderID)
		}
	}
	if r.NumberStart != nil && (*r.NumberStart < 1 || *r.NumberStart > 99999) {
		return invalid("number_start must be 1-99999 (or 0 for automatic)")
	}
	return nil
}

// compiled is a rule ready to match streams.
type compiled struct {
	Rule
	groupInc, groupExc, nameInc, nameExc, strip *regexp.Regexp
}

func compileRule(r Rule) (*compiled, error) {
	c := &compiled{Rule: r}
	for _, f := range []struct {
		field string
		src   string
		dst   **regexp.Regexp
	}{
		{"group_include", r.GroupInclude, &c.groupInc},
		{"group_exclude", r.GroupExclude, &c.groupExc},
		{"name_include", r.NameInclude, &c.nameInc},
		{"name_exclude", r.NameExclude, &c.nameExc},
		{"name_strip", r.NameStrip, &c.strip},
	} {
		if f.src == "" {
			continue
		}
		if len(f.src) > 1000 {
			return nil, invalid("%s is too long", f.field)
		}
		re, err := regexp.Compile("(?i)" + f.src)
		if err != nil {
			return nil, invalid("%s is not a valid regular expression: %v", f.field, err)
		}
		*f.dst = re
	}
	return c, nil
}

type ruleStream struct {
	ID         int64
	ProviderID int64
	Name       string
	Group      string
	TvgID      string
	Logo       string
}

func (c *compiled) matches(s ruleStream) bool {
	if c.ProviderID != nil && *c.ProviderID != s.ProviderID {
		return false
	}
	if c.groupInc != nil && !c.groupInc.MatchString(s.Group) {
		return false
	}
	if c.groupExc != nil && c.groupExc.MatchString(s.Group) {
		return false
	}
	if c.nameInc != nil && !c.nameInc.MatchString(s.Name) {
		return false
	}
	if c.nameExc != nil && c.nameExc.MatchString(s.Name) {
		return false
	}
	return true
}

// channelName is the stream's provider name with name_strip matches removed.
func (c *compiled) channelName(s ruleStream) string {
	name := s.Name
	if c.strip != nil {
		name = c.strip.ReplaceAllString(name, "")
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return strings.TrimSpace(s.Name)
	}
	return name
}

// key identifies the channel a stream belongs to within this rule.
func (c *compiled) key(s ruleStream, name string) string {
	if c.MergeByName {
		return "n:" + normalizeName(name)
	}
	return "s:" + strconv.FormatInt(s.ID, 10)
}

// normalizeName lower-cases and keeps only letters and digits separated by
// single spaces, so "ESPN  HD" and "espn-hd" merge.
func normalizeName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

func loadRuleStreams(ctx context.Context, q queryer, providerID *int64) ([]ruleStream, error) {
	query := `SELECT id, provider_id, name, group_title, tvg_id, tvg_logo FROM streams WHERE removed_at IS NULL`
	var args []any
	if providerID != nil {
		query += ` AND provider_id = ?`
		args = append(args, *providerID)
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY provider_id, id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ruleStream
	for rows.Next() {
		var s ruleStream
		if err := rows.Scan(&s.ID, &s.ProviderID, &s.Name, &s.Group, &s.TvgID, &s.Logo); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ApplyResult summarises a rule run.
type ApplyResult struct {
	ChannelsCreated int `json:"channels_created"`
	StreamsLinked   int `json:"streams_linked"`
}

type chanKey struct {
	rule int64
	key  string
}

type linkKey struct{ channel, stream int64 }

// ApplyRules runs every enabled rule in order in one transaction. Rules only
// add: they create missing channels and link new streams, and never change a
// channel the user has edited, re-link a stream the user removed, or
// recreate a channel the user deleted.
func (st *Store) ApplyRules(ctx context.Context) (ApplyResult, error) {
	var res ApplyResult
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()

	rules, err := st.listRules(ctx, tx, true)
	if err != nil || len(rules) == 0 {
		return res, err
	}
	state, err := loadApplyState(ctx, tx)
	if err != nil {
		return res, err
	}
	now := st.now().UTC()
	streamCache := map[int64][]ruleStream{} // provider id (0 = all) -> streams
	var skip map[int64]bool
	if st.SkipStreams != nil {
		if skip, err = st.SkipStreams(ctx); err != nil {
			return res, err
		}
	}

	for _, r := range rules {
		c, err := compileRule(r)
		if err != nil {
			continue // stored rules are validated; skip if a regex no longer compiles
		}
		cacheKey := int64(0)
		if r.ProviderID != nil {
			cacheKey = *r.ProviderID
		}
		streams, ok := streamCache[cacheKey]
		if !ok {
			if streams, err = loadRuleStreams(ctx, tx, r.ProviderID); err != nil {
				return res, err
			}
			streamCache[cacheKey] = streams
		}
		for _, s := range streams {
			if skip[s.ID] || !c.matches(s) {
				continue
			}
			name := c.channelName(s)
			ck := chanKey{r.ID, c.key(s, name)}
			if state.ignored[ck] {
				continue
			}
			chID, exists := state.channels[ck]
			if !exists {
				if chID, err = state.createChannel(ctx, tx, c, s, name, ck, now); err != nil {
					return res, err
				}
				res.ChannelsCreated++
			}
			lk := linkKey{chID, s.ID}
			if state.linked[lk] || state.excluded[lk] {
				continue
			}
			prio := state.nextPrio[chID]
			if _, err := tx.ExecContext(ctx, `INSERT INTO channel_streams (channel_id, stream_id, priority) VALUES (?, ?, ?)`, chID, s.ID, prio); err != nil {
				return res, err
			}
			state.linked[lk] = true
			state.nextPrio[chID] = prio + 1
			res.StreamsLinked++
		}
	}
	return res, tx.Commit()
}

type applyState struct {
	channels map[chanKey]int64
	ignored  map[chanKey]bool
	linked   map[linkKey]bool
	excluded map[linkKey]bool
	nextPrio map[int64]int
	used     map[int]bool
	groups   map[string]int64 // lower-case name -> id
}

func loadApplyState(ctx context.Context, tx *sql.Tx) (*applyState, error) {
	s := &applyState{
		channels: map[chanKey]int64{}, ignored: map[chanKey]bool{}, linked: map[linkKey]bool{},
		excluded: map[linkKey]bool{}, nextPrio: map[int64]int{}, groups: map[string]int64{},
	}
	scan := func(query string, fn func(*sql.Rows) error) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := fn(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	steps := []struct {
		q  string
		fn func(*sql.Rows) error
	}{
		{`SELECT id, rule_id, rule_key FROM channels WHERE rule_id IS NOT NULL`, func(r *sql.Rows) error {
			var id int64
			var k chanKey
			if err := r.Scan(&id, &k.rule, &k.key); err != nil {
				return err
			}
			s.channels[k] = id
			return nil
		}},
		{`SELECT rule_id, rule_key FROM sync_rule_ignores`, func(r *sql.Rows) error {
			var k chanKey
			if err := r.Scan(&k.rule, &k.key); err != nil {
				return err
			}
			s.ignored[k] = true
			return nil
		}},
		{`SELECT channel_id, stream_id, priority FROM channel_streams`, func(r *sql.Rows) error {
			var k linkKey
			var p int
			if err := r.Scan(&k.channel, &k.stream, &p); err != nil {
				return err
			}
			s.linked[k] = true
			if p+1 > s.nextPrio[k.channel] {
				s.nextPrio[k.channel] = p + 1
			}
			return nil
		}},
		{`SELECT channel_id, stream_id FROM channel_stream_exclusions`, func(r *sql.Rows) error {
			var k linkKey
			if err := r.Scan(&k.channel, &k.stream); err != nil {
				return err
			}
			s.excluded[k] = true
			return nil
		}},
		{`SELECT id, name FROM channel_groups`, func(r *sql.Rows) error {
			var id int64
			var name string
			if err := r.Scan(&id, &name); err != nil {
				return err
			}
			s.groups[strings.ToLower(name)] = id
			return nil
		}},
	}
	for _, step := range steps {
		if err := scan(step.q, step.fn); err != nil {
			return nil, err
		}
	}
	var err error
	s.used, err = usedNumbers(ctx, tx)
	return s, err
}

func (s *applyState) createChannel(ctx context.Context, tx *sql.Tx, c *compiled, st ruleStream, name string, ck chanKey, now time.Time) (int64, error) {
	var groupID *int64
	switch c.GroupMode {
	case "fixed":
		groupID = c.TargetGroupID
	case "source":
		if g := strings.TrimSpace(st.Group); g != "" {
			id, ok := s.groups[strings.ToLower(g)]
			if !ok {
				var err error
				if len(g) > 100 {
					g = g[:100]
				}
				if id, err = insertGroup(ctx, tx, now, g, 0); err != nil {
					return 0, err
				}
				s.groups[strings.ToLower(g)] = id
			}
			groupID = &id
		}
	}
	start := 1
	if c.NumberStart != nil {
		start = *c.NumberStart
	}
	number := nextFree(s.used, start)
	s.used[number] = true
	res, err := tx.ExecContext(ctx, `INSERT INTO channels (name, number, group_id, logo_url, tvg_id, enabled, rule_id, rule_key, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, TRUE, ?, ?, ?, ?)`, name, number, groupID, st.Logo, st.TvgID, ck.rule, ck.key, now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	s.channels[ck] = id
	return id, nil
}

// PreviewChannel is one channel a rule would produce.
type PreviewChannel struct {
	Name        string   `json:"name"`
	StreamNames []string `json:"stream_names"`
	StreamCount int      `json:"stream_count"`
	Exists      bool     `json:"exists"`
}

// Preview is the result of dry-running a rule.
type Preview struct {
	MatchedStreams int              `json:"matched_streams"`
	ChannelCount   int              `json:"channel_count"`
	Channels       []PreviewChannel `json:"channels"`
}

// PreviewRule dry-runs an unsaved rule (and, for an existing rule id, shows
// which channels already exist). At most 200 channels are listed.
func (st *Store) PreviewRule(ctx context.Context, ruleID int64, in RuleInput) (Preview, error) {
	r := Rule{Enabled: true, GroupMode: "none", ID: ruleID}
	if ruleID != 0 {
		var err error
		if r, err = st.GetRule(ctx, ruleID); err != nil {
			return Preview{}, err
		}
	}
	if in.Name == nil && r.Name == "" {
		in.Name = new(string)
		*in.Name = "preview"
	}
	if err := st.applyRuleInput(ctx, &r, in); err != nil {
		return Preview{}, err
	}
	c, err := compileRule(r)
	if err != nil {
		return Preview{}, err
	}
	streams, err := loadRuleStreams(ctx, st.db, r.ProviderID)
	if err != nil {
		return Preview{}, err
	}
	existing := map[string]bool{}
	if ruleID != 0 {
		rows, err := st.db.QueryContext(ctx, `SELECT rule_key FROM channels WHERE rule_id = ?`, ruleID)
		if err != nil {
			return Preview{}, err
		}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				_ = rows.Close()
				return Preview{}, err
			}
			existing[k] = true
		}
		_ = rows.Close()
	}
	p := Preview{Channels: []PreviewChannel{}}
	index := map[string]int{}
	for _, s := range streams {
		if !c.matches(s) {
			continue
		}
		p.MatchedStreams++
		name := c.channelName(s)
		k := c.key(s, name)
		i, ok := index[k]
		if !ok {
			p.ChannelCount++
			if len(p.Channels) >= 200 {
				index[k] = -1
				continue
			}
			p.Channels = append(p.Channels, PreviewChannel{Name: name, StreamNames: []string{}, Exists: existing[k]})
			i = len(p.Channels) - 1
			index[k] = i
		}
		if i < 0 {
			continue
		}
		pc := &p.Channels[i]
		pc.StreamCount++
		if len(pc.StreamNames) < 5 {
			pc.StreamNames = append(pc.StreamNames, s.Name)
		}
	}
	return p, nil
}

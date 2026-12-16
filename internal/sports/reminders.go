package sports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// EventReminder is a game reminder for one user (notify topic
// "sports.reminder", a personal topic: Data carries user_id and the shared
// destinations they chose).
const EventReminder = "sports.reminder"

// Reminder limits and defaults.
const (
	DefaultReminderLead = 15
	MaxReminderLead     = 180
	maxReminderDests    = 20
	// reminderShift: a game that moved later by more than this after its
	// reminder was sent (postponed) is reminded once more. Smaller shifts
	// never send a second reminder.
	reminderShift = 3 * time.Hour
	// maxRemindersPerUser bounds one run for one user (a whole league's
	// Saturday followed).
	maxRemindersPerUser = 10
	// keepRemindersSent: sent records older than this are pruned.
	keepRemindersSent = 30 * 24 * time.Hour
)

// ReminderSettings are a user's game reminder settings.
type ReminderSettings struct {
	Enabled bool `json:"enabled"`
	// LeadMinutes is how long before the start to remind.
	LeadMinutes int `json:"lead_minutes"`
	// Teams: games of followed teams. Leagues: every game or session of
	// followed leagues and series.
	Teams   bool `json:"teams"`
	Leagues bool `json:"leagues"`
	// QuietStart and QuietEnd ("HH:MM" in TimeZone) silence reminders in
	// between; both empty means none. The range may wrap midnight.
	QuietStart string `json:"quiet_start"`
	QuietEnd   string `json:"quiet_end"`
	// TimeZone is the user's IANA zone (empty: UTC).
	TimeZone string `json:"time_zone"`
	// Destinations are shared notification destinations the user chose;
	// their own destinations always get their reminders.
	Destinations []int64 `json:"destinations"`
	// LinkBase is the address the user opens Riskwatch at
	// (scheme://host[:port]), for watch links when no base URL is set.
	LinkBase string `json:"link_base"`
}

// ReminderInput changes reminder settings; nil fields are unchanged.
type ReminderInput struct {
	Enabled      *bool    `json:"enabled"`
	LeadMinutes  *int     `json:"lead_minutes"`
	Teams        *bool    `json:"teams"`
	Leagues      *bool    `json:"leagues"`
	QuietStart   *string  `json:"quiet_start"`
	QuietEnd     *string  `json:"quiet_end"`
	TimeZone     *string  `json:"time_zone"`
	Destinations *[]int64 `json:"destinations"`
	LinkBase     *string  `json:"link_base"`
}

func defaultReminders() ReminderSettings {
	return ReminderSettings{LeadMinutes: DefaultReminderLead, Teams: true, Leagues: true, Destinations: []int64{}}
}

const reminderCols = `reminders_enabled, reminder_lead_minutes, remind_teams, remind_leagues, quiet_start, quiet_end,
	time_zone, reminder_destinations, link_base`

func scanReminders(sc interface{ Scan(...any) error }, extra ...any) (ReminderSettings, error) {
	var (
		r     ReminderSettings
		dests string
	)
	err := sc.Scan(append(extra, &r.Enabled, &r.LeadMinutes, &r.Teams, &r.Leagues, &r.QuietStart, &r.QuietEnd,
		&r.TimeZone, &dests, &r.LinkBase)...)
	r.Destinations = parseIDs(dests)
	return r, err
}

func parseIDs(csv string) []int64 {
	out := []int64{}
	for _, s := range strings.Split(csv, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func joinIDs(ids []int64) string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(s, ",")
}

// Reminders returns a user's reminder settings.
func (st *Store) Reminders(ctx context.Context, userID int64) (ReminderSettings, error) {
	return st.reminders(ctx, st.db, userID)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (st *Store) reminders(ctx context.Context, q queryer, userID int64) (ReminderSettings, error) {
	r, err := scanReminders(q.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM user_sports_prefs WHERE user_id = ?`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return defaultReminders(), nil
	}
	return r, err
}

// apply merges in into r and validates the result.
func (r *ReminderSettings) apply(in ReminderInput) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.LeadMinutes != nil {
		r.LeadMinutes = *in.LeadMinutes
	}
	if in.Teams != nil {
		r.Teams = *in.Teams
	}
	if in.Leagues != nil {
		r.Leagues = *in.Leagues
	}
	set(&r.QuietStart, in.QuietStart)
	set(&r.QuietEnd, in.QuietEnd)
	set(&r.TimeZone, in.TimeZone)
	set(&r.LinkBase, in.LinkBase)
	if in.Destinations != nil {
		r.Destinations = []int64{}
		for _, id := range *in.Destinations {
			if id > 0 && !slices.Contains(r.Destinations, id) {
				r.Destinations = append(r.Destinations, id)
			}
		}
	}
	if r.LeadMinutes < 1 || r.LeadMinutes > MaxReminderLead {
		return invalid("lead_minutes must be between 1 and %d", MaxReminderLead)
	}
	if (r.QuietStart == "") != (r.QuietEnd == "") {
		return invalid("set both quiet_start and quiet_end, or neither")
	}
	for _, s := range []string{r.QuietStart, r.QuietEnd} {
		if _, ok := clockMinutes(s); s != "" && !ok {
			return invalid("quiet hours must be HH:MM (24-hour)")
		}
	}
	if r.TimeZone != "" {
		if _, err := time.LoadLocation(r.TimeZone); err != nil || len(r.TimeZone) > 64 {
			return invalid("unknown time_zone %q", r.TimeZone)
		}
	}
	if r.LinkBase != "" {
		u, err := url.Parse(r.LinkBase)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(r.LinkBase) > 200 {
			return invalid("link_base must be an http(s) address")
		}
		r.LinkBase = u.Scheme + "://" + u.Host
	}
	if len(r.Destinations) > maxReminderDests {
		return invalid("choose at most %d destinations", maxReminderDests)
	}
	return nil
}

// clockMinutes parses "HH:MM" into minutes after midnight.
func clockMinutes(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// location is the user's zone, UTC when unset or unknown.
func (r ReminderSettings) location() *time.Location {
	if loc, err := time.LoadLocation(r.TimeZone); err == nil && r.TimeZone != "" {
		return loc
	}
	return time.UTC
}

// quiet reports whether now falls in the user's quiet hours.
func (r ReminderSettings) quiet(now time.Time) bool {
	from, ok1 := clockMinutes(r.QuietStart)
	to, ok2 := clockMinutes(r.QuietEnd)
	if !ok1 || !ok2 || from == to {
		return false
	}
	local := now.In(r.location())
	m := local.Hour()*60 + local.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to // wraps midnight, e.g. 23:00-07:00
}

// saveReminders writes reminder settings inside UpdateFollows' transaction.
func saveReminders(ctx context.Context, tx *sql.Tx, userID int64, spoilerFree bool, r ReminderSettings, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO user_sports_prefs (user_id, spoiler_free, updated_at, `+reminderCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET
		reminders_enabled = excluded.reminders_enabled, reminder_lead_minutes = excluded.reminder_lead_minutes,
		remind_teams = excluded.remind_teams, remind_leagues = excluded.remind_leagues,
		quiet_start = excluded.quiet_start, quiet_end = excluded.quiet_end, time_zone = excluded.time_zone,
		reminder_destinations = excluded.reminder_destinations, link_base = excluded.link_base,
		updated_at = excluded.updated_at`,
		userID, spoilerFree, now, r.Enabled, r.LeadMinutes, r.Teams, r.Leagues, r.QuietStart, r.QuietEnd, r.TimeZone,
		joinIDs(r.Destinations), r.LinkBase)
	return err
}

// Reminder sends each user who turned reminders on a notification shortly
// before games and sessions they follow, with a link that opens the game in
// the Riskwatch player once an automatic event channel carries it. Sent
// reminders are recorded, so restarts, schedule shifts and the same game
// listed by two sources never repeat one; a game postponed by more than
// three hours is reminded again. It never mentions scores.
type Reminder struct {
	Store *Store
	Bus   *events.Bus
	// BaseURL is the configured public address (RISKWATCH_BASE_URL); it wins
	// over the address the user saved their settings from.
	BaseURL string
	Now     func() time.Time
}

type reminderUser struct {
	id int64
	ReminderSettings
}

// sentReminder is a reminder already sent to a user.
type sentReminder struct {
	eventID     int64
	leagueLabel string
	teams       []string
	title       string
	startAt     time.Time
}

// Tick is the scheduler job.
func (rm *Reminder) Tick(ctx context.Context) error {
	now := time.Now()
	if rm.Now != nil {
		now = rm.Now()
	}
	st := rm.Store
	if _, err := st.db.ExecContext(ctx, `DELETE FROM sports_reminders_sent WHERE sent_at < ?`,
		now.Add(-keepRemindersSent).UTC()); err != nil {
		return err
	}
	rows, err := st.db.QueryContext(ctx, `SELECT user_id, `+reminderCols+` FROM user_sports_prefs
		WHERE reminders_enabled = ? ORDER BY user_id`, true)
	if err != nil {
		return err
	}
	var users []reminderUser
	for rows.Next() {
		var u reminderUser
		if u.ReminderSettings, err = scanReminders(rows, &u.id); err != nil {
			_ = rows.Close()
			return err
		}
		users = append(users, u)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, u := range users {
		if err := rm.remindUser(ctx, u, now); err != nil {
			errs = append(errs, fmt.Errorf("user %d: %w", u.id, err))
		}
	}
	return errors.Join(errs...)
}

func (rm *Reminder) remindUser(ctx context.Context, u reminderUser, now time.Time) error {
	if (!u.Teams && !u.Leagues) || u.quiet(now) {
		return nil
	}
	st := rm.Store
	lead := time.Duration(u.LeadMinutes) * time.Minute
	// A reminder whose minute was missed (a restart) still goes out while
	// the game has not started.
	list, _, err := st.ListEvents(ctx, EventFilter{From: now.Add(-30 * time.Second), To: now.Add(lead + 30*time.Second),
		FollowedBy: u.id, Status: StatusScheduled, Limit: 100})
	if err != nil || len(list) == 0 {
		return err
	}
	teams, leagues, err := st.followedIDs(ctx, u.id)
	if err != nil {
		return err
	}
	sent, err := st.sentReminders(ctx, u.id, now.Add(-2*24*time.Hour))
	if err != nil {
		return err
	}
	var todo []Event
	for _, e := range list {
		if e.TimeTBD || len(todo) == maxRemindersPerUser || !u.covers(e, teams, leagues) {
			continue
		}
		s := reminderOf(e)
		if prev := findSent(sent, s); prev != nil {
			// Same game: once, unless it was postponed by hours.
			if prev.eventID != e.ID || !e.StartAt.After(prev.startAt.Add(reminderShift)) {
				continue
			}
		}
		sent = append(sent, s)
		todo = append(todo, e)
	}
	if len(todo) == 0 {
		return nil
	}
	if err := st.WhereToWatch(ctx, todo, true); err != nil {
		return err
	}
	base := rm.BaseURL
	if base == "" {
		base = u.LinkBase
	}
	for _, e := range todo {
		s := reminderOf(e)
		// Record first: a failed write must not turn into a reminder a
		// minute that repeats every minute.
		if _, err := st.db.ExecContext(ctx, `INSERT INTO sports_reminders_sent (user_id, event_id, league_label, teams,
			title, start_at, sent_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (user_id, event_id) DO UPDATE SET
			start_at = excluded.start_at, sent_at = excluded.sent_at`,
			u.id, e.ID, s.leagueLabel, strings.Join(s.teams, "|"), s.title, e.StartAt.UTC(), now.UTC()); err != nil {
			return err
		}
		rm.Bus.Publish(reminderEvent(e, u, teams, base, now))
	}
	return nil
}

// covers reports whether the user's settings ask for a reminder of e.
func (r ReminderSettings) covers(e Event, teams, leagues map[int64]bool) bool {
	if r.Leagues && leagues[e.LeagueID] {
		return true
	}
	return r.Teams && (e.Home != nil && teams[e.Home.ID] || e.Away != nil && teams[e.Away.ID])
}

func (st *Store) followedIDs(ctx context.Context, userID int64) (teams, leagues map[int64]bool, err error) {
	teams, leagues = map[int64]bool{}, map[int64]bool{}
	for _, q := range []struct {
		sql string
		set map[int64]bool
	}{
		{`SELECT team_id FROM user_followed_teams WHERE user_id = ?`, teams},
		{`SELECT league_id FROM user_followed_leagues WHERE user_id = ?`, leagues},
	} {
		rows, err := st.db.QueryContext(ctx, q.sql, userID)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, nil, err
			}
			q.set[id] = true
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
	}
	return teams, leagues, nil
}

func (st *Store) sentReminders(ctx context.Context, userID int64, since time.Time) ([]sentReminder, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT event_id, league_label, teams, title, start_at FROM sports_reminders_sent
		WHERE user_id = ? AND (start_at >= ? OR sent_at >= ?)`, userID, since.UTC(), since.UTC())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []sentReminder
	for rows.Next() {
		var (
			s     sentReminder
			teams string
		)
		if err := rows.Scan(&s.eventID, &s.leagueLabel, &teams, &s.title, &s.startAt); err != nil {
			return nil, err
		}
		if teams != "" {
			s.teams = strings.Split(teams, "|")
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// reminderOf is what identifies a game across sources: the league label
// (abbreviation, else name), the teams' names and short names, the title.
func reminderOf(e Event) sentReminder {
	s := sentReminder{eventID: e.ID, leagueLabel: strings.ToLower(e.LeagueAbbreviation), title: strings.ToLower(e.Title()),
		startAt: e.StartAt}
	if s.leagueLabel == "" {
		s.leagueLabel = strings.ToLower(e.LeagueName)
	}
	for _, t := range []*TeamRef{e.Home, e.Away} {
		if t == nil {
			continue
		}
		for _, n := range []string{t.Name, t.ShortName} {
			if n = strings.ToLower(strings.TrimSpace(n)); n != "" && !slices.Contains(s.teams, n) {
				s.teams = append(s.teams, n)
			}
		}
	}
	return s
}

// findSent returns the reminder already sent for this game: the same event,
// or the same league label, title or a shared team, starting within
// reminderShift of it (the same game from a second source).
func findSent(sent []sentReminder, s sentReminder) *sentReminder {
	for i := range sent {
		p := &sent[i]
		if p.eventID == s.eventID {
			return p
		}
	}
	for i := range sent {
		p := &sent[i]
		if p.leagueLabel != s.leagueLabel || absDur(p.startAt.Sub(s.startAt)) > reminderShift {
			continue
		}
		if p.title == s.title {
			return p
		}
		for _, t := range s.teams {
			if slices.Contains(p.teams, t) {
				return p
			}
		}
	}
	return nil
}

// kickoffVerb is what a game does at its start, for "Lions kick off".
func kickoffVerb(sport string) (plural, singular string) {
	s := strings.ToLower(sport)
	switch {
	case strings.Contains(s, "basketball"):
		return "tip off", "tips off"
	case strings.Contains(s, "hockey"):
		return "face off", "faces off"
	case strings.Contains(s, "football"), strings.Contains(s, "soccer"), strings.Contains(s, "rugby"):
		return "kick off", "kicks off"
	}
	return "start", "starts"
}

func inMinutes(start, now time.Time) string {
	mins := int(start.Sub(now).Round(time.Minute) / time.Minute)
	switch {
	case mins <= 0:
		return "now"
	case mins == 1:
		return "in 1 minute"
	}
	return fmt.Sprintf("in %d minutes", mins)
}

func teamLabel(t *TeamRef) string {
	if t.ShortName != "" {
		return t.ShortName
	}
	return t.Name
}

// reminderHeadline is the notification title: "Lions kick off in 15
// minutes", "F1: Abu Dhabi Grand Prix - Qualifying starts in 15 minutes".
func reminderHeadline(e Event, teams map[int64]bool, now time.Time) string {
	when := inMinutes(e.StartAt, now)
	if e.Home != nil && e.Away != nil && e.Kind != KindMotorsport && e.Session == SessionNone {
		plural, singular := kickoffVerb(e.Sport)
		home, away := teams[e.Home.ID], teams[e.Away.ID]
		switch {
		case home && !away:
			return teamLabel(e.Home) + " " + plural + " " + when
		case away && !home:
			return teamLabel(e.Away) + " " + plural + " " + when
		}
		return teamLabel(e.Away) + " at " + teamLabel(e.Home) + " " + singular + " " + when
	}
	title := e.Title()
	if e.Kind == KindMotorsport || e.Session != SessionNone {
		label := e.LeagueAbbreviation
		if label == "" {
			label = e.LeagueName
		}
		if label != "" && !strings.HasPrefix(strings.ToLower(title), strings.ToLower(label)) {
			title = label + ": " + title
		}
	}
	return title + " starts " + when
}

// watchTarget picks the channel a reminder links to: the automatic event
// channel's main feed, else any of its feeds. Guide channels are named but
// not linked (the guide match may be a pre-game show).
func watchTarget(e Event) *WatchChannel {
	var first *WatchChannel
	for i := range e.Channels {
		c := &e.Channels[i]
		if c.Kind != WatchEvent {
			continue
		}
		if c.Feed == "" {
			return c
		}
		if first == nil {
			first = c
		}
	}
	return first
}

func channelLabel(c WatchChannel) string {
	if c.Number != nil {
		return fmt.Sprintf("%d %s", *c.Number, c.Name)
	}
	return c.Name
}

// reminderEvent builds the bus event for one user's reminder. It carries no
// score or result, whatever the user's spoiler-free setting.
func reminderEvent(e Event, u reminderUser, teams map[int64]bool, base string, now time.Time) events.Event {
	loc := u.location()
	start := e.StartAt.In(loc).Format("3:04 PM MST")
	league := e.LeagueName
	var where []string
	for _, c := range e.Channels {
		where = append(where, channelLabel(c))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s) at %s.", e.Title(), league, start)
	data := map[string]any{"user_id": u.id, "destinations": slices.Clone(u.Destinations), "event_id": e.ID,
		"league": league, "starts": start, "notify_title": reminderHeadline(e, teams, now)}
	target := watchTarget(e)
	switch {
	case len(where) > 0:
		fmt.Fprintf(&b, " Watch on %s.", strings.Join(where, ", "))
		data["channel"] = strings.Join(where, ", ")
	default:
		b.WriteString(" No channel carries it yet.")
	}
	if target != nil && base != "" {
		data["url"] = base + "/watch/" + strconv.FormatInt(target.ChannelID, 10)
	}
	return events.Event{Type: EventReminder, Level: events.Info, Message: b.String(), Data: data, Personal: true}
}

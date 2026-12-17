package redzone

import (
	"context"
	"database/sql"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

// States fetches live game states (sports.Service.GameStates).
type States interface {
	GameStates(ctx context.Context, leagueID int64) (map[string]sports.GameState, error)
}

// Options configure a Service.
type Options struct {
	DB     *sql.DB
	Store  *Store
	States States // nil: games are rated from the schedule only
	Events *events.Bus
	Logger *slog.Logger
	Now    func() time.Time
}

// failedFor keeps a channel that could not be played out of the picks.
const failedFor = 3 * time.Minute

// run is a RedZone channel while its relay plays.
type run struct {
	cur     choice
	target  int64 // the channel to play
	onAir   int64 // what the relay plays now
	failed  map[int64]time.Time
	lock    int64 // event id, 0: none
	rated   []Rated
	checked time.Time
	cuts    int
	since   time.Time
}

// Service rates games and tells RedZone relays what to play. It
// implements stream.Director.
type Service struct {
	opt Options
	log *slog.Logger

	mu   sync.Mutex
	runs map[int64]*run
	// locks survive a relay restart (a viewer reconnecting).
	locks map[int64]int64
}

// New returns a Service.
func New(opt Options) *Service {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	log := opt.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{opt: opt, log: log, runs: map[int64]*run{}, locks: map[int64]int64{}}
}

// Store returns the settings store.
func (s *Service) Store() *Store { return s.opt.Store }

// Directed implements stream.Director: whether a channel is an enabled
// RedZone channel, and its name.
func (s *Service) Directed(ctx context.Context, channelID int64) (string, bool, error) {
	return s.opt.Store.IsRedZone(ctx, channelID)
}

// Target implements stream.Director: the channel a RedZone relay should
// play now (0: no game). The first call of a run rates games at once;
// later calls return what the last Tick decided.
func (s *Service) Target(ctx context.Context, channelID int64) int64 {
	s.mu.Lock()
	r := s.runs[channelID]
	if r == nil {
		r = &run{failed: map[int64]time.Time{}, lock: s.locks[channelID], since: s.opt.Now()}
		s.runs[channelID] = r
	}
	fresh := !r.checked.IsZero()
	target := r.target
	s.mu.Unlock()
	if fresh {
		return target
	}
	if err := s.evaluate(ctx, channelID); err != nil {
		s.log.Warn("redzone: rating games failed", "channel_id", channelID, "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.runs[channelID]; r != nil {
		return r.target
	}
	return 0
}

// Preview implements stream.Director: what the channel plays, or would
// play if it started now, without starting anything.
func (s *Service) Preview(ctx context.Context, channelID int64) int64 {
	s.mu.Lock()
	if r := s.runs[channelID]; r != nil && !r.checked.IsZero() && r.target != 0 {
		t := r.target
		s.mu.Unlock()
		return t
	}
	lock := s.locks[channelID]
	s.mu.Unlock()
	cfg, err := s.opt.Store.Get(ctx, channelID)
	if err != nil {
		return 0
	}
	rated, err := s.Rate(ctx, cfg)
	if err != nil {
		return 0
	}
	pick := decide(rated, choice{}, lock, 0, s.opt.Now())
	for _, g := range rated {
		if g.EventID == pick {
			return g.Channels[0]
		}
	}
	return 0
}

// OnAir implements stream.Director: the relay now plays target (0: the
// relay stopped).
func (s *Service) OnAir(channelID, target int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if target == 0 {
		delete(s.runs, channelID)
		return
	}
	if r := s.runs[channelID]; r != nil {
		if r.onAir != 0 && r.onAir != target {
			r.cuts++
		}
		r.onAir = target
	}
}

// Failed implements stream.Director: target could not be played; it is
// left out for a few minutes.
func (s *Service) Failed(channelID, target int64) {
	s.mu.Lock()
	r := s.runs[channelID]
	if r != nil {
		r.failed[target] = s.opt.Now()
		if r.target == target {
			r.checked = time.Time{} // decide again on the next Target
			r.target = 0
		}
	}
	s.mu.Unlock()
	if r != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = s.evaluate(ctx, channelID)
	}
}

// Lock keeps a channel on one game until it ends (0 unlocks).
func (s *Service) Lock(ctx context.Context, channelID, eventID int64) error {
	if _, err := s.opt.Store.Get(ctx, channelID); err != nil {
		return err
	}
	s.mu.Lock()
	if eventID == 0 {
		delete(s.locks, channelID)
	} else {
		s.locks[channelID] = eventID
	}
	if r := s.runs[channelID]; r != nil {
		r.lock = eventID
	}
	s.mu.Unlock()
	return s.evaluate(ctx, channelID)
}

// Tick re-rates the games of every RedZone channel that is playing. Run
// it every 10 seconds.
func (s *Service) Tick(ctx context.Context) error {
	s.mu.Lock()
	ids := make([]int64, 0, len(s.runs))
	for id := range s.runs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		if err := s.evaluate(ctx, id); err != nil {
			s.log.Warn("redzone: rating games failed", "channel_id", id, "err", err)
		}
	}
	return nil
}

// evaluate rates a playing channel's games and picks one.
func (s *Service) evaluate(ctx context.Context, channelID int64) error {
	cfg, err := s.opt.Store.Get(ctx, channelID)
	if err != nil {
		return err
	}
	rated, err := s.Rate(ctx, cfg)
	if err != nil {
		return err
	}
	now := s.opt.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.runs[channelID]
	if r == nil {
		return nil
	}
	for id, at := range r.failed {
		if now.Sub(at) > failedFor {
			delete(r.failed, id)
		}
	}
	// Games with a channel that hasn't just failed.
	usable := make([]Rated, 0, len(rated))
	for _, g := range rated {
		var chans []int64
		for _, c := range g.Channels {
			if _, bad := r.failed[c]; !bad {
				chans = append(chans, c)
			}
		}
		if len(chans) > 0 {
			g.Channels = chans
			usable = append(usable, g)
		}
	}
	if r.lock != 0 {
		found := false
		for _, g := range rated {
			found = found || g.EventID == r.lock
		}
		if !found { // the locked game ended
			r.lock = 0
			delete(s.locks, channelID)
		}
	}
	pick := decide(usable, r.cur, r.lock, time.Duration(cfg.MinDwellSeconds)*time.Second, now)
	r.rated, r.checked = rated, now
	if pick == 0 {
		// Nothing to show: keep what plays (a game going final stays on
		// until its channel ends).
		return nil
	}
	if pick != r.cur.EventID {
		r.cur = choice{EventID: pick, Since: now}
	}
	for _, g := range usable {
		if g.EventID != pick {
			continue
		}
		// Stay on the same feed while it still carries the game.
		target := g.Channels[0]
		for _, c := range g.Channels {
			if c == r.target {
				target = c
			}
		}
		if target != r.target && s.opt.Events != nil && r.target != 0 {
			s.opt.Events.Publish(events.Event{Type: "redzone.cut", Message: cfg.Name + ": cut to " + g.Name,
				Data: map[string]any{"channel_id": channelID, "channel": cfg.Name, "event_id": g.EventID, "game": g.Name,
					"score": g.Score}})
		}
		r.target = target
	}
	return nil
}

// Rate lists a RedZone channel's games in progress, most exciting first.
func (s *Service) Rate(ctx context.Context, cfg Config) ([]Rated, error) {
	now := s.opt.Now()
	games, err := s.candidates(ctx, cfg, now)
	if err != nil {
		return nil, err
	}
	states := map[int64]map[string]sports.GameState{}
	out := make([]Rated, 0, len(games))
	for _, cg := range games {
		g := cg.Game
		if s.opt.States != nil {
			st, ok := states[g.LeagueID]
			if !ok {
				st, err = s.opt.States.GameStates(ctx, g.LeagueID)
				if err != nil {
					s.log.Debug("redzone: game states failed", "league_id", g.LeagueID, "err", err)
				}
				states[g.LeagueID] = st
			}
			if gs, ok := st[cg.extID]; ok {
				gs := gs
				g.State = &gs
				g.Status = gs.Status
			}
		}
		switch g.Status {
		case sports.StatusFinal, sports.StatusPostponed, sports.StatusCanceled:
			continue
		case sports.StatusScheduled:
			// The schedule hasn't caught up: on between its start and its
			// typical end.
			if g.State == nil && now.After(g.Start.Add(g.Typical)) {
				continue
			}
		}
		out = append(out, Rate(g, now))
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Followed != b.Followed {
			return a.Followed
		}
		if !a.Start.Equal(b.Start) {
			return a.Start.Before(b.Start)
		}
		return a.EventID < b.EventID
	})
	return out, nil
}

type candidate struct {
	Game
	extID string
}

// candidates are games of the channel's leagues that started within 12
// hours and aren't over by the schedule, with the event channels that
// carry them.
func (s *Service) candidates(ctx context.Context, cfg Config, now time.Time) ([]candidate, error) {
	q := `SELECT e.id, e.league_id, e.ext_id, e.name, e.start_at, e.status, e.home_score, e.away_score, l.sport, l.source_key,
		COALESCE(NULLIF(l.abbreviation, ''), l.name),
		(EXISTS (SELECT 1 FROM user_followed_teams f WHERE f.team_id = e.home_team_id OR f.team_id = e.away_team_id)
		 OR EXISTS (SELECT 1 FROM user_followed_leagues fl WHERE fl.league_id = e.league_id))
		FROM sports_events e JOIN sports_leagues l ON l.id = e.league_id
		WHERE e.removed_at IS NULL AND l.enabled = ? AND l.kind = ? AND e.status IN (?, ?) AND e.start_at <= ? AND e.start_at >= ?`
	args := []any{true, sports.KindTeam, sports.StatusScheduled, sports.StatusLive, now.UTC(), now.Add(-12 * time.Hour).UTC()}
	if len(cfg.LeagueIDs) > 0 {
		ph, a := placeholders(cfg.LeagueIDs)
		//nolint:gosec // G202: only "?" placeholders are joined in
		q += ` AND e.league_id IN (SELECT id FROM sports_leagues WHERE LOWER(name) IN
			(SELECT LOWER(name) FROM sports_leagues WHERE id IN (` + ph + `)))`
		args = append(args, a...)
	}
	rows, err := s.opt.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var (
		out []candidate
		ids []int64
	)
	for rows.Next() {
		var (
			c          candidate
			home, away string
		)
		if err := rows.Scan(&c.EventID, &c.LeagueID, &c.extID, &c.Name, &c.Start, &c.Status, &home, &away, &c.Sport,
			&c.SourceKey, &c.League, &c.Followed); err != nil {
			_ = rows.Close()
			return nil, err
		}
		c.HomeScore, c.AwayScore = atoi(home), atoi(away)
		c.Typical = sports.TypicalLength(sports.KindTeam, c.Sport, sports.SessionNone)
		if cfg.FollowedOnly && !c.Followed {
			continue
		}
		out = append(out, c)
		ids = append(ids, c.EventID)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	ph, a := placeholders(ids)
	//nolint:gosec // G202: only "?" placeholders are joined in
	cq := `SELECT ca.event_id, ca.channel_id FROM channel_auto ca JOIN channels c ON c.id = ca.channel_id
		WHERE ca.event_id IN (` + ph + `) AND c.enabled = ?
		AND EXISTS (SELECT 1 FROM channel_streams cs JOIN streams st ON st.id = cs.stream_id JOIN providers p ON p.id = st.provider_id
			LEFT JOIN stream_slate ss ON ss.stream_id = st.id
			WHERE cs.channel_id = c.id AND st.removed_at IS NULL AND p.enabled = ?
			AND (ss.waiting_until IS NULL OR ss.waiting_until <= ?))`
	// A channel whose every stream shows the provider's waiting screen
	// (package slate) has nothing to look in on yet.
	cargs := append(append([]any{}, a...), true, true, now.UTC())
	if len(cfg.SourceIDs) > 0 {
		sph, sa := placeholders(cfg.SourceIDs)
		cq += ` AND ca.source_id IN (` + sph + `)`
		cargs = append(cargs, sa...)
	}
	cq += ` ORDER BY ca.event_id, CASE WHEN ca.feed = '' THEN 0 ELSE 1 END, CASE WHEN c.number IS NULL THEN 1 ELSE 0 END, c.number, c.id`
	//nolint:gosec // G202: only "?" placeholders are joined in
	crows, err := s.opt.DB.QueryContext(ctx, cq, cargs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = crows.Close() }()
	chans := map[int64][]int64{}
	for crows.Next() {
		var ev, ch int64
		if err := crows.Scan(&ev, &ch); err != nil {
			return nil, err
		}
		chans[ev] = append(chans[ev], ch)
	}
	if err := crows.Err(); err != nil {
		return nil, err
	}
	kept := out[:0]
	for _, c := range out {
		if len(chans[c.EventID]) > 0 {
			c.Channels = chans[c.EventID]
			kept = append(kept, c)
		}
	}
	return kept, nil
}

func atoi(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return -1
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// Status is a RedZone channel with what it shows now.
type Status struct {
	Config
	// Playing is true while someone watches it (its relay runs).
	Playing bool `json:"playing"`
	// OnAir is the game on screen (0: none), since when, and its channel.
	OnAirEventID   int64      `json:"on_air_event_id"`
	OnAirChannelID int64      `json:"on_air_channel_id"`
	OnAirSince     *time.Time `json:"on_air_since"`
	LockedEventID  int64      `json:"locked_event_id"`
	Cuts           int        `json:"cuts"`
	// Games are its games in progress, most exciting first.
	Games []RatedGame `json:"games"`
}

// RatedGame is a game as the API shows it.
type RatedGame struct {
	EventID   int64     `json:"event_id"`
	Name      string    `json:"name"`
	League    string    `json:"league"`
	StartAt   time.Time `json:"start_at"`
	Score     float64   `json:"score"`
	Clock     string    `json:"clock"`
	Break     bool      `json:"break"`
	Moment    bool      `json:"moment"`
	Reasons   []Reason  `json:"reasons"`
	Followed  bool      `json:"followed"`
	ChannelID int64     `json:"channel_id"`
}

// Statuses lists every RedZone channel with its games.
func (s *Service) Statuses(ctx context.Context) ([]Status, error) {
	cfgs, err := s.opt.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(cfgs))
	for _, c := range cfgs {
		st, err := s.status(ctx, c)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// StatusOf returns one RedZone channel with its games.
func (s *Service) StatusOf(ctx context.Context, channelID int64) (Status, error) {
	c, err := s.opt.Store.Get(ctx, channelID)
	if err != nil {
		return Status{}, err
	}
	return s.status(ctx, c)
}

func (s *Service) status(ctx context.Context, c Config) (Status, error) {
	st := Status{Config: c, Games: []RatedGame{}}
	s.mu.Lock()
	st.LockedEventID = s.locks[c.ChannelID]
	r := s.runs[c.ChannelID]
	var rated []Rated
	if r != nil {
		st.Playing, st.Cuts = true, r.cuts
		st.OnAirChannelID = r.onAir
		if r.onAir != 0 {
			st.OnAirEventID = r.cur.EventID
			since := r.cur.Since.UTC()
			st.OnAirSince = &since
		}
		if s.opt.Now().Sub(r.checked) < time.Minute {
			rated = r.rated
		}
	}
	s.mu.Unlock()
	if rated == nil {
		var err error
		if rated, err = s.Rate(ctx, c); err != nil {
			return st, err
		}
	}
	for _, g := range rated {
		rg := RatedGame{EventID: g.EventID, Name: g.Name, League: g.League, StartAt: g.Start, Score: g.Score, Clock: g.Clock,
			Break: g.Break, Moment: g.Moment, Reasons: g.Reasons, Followed: g.Followed}
		if rg.Reasons == nil {
			rg.Reasons = []Reason{}
		}
		if len(g.Channels) > 0 {
			rg.ChannelID = g.Channels[0]
		}
		st.Games = append(st.Games, rg)
	}
	return st, nil
}

// Programmes is a RedZone channel's guide: one programme per stretch of
// games in its leagues ("NFL RedZone: Bears at Lions, …"), and "No games"
// between them.
func (s *Service) Programmes(ctx context.Context, channelID int64, from, to time.Time) ([]epg.Programme, error) {
	c, err := s.opt.Store.Get(ctx, channelID)
	if err != nil {
		return nil, err
	}
	q := `SELECT e.name, e.start_at, e.end_at, l.sport,
		(EXISTS (SELECT 1 FROM user_followed_teams f WHERE f.team_id = e.home_team_id OR f.team_id = e.away_team_id)
		 OR EXISTS (SELECT 1 FROM user_followed_leagues fl WHERE fl.league_id = e.league_id))
		FROM sports_events e JOIN sports_leagues l ON l.id = e.league_id
		WHERE e.removed_at IS NULL AND l.enabled = ? AND l.kind = ? AND e.status NOT IN (?, ?) AND e.time_tbd = ?
		AND e.start_at < ? AND e.start_at >= ?`
	args := []any{true, sports.KindTeam, sports.StatusPostponed, sports.StatusCanceled, false, to.UTC(), from.Add(-6 * time.Hour).UTC()}
	if len(c.LeagueIDs) > 0 {
		ph, a := placeholders(c.LeagueIDs)
		//nolint:gosec // G202: only "?" placeholders are joined in
		q += ` AND e.league_id IN (SELECT id FROM sports_leagues WHERE LOWER(name) IN
			(SELECT LOWER(name) FROM sports_leagues WHERE id IN (` + ph + `)))`
		args = append(args, a...)
	}
	q += ` ORDER BY e.start_at, e.id`
	rows, err := s.opt.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type block struct {
		start, end time.Time
		names      []string
	}
	var blocks []*block
	for rows.Next() {
		var (
			name     string
			start    time.Time
			end      sql.NullTime
			sport    string
			followed bool
		)
		if err := rows.Scan(&name, &start, &end, &sport, &followed); err != nil {
			return nil, err
		}
		if c.FollowedOnly && !followed {
			continue
		}
		stop := start.Add(sports.TypicalLength(sports.KindTeam, sport, sports.SessionNone))
		if end.Valid && end.Time.After(start) {
			stop = end.Time
		}
		if !stop.After(from) {
			continue
		}
		if n := len(blocks); n > 0 && !start.After(blocks[n-1].end) {
			b := blocks[n-1]
			if stop.After(b.end) {
				b.end = stop
			}
			b.names = append(b.names, name)
			continue
		}
		blocks = append(blocks, &block{start: start, end: stop, names: []string{name}})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []epg.Programme
	idle := func(a, b time.Time) {
		if b.Sub(a) >= time.Minute {
			out = append(out, epg.Programme{Start: a, Stop: b, Title: c.Name, SubTitle: "No games on",
				Description: "This channel shows the most exciting game in progress. Nothing is on right now.", Dummy: true})
		}
	}
	cursor := from
	for _, b := range blocks {
		start, end := b.start, b.end
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if !end.After(start) {
			continue
		}
		idle(cursor, start)
		names := b.names
		more := ""
		if len(names) > 12 {
			more = " and more"
			names = names[:12]
		}
		out = append(out, epg.Programme{Start: start, Stop: end, Title: c.Name, SubTitle: "Live look-ins",
			Description: "Cuts to whichever game is most exciting: " + strings.Join(names, ", ") + more + ".",
			Categories:  []string{"Sports", "Sports event"}, Live: true})
		cursor = end
	}
	idle(cursor, to)
	return out, nil
}

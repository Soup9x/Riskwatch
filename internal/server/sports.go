package server

import (
	"net/http"
	"time"

	"github.com/Soup9x/Riskwatch/internal/sports"
)

// requireSports answers 503 when the sports service is not wired.
func (s *server) requireSports(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.sports == nil {
			notConfigured(w, "sports data")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) withLeagueRefreshing(l sports.League) sports.League {
	l.Refreshing = s.sports.IsRefreshing(l.ID)
	return l
}

func (s *server) handleListLeagues(w http.ResponseWriter, r *http.Request) {
	list, err := s.sports.Store.ListLeagues(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	for i := range list {
		list[i] = s.withLeagueRefreshing(list[i])
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateLeague(w http.ResponseWriter, r *http.Request) {
	var in sports.LeagueInput
	if !decodeJSON(w, r, &in) {
		return
	}
	l, err := s.sports.Store.CreateLeague(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if l.Enabled {
		if err := s.sports.StartRefresh(l.ID, false); err == nil {
			l.Refreshing = true
		}
	}
	writeJSON(w, http.StatusCreated, l)
}

func (s *server) handleGetLeague(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	l, err := s.sports.Store.GetLeague(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withLeagueRefreshing(l))
}

func (s *server) handleUpdateLeague(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in sports.LeagueInput
	if !decodeJSON(w, r, &in) {
		return
	}
	l, err := s.sports.Store.UpdateLeague(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withLeagueRefreshing(l))
}

func (s *server) handleDeleteLeague(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.sports.Store.DeleteLeague(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleRefreshLeague(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.sports.StartRefresh(id, queryBool(r, "force")); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

func (s *server) handleListLeagueRefreshes(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.sports.Store.ListRefreshes(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleSportsCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, sports.Catalog)
}

func (s *server) handleSearchTSDBLeagues(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sports.SearchTheSportsDBLeagues(r.Context(), r.URL.Query().Get("q")))
}

// queryTime parses an RFC 3339 query parameter, or returns def.
func queryTime(r *http.Request, key string, def time.Time) (time.Time, bool) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def, true
	}
	t, err := time.Parse(time.RFC3339, v)
	return t, err == nil
}

func (s *server) handleListSportsEvents(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	from, ok1 := queryTime(r, "from", now.Add(-12*time.Hour))
	to, ok2 := queryTime(r, "to", now.Add(7*24*time.Hour))
	if !ok1 || !ok2 {
		writeError(w, http.StatusBadRequest, "invalid", "from and to must be RFC 3339 times, e.g. 2026-12-15T00:00:00Z")
		return
	}
	if !to.After(from) || to.Sub(from) > 62*24*time.Hour {
		writeError(w, http.StatusBadRequest, "invalid", "to must be after from, at most 62 days later")
		return
	}
	q := r.URL.Query()
	f := sports.EventFilter{From: from, To: to,
		LeagueID: queryInt64(r, "league_id"), TeamID: queryInt64(r, "team_id"), Query: q.Get("q"),
		Status: q.Get("status"), IncludeRemoved: queryBool(r, "include_removed"), MeetingOf: queryInt64(r, "meeting_of"),
		Limit: queryInt(r, "limit"), Offset: queryInt(r, "offset")}
	if queryBool(r, "followed") {
		p, _ := principalFrom(r.Context())
		f.FollowedBy = p.User.ID
	}
	list, total, err := s.sports.Store.ListEvents(r.Context(), f)
	if err == nil {
		err = s.sports.Store.WhereToWatch(r.Context(), list, queryBool(r, "watch"))
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page[sports.Event]{Items: list, Total: total})
}

// handleGetMySports returns the caller's followed teams and leagues and
// spoiler-free setting.
func (s *server) handleGetMySports(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	f, err := s.sports.Store.GetFollows(r.Context(), p.User.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *server) handleUpdateMySports(w http.ResponseWriter, r *http.Request) {
	var in sports.FollowsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Reminders != nil && in.Reminders.Destinations != nil {
		if err := s.checkReminderDests(r, *in.Reminders.Destinations); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
	}
	p, _ := principalFrom(r.Context())
	f, err := s.sports.Store.UpdateFollows(r.Context(), p.User.ID, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// Calendar feed window.
const (
	icalPast   = 7 * 24 * time.Hour
	icalFuture = 60 * 24 * time.Hour
)

// handleSportsICal is a calendar feed of games and sessions for calendar
// apps, authenticated by the output token like playlists. By default it
// lists what the user follows (everything when they follow nothing);
// ?scope=all lists every league, ?league_id= one league. Spoiler-free
// users get no results in it.
func (s *server) handleSportsICal(w http.ResponseWriter, r *http.Request) {
	if s.sports == nil {
		http.Error(w, "sports data is not configured", http.StatusServiceUnavailable)
		return
	}
	u := outputUser(r.Context())
	ctx := r.Context()
	now := s.now()
	f := sports.EventFilter{From: now.Add(-icalPast), To: now.Add(icalFuture), LeagueID: queryInt64(r, "league_id"),
		Limit: sports.MaxEventLimit}
	name := "Riskwatch sports"
	if r.URL.Query().Get("scope") != "all" && f.LeagueID == 0 {
		follows, err := s.sports.Store.GetFollows(ctx, u.ID)
		if err != nil {
			s.log.Error("ical follows", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if len(follows.Teams)+len(follows.Leagues) > 0 {
			f.FollowedBy, name = u.ID, "Riskwatch: my teams"
		}
	}
	spoilerFree, err := s.sports.Store.SpoilerFree(ctx, u.ID)
	var list []sports.Event
	if err == nil {
		list, _, err = s.sports.Store.ListEvents(ctx, f)
	}
	if err == nil {
		err = s.sports.Store.WhereToWatch(ctx, list, false)
	}
	if err != nil {
		s.log.Error("ical", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="riskwatch-sports.ics"`)
	_ = sports.WriteICal(w, list, sports.ICalOptions{Name: name, SpoilerFree: spoilerFree, Now: now})
}

func (s *server) handleGetSportsEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	e, err := s.sports.Store.GetEvent(r.Context(), id)
	if err == nil {
		list := []sports.Event{e}
		err = s.sports.Store.WhereToWatch(r.Context(), list, true)
		e = list[0]
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *server) handleListSportsTeams(w http.ResponseWriter, r *http.Request) {
	list, err := s.sports.Store.ListTeams(r.Context(), queryInt64(r, "league_id"), r.URL.Query().Get("q"),
		queryInt(r, "limit"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// maxParseNames bounds one parse request.
const maxParseNames = 500

type parseRequest struct {
	Names    []string `json:"names"`
	TimeZone string   `json:"time_zone"`
	LeagueID int64    `json:"league_id"`
}

// handleParseNames shows what Riskwatch reads from stream names: either the
// names given, or the streams a provider league reads.
func (s *server) handleParseNames(w http.ResponseWriter, r *http.Request) {
	var in parseRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.LeagueID > 0 {
		l, err := s.sports.Store.GetLeague(r.Context(), in.LeagueID)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		d, _ := s.sports.Providers[sports.SourceProvider].(*sports.Derived)
		if d == nil {
			notConfigured(w, "provider schedules")
			return
		}
		list, err := d.PreviewLeague(r.Context(), l, maxParseNames)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
		return
	}
	if len(in.Names) == 0 || len(in.Names) > maxParseNames {
		writeError(w, http.StatusBadRequest, "invalid", "give 1-500 names, or a provider league_id")
		return
	}
	if in.TimeZone == "" {
		in.TimeZone = sports.DefaultTimeZone
	}
	list, err := sports.PreviewNames(in.Names, in.TimeZone, s.now())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

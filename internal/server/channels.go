package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

func (s *server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	f := channels.Filter{
		GroupID:   queryInt64(r, "group_id"),
		Ungrouped: queryBool(r, "ungrouped"),
		Query:     r.URL.Query().Get("q"),
		Limit:     queryInt(r, "limit"),
		Offset:    queryInt(r, "offset"),
	}
	for _, v := range r.URL.Query()["state"] {
		for part := range strings.SplitSeq(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				f.States = append(f.States, part)
			}
		}
	}
	items, total, err := s.channels.List(r.Context(), f)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	resp := channelPage{Items: items, Total: total}
	if queryBool(r, "counts") {
		c, err := s.channels.CountStates(r.Context(), f)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		resp.States = &c
	}
	writeJSON(w, http.StatusOK, resp)
}

// channelPage is a page of channels, with per-state counts when asked.
type channelPage struct {
	Items  []channels.Channel    `json:"items"`
	Total  int                   `json:"total"`
	States *channels.StateCounts `json:"states,omitempty"`
}

func (s *server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	var in channels.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := s.channels.Create(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *server) handleGetChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	c, err := s.channels.Get(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in channels.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := s.channels.Update(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.channels.Delete(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleSetChannelStreams(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		StreamIDs []int64 `json:"stream_ids"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.StreamIDs == nil {
		body.StreamIDs = []int64{}
	}
	c, err := s.channels.SetStreams(r.Context(), id, body.StreamIDs)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *server) handleBulkChannels(w http.ResponseWriter, r *http.Request) {
	var b channels.BulkAction
	if !decodeJSON(w, r, &b) {
		return
	}
	res, err := s.channels.Bulk(r.Context(), b)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	list, err := s.channels.ListGroups(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in channels.GroupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	g, err := s.channels.CreateGroup(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in channels.GroupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	g, err := s.channels.UpdateGroup(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.channels.DeleteGroup(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleListRules(w http.ResponseWriter, r *http.Request) {
	list, err := s.channels.ListRules(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// applyAndGetRule runs all rules after a rule change and returns the rule
// with its updated channel count.
func (s *server) applyAndGetRule(w http.ResponseWriter, r *http.Request, id int64, status int) {
	if _, err := s.channels.ApplyRules(r.Context()); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	rule, err := s.channels.GetRule(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, status, rule)
}

func (s *server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	var in channels.RuleInput
	if !decodeJSON(w, r, &in) {
		return
	}
	rule, err := s.channels.CreateRule(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.applyAndGetRule(w, r, rule.ID, http.StatusCreated)
}

func (s *server) handleGetRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rule, err := s.channels.GetRule(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *server) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in channels.RuleInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if _, err := s.channels.UpdateRule(r.Context(), id, in); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.applyAndGetRule(w, r, id, http.StatusOK)
}

func (s *server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.channels.DeleteRule(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handlePreviewRule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		channels.RuleInput
		RuleID int64 `json:"rule_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	p, err := s.channels.PreviewRule(r.Context(), body.RuleID, body.RuleInput)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleApplyRules(w http.ResponseWriter, r *http.Request) {
	res, err := s.channels.ApplyRules(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type searchResponse struct {
	Query         string             `json:"query"`
	Channels      []channels.Channel `json:"channels"`
	ChannelsTotal int                `json:"channels_total"`
	Streams       []providers.Stream `json:"streams"`
	StreamsTotal  int                `json:"streams_total"`
	Events        []sports.Event     `json:"events"`
	EventsTotal   int                `json:"events_total"`
}

// handleSearch searches channels and provider streams at once. Every word of
// q must match, in any order, so "raptors hornets" finds
// "NBA 01: Raptors vs Hornets 7:00 PM ET".
func (s *server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit := queryInt(r, "limit")
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	resp := searchResponse{Query: q, Channels: []channels.Channel{}, Streams: []providers.Stream{},
		Events: []sports.Event{}}
	if q == "" {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	var err error
	resp.Channels, resp.ChannelsTotal, err = s.channels.List(r.Context(), channels.Filter{Query: q, Limit: limit})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	resp.Streams, resp.StreamsTotal, err = s.providers.Store.ListStreams(r.Context(), providers.StreamFilter{Query: q, Limit: limit})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if s.sports != nil {
		// Sports-aware: games and sessions from a few days back to a month
		// ahead, live and upcoming first, with where to watch.
		now := s.now()
		resp.Events, resp.EventsTotal, err = s.sports.Store.ListEvents(r.Context(), sports.EventFilter{
			From: now.Add(-3 * 24 * time.Hour), To: now.Add(30 * 24 * time.Hour), Query: q, Order: "relevance",
			Now: now, Limit: min(limit, 20)})
		if err == nil {
			err = s.sports.Store.WhereToWatch(r.Context(), resp.Events, false)
		}
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

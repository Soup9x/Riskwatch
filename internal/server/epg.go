package server

import (
	"net/http"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
)

// maxGuideUpload bounds an uploaded XMLTV file (gzip is accepted too).
const maxGuideUpload = 1 << 30

func (s *server) withGuideRefreshing(src epg.Source) epg.Source {
	src.Refreshing = s.epg.IsRefreshing(src.ID)
	return src
}

func (s *server) handleListGuideSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.epg.Store.ListSources(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	for i := range list {
		list[i] = s.withGuideRefreshing(list[i])
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateGuideSource(w http.ResponseWriter, r *http.Request) {
	var in epg.SourceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	src, err := s.epg.Store.CreateSource(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if src.Kind != epg.KindUpload && src.Enabled {
		if err := s.epg.StartRefresh(src.ID, false); err == nil {
			src.Refreshing = true
		}
	}
	writeJSON(w, http.StatusCreated, src)
}

func (s *server) handleGetGuideSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	src, err := s.epg.Store.GetSource(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withGuideRefreshing(src))
}

func (s *server) handleUpdateGuideSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in epg.SourceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	src, err := s.epg.Store.UpdateSource(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Priority and enabled change which guide channel wins.
	s.epg.MarkDirty()
	writeJSON(w, http.StatusOK, s.withGuideRefreshing(src))
}

func (s *server) handleDeleteGuideSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.epg.Store.DeleteSource(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.epg.MarkDirty()
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleRefreshGuideSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.epg.StartRefresh(id, queryBool(r, "force")); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

func (s *server) handleUploadGuideSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxGuideUpload)
	rec, err := s.epg.Upload(r.Context(), id, body, queryBool(r, "force"))
	if rec.ID != 0 {
		writeJSON(w, http.StatusOK, rec)
		return
	}
	s.writeDomainError(w, r, err)
}

func (s *server) handleListGuideRefreshes(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.epg.Store.Refreshes(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleListGuideChannels(w http.ResponseWriter, r *http.Request) {
	items, total, err := s.epg.Store.ListGuideChannels(r.Context(), epg.GuideChannelFilter{
		SourceID: queryInt64(r, "source_id"),
		Query:    r.URL.Query().Get("q"),
		Limit:    queryInt(r, "limit"),
		Offset:   queryInt(r, "offset"),
	})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page[epg.GuideChannel]{Items: items, Total: total})
}

type mappingPage struct {
	Items   []epg.Mapping      `json:"items"`
	Total   int                `json:"total"`
	Summary epg.MappingSummary `json:"summary"`
}

func (s *server) handleListMappings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items, total, sum, err := s.epg.Store.ListMappings(r.Context(), epg.MappingFilter{
		Status:  q.Get("status"),
		GroupID: queryInt64(r, "group_id"),
		Query:   q.Get("q"),
		Limit:   queryInt(r, "limit"),
		Offset:  queryInt(r, "offset"),
	})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mappingPage{Items: items, Total: total, Summary: sum})
}

func (s *server) handleRunMatch(w http.ResponseWriter, r *http.Request) {
	res, err := s.epg.Match(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleGetGuideSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.epg.Store.Settings(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

func (s *server) handleUpdateGuideSettings(w http.ResponseWriter, r *http.Request) {
	var in epg.SettingsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	set, err := s.epg.Store.UpdateSettings(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if in.MatchThreshold != nil {
		if _, err := s.epg.Match(r.Context()); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, set)
}

func (s *server) handleGetChannelGuide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	m, err := s.epg.Store.GetMapping(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *server) handleSetChannelGuide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in epg.MappingInput
	if !decodeJSON(w, r, &in) {
		return
	}
	m, err := s.epg.Store.SetMapping(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *server) handleChannelGuideSuggestions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.epg.Store.Suggestions(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleGuide(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := epg.GuideFilter{
		Hours:   queryInt(r, "hours"),
		GroupID: queryInt64(r, "group_id"),
		Query:   q.Get("q"),
		Limit:   queryInt(r, "limit"),
		Offset:  queryInt(r, "offset"),
	}
	if v := q.Get("start"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "start must be an RFC 3339 time, e.g. 2026-12-15T18:00:00Z")
			return
		}
		f.Start = t
	}
	g, err := s.epg.Store.Guide(r.Context(), f)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// markGuideDirty re-runs guide matching on the next scheduler tick after any
// change to channels or sync rules (new channels, renames, new streams).
func (s *server) markGuideDirty(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet && s.epg != nil {
			s.epg.MarkDirty()
		}
	})
}

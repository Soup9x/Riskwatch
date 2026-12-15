package server

import (
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/providers"
)

// maxUpload bounds an uploaded M3U playlist.
const maxUpload = 256 << 20

func (s *server) withRefreshing(p providers.Provider) providers.Provider {
	p.Refreshing = s.providers.IsRefreshing(p.ID)
	return p
}

func (s *server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	list, err := s.providers.Store.List(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	for i := range list {
		list[i] = s.withRefreshing(list[i])
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in providers.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := s.providers.Store.Create(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Fetch the new provider's streams right away (uploads wait for a file).
	if p.Kind != providers.KindM3UUpload && p.Enabled {
		if err := s.providers.StartRefresh(p.ID, false); err == nil {
			p.Refreshing = true
		}
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *server) handleGetProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, err := s.providers.Store.Get(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withRefreshing(p))
}

func (s *server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in providers.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := s.providers.Store.Update(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.withRefreshing(p))
}

func (s *server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.providers.Store.Delete(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleRefreshProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.providers.StartRefresh(id, queryBool(r, "force")); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

func (s *server) handleUploadProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxUpload)
	rec, err := s.providers.Upload(r.Context(), id, body, queryBool(r, "force"))
	if rec.ID != 0 {
		// The attempt was recorded; its status says whether it was applied.
		writeJSON(w, http.StatusOK, rec)
		return
	}
	s.writeDomainError(w, r, err)
}

func (s *server) handleListRefreshes(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.providers.Store.Refreshes(r.Context(), id, queryInt(r, "limit"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleProviderGroups(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.providers.Store.Groups(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleListStreams(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := providers.StreamFilter{
		ProviderID:     queryInt64(r, "provider_id"),
		Query:          q.Get("q"),
		Unassigned:     queryBool(r, "unassigned"),
		IncludeRemoved: queryBool(r, "include_removed"),
		Limit:          queryInt(r, "limit"),
		Offset:         queryInt(r, "offset"),
	}
	if q.Has("group") {
		g := q.Get("group")
		f.Group = &g
	}
	items, total, err := s.providers.Store.ListStreams(r.Context(), f)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page[providers.Stream]{Items: items, Total: total})
}

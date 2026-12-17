package server

import (
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/quality"
)

// streamHealthItem is a rated stream with its measured picture.
type streamHealthItem struct {
	health.StreamHealth
	Quality *quality.Info `json:"quality"`
}

// handleListStreamHealth lists streams with a playback history, worst first.
func (s *server) handleListStreamHealth(w http.ResponseWriter, r *http.Request) {
	if s.health == nil {
		notConfigured(w, "stream health")
		return
	}
	sort := r.URL.Query().Get("sort")
	if sort != "" && sort != "worst" && sort != "best" {
		writeError(w, http.StatusBadRequest, "invalid_sort", "sort must be worst or best")
		return
	}
	items, total, err := s.health.List(r.Context(), health.Filter{ProviderID: queryInt64(r, "provider_id"), Sort: sort,
		Limit: queryIntDefault(r, "limit", 100), Offset: queryInt(r, "offset")})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	out := make([]streamHealthItem, len(items))
	ids := make([]int64, len(items))
	for i, it := range items {
		out[i].StreamHealth, ids[i] = it, it.StreamID
	}
	if s.pictures != nil && len(ids) > 0 {
		pics, err := s.pictures.Get(r.Context(), ids)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		for i := range out {
			if in, ok := pics[out[i].StreamID]; ok {
				out[i].Quality = &in
			}
		}
	}
	writeJSON(w, http.StatusOK, page[streamHealthItem]{Items: out, Total: total})
}

// handleResetStreamHealth forgets a stream's history.
func (s *server) handleResetStreamHealth(w http.ResponseWriter, r *http.Request) {
	if s.health == nil {
		notConfigured(w, "stream health")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.health.Reset(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package server

import (
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/health"
)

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
	writeJSON(w, http.StatusOK, page[health.StreamHealth]{Items: items, Total: total})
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

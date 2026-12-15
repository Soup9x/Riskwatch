package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/notify"
)

// requireNotify answers 503 when notifications are not wired.
func (s *server) requireNotify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.notify == nil {
			notConfigured(w, "notifications")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) routesNotify(r chi.Router) {
	r.Get("/notifications/topics", s.handleListNotifyTopics)
	r.Get("/notifications/destinations", s.handleListNotifyDests)
	r.Post("/notifications/destinations", s.handleCreateNotifyDest)
	r.Get("/notifications/destinations/{id}", s.handleGetNotifyDest)
	r.Patch("/notifications/destinations/{id}", s.handleUpdateNotifyDest)
	r.Delete("/notifications/destinations/{id}", s.handleDeleteNotifyDest)
	r.Post("/notifications/destinations/{id}/test", s.handleTestNotifyDest)
}

func (s *server) handleListNotifyTopics(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, notify.Topics())
}

func (s *server) handleListNotifyDests(w http.ResponseWriter, r *http.Request) {
	list, err := s.notify.Store.List(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateNotifyDest(w http.ResponseWriter, r *http.Request) {
	var in notify.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	d, err := s.notify.Store.Create(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (s *server) handleGetNotifyDest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := s.notify.Store.Get(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *server) handleUpdateNotifyDest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in notify.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	d, err := s.notify.Store.Update(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *server) handleDeleteNotifyDest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.notify.Store.Delete(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleTestNotifyDest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	if err := s.notify.Test(r.Context(), id, p.User.Username); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

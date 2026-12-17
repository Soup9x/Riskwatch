package server

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/notify"
	"github.com/Soup9x/Riskwatch/internal/sports"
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
	s.routesDests(r, "/notifications/destinations", s.sharedDests)
}

// routesMyNotify are the caller's own destinations (any role) for personal
// topics such as game reminders, and the shared ones they may choose.
func (s *server) routesMyNotify(r chi.Router) {
	s.routesDests(r, "/me/notifications/destinations", s.myDests)
	r.Get("/me/notifications/shared", s.handleListOfferedDests)
	r.Get("/notifications/push-key", s.handlePushKey)
}

// PushKey is the key browsers subscribe to Web Push with.
type PushKey struct {
	// PublicKey is the VAPID application server key (base64url), or "" when
	// push is off because RISKWATCH_SECRET_KEY isn't set.
	PublicKey string `json:"public_key"`
}

func (s *server) handlePushKey(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, PushKey{PublicKey: s.notify.PushKey()})
}

func (s *server) sharedDests(*http.Request) *notify.Store { return s.notify.Store }

func (s *server) myDests(r *http.Request) *notify.Store {
	p, _ := principalFrom(r.Context())
	return s.notify.Store.Owned(p.User.ID)
}

// routesDests registers destination CRUD and test under prefix for the
// store store(r) picks (shared, or the caller's own).
func (s *server) routesDests(r chi.Router, prefix string, store func(*http.Request) *notify.Store) {
	r.Get(prefix, func(w http.ResponseWriter, r *http.Request) {
		list, err := store(r).List(r.Context())
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})
	r.Post(prefix, func(w http.ResponseWriter, r *http.Request) {
		var in notify.Input
		if !decodeJSON(w, r, &in) {
			return
		}
		d, err := store(r).Create(r.Context(), in)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, d)
	})
	r.Get(prefix+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		d, err := store(r).Get(r.Context(), id)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	})
	r.Patch(prefix+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var in notify.Input
		if !decodeJSON(w, r, &in) {
			return
		}
		d, err := store(r).Update(r.Context(), id, in)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	})
	r.Delete(prefix+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := store(r).Delete(r.Context(), id); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r.Post(prefix+"/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		p, _ := principalFrom(r.Context())
		if err := s.notify.TestIn(r.Context(), store(r), id, p.User.Username); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
	})
}

func (s *server) handleListNotifyTopics(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, notify.Topics())
}

// handleListOfferedDests lists the shared destinations an admin opened to
// game reminders (names and kinds only).
func (s *server) handleListOfferedDests(w http.ResponseWriter, r *http.Request) {
	list, err := s.notify.Store.Offering(r.Context(), notify.SportsReminder)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// checkReminderDests reports an invalid choice of shared destinations for
// game reminders.
func (s *server) checkReminderDests(r *http.Request, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if s.notify == nil {
		return &sports.ValidationError{Msg: "notifications are not configured"}
	}
	offered, err := s.notify.Store.Offering(r.Context(), notify.SportsReminder)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !slices.ContainsFunc(offered, func(o notify.Offered) bool { return o.ID == id }) {
			return &sports.ValidationError{Msg: fmt.Sprintf("destination %d does not take game reminders", id)}
		}
	}
	return nil
}

package server

import (
	"context"
	"net/http"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/redzone"
)

func (s *server) requireRedZone(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.redzone == nil {
			notConfigured(w, "RedZone channels")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// redzonePage lists RedZone channels with their games.
type redzonePage struct {
	Items []redzone.Status `json:"items"`
}

func (s *server) handleListRedZone(w http.ResponseWriter, r *http.Request) {
	items, err := s.redzone.Statuses(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, redzonePage{Items: items})
}

func (s *server) handleGetRedZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	st, err := s.redzone.StatusOf(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) handleCreateRedZone(w http.ResponseWriter, r *http.Request) {
	var in redzone.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	cfg, err := s.redzone.Store().Create(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	st, err := s.redzone.StatusOf(r.Context(), cfg.ChannelID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

func (s *server) handleUpdateRedZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in redzone.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	if _, err := s.redzone.Store().Update(r.Context(), id, in); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	st, err := s.redzone.StatusOf(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) handleDeleteRedZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.redzone.Store().Delete(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// redzoneLock keeps a RedZone channel on one game.
type redzoneLock struct {
	EventID int64 `json:"event_id"`
}

func (s *server) handleLockRedZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in redzoneLock
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.EventID < 1 {
		writeError(w, http.StatusBadRequest, "invalid", "event_id is required")
		return
	}
	s.setRedZoneLock(w, r, id, in.EventID)
}

func (s *server) handleUnlockRedZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.setRedZoneLock(w, r, id, 0)
}

func (s *server) setRedZoneLock(w http.ResponseWriter, r *http.Request, id, eventID int64) {
	if err := s.redzone.Lock(r.Context(), id, eventID); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	st, err := s.redzone.StatusOf(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// guideExport is the guide of channels for outputs: the matched guide, with
// RedZone channels' own programmes.
func (s *server) guideExport(ctx context.Context, ids []int64, from, to time.Time, fn func(epg.ExportChannel) error) error {
	var rz map[int64]bool
	if s.redzone != nil {
		var err error
		if rz, err = s.redzone.Store().Channels(ctx); err != nil {
			return err
		}
	}
	return s.epg.Store.Export(ctx, ids, from, to, func(ec epg.ExportChannel) error {
		if rz[ec.ChannelID] {
			progs, err := s.redzone.Programmes(ctx, ec.ChannelID, from, to)
			if err != nil {
				return err
			}
			ec.Effective, ec.Programmes = "redzone", progs
		}
		return fn(ec)
	})
}

package server

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/updater"
	"github.com/Soup9x/Riskwatch/internal/version"
)

// updateStatusResponse is the Updates page: the running build plus what the
// host updater reports.
type updateStatusResponse struct {
	updater.Status
	Running version.Info `json:"running"`
}

func (s *server) updaterOrDisabled() *updater.Service {
	if s.updater == nil {
		return updater.New("", nil)
	}
	return s.updater
}

func (s *server) handleUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, updateStatusResponse{Status: s.updaterOrDisabled().Status(), Running: version.Get()})
}

func (s *server) handleStartUpdate(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id, err := s.updaterOrDisabled().RequestUpdate(p.User.Username)
	if !s.updateRequestError(w, err) {
		return
	}
	s.log.Info("update requested from the web UI", "id", id, "by", p.User.Username)
	if s.events != nil {
		s.events.Publish(events.Event{Type: events.UpdateRequested, Message: fmt.Sprintf("%s started an update", p.User.Username),
			Data: map[string]any{"id": id, "by": p.User.Username}})
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

// handleCheckUpdate asks GitHub now (and nudges the host updater to fetch,
// when it is installed), then answers with the new status.
func (s *server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	u := s.updaterOrDisabled()
	if _, err := u.CheckNow(r.Context()); err != nil {
		if !u.Status().Available {
			writeError(w, http.StatusServiceUnavailable, "updater_unavailable", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, updateStatusResponse{Status: u.Status(), Running: version.Get()})
}

func (s *server) handleUpdateHistory(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updaterOrDisabled().History(r.Context()))
}

// updateRequestError writes the error response for err and reports whether
// the handler may continue.
func (s *server) updateRequestError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, updater.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "updater_unavailable", s.updaterOrDisabled().Status().Problem)
	case errors.Is(err, updater.ErrBusy):
		writeError(w, http.StatusConflict, "update_running", err.Error())
	default:
		s.log.Error("update request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not reach the host updater")
	}
	return false
}

func (s *server) handleUpdateLog(w http.ResponseWriter, r *http.Request) {
	chunk, err := s.updaterOrDisabled().Log(queryInt64(r, "offset"))
	if errors.Is(err, updater.ErrUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "updater_unavailable", "updates from the web UI are not set up")
		return
	}
	if err != nil {
		s.log.Error("read update log", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the update log")
		return
	}
	writeJSON(w, http.StatusOK, chunk)
}

package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/api"
	"github.com/Soup9x/Riskwatch/internal/version"
)

type healthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

type systemInfoResponse struct {
	version.Info
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds int64     `json:"uptime_seconds"`
}

// handleLiveness reports that the process is up. It does no I/O so it stays
// cheap for container health checks.
func (s *server) handleLiveness(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleHealth checks dependencies (currently the database).
func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := healthResponse{Status: "ok", Checks: map[string]string{"database": "ok"}}
	status := http.StatusOK

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.db == nil {
		resp.Checks["database"] = "not configured"
		resp.Status, status = "unavailable", http.StatusServiceUnavailable
	} else if err := s.db.PingContext(ctx); err != nil {
		s.log.Warn("health: database ping failed", "err", err)
		resp.Checks["database"] = "unreachable"
		resp.Status, status = "unavailable", http.StatusServiceUnavailable
	}
	writeJSON(w, status, resp)
}

func (s *server) handleSystemInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, systemInfoResponse{
		Info:          version.Get(),
		StartedAt:     s.started.UTC(),
		UptimeSeconds: int64(s.now().Sub(s.started).Seconds()),
	})
}

// handleOpenAPI serves the API description for the in-app API docs page and
// for API clients.
func (s *server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, ".yaml") {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(api.YAML())
		return
	}
	b, err := api.JSON()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "the API description could not be read")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

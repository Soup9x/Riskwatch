// Package server wires the HTTP router: health checks, the /api/v1 REST API
// and the embedded single-page web UI.
package server

import (
	"database/sql"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Options are the dependencies of the HTTP server.
type Options struct {
	Logger *slog.Logger
	DB     *sql.DB
	// UI is the built frontend (index.html at its root). May be empty.
	UI fs.FS
	// Now is overridable for tests.
	Now func() time.Time
}

type server struct {
	log     *slog.Logger
	db      *sql.DB
	started time.Time
	now     func() time.Time
}

// New returns the root handler.
func New(opts Options) http.Handler {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &server{log: opts.Logger, db: opts.DB, started: now(), now: now}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestLogger(opts.Logger))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/healthz", s.handleLiveness)
	r.Head("/healthz", s.handleLiveness)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.Timeout(30 * time.Second))
		s.routesV1(r)
		r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, "not_found", "no such API endpoint")
		})
		r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		})
	})

	r.NotFound(spaHandler(opts.UI))
	return r
}

// routesV1 registers every /api/v1 route. Keep api/openapi.yaml in sync;
// TestOpenAPIMatchesRoutes enforces it.
func (s *server) routesV1(r chi.Router) {
	r.Get("/health", s.handleHealth)
	r.Get("/system/info", s.handleSystemInfo)
}

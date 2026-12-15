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

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/providers"
)

// Options are the dependencies of the HTTP server.
type Options struct {
	Logger *slog.Logger
	DB     *sql.DB
	// UI is the built frontend (index.html at its root). May be empty.
	UI fs.FS
	// Providers and Channels back the M1 API. Nil disables those routes'
	// handlers (they answer 503), which keeps small tests simple.
	Providers *providers.Service
	Channels  *channels.Store
	// EPG backs the M2 guide API. Nil makes those routes answer 503.
	EPG *epg.Service
	// Now is overridable for tests.
	Now func() time.Time
}

type server struct {
	log       *slog.Logger
	db        *sql.DB
	providers *providers.Service
	channels  *channels.Store
	epg       *epg.Service
	started   time.Time
	now       func() time.Time
}

// New returns the root handler.
func New(opts Options) http.Handler {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &server{log: opts.Logger, db: opts.DB, providers: opts.Providers, channels: opts.Channels, epg: opts.EPG, started: now(), now: now}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestLogger(opts.Logger))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/healthz", s.handleLiveness)
	r.Head("/healthz", s.handleLiveness)

	r.Route("/api/v1", func(r chi.Router) {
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
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(30 * time.Second))
		r.Get("/health", s.handleHealth)
		r.Get("/system/info", s.handleSystemInfo)

		r.Group(func(r chi.Router) {
			r.Use(s.requireCatalog)
			r.Get("/providers", s.handleListProviders)
			r.Post("/providers", s.handleCreateProvider)
			r.Get("/providers/{id}", s.handleGetProvider)
			r.Patch("/providers/{id}", s.handleUpdateProvider)
			r.Delete("/providers/{id}", s.handleDeleteProvider)
			r.Post("/providers/{id}/refresh", s.handleRefreshProvider)
			r.Get("/providers/{id}/refreshes", s.handleListRefreshes)
			r.Get("/providers/{id}/groups", s.handleProviderGroups)
			r.Get("/streams", s.handleListStreams)
			r.Get("/search", s.handleSearch)

			r.Group(func(r chi.Router) {
				r.Use(s.markGuideDirty)
				s.routesChannels(r)
			})
		})

		r.Group(func(r chi.Router) {
			r.Use(s.requireGuide)
			r.Get("/guide", s.handleGuide)
			r.Get("/guide/sources", s.handleListGuideSources)
			r.Post("/guide/sources", s.handleCreateGuideSource)
			r.Get("/guide/sources/{id}", s.handleGetGuideSource)
			r.Patch("/guide/sources/{id}", s.handleUpdateGuideSource)
			r.Delete("/guide/sources/{id}", s.handleDeleteGuideSource)
			r.Post("/guide/sources/{id}/refresh", s.handleRefreshGuideSource)
			r.Get("/guide/sources/{id}/refreshes", s.handleListGuideRefreshes)
			r.Get("/guide/channels", s.handleListGuideChannels)
			r.Get("/guide/mappings", s.handleListMappings)
			r.Post("/guide/match", s.handleRunMatch)
			r.Get("/guide/settings", s.handleGetGuideSettings)
			r.Patch("/guide/settings", s.handleUpdateGuideSettings)
			r.Get("/channels/{id}/guide", s.handleGetChannelGuide)
			r.Put("/channels/{id}/guide", s.handleSetChannelGuide)
			r.Get("/channels/{id}/guide/suggestions", s.handleChannelGuideSuggestions)
		})
	})

	// Playlist and guide uploads can be large and slow to send, so they get
	// a longer timeout than the rest of the API.
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(10 * time.Minute))
		r.With(s.requireCatalog).Post("/providers/{id}/upload", s.handleUploadProvider)
		r.With(s.requireGuide).Post("/guide/sources/{id}/upload", s.handleUploadGuideSource)
	})
}

// routesChannels registers the channel manager routes, which can change what
// the guide matcher sees.
func (s *server) routesChannels(r chi.Router) {
	r.Get("/channels", s.handleListChannels)
	r.Post("/channels", s.handleCreateChannel)
	r.Post("/channels/bulk", s.handleBulkChannels)
	r.Get("/channels/{id}", s.handleGetChannel)
	r.Patch("/channels/{id}", s.handleUpdateChannel)
	r.Delete("/channels/{id}", s.handleDeleteChannel)
	r.Put("/channels/{id}/streams", s.handleSetChannelStreams)

	r.Get("/channel-groups", s.handleListGroups)
	r.Post("/channel-groups", s.handleCreateGroup)
	r.Patch("/channel-groups/{id}", s.handleUpdateGroup)
	r.Delete("/channel-groups/{id}", s.handleDeleteGroup)

	r.Get("/sync-rules", s.handleListRules)
	r.Post("/sync-rules", s.handleCreateRule)
	r.Post("/sync-rules/preview", s.handlePreviewRule)
	r.Post("/sync-rules/apply", s.handleApplyRules)
	r.Get("/sync-rules/{id}", s.handleGetRule)
	r.Patch("/sync-rules/{id}", s.handleUpdateRule)
	r.Delete("/sync-rules/{id}", s.handleDeleteRule)
}

// requireGuide answers 503 when the EPG service is not wired.
func (s *server) requireGuide(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.epg == nil || s.channels == nil {
			notConfigured(w, "the guide")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCatalog answers 503 when the provider and channel services are not
// wired (only in narrow unit tests).
func (s *server) requireCatalog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.providers == nil || s.channels == nil {
			notConfigured(w, "the channel manager")
			return
		}
		next.ServeHTTP(w, r)
	})
}

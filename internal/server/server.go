// Package server wires the HTTP router: health checks, the /api/v1 REST API
// and the embedded single-page web UI.
package server

import (
	"database/sql"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/auto"
	"github.com/Soup9x/Riskwatch/internal/cast"
	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/logos"
	"github.com/Soup9x/Riskwatch/internal/notify"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/quality"
	"github.com/Soup9x/Riskwatch/internal/redzone"
	"github.com/Soup9x/Riskwatch/internal/slate"
	"github.com/Soup9x/Riskwatch/internal/sports"
	"github.com/Soup9x/Riskwatch/internal/stream"
	"github.com/Soup9x/Riskwatch/internal/transcode"
	"github.com/Soup9x/Riskwatch/internal/tvapps"
	"github.com/Soup9x/Riskwatch/internal/updater"
	"github.com/Soup9x/Riskwatch/internal/verify"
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
	// Auth holds users, sessions and API keys (M3). Nil makes every
	// authenticated route answer 503.
	Auth *auth.Store
	// Streams is the stream proxy. Nil makes stream URLs answer 503.
	Streams *stream.Manager
	// Sports keeps league schedules (M4). Nil makes those routes answer 503.
	Sports *sports.Service
	// Auto runs automatic channels (M5). Nil makes those routes answer 503.
	Auto *auto.Service
	// Health holds stream reliability scores. Nil makes /stream-health
	// answer 503.
	Health *health.Store
	// Checks and Checker run wrong-game detection (caption checks). Nil
	// makes /stream-checks answer 503.
	Checks  *verify.Store
	Checker *verify.Checker
	// RedZone runs Auto-RedZone channels. Nil makes /redzone answer 503.
	RedZone *redzone.Service
	// Pictures holds streams' measured pictures (1080p60, ...). Nil leaves
	// them out of the stream health list.
	Pictures *quality.Store
	// Slates learns providers' waiting screens. Nil makes /waiting-screens
	// answer 503.
	Slates *slate.Store
	// Activity keeps the streaming log and spots shared accounts. Nil makes
	// the streaming log answer 503.
	Activity *activity.Store
	// Events receives sign-in and user events and feeds the dashboard.
	Events *events.Bus
	// Notify sends admin notifications (M7). Nil makes its routes answer 503.
	Notify *notify.Service
	// FFmpeg and Transcode describe transcoding presets. A nil Transcode
	// store makes /transcode answer 503 and apps get original streams.
	FFmpeg    transcode.Info
	Transcode *transcode.Store
	// Updater reaches the host updater for updates from the web UI. Nil
	// makes /system/update report that updates are unavailable.
	Updater *updater.Service
	// Logos fetches and caches images for clients. Nil uses a default
	// cache.
	Logos *logos.Cache
	// BaseURL overrides the scheme and host used in output URLs.
	BaseURL string
	// CastURL overrides the scheme and host of cast URLs (what TVs on the
	// local network use); empty falls back to BaseURL, then the request.
	CastURL string
	// EmbedOrigins are the sites that may show /embed/ pages in a frame.
	EmbedOrigins []string
	// CastDevices are the TVs the server casts to itself. Nil uses saved
	// TVs plus mDNS discovery.
	CastDevices *cast.Directory
	// TrustedProxies may set forwarding headers.
	TrustedProxies []netip.Prefix
	// Now is overridable for tests.
	Now func() time.Time
}

type server struct {
	log            *slog.Logger
	db             *sql.DB
	providers      *providers.Service
	channels       *channels.Store
	epg            *epg.Service
	auth           *auth.Store
	streams        *stream.Manager
	health         *health.Store
	checks         *verify.Store
	checker        *verify.Checker
	redzone        *redzone.Service
	pictures       *quality.Store
	slates         *slate.Store
	activity       *activity.Store
	events         *events.Bus
	notify         *notify.Service
	ffmpeg         transcode.Info
	transcode      *transcode.Store
	sports         *sports.Service
	auto           *auto.Service
	updater        *updater.Service
	logos          *logos.Cache
	baseURL        string
	castURL        string
	cast           *cast.Manager
	castDevices    *cast.Directory
	trustedProxies []netip.Prefix
	loginLimit     *auth.Limiter
	tokenLimit     *auth.Limiter
	pairings       *auth.Pairings
	pairStarts     *auth.Limiter // new TV pairing codes per IP
	pairCodes      *auth.Limiter // wrong pairing codes per user
	roku           tvapps.RokuInstaller
	started        time.Time
	now            func() time.Time
}

// Sign-in limits: 10 failures per IP (or 20 per username) in 15 minutes
// block further attempts until the window ends. Bad output tokens are
// counted separately and more generously, since players retry stale URLs.
func newLimiters(now func() time.Time) (login, token *auth.Limiter) {
	return auth.NewLimiter(10, 15*time.Minute, now), auth.NewLimiter(60, 15*time.Minute, now)
}

// New returns the root handler.
func New(opts Options) http.Handler {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &server{log: opts.Logger, db: opts.DB, providers: opts.Providers, channels: opts.Channels, epg: opts.EPG,
		auth: opts.Auth, streams: opts.Streams, health: opts.Health, checks: opts.Checks, checker: opts.Checker, redzone: opts.RedZone, pictures: opts.Pictures, slates: opts.Slates, activity: opts.Activity, events: opts.Events, notify: opts.Notify, ffmpeg: opts.FFmpeg, transcode: opts.Transcode, sports: opts.Sports, auto: opts.Auto, updater: opts.Updater, baseURL: opts.BaseURL, castURL: opts.CastURL, trustedProxies: opts.TrustedProxies,
		started: now(), now: now}
	s.loginLimit, s.tokenLimit = newLimiters(now)
	// A TV starts a pairing, and again each time a code expires; a
	// signed-in account may mistype a code a few times, never guess them.
	s.pairings = auth.NewPairings(now)
	s.pairStarts, s.pairCodes = auth.NewLimiter(30, 15*time.Minute, now), auth.NewLimiter(10, 15*time.Minute, now)
	s.logos = opts.Logos
	if s.logos == nil {
		s.logos = logos.New(logos.Options{})
	}
	if s.streams != nil {
		s.cast = cast.NewManager(cast.Options{})
		s.castDevices = opts.CastDevices
		if s.castDevices == nil && opts.DB != nil {
			s.castDevices = cast.NewDirectory(opts.DB)
		}
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestLogger(opts.Logger))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders(opts.EmbedOrigins))

	r.Get("/healthz", s.handleLiveness)
	r.Head("/healthz", s.handleLiveness)
	// The Android TV app, for the Downloader app on Google TV / Fire TV.
	r.Get("/tv/android.apk", s.handleAndroidAPK)

	r.Route("/api/v1", func(r chi.Router) {
		s.routesV1(r)
		r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, "not_found", "no such API endpoint")
		})
		r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		})
	})

	s.routesOutputs(r)
	s.routesCast(r)
	r.NotFound(spaHandler(opts.UI))
	return r
}

// routesV1 registers every /api/v1 route. Keep api/openapi.yaml in sync;
// TestOpenAPIMatchesRoutes enforces it.
func (s *server) routesV1(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(30 * time.Second))
		r.Get("/health", s.handleHealth)
		r.Get("/auth/status", s.handleAuthStatus)
		r.Post("/auth/login", s.requireAuthStore(s.handleLogin))
		r.Post("/auth/setup", s.requireAuthStore(s.handleSetup))
		r.Post("/auth/login/2fa", s.requireAuthStore(s.handleLoginTwoFactor))
		r.Post("/tv/pair", s.requireAuthStore(s.handlePairStart))
		r.Post("/tv/pair/poll", s.requireAuthStore(s.handlePairPoll))

		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)
			r.Get("/system/info", s.handleSystemInfo)
			r.Get("/openapi.json", s.handleOpenAPI)
			r.Get("/openapi.yaml", s.handleOpenAPI)
			r.Post("/auth/logout", s.handleLogout)
			r.Get("/me", s.handleMe)
			r.Get("/logo", s.handleLogo)
			r.Put("/me/password", s.handleChangePassword)
			r.With(adminWrites, s.requireTranscode).Get("/transcode", s.handleGetTranscode)
			r.With(adminWrites, s.requireTranscode).Patch("/transcode", s.handleUpdateTranscode)
			s.routesMySecurity(r)
			r.Get("/me/outputs", s.handleMyOutputs)
			r.Post("/me/outputs/rotate", s.handleRotateMyOutputs)
			r.Get("/me/api-keys", s.handleListAPIKeys)
			r.Post("/me/api-keys", s.handleCreateAPIKey)
			r.Delete("/me/api-keys/{id}", s.handleDeleteAPIKey)
			r.Post("/me/tv/pair", s.handlePairApprove)
			r.Get("/tv/roku.zip", s.handleRokuPackage)
			r.With(s.requireCatalog).Post("/watch/plan", s.handleWatchPlan)
			r.With(s.requireCatalog).Post("/cast", s.handleCreateCast)
			r.Delete("/cast/{id}", s.handleStopCast)
			r.Get("/cast/{id}", s.handleCastStatus)
			r.Get("/cast/devices", s.handleCastDevices)
			r.With(requireAdmin).Post("/cast/devices", s.handleAddCastDevice)
			r.With(requireAdmin).Delete("/cast/devices/{id}", s.handleDeleteCastDevice)
			r.With(s.requireNotify).Group(s.routesMyNotify)

			r.Group(func(r chi.Router) {
				r.Use(requireAdmin)
				r.Get("/users", s.handleListUsers)
				r.Post("/users", s.handleCreateUser)
				r.Get("/users/{id}", s.handleGetUser)
				r.Patch("/users/{id}", s.handleUpdateUser)
				r.Delete("/users/{id}", s.handleDeleteUser)
				r.Post("/users/{id}/outputs/rotate", s.handleRotateUserOutputs)
				s.routesSecurity(r)
				r.Get("/dashboard", s.handleDashboard)
				r.Delete("/dashboard/viewers/{id}", s.handleKickViewer)
				r.With(s.requireNotify).Group(s.routesNotify)
				r.Get("/system/update", s.handleUpdateStatus)
				r.Post("/system/update", s.handleStartUpdate)
				r.Post("/system/update/check", s.handleCheckUpdate)
				r.Get("/system/update/log", s.handleUpdateLog)
				r.Get("/system/update/history", s.handleUpdateHistory)
			})

			r.Group(func(r chi.Router) {
				r.Use(s.requireCatalog)
				r.Group(func(r chi.Router) {
					r.Use(requireAdmin)
					r.Get("/providers", s.handleListProviders)
					r.Post("/providers", s.handleCreateProvider)
					r.Get("/providers/{id}", s.handleGetProvider)
					r.Patch("/providers/{id}", s.handleUpdateProvider)
					r.Delete("/providers/{id}", s.handleDeleteProvider)
					r.Post("/providers/{id}/refresh", s.handleRefreshProvider)
					r.Get("/providers/{id}/refreshes", s.handleListRefreshes)
					r.Get("/providers/{id}/groups", s.handleProviderGroups)
					r.Get("/streams", s.handleListStreams)
					r.Get("/stream-health", s.handleListStreamHealth)
					r.Delete("/stream-health/{id}", s.handleResetStreamHealth)
					r.Get("/stream-checks", s.handleListStreamChecks)
					r.Get("/stream-checks/settings", s.handleGetStreamCheckSettings)
					r.Patch("/stream-checks/settings", s.handleUpdateStreamCheckSettings)
					r.Post("/stream-checks/{id}/recheck", s.handleRecheckStream)
					r.Put("/stream-checks/{id}/ignored", s.handleSetStreamCheckIgnored)
					r.Get("/waiting-screens", s.handleListWaitingScreens)
					r.Post("/waiting-screens/mark", s.handleMarkWaitingScreen)
					r.Delete("/waiting-screens/{id}", s.handleDeleteWaitingScreen)
					r.Put("/waiting-screens/{id}/ignored", s.handleSetWaitingScreenIgnored)
					r.Get("/av-sync", s.handleGetAVSync)
					r.Put("/av-sync", s.handleSetAVSync)
				})
				r.Get("/search", s.handleSearch)

				r.Group(func(r chi.Router) {
					r.Use(adminWrites)
					r.Use(s.markGuideDirty)
					s.routesChannels(r)
				})
			})

			r.Group(func(r chi.Router) {
				r.Use(s.requireGuide)
				r.Get("/guide", s.handleGuide)
				r.Get("/channels/{id}/guide", s.handleGetChannelGuide)
				r.Group(func(r chi.Router) {
					r.Use(requireAdmin)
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
					r.Put("/channels/{id}/guide", s.handleSetChannelGuide)
					r.Get("/channels/{id}/guide/suggestions", s.handleChannelGuideSuggestions)
				})
			})

			r.Group(func(r chi.Router) {
				r.Use(s.requireRedZone)
				r.Get("/redzone", s.handleListRedZone)
				r.Get("/redzone/{id}", s.handleGetRedZone)
				r.Group(func(r chi.Router) {
					r.Use(requireAdmin)
					r.Post("/redzone", s.handleCreateRedZone)
					r.Patch("/redzone/{id}", s.handleUpdateRedZone)
					r.Delete("/redzone/{id}", s.handleDeleteRedZone)
					r.Put("/redzone/{id}/lock", s.handleLockRedZone)
					r.Delete("/redzone/{id}/lock", s.handleUnlockRedZone)
				})
			})

			r.Group(func(r chi.Router) {
				r.Use(s.requireSports)
				r.Get("/sports/events", s.handleListSportsEvents)
				r.Get("/sports/events/{id}", s.handleGetSportsEvent)
				r.Get("/sports/teams", s.handleListSportsTeams)
				r.Get("/sports/leagues", s.handleListLeagues)
				r.Get("/me/sports", s.handleGetMySports)
				r.Patch("/me/sports", s.handleUpdateMySports)
				r.Group(func(r chi.Router) {
					r.Use(requireAdmin)
					r.Get("/sports/catalog", s.handleSportsCatalog)
					r.Get("/sports/thesportsdb/leagues", s.handleSearchTSDBLeagues)
					r.Post("/sports/parse", s.handleParseNames)
					r.Post("/sports/leagues", s.handleCreateLeague)
					r.Get("/sports/leagues/{id}", s.handleGetLeague)
					r.Patch("/sports/leagues/{id}", s.handleUpdateLeague)
					r.Delete("/sports/leagues/{id}", s.handleDeleteLeague)
					r.Post("/sports/leagues/{id}/refresh", s.handleRefreshLeague)
					r.Get("/sports/leagues/{id}/refreshes", s.handleListLeagueRefreshes)
				})
			})

			r.Group(func(r chi.Router) {
				r.Use(s.requireAuto)
				r.Use(requireAdmin)
				r.Get("/auto/sources", s.handleListAutoSources)
				r.Post("/auto/sources", s.handleCreateAutoSource)
				r.Get("/auto/sources/{id}", s.handleGetAutoSource)
				r.Patch("/auto/sources/{id}", s.handleUpdateAutoSource)
				r.Delete("/auto/sources/{id}", s.handleDeleteAutoSource)
				r.Get("/auto/sources/{id}/preview", s.handlePreviewAutoSource)
				r.Post("/auto/sources/preview", s.handlePreviewAutoSourceDraft)
				r.Get("/auto/settings", s.handleGetAutoSettings)
				r.Patch("/auto/settings", s.handleUpdateAutoSettings)
				r.Get("/auto/status", s.handleAutoStatus)
				r.Post("/auto/run", s.handleRunAuto)
				r.Get("/auto/issues", s.handleListAutoIssues)
				r.Post("/auto/issues/{id}/dismiss", s.handleDismissAutoIssue)
				r.Post("/auto/issues/link-suggested", s.handleLinkSuggested)
				r.Post("/auto/issues/bulk", s.handleBulkAutoIssues)
				r.Get("/auto/ignored", s.handleListAutoIgnored)
				r.Delete("/auto/ignored", s.handleRestoreAutoIgnored)
				r.Get("/streams/{id}/event-candidates", s.handleStreamEventCandidates)
				r.Put("/streams/{id}/event-link", s.handleSetStreamEventLink)
			})
		})
	})

	// Playlist and guide uploads can be large and slow to send, so they get
	// a longer timeout than the rest of the API.
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(10 * time.Minute))
		r.Use(s.authenticate)
		r.Use(requireAdmin)
		r.With(s.requireCatalog).Post("/providers/{id}/upload", s.handleUploadProvider)
		r.With(s.requireGuide).Post("/guide/sources/{id}/upload", s.handleUploadGuideSource)
	})

	// Installing on a Roku uploads the package and waits for the Roku to
	// unpack and start it, which can outlast the API's 30 s.
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(2 * time.Minute))
		r.Use(s.authenticate)
		r.Use(requireAdmin)
		r.Post("/tv/roku/install", s.handleRokuInstall)
	})

	// The browser player streams for as long as someone watches, so its
	// route has no timeout. Viewers may watch; their stream limit applies.
	r.Group(func(r chi.Router) {
		r.Use(s.authenticate)
		r.Use(s.requireCatalog)
		r.Get("/channels/{id}/watch", s.handleWatch)
		r.Get("/streams/{id}/watch", s.handleWatchStream)
	})
}

// requireAuthStore answers 503 when users are not wired.
func (s *server) requireAuthStore(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			notConfigured(w, "sign-in")
			return
		}
		h(w, r)
	}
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

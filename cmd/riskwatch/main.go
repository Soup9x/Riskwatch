// Command riskwatch is the Riskwatch server: a self-hosted, sports-first IPTV
// manager in a single binary.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/auto"
	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/config"
	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/jobs"
	"github.com/Soup9x/Riskwatch/internal/logging"
	"github.com/Soup9x/Riskwatch/internal/notify"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/quality"
	"github.com/Soup9x/Riskwatch/internal/redzone"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/server"
	"github.com/Soup9x/Riskwatch/internal/slate"
	"github.com/Soup9x/Riskwatch/internal/sports"
	"github.com/Soup9x/Riskwatch/internal/stream"
	"github.com/Soup9x/Riskwatch/internal/transcode"
	"github.com/Soup9x/Riskwatch/internal/updater"
	"github.com/Soup9x/Riskwatch/internal/verify"
	"github.com/Soup9x/Riskwatch/internal/version"
	"github.com/Soup9x/Riskwatch/web"
)

const usage = `Usage: riskwatch [command]

Commands:
  serve        Run the server (default)
  healthcheck  Exit 0 if the local server answers /healthz (for Docker)
  backup [label]
               Copy the database to DATA_DIR/backups (keeps the newest 10)
               and print the file's path; safe while the server runs
  restore <file>
               Replace the database with a backup; stop the server first
  version      Print version information

Configuration comes from RISKWATCH_* environment variables; see README.md.
`

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}

	switch cmd {
	case "version", "--version", "-v":
		v := version.Get()
		_, _ = fmt.Fprintf(stdout, "riskwatch %s (commit %s, built %s, %s)\n", v.Version, v.Commit, v.BuildDate, v.GoVersion)
		return 0
	case "help", "--help", "-h":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "riskwatch: invalid configuration:\n%v\n", err)
		return 2
	}

	switch cmd {
	case "serve":
		log, err := logging.New(stderr, cfg.LogLevel, cfg.LogFormat)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "riskwatch: %v\n", err)
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := serve(ctx, cfg, log); err != nil {
			log.Error("riskwatch stopped with error", "err", err)
			return 1
		}
		return 0
	case "backup":
		label := ""
		if len(args) > 1 {
			label = args[1]
		}
		path, err := db.Backup(context.Background(), cfg.DBPath, filepath.Join(cfg.DataDir, "backups"), label, keepBackups, time.Now())
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "riskwatch: %v\n", err)
			return 1
		}
		if path == "" {
			_, _ = fmt.Fprintln(stdout, "backup: none (no database yet)")
			return 0
		}
		_, _ = fmt.Fprintf(stdout, "backup: %s\n", path)
		return 0
	case "restore":
		if len(args) < 2 {
			_, _ = fmt.Fprintf(stderr, "riskwatch: restore needs a backup file\n")
			return 2
		}
		if err := db.Restore(context.Background(), cfg.DBPath, args[1]); err != nil {
			_, _ = fmt.Fprintf(stderr, "riskwatch: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "restored %s\n", args[1])
		return 0
	case "healthcheck":
		if err := healthcheck(cfg); err != nil {
			_, _ = fmt.Fprintf(stderr, "unhealthy: %v\n", err)
			return 1
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "riskwatch: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

// keepBackups is how many database backups "riskwatch backup" keeps.
const keepBackups = 10

func serve(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	v := version.Get()
	log.Info("starting riskwatch", "version", v.Version, "commit", v.Commit, "addr", cfg.Addr(), "data_dir", cfg.DataDir)
	if cfg.SecretKey == "" {
		log.Warn("RISKWATCH_SECRET_KEY is not set; it will be required to store provider credentials")
	}

	conn, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := db.Migrate(ctx, conn, log); err != nil {
		return err
	}

	box, err := secrets.New(cfg.SecretKey)
	if err != nil {
		return err
	}
	if err := providers.CheckKey(ctx, conn, box, time.Now()); err != nil {
		// Keep serving so the UI stays reachable, but make the cause obvious.
		log.Error("RISKWATCH_SECRET_KEY does not match the key used to store provider credentials; provider refreshes will fail until the original key is restored", "err", err)
	}
	chans := channels.NewStore(conn, nil)
	provs := providers.NewService(providers.Options{DB: conn, Box: box, Logger: log})
	guide := epg.NewService(epg.NewStore(conn, box, nil), log, nil)
	guide.GuideURL = provs.Store.GuideURL
	defer guide.Close()
	sportsSvc := sports.NewService(sports.Options{DB: conn, Logger: log, TheSportsDBKey: cfg.TheSportsDBKey})
	defer sportsSvc.Close()
	bus := events.New(200, nil)
	autoSvc := auto.NewService(auto.Options{DB: conn, Logger: log, Events: bus, Guide: guide.Store})
	autoSvc.OnChanged = guide.MarkDirty
	// Sync rules leave streams that automatic channels manage alone.
	chans.SkipStreams = autoSvc.ClaimedStreams
	provs.OnChanged = func(ctx context.Context, _ int64) error {
		// New streams can carry tvg-ids and names that match guide channels,
		// and event names that provider-derived schedules read.
		guide.MarkDirty()
		sportsSvc.StreamsChanged()
		autoSvc.MarkDirty()
		res, err := chans.ApplyRules(ctx)
		if err == nil && (res.ChannelsCreated > 0 || res.StreamsLinked > 0) {
			log.Info("sync rules applied", "channels_created", res.ChannelsCreated, "streams_linked", res.StreamsLinked)
		}
		return err
	}
	defer provs.Close()

	provs.OnRefreshed = func(rec providers.Refresh) { bus.Publish(providerEvent(provs.Store, rec)) }
	guide.OnRefreshed = func(rec epg.Refresh) {
		autoSvc.MarkDirty()
		bus.Publish(guideEvent(guide.Store, rec))
	}
	alerts := notify.New(notify.Options{DB: conn, Box: box, Logger: log})
	defer alerts.Close()
	defer alerts.Start(bus)()
	sportsSvc.OnRefreshed = func(rec sports.Refresh) {
		autoSvc.MarkDirty()
		bus.Publish(sportsEvent(sportsSvc.Store, rec))
	}
	users := auth.NewStore(conn, nil)
	users.Box = box
	if n, err := users.CountUsers(ctx); err == nil && n == 0 {
		log.Warn("no users yet: open the web UI to create the first admin account", "addr", cfg.Addr())
	}
	ffmpeg := transcode.Detect(ctx, cfg.FFmpeg)
	if ffmpeg.Available {
		log.Info("ffmpeg found: transcoding presets available", "version", ffmpeg.Version, "encoders", ffmpeg.Encoders)
	} else {
		log.Info("transcoding presets unavailable", "reason", ffmpeg.Problem)
	}
	tcSettings, err := transcode.NewStore(ctx, conn, nil)
	if err != nil {
		return err
	}
	healthStore := health.NewStore(conn, nil, log)
	chans.Health = healthStore
	// Stream quality: each stream's picture, measured as it plays.
	pictures := quality.NewStore(conn, nil, log)
	defer pictures.Close()
	healthStore.Pictures = pictures
	chans.Pictures = pictures
	// Waiting screens: providers' "waiting for the live signal" pictures,
	// learned as streams play; a stream showing one is left for another.
	slates, err := slate.NewStore(ctx, conn, nil, log)
	if err != nil {
		return err
	}
	defer slates.Close()
	streamLog := activity.New(activity.Options{DB: conn, Events: bus, Auth: users, Logger: log})
	defer streamLog.Close()
	// Auto-RedZone: channels that cut to the most exciting game in progress.
	rz := redzone.New(redzone.Options{DB: conn, Store: redzone.NewStore(conn, chans, nil), States: sportsSvc, Events: bus, Logger: log})
	streams := stream.NewManager(stream.Options{Resolver: server.StreamResolver(provs.Store, healthStore), Events: bus, Logger: log,
		FFmpeg: ffmpeg, MaxTranscodes: tcSettings.MaxSessions, Health: healthStore, Sessions: streamLog, Director: rz, Pictures: pictures, Slates: slates})
	defer streams.Close()
	// Wrong-game detection: caption checks of event channels' streams.
	checks, err := verify.NewStore(ctx, conn, nil)
	if err != nil {
		return err
	}
	chans.Checks = checks
	checker := verify.New(verify.Options{DB: conn, Store: checks, Prober: streams, Rosters: sportsSvc, Events: bus, Logger: log})
	defer checker.Close()
	// Streams nobody played are measured on free connections, under the
	// same setting that lets caption checks open streams.
	pictureChecks := quality.NewChecker(quality.CheckerOptions{DB: conn, Store: pictures, Prober: streams, Logger: log,
		Open: func() bool { return checks.Settings().OpenStreams }})
	defer pictureChecks.Close()
	slateChecks := slate.NewChecker(slate.CheckerOptions{DB: conn, Prober: streams, Logger: log,
		Open: func() bool { return checks.Settings().OpenStreams }})
	defer slateChecks.Close()

	runner := jobs.New(log)
	if err := runner.Add(jobs.Job{Name: "providers.refresh", Interval: time.Minute, RunOnStart: true, Run: provs.RefreshDue}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "epg.refresh", Interval: time.Minute, RunOnStart: true, Run: guide.Tick}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "sports.refresh", Interval: time.Minute, RunOnStart: true, Run: sportsSvc.Tick}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "auto.channels", Interval: time.Minute, RunOnStart: true, Run: autoSvc.Tick}); err != nil {
		return err
	}
	alerter := &sports.Alerter{Store: sportsSvc.Store, Bus: bus}
	if err := runner.Add(jobs.Job{Name: "sports.alerts", Interval: time.Minute, Run: alerter.Tick}); err != nil {
		return err
	}
	reminder := &sports.Reminder{Store: sportsSvc.Store, Bus: bus, BaseURL: cfg.BaseURL}
	if err := runner.Add(jobs.Job{Name: "sports.reminders", Interval: time.Minute, Run: reminder.Tick}); err != nil {
		return err
	}
	// Stream health is written once a minute, whatever the number of viewers.
	if err := runner.Add(jobs.Job{Name: "streams.verify", Interval: 2 * time.Minute, Run: checker.Tick}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "streams.quality", Interval: time.Minute, Run: pictureChecks.Tick}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "streams.slates", Interval: time.Minute, Run: slateChecks.Tick}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "redzone.rate", Interval: 10 * time.Second, Run: rz.Tick}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "stream.health", Interval: time.Minute, Run: healthStore.Flush}); err != nil {
		return err
	}
	if err := runner.Add(jobs.Job{Name: "auth.purge_sessions", Interval: time.Hour, RunOnStart: true, Run: users.PurgeExpired}); err != nil {
		return err
	}
	// The sign-in log and streaming log keep 90 days.
	if err := runner.Add(jobs.Job{Name: "security.purge", Interval: 6 * time.Hour, RunOnStart: true, Run: func(ctx context.Context) error {
		return errors.Join(users.PurgeLog(ctx), streamLog.Purge(ctx))
	}}); err != nil {
		return err
	}
	updates := newUpdates(ctx, cfg, conn, v, log)
	if err := runner.Add(jobs.Job{Name: "updates.check", Interval: time.Hour, RunOnStart: true, Run: updates.Tick}); err != nil {
		return err
	}
	runner.Start(ctx)
	defer runner.Stop()

	srv := &http.Server{
		Addr: cfg.Addr(),
		Handler: server.New(server.Options{Logger: log, DB: conn, UI: web.Dist(), Providers: provs, Channels: chans, EPG: guide,
			Auth: users, Streams: streams, Events: bus, Notify: alerts, Sports: sportsSvc, Auto: autoSvc,
			Health: healthStore, Checks: checks, Checker: checker, RedZone: rz, Pictures: pictures, Slates: slates, Activity: streamLog, FFmpeg: ffmpeg, Transcode: tcSettings, Updater: updates, BaseURL: cfg.BaseURL, CastURL: cfg.CastURL, EmbedOrigins: cfg.EmbedOrigins, TrustedProxies: cfg.TrustedProxies}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: stream responses are long-lived by design.
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	log.Info("shutting down", "timeout", cfg.ShutdownTimeout)
	// End live streams first: their handlers never finish on their own.
	streams.Close()
	streamLog.Close()
	if err := healthStore.Flush(context.Background()); err != nil {
		log.Warn("saving stream health", "err", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	log.Info("stopped")
	return nil
}

// newUpdates wires the Updates page: GitHub checks (unless
// RISKWATCH_UPDATE_REPO=off), the host updater folder and build history.
func newUpdates(ctx context.Context, cfg config.Config, conn *sql.DB, v version.Info, log *slog.Logger) *updater.Service {
	opts := updater.Options{Dir: cfg.UpdateDir, DB: conn, Repo: cfg.UpdateRepo, Branch: cfg.UpdateBranch,
		Commit: v.Commit, Version: v.Version}
	if !strings.EqualFold(cfg.UpdateRepo, "off") {
		opts.GitHub = &updater.GitHub{Client: &http.Client{Timeout: 30 * time.Second}, Token: cfg.GitHubToken}
	} else {
		opts.Repo = updater.DefaultRepo
	}
	u := updater.NewService(opts)
	if err := u.RecordBuild(ctx); err != nil {
		log.Warn("could not record the running build", "err", err)
	}
	return u
}

func healthcheck(cfg config.Config) error {
	host := cfg.Host
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(host, fmt.Sprint(cfg.Port)) + "/healthz"
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(url) //nolint:noctx // short-lived CLI call with client timeout
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func providerEvent(st *providers.Store, rec providers.Refresh) events.Event {
	name := fmt.Sprintf("provider %d", rec.ProviderID)
	if p, err := st.Get(context.Background(), rec.ProviderID); err == nil {
		name = p.Name
	}
	e := events.Event{Type: events.ProviderRefreshed, Level: events.Info,
		Data: map[string]any{"provider_id": rec.ProviderID, "provider": name, "status": rec.Status, "total": rec.Total,
			"added": rec.Added, "removed": rec.Removed, "changed": rec.Changed, "message": rec.Message}}
	switch rec.Status {
	case providers.StatusOK:
		e.Message = fmt.Sprintf("%s refreshed: %d streams (+%d -%d ~%d)", name, rec.Total, rec.Added, rec.Removed, rec.Changed)
	case providers.StatusKept:
		e.Level, e.Message = events.Warn, fmt.Sprintf("%s refresh kept the last good list: %s", name, rec.Message)
	default:
		e.Level, e.Message = events.Error, fmt.Sprintf("%s refresh failed: %s", name, rec.Message)
	}
	return e
}

func guideEvent(st *epg.Store, rec epg.Refresh) events.Event {
	name := fmt.Sprintf("guide %d", rec.SourceID)
	if src, err := st.GetSource(context.Background(), rec.SourceID); err == nil {
		name = src.Name
	}
	e := events.Event{Type: events.GuideRefreshed, Level: events.Info,
		Data: map[string]any{"source_id": rec.SourceID, "source": name, "status": rec.Status, "channels": rec.Channels,
			"programmes": rec.Programmes, "message": rec.Message}}
	switch rec.Status {
	case epg.StatusOK:
		e.Message = fmt.Sprintf("%s imported: %d channels, %d programmes", name, rec.Channels, rec.Programmes)
	case epg.StatusKept:
		e.Level, e.Message = events.Warn, fmt.Sprintf("%s import kept the last good guide: %s", name, rec.Message)
	default:
		e.Level, e.Message = events.Error, fmt.Sprintf("%s import failed: %s", name, rec.Message)
	}
	return e
}

func sportsEvent(st *sports.Store, rec sports.Refresh) events.Event {
	name := fmt.Sprintf("league %d", rec.LeagueID)
	if l, err := st.GetLeague(context.Background(), rec.LeagueID); err == nil {
		name = l.Name
	}
	e := events.Event{Type: events.SportsRefreshed, Level: events.Info,
		Data: map[string]any{"league_id": rec.LeagueID, "league": name, "status": rec.Status, "events": rec.Events,
			"added": rec.Added, "changed": rec.Changed, "removed": rec.Removed, "message": rec.Message}}
	switch rec.Status {
	case sports.StatusOK:
		e.Message = fmt.Sprintf("%s schedule refreshed: %d events (+%d ~%d -%d)", name, rec.Events, rec.Added, rec.Changed, rec.Removed)
	case sports.StatusKept:
		e.Level, e.Message = events.Warn, fmt.Sprintf("%s schedule kept the last good one: %s", name, rec.Message)
	default:
		e.Level, e.Message = events.Error, fmt.Sprintf("%s schedule refresh failed: %s", name, rec.Message)
	}
	return e
}

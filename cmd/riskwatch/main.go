// Command riskwatch is the Riskwatch server: a self-hosted, sports-first IPTV
// manager in a single binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/config"
	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/jobs"
	"github.com/Soup9x/Riskwatch/internal/logging"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/server"
	"github.com/Soup9x/Riskwatch/internal/version"
	"github.com/Soup9x/Riskwatch/web"
)

const usage = `Usage: riskwatch [command]

Commands:
  serve        Run the server (default)
  healthcheck  Exit 0 if the local server answers /healthz (for Docker)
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
	provs.OnChanged = func(ctx context.Context, _ int64) error {
		// New streams can carry tvg-ids and names that match guide channels.
		guide.MarkDirty()
		res, err := chans.ApplyRules(ctx)
		if err == nil && (res.ChannelsCreated > 0 || res.StreamsLinked > 0) {
			log.Info("sync rules applied", "channels_created", res.ChannelsCreated, "streams_linked", res.StreamsLinked)
		}
		return err
	}
	defer provs.Close()

	sched := jobs.New(log)
	if err := sched.Add(jobs.Job{Name: "providers.refresh", Interval: time.Minute, RunOnStart: true, Run: provs.RefreshDue}); err != nil {
		return err
	}
	if err := sched.Add(jobs.Job{Name: "epg.refresh", Interval: time.Minute, RunOnStart: true, Run: guide.Tick}); err != nil {
		return err
	}
	sched.Start(ctx)
	defer sched.Stop()

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           server.New(server.Options{Logger: log, DB: conn, UI: web.Dist(), Providers: provs, Channels: chans, EPG: guide}),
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
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	log.Info("stopped")
	return nil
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

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/config"
)

func TestRunVersionAndHelp(t *testing.T) {
	var out bytes.Buffer
	if code := run([]string{"version"}, func(string) string { return "" }, &out, io.Discard); code != 0 {
		t.Fatalf("version exit = %d", code)
	}
	if !strings.HasPrefix(out.String(), "riskwatch ") {
		t.Errorf("version output = %q", out.String())
	}
	if code := run([]string{"nope"}, func(string) string { return "" }, io.Discard, io.Discard); code != 2 {
		t.Errorf("unknown command exit = %d, want 2", code)
	}
}

func TestRunInvalidConfig(t *testing.T) {
	env := map[string]string{"RISKWATCH_PORT": "zero"}
	var errOut bytes.Buffer
	if code := run([]string{"serve"}, func(k string) string { return env[k] }, io.Discard, &errOut); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "PORT") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

// TestServeAndHealthcheck boots the real server on a free port, checks the
// healthcheck subcommand against it, then shuts it down gracefully.
func TestServeAndHealthcheck(t *testing.T) {
	port := freePort(t)
	dir := t.TempDir()
	env := map[string]string{
		"RISKWATCH_HOST":     "127.0.0.1",
		"RISKWATCH_PORT":     strconv.Itoa(port),
		"RISKWATCH_DATA_DIR": dir,
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := healthcheck(cfg); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("server never became healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Keep-alives off so no idle client connection delays graceful shutdown.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/api/v1/health = %d", resp.StatusCode)
	}
	if code := run([]string{"healthcheck"}, func(k string) string { return env[k] }, io.Discard, io.Discard); code != 0 {
		t.Errorf("healthcheck exit = %d", code)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
	if _, err := os.Stat(filepath.Join(dir, "riskwatch.db")); err != nil {
		t.Errorf("database file not created: %v", err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

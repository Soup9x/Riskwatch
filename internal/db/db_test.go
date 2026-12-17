package db

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenAndMigrate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nested", "riskwatch.db")
	conn, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := Migrate(ctx, conn, log); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Running again must be a no-op.
	if err := Migrate(ctx, conn, log); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	var mode string
	if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var busy int
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if busy != 30000 {
		t.Errorf("busy_timeout = %d, want 30000", busy)
	}
	var fk int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := conn.ExecContext(ctx, "INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)", "k", "v", now); err != nil {
		t.Fatalf("insert: %v", err)
	}
	var got time.Time
	if err := conn.QueryRowContext(ctx, "SELECT updated_at FROM settings WHERE key = ?", "k").Scan(&got); err != nil {
		t.Fatalf("select: %v", err)
	}
	if !got.Equal(now) {
		t.Errorf("updated_at = %v, want %v", got, now)
	}
}

func TestMigrationsDownUp(t *testing.T) {
	ctx := context.Background()
	conn, err := Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	p, err := newProvider(conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestWebPushMigrationKeepsDestinations: 00017 rebuilds the destinations
// table to allow webpush and must keep every row and id.
func TestWebPushMigrationKeepsDestinations(t *testing.T) {
	ctx := context.Background()
	conn, err := Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	p, err := newProvider(conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 15); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := conn.ExecContext(ctx, `INSERT INTO notification_destinations (id, name, kind, config_enc, topics, created_at, updated_at)
		VALUES (7, 'Discord', 'discord', 'x', 'stream.started', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO notification_destinations (name, kind, config_enc, created_at, updated_at)
		VALUES ('Phone', 'webpush', 'x', ?, ?)`, now, now); err == nil {
		t.Fatal("webpush accepted before 00017")
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var name, topics string
	if err := conn.QueryRowContext(ctx, `SELECT name, topics FROM notification_destinations WHERE id = 7`).Scan(&name, &topics); err != nil {
		t.Fatal(err)
	}
	if name != "Discord" || topics != "stream.started" {
		t.Fatalf("row = %q %q", name, topics)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO notification_destinations (name, kind, config_enc, created_at, updated_at)
		VALUES ('Phone', 'webpush', 'x', ?, ?)`, now, now); err != nil {
		t.Fatalf("webpush refused after 00017: %v", err)
	}
}

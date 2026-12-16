package db

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "riskwatch.db")
	backups := filepath.Join(dir, "backups")
	at := time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC)

	// No database yet: nothing to back up.
	if p, err := Backup(ctx, dbPath, backups, "", 3, at); err != nil || p != "" {
		t.Fatalf("no db: %q %v", p, err)
	}

	conn, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "CREATE TABLE t (v TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "INSERT INTO t VALUES ('before')"); err != nil {
		t.Fatal(err)
	}

	var first string
	for i := range 5 {
		p, err := Backup(ctx, dbPath, backups, "abc1234 x/y", 3, at.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			first = p
		}
	}
	if filepath.Base(first) != "riskwatch-20261216-070004-abc1234xy.db" {
		t.Fatalf("name: %s", first)
	}
	entries, _ := os.ReadDir(backups)
	if len(entries) != 3 {
		t.Fatalf("kept %d backups, want 3", len(entries))
	}

	// Change the live database, then restore the backup over it.
	if _, err := conn.ExecContext(ctx, "UPDATE t SET v = 'after'"); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if err := Restore(ctx, dbPath, first); err != nil {
		t.Fatal(err)
	}
	conn, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var v string
	if err := conn.QueryRowContext(ctx, "SELECT v FROM t").Scan(&v); err != nil || v != "before" {
		t.Fatalf("restored value %q %v", v, err)
	}

	// A broken backup is refused and leaves the database alone.
	bad := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(bad, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, dbPath, bad); err == nil {
		t.Fatal("restored a broken backup")
	}
}

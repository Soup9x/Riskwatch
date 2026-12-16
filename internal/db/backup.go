package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupPrefix starts every backup file name, so pruning never touches
// anything else in the folder.
const BackupPrefix = "riskwatch-"

// Backup writes a consistent copy of the database at dbPath into dir, named
// riskwatch-<UTC time>[-<label>].db, and keeps only the newest keep backups.
// It is safe while the server runs (VACUUM INTO reads a snapshot) and returns
// "" without error when there is no database yet (a first install).
//
// VACUUM INTO is SQLite's own backup statement. This is operational tooling
// for the SQLite backend, not a query the data layer depends on.
func Backup(ctx context.Context, dbPath, dir, label string, keep int, now time.Time) (string, error) {
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("create backup folder: %w", err)
	}
	name := BackupPrefix + now.UTC().Format("20060102-150405")
	if label = cleanLabel(label); label != "" {
		name += "-" + label
	}
	dest := filepath.Join(dir, name+".db")
	_ = os.Remove(dest) // VACUUM INTO refuses to overwrite

	conn, err := Open(ctx, dbPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		_ = os.Remove(dest)
		return "", fmt.Errorf("back up database: %w", err)
	}
	if keep > 0 {
		if err := prune(dir, keep); err != nil {
			return dest, err
		}
	}
	return dest, nil
}

// Restore replaces the database at dbPath with the backup at src. The server
// must not be running. The backup is checked first, and the WAL files of the
// replaced database are removed so SQLite does not replay them onto it.
func Restore(ctx context.Context, dbPath, src string) error {
	if err := checkBackup(ctx, src); err != nil {
		return err
	}
	tmp := dbPath + ".restore"
	if err := copyFile(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("copy backup: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(tmp)
			return fmt.Errorf("remove %s: %w", suffix, err)
		}
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace database: %w", err)
	}
	return nil
}

// checkBackup opens src read-only and runs a quick integrity check.
func checkBackup(ctx context.Context, src string) error {
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	conn, err := sql.Open("sqlite", "file:"+src+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	defer func() { _ = conn.Close() }()
	var res string
	if err := conn.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&res); err != nil {
		return fmt.Errorf("check backup: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("backup is damaged: %s", res)
	}
	return nil
}

// prune deletes all but the newest keep backups in dir. Names sort by time.
func prune(dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), BackupPrefix) && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}

func cleanLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 40 {
			break
		}
	}
	return b.String()
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // G304: an operator-chosen backup file (CLI)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640) //nolint:gosec // G304: next to the configured database
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

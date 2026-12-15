package transcode

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"sync"
	"time"
)

// Settings are the admin's transcoding choices, kept in the settings table.
type Settings struct {
	// DefaultPreset applies to app outputs (M3U, Xtream, HDHomeRun) when a
	// URL names no preset. "" or Original plays streams untouched.
	DefaultPreset string `json:"default_preset"`
	// MaxSessions limits concurrent FFmpeg processes (0 = unlimited).
	MaxSessions int `json:"max_sessions"`
}

// SettingsInput is a partial update.
type SettingsInput struct {
	DefaultPreset *string `json:"default_preset"`
	MaxSessions   *int    `json:"max_sessions"`
}

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

const (
	keyDefaultPreset = "transcode.default_preset"
	keyMaxSessions   = "transcode.max_sessions"
	// DefaultMaxSessions suits a small VPS: re-encoding takes about a core
	// per channel.
	DefaultMaxSessions = 2
	// MaxMaxSessions caps the setting.
	MaxMaxSessions = 64
)

// Store reads and writes Settings and caches them for the stream proxy.
type Store struct {
	db  *sql.DB
	now func() time.Time

	mu    sync.RWMutex
	cache Settings
}

// NewStore returns a store with defaults loaded from db.
func NewStore(ctx context.Context, db *sql.DB, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	st := &Store{db: db, now: now}
	s, err := st.load(ctx)
	if err != nil {
		return nil, err
	}
	st.cache = s
	return st, nil
}

// Get returns the cached settings.
func (st *Store) Get() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cache
}

// MaxSessions is Get().MaxSessions, shaped for stream.Options.
func (st *Store) MaxSessions() int { return st.Get().MaxSessions }

func (st *Store) load(ctx context.Context) (Settings, error) {
	s := Settings{MaxSessions: DefaultMaxSessions}
	rows, err := st.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key IN (?, ?)`, keyDefaultPreset, keyMaxSessions)
	if err != nil {
		return s, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return s, err
		}
		switch k {
		case keyDefaultPreset:
			if _, ok := Get(v); ok {
				s.DefaultPreset = v
			}
		case keyMaxSessions:
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				s.MaxSessions = n
			}
		}
	}
	return s, rows.Err()
}

// Update validates and stores a partial update.
func (st *Store) Update(ctx context.Context, in SettingsInput) (Settings, error) {
	kv := map[string]string{}
	if in.DefaultPreset != nil {
		v := *in.DefaultPreset
		if v == Original {
			v = ""
		}
		if _, ok := Get(v); v != "" && !ok {
			return Settings{}, &ValidationError{Msg: fmt.Sprintf("unknown preset %q", v)}
		}
		kv[keyDefaultPreset] = v
	}
	if in.MaxSessions != nil {
		if *in.MaxSessions < 0 || *in.MaxSessions > MaxMaxSessions {
			return Settings{}, &ValidationError{Msg: fmt.Sprintf("max_sessions must be between 0 (unlimited) and %d", MaxMaxSessions)}
		}
		kv[keyMaxSessions] = strconv.Itoa(*in.MaxSessions)
	}
	now := st.now().UTC()
	for k, v := range kv {
		if _, err := st.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, now); err != nil {
			return Settings{}, err
		}
	}
	s, err := st.load(ctx)
	if err != nil {
		return s, err
	}
	st.mu.Lock()
	st.cache = s
	st.mu.Unlock()
	return s, nil
}

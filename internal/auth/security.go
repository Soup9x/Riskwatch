package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ---- Sessions (devices signed in) ----

// SessionInfo describes a browser session without its token.
type SessionInfo struct {
	ID         int64     `json:"id"`
	UserAgent  string    `json:"user_agent"`
	ClientIP   string    `json:"client_ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// ListSessions lists a user's live sessions, most recently used first.
func (st *Store) ListSessions(ctx context.Context, userID int64) ([]SessionInfo, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT id, user_agent, client_ip, created_at, last_seen_at, expires_at
		FROM sessions WHERE user_id = ? AND expires_at > ? ORDER BY last_seen_at DESC, id DESC`, userID, st.now().UTC())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SessionInfo{}
	for rows.Next() {
		var s SessionInfo
		if err := rows.Scan(&s.ID, &s.UserAgent, &s.ClientIP, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt); err != nil {
			return nil, err
		}
		s.CreatedAt, s.LastSeenAt, s.ExpiresAt = s.CreatedAt.UTC(), s.LastSeenAt.UTC(), s.ExpiresAt.UTC()
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteUserSession signs one of a user's sessions out.
func (st *Store) DeleteUserSession(ctx context.Context, userID, id int64) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSessions signs a user out everywhere except session keep (0 keeps
// none) and returns how many sessions ended.
func (st *Store) DeleteSessions(ctx context.Context, userID, keep int64) (int64, error) {
	res, err := st.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, keep)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ---- Sign-in log ----

// Log actions.
const (
	ActLogin            = "login"
	ActLoginFailed      = "login_failed"
	ActTwoFactorFailed  = "two_factor_failed"
	ActBlocked          = "blocked"
	ActLogout           = "logout"
	ActPasswordChanged  = "password_changed"
	ActPasswordReset    = "password_reset"
	ActTwoFactorOn      = "two_factor_enabled"
	ActTwoFactorOff     = "two_factor_disabled"
	ActTwoFactorReset   = "two_factor_reset"
	ActRecoveryUsed     = "recovery_code_used"
	ActRecoveryRenewed  = "recovery_codes_renewed"
	ActSessionRevoked   = "session_revoked"
	ActSessionsRevoked  = "sessions_revoked"
	ActOutputsRotated   = "outputs_rotated"
	ActAPIKeyCreated    = "api_key_created"
	ActAPIKeyDeleted    = "api_key_deleted"
	ActUnblocked        = "unblocked"
	ActSettingChanged   = "setting_changed"
	ActUserDisabled     = "user_disabled"
	ActUserDeleted      = "user_deleted"
	ActUserCreated      = "user_created"
	ActNewDevice        = "new_device"
	ActSharingSuspected = "sharing_suspected"
	ActTVPaired         = "tv_paired"
)

// LogEntry is one line of the sign-in and security log.
type LogEntry struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	UserID    *int64    `json:"user_id"`
	Username  string    `json:"username"`
	Action    string    `json:"action"`
	OK        bool      `json:"ok"`
	ClientIP  string    `json:"client_ip"`
	UserAgent string    `json:"user_agent"`
	Detail    string    `json:"detail"`
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Log writes an entry. At defaults to now; usernames are normalised.
func (st *Store) Log(ctx context.Context, e LogEntry) error {
	if e.At.IsZero() {
		e.At = st.now()
	}
	var uid any
	if e.UserID != nil && *e.UserID != 0 {
		uid = *e.UserID
	}
	_, err := st.db.ExecContext(ctx, `INSERT INTO auth_log (at, user_id, username, action, ok, client_ip, user_agent, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, e.At.UTC(), uid, clip(NormalizeUsername(e.Username), 64), e.Action, e.OK,
		clip(e.ClientIP, 64), clip(e.UserAgent, 300), clip(e.Detail, 300))
	return err
}

// LogQuery filters ListLog. Zero values match everything.
type LogQuery struct {
	UserID   int64
	ClientIP string
	Actions  []string
	Failed   bool // only entries that weren't ok
	Before   int64
	Limit    int
}

// ListLog returns entries newest first. Page with Before = last id.
func (st *Store) ListLog(ctx context.Context, q LogQuery) ([]LogEntry, error) {
	where, args := []string{"1 = 1"}, []any{}
	if q.UserID != 0 {
		where, args = append(where, "user_id = ?"), append(args, q.UserID)
	}
	if q.ClientIP != "" {
		where, args = append(where, "client_ip = ?"), append(args, q.ClientIP)
	}
	if len(q.Actions) > 0 {
		where = append(where, "action IN (?"+strings.Repeat(", ?", len(q.Actions)-1)+")")
		for _, a := range q.Actions {
			args = append(args, a)
		}
	}
	if q.Failed {
		where, args = append(where, "ok = ?"), append(args, false)
	}
	if q.Before > 0 {
		where, args = append(where, "id < ?"), append(args, q.Before)
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	cond := " WHERE " + strings.Join(where, " AND ")
	//nolint:gosec // G202: cond is fixed clauses with ? placeholders
	query := `SELECT id, at, user_id, username, action, ok, client_ip, user_agent, detail
		FROM auth_log` + cond + ` ORDER BY id DESC LIMIT ?`
	rows, err := st.db.QueryContext(ctx, query, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []LogEntry{}
	for rows.Next() {
		var (
			e   LogEntry
			uid sql.NullInt64
		)
		if err := rows.Scan(&e.ID, &e.At, &uid, &e.Username, &e.Action, &e.OK, &e.ClientIP, &e.UserAgent, &e.Detail); err != nil {
			return nil, err
		}
		e.At = e.At.UTC()
		if uid.Valid {
			v := uid.Int64
			e.UserID = &v
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// KnownIP reports whether userID signed in successfully from ip since.
func (st *Store) KnownIP(ctx context.Context, userID int64, ip string, since time.Time) bool {
	if userID == 0 || ip == "" {
		return false
	}
	var n int
	err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_log WHERE user_id = ? AND client_ip = ? AND action = ? AND ok = ? AND at >= ?`,
		userID, ip, ActLogin, true, since.UTC()).Scan(&n)
	return err == nil && n > 0
}

// SignInAgents returns the user agents of userID's successful sign-ins
// since, plus their sessions' (so a first sign-in after this feature isn't
// "new" for a browser that was already signed in).
func (st *Store) SignInAgents(ctx context.Context, userID int64, since time.Time) ([]string, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT DISTINCT user_agent FROM auth_log WHERE user_id = ? AND action = ? AND ok = ? AND at >= ?
		UNION SELECT DISTINCT user_agent FROM sessions WHERE user_id = ?`, userID, ActLogin, true, since.UTC(), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var ua string
		if err := rows.Scan(&ua); err != nil {
			return nil, err
		}
		out = append(out, ua)
	}
	return out, rows.Err()
}

// LogRetention is how long the sign-in log keeps entries.
const LogRetention = 90 * 24 * time.Hour

// PurgeLog deletes old log entries and stale blocks. Run it periodically.
func (st *Store) PurgeLog(ctx context.Context) error {
	now := st.now().UTC()
	if _, err := st.db.ExecContext(ctx, `DELETE FROM auth_log WHERE at < ?`, now.Add(-LogRetention)); err != nil {
		return err
	}
	_, err := st.db.ExecContext(ctx, `DELETE FROM auth_blocks WHERE blocked_until < ? AND last_strike_at < ?`, now, now.Add(-strikeMemory))
	return err
}

// ---- Saved sign-in blocks ----

// Each time an IP trips the failure limit it gets a strike; strikes within
// a week add up, and each one blocks the IP longer.
const strikeMemory = 7 * 24 * time.Hour

var strikeBlocks = []time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour}

// BlockFor is how long an IP with n strikes is blocked.
func BlockFor(strikes int) time.Duration {
	if strikes < 1 {
		strikes = 1
	}
	if strikes > len(strikeBlocks) {
		strikes = len(strikeBlocks)
	}
	return strikeBlocks[strikes-1]
}

// Block is an IP's sign-in block record.
type Block struct {
	ClientIP     string    `json:"client_ip"`
	Strikes      int       `json:"strikes"`
	BlockedUntil time.Time `json:"blocked_until"`
	LastStrikeAt time.Time `json:"last_strike_at"`
	LastUsername string    `json:"last_username"`
	Active       bool      `json:"active"`
}

// IPBlocked reports whether ip is blocked and for how long.
func (st *Store) IPBlocked(ctx context.Context, ip string) (bool, time.Duration) {
	var until time.Time
	err := st.db.QueryRowContext(ctx, `SELECT blocked_until FROM auth_blocks WHERE client_ip = ?`, ip).Scan(&until)
	if err != nil {
		return false, 0
	}
	if d := until.Sub(st.now()); d > 0 {
		return true, d
	}
	return false, 0
}

// Strike records that ip tripped the failure limit and blocks it.
func (st *Store) Strike(ctx context.Context, ip, username string) (Block, error) {
	now := st.now().UTC()
	b := Block{ClientIP: ip, LastStrikeAt: now, LastUsername: clip(NormalizeUsername(username), 64), Strikes: 1}
	var (
		strikes int
		last    time.Time
	)
	err := st.db.QueryRowContext(ctx, `SELECT strikes, last_strike_at FROM auth_blocks WHERE client_ip = ?`, ip).Scan(&strikes, &last)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return b, err
	}
	if exists && now.Sub(last) < strikeMemory {
		b.Strikes = strikes + 1
	}
	b.BlockedUntil = now.Add(BlockFor(b.Strikes))
	b.Active = true
	if exists {
		_, err = st.db.ExecContext(ctx, `UPDATE auth_blocks SET strikes = ?, blocked_until = ?, last_strike_at = ?, last_username = ? WHERE client_ip = ?`,
			b.Strikes, b.BlockedUntil, now, b.LastUsername, ip)
	} else {
		_, err = st.db.ExecContext(ctx, `INSERT INTO auth_blocks (client_ip, strikes, blocked_until, last_strike_at, last_username) VALUES (?, ?, ?, ?, ?)`,
			ip, b.Strikes, b.BlockedUntil, now, b.LastUsername)
	}
	return b, err
}

// ListBlocks returns IPs blocked now or with strikes in the last week,
// blocked ones first.
func (st *Store) ListBlocks(ctx context.Context) ([]Block, error) {
	now := st.now().UTC()
	rows, err := st.db.QueryContext(ctx, `SELECT client_ip, strikes, blocked_until, last_strike_at, last_username FROM auth_blocks
		WHERE blocked_until > ? OR last_strike_at > ? ORDER BY blocked_until DESC`, now, now.Add(-strikeMemory))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Block{}
	for rows.Next() {
		var b Block
		if err := rows.Scan(&b.ClientIP, &b.Strikes, &b.BlockedUntil, &b.LastStrikeAt, &b.LastUsername); err != nil {
			return nil, err
		}
		b.BlockedUntil, b.LastStrikeAt = b.BlockedUntil.UTC(), b.LastStrikeAt.UTC()
		b.Active = b.BlockedUntil.After(now)
		out = append(out, b)
	}
	return out, rows.Err()
}

// Unblock forgets an IP's block and strikes.
func (st *Store) Unblock(ctx context.Context, ip string) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM auth_blocks WHERE client_ip = ?`, ip)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

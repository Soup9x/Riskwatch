// Package auth holds local users, browser sessions, API keys and the
// per-user output tokens that protect playlist, guide and stream URLs.
//
// Secrets are never stored in clear except output tokens, which must be shown
// again to build URLs: passwords are PBKDF2 hashes, and session cookies and
// API keys are stored as SHA-256 digests (they are long random values, so a
// fast hash is enough).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/secrets"
)

// Roles.
const (
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

// Session and key lifetimes.
const (
	// SessionTTL is how long a session lasts without being used.
	SessionTTL = 30 * 24 * time.Hour
	// touchEvery limits how often last_seen/expiry are written.
	touchEvery = 5 * time.Minute
	// APIKeyPrefix starts every API key, so leaked keys are easy to grep for.
	APIKeyPrefix = "rwk_"
)

// Errors returned to API callers.
var (
	ErrNotFound      = errors.New("user not found")
	ErrInvalidLogin  = errors.New("wrong username or password")
	ErrUnauthorized  = errors.New("not signed in")
	ErrSetupDone     = errors.New("setup is already complete; sign in instead")
	ErrConflict      = errors.New("that username is taken")
	ErrWrongPassword = errors.New("current password is wrong")
)

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// User is an account as shown in the API.
type User struct {
	ID         int64  `json:"id"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	Enabled    bool   `json:"enabled"`
	MaxStreams int    `json:"max_streams"`
	// TwoFactor reports whether sign-in needs an authenticator code.
	TwoFactor   bool       `json:"two_factor"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// IsAdmin reports whether u may change settings and see other users.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// UserInput creates or updates a user. Nil fields are unchanged on update.
type UserInput struct {
	Username   *string `json:"username"`
	Password   *string `json:"password"`
	Role       *string `json:"role"`
	Enabled    *bool   `json:"enabled"`
	MaxStreams *int    `json:"max_streams"`
}

// Store is the auth repository.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// Iterations is the PBKDF2 work factor for new hashes; 0 means
	// DefaultIterations. Tests lower it.
	Iterations int
	// dummyHash is verified when a username doesn't exist, so a failed login
	// takes the same time either way.
	dummyOnce sync.Once
	dummyHash string
	// Box seals TOTP secrets. Without a key, 2FA can't be turned on.
	Box    *secrets.Box
	tfOnce sync.Once
	tf     *twoFactorState
}

// NewStore returns a Store.
func NewStore(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

func (st *Store) hash(password string) (string, error) { return hashPassword(password, st.Iterations) }

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// NormalizeUsername lowercases and trims a username.
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func validUsername(s string) error {
	if !usernameRe.MatchString(s) {
		return invalid("username must be 2-32 characters: letters, digits, dot, dash or underscore, starting with a letter or digit")
	}
	return nil
}

// MinPasswordLen is the shortest accepted password.
const MinPasswordLen = 8

func validPassword(p string) error {
	if len(p) < MinPasswordLen || len(p) > 256 {
		return invalid("password must be %d-256 characters", MinPasswordLen)
	}
	return nil
}

// randomToken returns n random bytes, hex encoded (safe in URL paths and as
// an Xtream password in any client).
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

const userCols = `id, username, role, enabled, max_streams, totp_secret_enc <> '', last_login_at, created_at, updated_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var (
		u    User
		last sql.NullTime
	)
	err := row.Scan(&u.ID, &u.Username, &u.Role, &u.Enabled, &u.MaxStreams, &u.TwoFactor, &last, &u.CreatedAt, &u.UpdatedAt)
	if last.Valid {
		t := last.Time.UTC()
		u.LastLoginAt = &t
	}
	u.CreatedAt, u.UpdatedAt = u.CreatedAt.UTC(), u.UpdatedAt.UTC()
	return u, err
}

// CountUsers returns how many users exist. Zero means first-run setup.
func (st *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// ListUsers returns all users by username.
func (st *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetUser returns one user.
func (st *Store) GetUser(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(st.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// Setup creates the first admin. It fails with ErrSetupDone once any user
// exists; the check and insert share a transaction so two racing setups
// can't both win.
func (st *Store) Setup(ctx context.Context, username, password string) (User, error) {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return User{}, err
	}
	if n > 0 {
		return User{}, ErrSetupDone
	}
	role, enabled := RoleAdmin, true
	id, err := st.insertUser(ctx, tx, UserInput{Username: &username, Password: &password, Role: &role, Enabled: &enabled})
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return st.GetUser(ctx, id)
}

// CreateUser adds a user. Role defaults to viewer.
func (st *Store) CreateUser(ctx context.Context, in UserInput) (User, error) {
	id, err := st.insertUser(ctx, st.db, in)
	if err != nil {
		return User{}, err
	}
	return st.GetUser(ctx, id)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (st *Store) insertUser(ctx context.Context, q execer, in UserInput) (int64, error) {
	if in.Username == nil || in.Password == nil {
		return 0, invalid("username and password are required")
	}
	name := NormalizeUsername(*in.Username)
	if err := validUsername(name); err != nil {
		return 0, err
	}
	if err := validPassword(*in.Password); err != nil {
		return 0, err
	}
	u := User{Role: RoleViewer, Enabled: true}
	if err := applyUserInput(&u, in); err != nil {
		return 0, err
	}
	var exists int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username = ?`, name).Scan(&exists); err != nil {
		return 0, err
	}
	if exists > 0 {
		return 0, ErrConflict
	}
	hash, err := st.hash(*in.Password)
	if err != nil {
		return 0, err
	}
	token, err := randomToken(20)
	if err != nil {
		return 0, err
	}
	now := st.now().UTC()
	res, err := q.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, enabled, max_streams, output_token, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, name, hash, u.Role, u.Enabled, u.MaxStreams, token, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func applyUserInput(u *User, in UserInput) error {
	if in.Role != nil {
		if *in.Role != RoleAdmin && *in.Role != RoleViewer {
			return invalid("role must be admin or viewer")
		}
		u.Role = *in.Role
	}
	if in.Enabled != nil {
		u.Enabled = *in.Enabled
	}
	if in.MaxStreams != nil {
		if *in.MaxStreams < 0 || *in.MaxStreams > 1000 {
			return invalid("max_streams must be 0 (unlimited) to 1000")
		}
		u.MaxStreams = *in.MaxStreams
	}
	return nil
}

// UpdateUser applies an admin's change to user id. It refuses to leave the
// server without an enabled admin. A password change or disabling signs the
// user out everywhere.
func (st *Store) UpdateUser(ctx context.Context, id int64, in UserInput) (User, error) {
	u, err := st.GetUser(ctx, id)
	if err != nil {
		return u, err
	}
	wasAdmin := u.IsAdmin() && u.Enabled
	if in.Username != nil && NormalizeUsername(*in.Username) != u.Username {
		return u, invalid("usernames cannot be changed")
	}
	if err := applyUserInput(&u, in); err != nil {
		return u, err
	}
	if wasAdmin && (!u.IsAdmin() || !u.Enabled) {
		if err := st.requireOtherAdmin(ctx, id); err != nil {
			return u, err
		}
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return u, err
	}
	defer func() { _ = tx.Rollback() }()
	now := st.now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, enabled = ?, max_streams = ?, updated_at = ? WHERE id = ?`,
		u.Role, u.Enabled, u.MaxStreams, now, id); err != nil {
		return u, err
	}
	signOut := !u.Enabled
	if in.Password != nil {
		if err := validPassword(*in.Password); err != nil {
			return u, err
		}
		hash, err := st.hash(*in.Password)
		if err != nil {
			return u, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
			return u, err
		}
		signOut = true
	}
	if signOut {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
			return u, err
		}
	}
	if err := tx.Commit(); err != nil {
		return u, err
	}
	return st.GetUser(ctx, id)
}

func (st *Store) requireOtherAdmin(ctx context.Context, id int64) error {
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = ? AND enabled = ? AND id <> ?`,
		RoleAdmin, true, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("this is the last enabled admin; make someone else an admin first")
	}
	return nil
}

// DeleteUser removes a user with their sessions and API keys.
func (st *Store) DeleteUser(ctx context.Context, id int64) error {
	u, err := st.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if u.IsAdmin() && u.Enabled {
		if err := st.requireOtherAdmin(ctx, id); err != nil {
			return err
		}
	}
	_, err = st.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return err
}

// Authenticate checks a username and password and records the login.
func (st *Store) Authenticate(ctx context.Context, username, password string) (User, error) {
	u, err := st.CheckPassword(ctx, username, password)
	if err != nil {
		return u, err
	}
	return st.RecordLogin(ctx, u.ID)
}

// RecordLogin sets a user's last sign-in time.
func (st *Store) RecordLogin(ctx context.Context, id int64) (User, error) {
	if _, err := st.db.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, st.now().UTC(), id); err != nil {
		return User{}, err
	}
	return st.GetUser(ctx, id)
}

// UserID returns the id of an existing username (enabled or not), or 0.
func (st *Store) UserID(ctx context.Context, username string) int64 {
	var id int64
	_ = st.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, NormalizeUsername(username)).Scan(&id)
	return id
}

// CheckPassword checks a username and password without recording a
// sign-in (the second factor may still be missing).
func (st *Store) CheckPassword(ctx context.Context, username, password string) (User, error) {
	var (
		id   int64
		hash string
	)
	err := st.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ? AND enabled = ?`,
		NormalizeUsername(username), true).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		st.burnTime(password)
		return User{}, ErrInvalidLogin
	}
	if err != nil {
		return User{}, err
	}
	ok, err := verifyPassword(password, hash)
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, ErrInvalidLogin
	}
	return st.GetUser(ctx, id)
}

// burnTime verifies against a throwaway hash so unknown usernames take as
// long to reject as wrong passwords.
func (st *Store) burnTime(password string) {
	st.dummyOnce.Do(func() { st.dummyHash, _ = st.hash("riskwatch-dummy-password") })
	_, _ = verifyPassword(password, st.dummyHash)
}

// ChangePassword changes a user's own password after checking the current
// one, and signs out their other sessions.
func (st *Store) ChangePassword(ctx context.Context, id int64, current, next string, keepSession int64) error {
	var hash string
	if err := st.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, id).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	ok, err := verifyPassword(current, hash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrWrongPassword
	}
	if err := validPassword(next); err != nil {
		return err
	}
	newHash, err := st.hash(next)
	if err != nil {
		return err
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, newHash, st.now().UTC(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, id, keepSession); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- Sessions ----

// Session identifies the browser session a request came with.
type Session struct {
	ID        int64
	UserID    int64
	ExpiresAt time.Time
}

// CreateSession starts a session and returns the cookie value.
func (st *Store) CreateSession(ctx context.Context, userID int64, userAgent, clientIP string) (string, Session, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", Session{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := st.now().UTC()
	s := Session{UserID: userID, ExpiresAt: now.Add(SessionTTL)}
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	res, err := st.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, user_agent, client_ip, created_at, last_seen_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, digest(token), userID, userAgent, clientIP, now, now, s.ExpiresAt)
	if err != nil {
		return "", s, err
	}
	s.ID, err = res.LastInsertId()
	return token, s, err
}

// SessionUser returns the enabled user of a live session, sliding its
// expiry forward when used.
func (st *Store) SessionUser(ctx context.Context, token, clientIP string) (User, Session, error) {
	if token == "" {
		return User{}, Session{}, ErrUnauthorized
	}
	var (
		s        Session
		lastSeen time.Time
		enabled  bool
		lastIP   string
	)
	err := st.db.QueryRowContext(ctx, `SELECT s.id, s.user_id, s.expires_at, s.last_seen_at, s.client_ip, u.enabled
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, digest(token)).
		Scan(&s.ID, &s.UserID, &s.ExpiresAt, &lastSeen, &lastIP, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, s, ErrUnauthorized
	}
	if err != nil {
		return User{}, s, err
	}
	now := st.now().UTC()
	if !enabled || !now.Before(s.ExpiresAt) {
		return User{}, s, ErrUnauthorized
	}
	if now.Sub(lastSeen) > touchEvery || (clientIP != "" && clientIP != lastIP) {
		if clientIP == "" {
			clientIP = lastIP
		}
		s.ExpiresAt = now.Add(SessionTTL)
		if _, err := st.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ?, client_ip = ? WHERE id = ?`,
			now, s.ExpiresAt, clientIP, s.ID); err != nil {
			return User{}, s, err
		}
	}
	u, err := st.GetUser(ctx, s.UserID)
	return u, s, err
}

// DeleteSession ends one session (sign out).
func (st *Store) DeleteSession(ctx context.Context, id int64) error {
	_, err := st.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return err
}

// PurgeExpired deletes expired sessions. Run it periodically.
func (st *Store) PurgeExpired(ctx context.Context) error {
	_, err := st.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, st.now().UTC())
	return err
}

// ---- API keys ----

// APIKey describes a key without revealing it.
type APIKey struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// CreateAPIKey makes a key for userID and returns it in full, once.
func (st *Store) CreateAPIKey(ctx context.Context, userID int64, name string) (string, APIKey, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", APIKey{}, invalid("name is required (at most 100 characters)")
	}
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return "", APIKey{}, err
	}
	if n >= 50 {
		return "", APIKey{}, invalid("a user can have at most 50 API keys")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", APIKey{}, err
	}
	key := APIKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	k := APIKey{Name: name, Prefix: key[:len(APIKeyPrefix)+6], CreatedAt: st.now().UTC()}
	res, err := st.db.ExecContext(ctx, `INSERT INTO api_keys (user_id, name, prefix, key_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		userID, k.Name, k.Prefix, digest(key), k.CreatedAt)
	if err != nil {
		return "", k, err
	}
	k.ID, err = res.LastInsertId()
	return key, k, err
}

// ListAPIKeys lists a user's keys, newest first.
func (st *Store) ListAPIKeys(ctx context.Context, userID int64) ([]APIKey, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT id, name, prefix, last_used_at, created_at FROM api_keys WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []APIKey{}
	for rows.Next() {
		var (
			k    APIKey
			last sql.NullTime
		)
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &last, &k.CreatedAt); err != nil {
			return nil, err
		}
		if last.Valid {
			t := last.Time.UTC()
			k.LastUsedAt = &t
		}
		k.CreatedAt = k.CreatedAt.UTC()
		out = append(out, k)
	}
	return out, rows.Err()
}

// DeleteAPIKey revokes one of a user's keys.
func (st *Store) DeleteAPIKey(ctx context.Context, userID, id int64) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// APIKeyUser returns the enabled owner of key.
func (st *Store) APIKeyUser(ctx context.Context, key string) (User, error) {
	if !strings.HasPrefix(key, APIKeyPrefix) {
		return User{}, ErrUnauthorized
	}
	var (
		id, userID int64
		last       sql.NullTime
	)
	err := st.db.QueryRowContext(ctx, `SELECT k.id, k.user_id, k.last_used_at FROM api_keys k JOIN users u ON u.id = k.user_id
		WHERE k.key_hash = ? AND u.enabled = ?`, digest(key), true).Scan(&id, &userID, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	if err != nil {
		return User{}, err
	}
	now := st.now().UTC()
	if !last.Valid || now.Sub(last.Time) > time.Minute {
		if _, err := st.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, now, id); err != nil {
			return User{}, err
		}
	}
	return st.GetUser(ctx, userID)
}

// ---- Output tokens ----

// OutputToken returns the secret in a user's output URLs.
func (st *Store) OutputToken(ctx context.Context, userID int64) (string, error) {
	var t string
	err := st.db.QueryRowContext(ctx, `SELECT output_token FROM users WHERE id = ?`, userID).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return t, err
}

// RotateOutputToken replaces a user's output token, revoking every playlist,
// guide, HDHomeRun and Xtream URL built from the old one.
func (st *Store) RotateOutputToken(ctx context.Context, userID int64) (string, error) {
	t, err := randomToken(20)
	if err != nil {
		return "", err
	}
	res, err := st.db.ExecContext(ctx, `UPDATE users SET output_token = ?, updated_at = ? WHERE id = ?`, t, st.now().UTC(), userID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return t, nil
}

// OutputUser returns the enabled user owning an output token.
func (st *Store) OutputUser(ctx context.Context, token string) (User, error) {
	if len(token) < 20 || len(token) > 128 {
		return User{}, ErrUnauthorized
	}
	u, err := scanUser(st.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE output_token = ? AND enabled = ?`, token, true))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	return u, err
}

// XtreamUser checks Xtream Codes style credentials: the Riskwatch username
// and the user's output token as password.
func (st *Store) XtreamUser(ctx context.Context, username, password string) (User, error) {
	var (
		id    int64
		token string
	)
	err := st.db.QueryRowContext(ctx, `SELECT id, output_token FROM users WHERE username = ? AND enabled = ?`,
		NormalizeUsername(username), true).Scan(&id, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	if err != nil {
		return User{}, err
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(password)) != 1 {
		return User{}, ErrUnauthorized
	}
	return st.GetUser(ctx, id)
}

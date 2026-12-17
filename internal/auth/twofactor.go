package auth

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// Two-factor sign-in with an authenticator app (TOTP) and one-time
// recovery codes. The TOTP secret is sealed with RISKWATCH_SECRET_KEY.

// Issuer names Riskwatch in authenticator apps.
const Issuer = "Riskwatch"

// Two-factor errors.
var (
	ErrInvalidCode   = errors.New("that code is wrong or was already used")
	ErrNoSetup       = errors.New("start two-factor setup again; the last one expired")
	ErrTwoFactorOn   = errors.New("two-factor sign-in is already on")
	ErrTwoFactorOff  = errors.New("two-factor sign-in is off")
	ErrNoSecretKey   = errors.New("two-factor sign-in needs RISKWATCH_SECRET_KEY to be set")
	ErrChallengeGone = errors.New("the sign-in expired; enter your password again")
)

// Lifetimes of the in-memory pieces of 2FA.
const (
	setupTTL        = 15 * time.Minute
	ChallengeTTL    = 5 * time.Minute
	challengeTries  = 5
	keyRequireAdmin = "auth.require_admin_2fa"
)

// TwoFactor is a user's 2FA status.
type TwoFactor struct {
	Enabled       bool       `json:"enabled"`
	EnabledAt     *time.Time `json:"enabled_at"`
	RecoveryCodes int        `json:"recovery_codes_left"`
}

// TOTPSetup is what the user scans or types into the app.
type TOTPSetup struct {
	Secret string `json:"secret"`
	URL    string `json:"otpauth_url"`
}

type pendingSetup struct {
	secret  string
	expires time.Time
}

// challenge is a sign-in waiting for its second factor.
type challenge struct {
	userID  int64
	expires time.Time
	tries   int
}

// twoFactorState is the in-memory part of the Store.
type twoFactorState struct {
	mu         sync.Mutex
	pending    map[int64]pendingSetup
	challenges map[string]*challenge
	// requireAdmin caches the setting: 0 unknown, 1 off, 2 on.
	requireAdmin int
}

func (st *Store) state() *twoFactorState {
	st.tfOnce.Do(func() {
		st.tf = &twoFactorState{pending: map[int64]pendingSetup{}, challenges: map[string]*challenge{}}
	})
	return st.tf
}

func (st *Store) checkPasswordByID(ctx context.Context, id int64, password string) error {
	var hash string
	if err := st.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, id).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	ok, err := verifyPassword(password, hash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrWrongPassword
	}
	return nil
}

// TwoFactorStatus returns whether a user has 2FA and how many recovery
// codes are left.
func (st *Store) TwoFactorStatus(ctx context.Context, userID int64) (TwoFactor, error) {
	var (
		tf  TwoFactor
		enc string
		at  sql.NullTime
	)
	err := st.db.QueryRowContext(ctx, `SELECT totp_secret_enc, totp_enabled_at FROM users WHERE id = ?`, userID).Scan(&enc, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return tf, ErrNotFound
	}
	if err != nil {
		return tf, err
	}
	tf.Enabled = enc != ""
	if at.Valid && tf.Enabled {
		t := at.Time.UTC()
		tf.EnabledAt = &t
	}
	if tf.Enabled {
		err = st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&tf.RecoveryCodes)
	}
	return tf, err
}

// BeginTOTP checks the password and returns a new secret to add to an
// authenticator app. Nothing is saved until EnableTOTP gets a valid code.
func (st *Store) BeginTOTP(ctx context.Context, u User, password string) (TOTPSetup, error) {
	if !st.Box.HasKey() {
		return TOTPSetup{}, ErrNoSecretKey
	}
	if u.TwoFactor {
		return TOTPSetup{}, ErrTwoFactorOn
	}
	if err := st.checkPasswordByID(ctx, u.ID, password); err != nil {
		return TOTPSetup{}, err
	}
	secret, err := newTOTPSecret()
	if err != nil {
		return TOTPSetup{}, err
	}
	s := st.state()
	s.mu.Lock()
	s.pending[u.ID] = pendingSetup{secret: secret, expires: st.now().Add(setupTTL)}
	s.mu.Unlock()
	return TOTPSetup{Secret: secret, URL: otpauthURL(Issuer, u.Username, secret)}, nil
}

// EnableTOTP turns 2FA on once the app shows a matching code, and returns
// fresh recovery codes (shown once).
func (st *Store) EnableTOTP(ctx context.Context, userID int64, code string) ([]string, error) {
	s := st.state()
	now := st.now()
	s.mu.Lock()
	p, ok := s.pending[userID]
	s.mu.Unlock()
	if !ok || now.After(p.expires) {
		return nil, ErrNoSetup
	}
	step, ok := matchTOTP(p.secret, code, now, 0)
	if !ok {
		return nil, ErrInvalidCode
	}
	sealed, err := st.Box.Seal(p.secret)
	if err != nil {
		return nil, err
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret_enc = ?, totp_enabled_at = ?, totp_last_step = ?, updated_at = ?
		WHERE id = ? AND totp_secret_enc = ''`, sealed, now.UTC(), step, now.UTC(), userID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrTwoFactorOn
	}
	codes, err := st.replaceRecoveryCodes(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.pending, userID)
	s.mu.Unlock()
	return codes, nil
}

func (st *Store) replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, userID int64) ([]string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return nil, err
	}
	now := st.now().UTC()
	codes := make([]string, 0, recoveryCodes)
	for range recoveryCodes {
		c, err := newRecoveryCode()
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_recovery_codes (user_id, code_hash, created_at) VALUES (?, ?, ?)`,
			userID, digest(normalizeCode(c)), now); err != nil {
			return nil, err
		}
		codes = append(codes, c)
	}
	return codes, nil
}

// RegenerateRecoveryCodes replaces a user's recovery codes after checking
// their password.
func (st *Store) RegenerateRecoveryCodes(ctx context.Context, userID int64, password string) ([]string, error) {
	if err := st.checkPasswordByID(ctx, userID, password); err != nil {
		return nil, err
	}
	tf, err := st.TwoFactorStatus(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !tf.Enabled {
		return nil, ErrTwoFactorOff
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	codes, err := st.replaceRecoveryCodes(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	return codes, tx.Commit()
}

// DisableTOTP turns a user's 2FA off after checking their password.
func (st *Store) DisableTOTP(ctx context.Context, userID int64, password string) error {
	if err := st.checkPasswordByID(ctx, userID, password); err != nil {
		return err
	}
	return st.ResetTOTP(ctx, userID)
}

// ResetTOTP turns 2FA off without a password (admins, for a user who lost
// their phone and codes).
func (st *Store) ResetTOTP(ctx context.Context, userID int64) error {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret_enc = '', totp_enabled_at = NULL, totp_last_step = 0, updated_at = ? WHERE id = ?`,
		st.now().UTC(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// VerifySecondFactor checks an app code or a recovery code. A recovery code
// is used up; recovery reports that one was used.
func (st *Store) VerifySecondFactor(ctx context.Context, userID int64, code string) (recovery bool, err error) {
	var (
		enc  string
		last int64
	)
	err = st.db.QueryRowContext(ctx, `SELECT totp_secret_enc, totp_last_step FROM users WHERE id = ?`, userID).Scan(&enc, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if enc == "" {
		return false, ErrTwoFactorOff
	}
	c := normalizeCode(code)
	if len(c) == totpDigits {
		secret, err := st.Box.Open(enc)
		if err != nil {
			return false, err
		}
		step, ok := matchTOTP(secret, c, st.now(), last)
		if !ok {
			return false, ErrInvalidCode
		}
		// Only move forward, so two racing sign-ins can't both use one code.
		res, err := st.db.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, userID, step)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return false, ErrInvalidCode
		}
		return false, nil
	}
	res, err := st.db.ExecContext(ctx, `UPDATE user_recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		st.now().UTC(), userID, digest(c))
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrInvalidCode
	}
	return true, nil
}

// ---- Sign-in challenges ----

// NewChallenge starts a sign-in that waits for the second factor. The
// token goes back to the browser; only its digest is kept.
func (st *Store) NewChallenge(userID int64) (string, time.Time, error) {
	token, err := randomToken(24)
	if err != nil {
		return "", time.Time{}, err
	}
	s := st.state()
	now := st.now()
	exp := now.Add(ChallengeTTL)
	s.mu.Lock()
	for k, c := range s.challenges {
		if now.After(c.expires) {
			delete(s.challenges, k)
		}
	}
	s.challenges[digest(token)] = &challenge{userID: userID, expires: exp}
	s.mu.Unlock()
	return token, exp.UTC(), nil
}

// ChallengeUser returns the user a live challenge belongs to.
func (st *Store) ChallengeUser(token string) (int64, error) {
	s := st.state()
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.challenges[digest(token)]
	if c == nil || st.now().After(c.expires) || c.tries >= challengeTries {
		return 0, ErrChallengeGone
	}
	return c.userID, nil
}

// FailChallenge counts a wrong code; after 5 the password must be entered
// again. It reports whether the challenge is now used up.
func (st *Store) FailChallenge(token string) bool {
	s := st.state()
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.challenges[digest(token)]
	if c == nil {
		return true
	}
	c.tries++
	if c.tries >= challengeTries {
		delete(s.challenges, digest(token))
		return true
	}
	return false
}

// EndChallenge forgets a challenge after a successful sign-in.
func (st *Store) EndChallenge(token string) {
	s := st.state()
	s.mu.Lock()
	delete(s.challenges, digest(token))
	s.mu.Unlock()
}

// ---- Require 2FA for admins ----

// RequireAdmin2FA reports whether admins must have 2FA to use admin pages.
func (st *Store) RequireAdmin2FA(ctx context.Context) bool {
	s := st.state()
	s.mu.Lock()
	v := s.requireAdmin
	s.mu.Unlock()
	if v != 0 {
		return v == 2
	}
	var val string
	err := st.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyRequireAdmin).Scan(&val)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false
	}
	on := val == "true"
	s.mu.Lock()
	s.requireAdmin = 1
	if on {
		s.requireAdmin = 2
	}
	s.mu.Unlock()
	return on
}

// SetRequireAdmin2FA changes the setting. Turning it on needs the admin
// doing it to have 2FA, so they can't lock themselves out.
func (st *Store) SetRequireAdmin2FA(ctx context.Context, by User, on bool) error {
	if on && !by.TwoFactor {
		return invalid("turn on two-factor sign-in for your own account first")
	}
	val := "false"
	if on {
		val = "true"
	}
	now := st.now().UTC()
	if _, err := st.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, keyRequireAdmin, val, now); err != nil {
		return err
	}
	s := st.state()
	s.mu.Lock()
	s.requireAdmin = 0
	s.mu.Unlock()
	return nil
}

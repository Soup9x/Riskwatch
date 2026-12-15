// Package providers manages stream sources (M3U URLs, uploaded M3U files and
// Xtream Codes accounts): their encrypted credentials, scheduled refreshes,
// the last-known-good stream snapshot and the diff of each refresh.
package providers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/xtream"
)

// Kind is the type of provider.
type Kind string

// Provider kinds.
const (
	KindM3UURL    Kind = "m3u_url"
	KindM3UUpload Kind = "m3u_upload"
	KindXtream    Kind = "xtream"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool {
	return k == KindM3UURL || k == KindM3UUpload || k == KindXtream
}

// Errors returned to API callers.
var (
	ErrNotFound          = errors.New("provider not found")
	ErrAlreadyRefreshing = errors.New("a refresh of this provider is already running")
)

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Provider is a stream source as shown to admins. It never carries secrets.
type Provider struct {
	ID                     int64      `json:"id"`
	Name                   string     `json:"name"`
	Kind                   Kind       `json:"kind"`
	Enabled                bool       `json:"enabled"`
	SourceHost             string     `json:"source_host"`
	Username               string     `json:"username"`
	UserAgent              string     `json:"user_agent"`
	MaxConnections         int        `json:"max_connections"`
	RefreshIntervalMinutes int        `json:"refresh_interval_minutes"`
	AccountStatus          string     `json:"account_status"`
	AccountExpiresAt       *time.Time `json:"account_expires_at"`
	AccountMaxConnections  *int       `json:"account_max_connections"`
	LastRefreshAt          *time.Time `json:"last_refresh_at"`
	LastSuccessAt          *time.Time `json:"last_success_at"`
	LastError              string     `json:"last_error"`
	StreamCount            int        `json:"stream_count"`
	GroupCount             int        `json:"group_count"`
	Refreshing             bool       `json:"refreshing"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// Input creates or updates a provider. Nil fields are left unchanged on
// update. Credentials are write-only: an empty Password on update keeps the
// stored one.
type Input struct {
	Name                   *string `json:"name"`
	Kind                   *Kind   `json:"kind"`
	Enabled                *bool   `json:"enabled"`
	URL                    *string `json:"url"`
	Server                 *string `json:"server"`
	Username               *string `json:"username"`
	Password               *string `json:"password"`
	UserAgent              *string `json:"user_agent"`
	MaxConnections         *int    `json:"max_connections"`
	RefreshIntervalMinutes *int    `json:"refresh_interval_minutes"`
}

// credentials are sealed as JSON in providers.credentials_enc.
type credentials struct {
	URL      string `json:"url,omitempty"`
	Server   string `json:"server,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

func (c credentials) account() xtream.Account {
	return xtream.Account{Server: c.Server, Username: c.Username, Password: c.Password}
}

// Limits for provider settings.
const (
	MinRefreshMinutes     = 15
	MaxRefreshMinutes     = 7 * 24 * 60
	DefaultRefreshMinutes = 720
)

// Store is the provider repository.
type Store struct {
	db  *sql.DB
	box *secrets.Box
	now func() time.Time
}

// NewStore returns a Store.
func NewStore(db *sql.DB, box *secrets.Box, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, box: box, now: now}
}

const providerCols = `p.id, p.name, p.kind, p.enabled, p.credentials_enc, p.user_agent, p.max_connections,
	p.refresh_interval_minutes, p.account_status, p.account_expires_at, p.account_max_connections,
	p.last_refresh_at, p.last_success_at, p.last_error, p.created_at, p.updated_at,
	(SELECT COUNT(*) FROM streams s WHERE s.provider_id = p.id AND s.removed_at IS NULL),
	(SELECT COUNT(DISTINCT s.group_title) FROM streams s WHERE s.provider_id = p.id AND s.removed_at IS NULL)`

type scanner interface{ Scan(dest ...any) error }

func (st *Store) scan(row scanner) (Provider, error) {
	var (
		p                        Provider
		credEnc                  string
		expires, lastRef, lastOK sql.NullTime
		accMax                   sql.NullInt64
	)
	err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.Enabled, &credEnc, &p.UserAgent, &p.MaxConnections,
		&p.RefreshIntervalMinutes, &p.AccountStatus, &expires, &accMax,
		&lastRef, &lastOK, &p.LastError, &p.CreatedAt, &p.UpdatedAt, &p.StreamCount, &p.GroupCount)
	if err != nil {
		return p, err
	}
	p.AccountExpiresAt = timePtr(expires)
	p.LastRefreshAt = timePtr(lastRef)
	p.LastSuccessAt = timePtr(lastOK)
	if accMax.Valid {
		n := int(accMax.Int64)
		p.AccountMaxConnections = &n
	}
	// Show where the provider points without revealing credentials.
	if c, err := st.openCreds(credEnc); err == nil {
		p.SourceHost, p.Username = describe(p.Kind, c)
	}
	return p, nil
}

func describe(k Kind, c credentials) (host, user string) {
	switch k {
	case KindXtream:
		if u, err := url.Parse(c.Server); err == nil {
			host = u.Host
		}
		return host, c.Username
	case KindM3UURL:
		if u, err := url.Parse(c.URL); err == nil {
			host = u.Host
		}
	}
	return host, ""
}

type nullTime struct{ sql.NullTime }

func (t nullTime) ptr() *time.Time { return timePtr(t.NullTime) }

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func (st *Store) openCreds(enc string) (credentials, error) {
	var c credentials
	if enc == "" {
		return c, nil
	}
	raw, err := st.box.Open(enc)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal([]byte(raw), &c)
	return c, err
}

// List returns all providers ordered by name.
func (st *Store) List(ctx context.Context) ([]Provider, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+providerCols+` FROM providers p ORDER BY LOWER(p.name), p.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Provider{}
	for rows.Next() {
		p, err := st.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get returns one provider.
func (st *Store) Get(ctx context.Context, id int64) (Provider, error) {
	p, err := st.scan(st.db.QueryRowContext(ctx, `SELECT `+providerCols+` FROM providers p WHERE p.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// loadCreds returns a provider's kind, user agent and decrypted credentials.
func (st *Store) loadCreds(ctx context.Context, id int64) (Kind, string, credentials, error) {
	var (
		kind    Kind
		ua, enc string
	)
	err := st.db.QueryRowContext(ctx, `SELECT kind, user_agent, credentials_enc FROM providers WHERE id = ?`, id).Scan(&kind, &ua, &enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", credentials{}, ErrNotFound
	}
	if err != nil {
		return "", "", credentials{}, err
	}
	c, err := st.openCreds(enc)
	return kind, ua, c, err
}

// Create validates in and inserts a provider.
func (st *Store) Create(ctx context.Context, in Input) (Provider, error) {
	if !st.box.HasKey() {
		return Provider{}, secrets.ErrNoKey
	}
	if in.Kind == nil || !in.Kind.Valid() {
		return Provider{}, invalid("kind must be m3u_url, m3u_upload or xtream")
	}
	p := Provider{Kind: *in.Kind, Enabled: true, MaxConnections: 1, RefreshIntervalMinutes: DefaultRefreshMinutes}
	var c credentials
	if err := applyInput(&p, &c, in, true); err != nil {
		return Provider{}, err
	}
	enc, err := st.sealCreds(c)
	if err != nil {
		return Provider{}, err
	}
	now := st.now().UTC()
	res, err := st.db.ExecContext(ctx, `INSERT INTO providers
		(name, kind, enabled, credentials_enc, user_agent, max_connections, refresh_interval_minutes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Kind, p.Enabled, enc, p.UserAgent, p.MaxConnections, p.RefreshIntervalMinutes, now, now)
	if err != nil {
		return Provider{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Provider{}, err
	}
	return st.Get(ctx, id)
}

// Update applies a partial update.
func (st *Store) Update(ctx context.Context, id int64, in Input) (Provider, error) {
	p, err := st.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if in.Kind != nil && *in.Kind != p.Kind {
		return p, invalid("a provider's kind cannot be changed; create a new provider instead")
	}
	_, _, c, err := st.loadCreds(ctx, id)
	if err != nil {
		return p, err
	}
	if err := applyInput(&p, &c, in, false); err != nil {
		return p, err
	}
	enc, err := st.sealCreds(c)
	if err != nil {
		return p, err
	}
	_, err = st.db.ExecContext(ctx, `UPDATE providers SET name = ?, enabled = ?, credentials_enc = ?, user_agent = ?,
		max_connections = ?, refresh_interval_minutes = ?, updated_at = ? WHERE id = ?`,
		p.Name, p.Enabled, enc, p.UserAgent, p.MaxConnections, p.RefreshIntervalMinutes, st.now().UTC(), id)
	if err != nil {
		return p, err
	}
	return st.Get(ctx, id)
}

func (st *Store) sealCreds(c credentials) (string, error) {
	if c == (credentials{}) {
		return "", nil
	}
	// The JSON is sealed immediately and never stored or logged in clear.
	b, err := json.Marshal(c) //nolint:gosec // G117: credentials are encrypted below

	if err != nil {
		return "", err
	}
	return st.box.Seal(string(b))
}

func applyInput(p *Provider, c *credentials, in Input, create bool) error {
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if p.Name == "" || len(p.Name) > 100 {
		return invalid("name is required (at most 100 characters)")
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if in.UserAgent != nil {
		p.UserAgent = strings.TrimSpace(*in.UserAgent)
	}
	if in.MaxConnections != nil {
		p.MaxConnections = *in.MaxConnections
	}
	if p.MaxConnections < 0 || p.MaxConnections > 1000 {
		return invalid("max_connections must be 0 (unlimited) to 1000")
	}
	if in.RefreshIntervalMinutes != nil {
		p.RefreshIntervalMinutes = *in.RefreshIntervalMinutes
	}
	if p.RefreshIntervalMinutes != 0 && (p.RefreshIntervalMinutes < MinRefreshMinutes || p.RefreshIntervalMinutes > MaxRefreshMinutes) {
		return invalid("refresh_interval_minutes must be 0 (manual only) or %d-%d", MinRefreshMinutes, MaxRefreshMinutes)
	}

	switch p.Kind {
	case KindM3UURL:
		if in.URL != nil {
			u := strings.TrimSpace(*in.URL)
			parsed, err := url.Parse(u)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				return invalid("url must be an http(s) URL")
			}
			c.URL = u
		}
		if create && c.URL == "" {
			return invalid("url is required for an M3U URL provider")
		}
	case KindXtream:
		if in.Server != nil {
			s, err := xtream.NormalizeServer(*in.Server)
			if err != nil {
				return invalid("server: %v", err)
			}
			c.Server = s
		}
		if in.Username != nil {
			c.Username = strings.TrimSpace(*in.Username)
		}
		if in.Password != nil && *in.Password != "" {
			c.Password = *in.Password
		}
		if c.Server == "" || c.Username == "" || c.Password == "" {
			return invalid("server, username and password are required for an Xtream provider")
		}
	case KindM3UUpload:
		p.RefreshIntervalMinutes = 0 // nothing to re-fetch; re-upload to refresh
	}
	return nil
}

// Delete removes a provider, its streams and their channel links. Channels
// themselves are kept.
func (st *Store) Delete(ctx context.Context, id int64) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Group is a provider group title with its active stream count.
type Group struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Groups lists a provider's group titles.
func (st *Store) Groups(ctx context.Context, id int64) ([]Group, error) {
	if _, err := st.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := st.db.QueryContext(ctx, `SELECT group_title, COUNT(*) FROM streams
		WHERE provider_id = ? AND removed_at IS NULL GROUP BY group_title ORDER BY group_title`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.Name, &g.Count); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// keyCheckSetting stores a sealed marker so a changed RISKWATCH_SECRET_KEY is
// detected at startup instead of at the next refresh.
const keyCheckSetting = "secret_key_check"

// CheckKey verifies that box can open values sealed earlier, storing a
// marker on first use. It returns secrets.ErrDecrypt when the key changed.
func CheckKey(ctx context.Context, db *sql.DB, box *secrets.Box, now time.Time) error {
	if !box.HasKey() {
		return nil
	}
	var sealed string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyCheckSetting).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		v, err := box.Seal("riskwatch")
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)`, keyCheckSetting, v, now.UTC())
		return err
	}
	if err != nil {
		return err
	}
	_, err = box.Open(sealed)
	return err
}

// GuideURL returns the XMLTV guide URL published by an Xtream Codes provider
// and the provider's user agent. The URL embeds credentials: never log it.
func (st *Store) GuideURL(ctx context.Context, id int64) (guideURL, userAgent string, err error) {
	kind, ua, c, err := st.loadCreds(ctx, id)
	if err != nil {
		return "", "", err
	}
	if kind != KindXtream {
		return "", "", invalid("only Xtream Codes providers publish a guide; add the M3U provider's XMLTV URL as its own source")
	}
	return xtream.GuideURL(c.account()), ua, nil
}

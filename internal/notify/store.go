package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/webpush"
)

// Kind is the type of destination.
type Kind string

// Destination kinds.
const (
	KindDiscord Kind = "discord"
	KindNtfy    Kind = "ntfy"
	KindGotify  Kind = "gotify"
	KindWebhook Kind = "webhook"
	// KindWebPush is a browser or home-screen web app (iPhone, iPad,
	// desktop) that subscribed with the Push API.
	KindWebPush Kind = "webpush"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool {
	return k == KindDiscord || k == KindNtfy || k == KindGotify || k == KindWebhook || k == KindWebPush
}

// Limits and defaults.
const (
	DefaultDedupMinutes  = 10
	MaxDedupMinutes      = 24 * 60
	DefaultRatePerMinute = 10
	MaxRatePerMinute     = 60
	DefaultNtfyServer    = "https://ntfy.sh"
)

// ErrNotFound is returned for an unknown destination.
var ErrNotFound = errors.New("notification destination not found")

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Destination is where notifications go, as shown to admins. It never
// carries the URL, token or signing secret.
type Destination struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Kind          Kind       `json:"kind"`
	Enabled       bool       `json:"enabled"`
	Target        string     `json:"target"`
	HasToken      bool       `json:"has_token"`
	HasSecret     bool       `json:"has_secret"`
	Topics        []string   `json:"topics"`
	DedupMinutes  int        `json:"dedup_minutes"`
	RatePerMinute int        `json:"rate_per_minute"`
	LastSentAt    *time.Time `json:"last_sent_at"`
	LastError     string     `json:"last_error"`
	LastErrorAt   *time.Time `json:"last_error_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	// UserID is set on a user's own destination (see Store.Owned).
	UserID *int64 `json:"-"`
}

// Input creates or updates a destination. Nil fields are left unchanged on
// update. URL, Server, Topic, Token and Secret are write-only.
type Input struct {
	Name    *string `json:"name"`
	Kind    *Kind   `json:"kind"`
	Enabled *bool   `json:"enabled"`
	URL     *string `json:"url"`
	Server  *string `json:"server"`
	Topic   *string `json:"topic"`
	Token   *string `json:"token"`
	Secret  *string `json:"secret"`
	// Push subscription (webpush): the endpoint and the browser's keys.
	Endpoint      *string   `json:"endpoint"`
	P256dh        *string   `json:"p256dh"`
	Auth          *string   `json:"auth"`
	Topics        *[]string `json:"topics"`
	DedupMinutes  *int      `json:"dedup_minutes"`
	RatePerMinute *int      `json:"rate_per_minute"`
}

// config is sealed as JSON in config_enc.
type config struct {
	URL    string `json:"url,omitempty"`    // discord, webhook
	Server string `json:"server,omitempty"` // ntfy, gotify
	Topic  string `json:"topic,omitempty"`  // ntfy
	Token  string `json:"token,omitempty"`  // ntfy (optional), gotify
	Secret string `json:"secret,omitempty"` // webhook signing (optional)
	// webpush subscription
	Endpoint string `json:"endpoint,omitempty"`
	P256dh   string `json:"p256dh,omitempty"`
	Auth     string `json:"auth,omitempty"`
}

func (c config) subscription() webpush.Subscription {
	return webpush.Subscription{Endpoint: c.Endpoint, P256dh: c.P256dh, Auth: c.Auth}
}

// target is the host shown in the UI.
func (c config) target(k Kind) string {
	raw := c.URL
	if k == KindNtfy || k == KindGotify {
		raw = c.Server
	}
	if k == KindWebPush {
		raw = c.Endpoint
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func (c config) validate(k Kind) error {
	switch k {
	case KindDiscord, KindWebhook:
		if err := checkURL("url", c.URL); err != nil {
			return err
		}
	case KindNtfy:
		if err := checkURL("server", c.Server); err != nil {
			return err
		}
		if c.Topic == "" {
			return invalid("topic is required for ntfy")
		}
		if strings.ContainsAny(c.Topic, "/?#& ") {
			return invalid("topic must be a single ntfy topic name")
		}
	case KindGotify:
		if err := checkURL("server", c.Server); err != nil {
			return err
		}
		if c.Token == "" {
			return invalid("token (a Gotify application token) is required")
		}
	case KindWebPush:
		if err := c.subscription().Validate(); err != nil {
			return invalid("%s", err.Error())
		}
	}
	return nil
}

func checkURL(field, raw string) error {
	if raw == "" {
		return invalid("%s is required", field)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return invalid("%s must be an http(s) URL", field)
	}
	return nil
}

// Store keeps destinations in the database.
type Store struct {
	db  *sql.DB
	box *secrets.Box
	now func() time.Time
	// owner scopes the store to one user's own destinations; 0 is the
	// shared (admin) ones.
	owner int64
	// onChange is called after any write so the notifier reloads.
	onChange func()
}

// NewStore returns a store. now may be nil.
func NewStore(db *sql.DB, box *secrets.Box, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, box: box, now: now}
}

// Owned returns the store of one user's own destinations. They only carry
// personal topics (game reminders) for that user and are not listed to
// admins; the shared store never shows or changes them.
func (s *Store) Owned(userID int64) *Store {
	c := *s
	c.owner = userID
	return &c
}

// scope is the WHERE condition selecting this store's destinations.
func (s *Store) scope() (string, []any) {
	if s.owner == 0 {
		return "user_id IS NULL", nil
	}
	return "user_id = ?", []any{s.owner}
}

func (s *Store) changed() {
	if s.onChange != nil {
		s.onChange()
	}
}

const destCols = `id, name, kind, enabled, config_enc, target, topics, dedup_minutes, rate_per_minute,
	last_sent_at, last_error, last_error_at, created_at, updated_at, user_id`

type scanner interface{ Scan(...any) error }

func scanDest(sc scanner) (Destination, string, error) {
	var (
		d                  Destination
		sealed, topicsCSV  string
		lastSent, lastErrA sql.NullTime
		userID             sql.NullInt64
	)
	err := sc.Scan(&d.ID, &d.Name, &d.Kind, &d.Enabled, &sealed, &d.Target, &topicsCSV, &d.DedupMinutes, &d.RatePerMinute,
		&lastSent, &d.LastError, &lastErrA, &d.CreatedAt, &d.UpdatedAt, &userID)
	if err != nil {
		return d, "", err
	}
	if userID.Valid {
		d.UserID = &userID.Int64
	}
	d.Topics = splitTopics(topicsCSV)
	if lastSent.Valid {
		t := lastSent.Time.UTC()
		d.LastSentAt = &t
	}
	if lastErrA.Valid {
		t := lastErrA.Time.UTC()
		d.LastErrorAt = &t
	}
	d.CreatedAt, d.UpdatedAt = d.CreatedAt.UTC(), d.UpdatedAt.UTC()
	return d, sealed, nil
}

func splitTopics(csv string) []string {
	out := []string{}
	for _, k := range strings.Split(csv, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// open decrypts a sealed config and fills the has_* flags.
func (s *Store) open(d *Destination, sealed string) (config, error) {
	var c config
	plain, err := s.box.Open(sealed)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(plain), &c); err != nil {
		return c, fmt.Errorf("decode destination config: %w", err)
	}
	d.HasToken, d.HasSecret = c.Token != "", c.Secret != ""
	return c, nil
}

// List returns the store's destinations, by name.
func (s *Store) List(ctx context.Context) ([]Destination, error) {
	where, args := s.scope()
	//nolint:gosec // G202: the scope is a constant condition
	rows, err := s.db.QueryContext(ctx, `SELECT `+destCols+` FROM notification_destinations WHERE `+where+`
		ORDER BY LOWER(name), id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Destination{}
	for rows.Next() {
		d, sealed, err := scanDest(rows)
		if err != nil {
			return nil, err
		}
		// A key mismatch must not hide the list; flags just stay false.
		_, _ = s.open(&d, sealed)
		out = append(out, d)
	}
	return out, rows.Err()
}

// Get returns one destination.
func (s *Store) Get(ctx context.Context, id int64) (Destination, error) {
	d, _, err := s.get(ctx, id)
	return d, err
}

func (s *Store) get(ctx context.Context, id int64) (Destination, string, error) {
	where, args := s.scope()
	//nolint:gosec // G202: the scope is a constant condition
	d, sealed, err := scanDest(s.db.QueryRowContext(ctx, `SELECT `+destCols+` FROM notification_destinations
		WHERE id = ? AND `+where, append([]any{id}, args...)...))
	if errors.Is(err, sql.ErrNoRows) {
		return d, "", ErrNotFound
	}
	if err != nil {
		return d, "", err
	}
	_, _ = s.open(&d, sealed)
	return d, sealed, nil
}

// withConfig is a destination with its decrypted config, for sending.
type withConfig struct {
	Destination
	cfg config
}

// loadEnabled returns every enabled destination, shared and personal, with
// their configs. Ones whose
// config cannot be opened are returned in bad.
func (s *Store) loadEnabled(ctx context.Context) (ok []withConfig, bad map[int64]error, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+destCols+` FROM notification_destinations WHERE enabled = ? ORDER BY id`, true)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	bad = map[int64]error{}
	for rows.Next() {
		d, sealed, err := scanDest(rows)
		if err != nil {
			return nil, nil, err
		}
		c, err := s.open(&d, sealed)
		if err != nil {
			bad[d.ID] = err
			continue
		}
		ok = append(ok, withConfig{d, c})
	}
	return ok, bad, rows.Err()
}

func (s *Store) loadOne(ctx context.Context, id int64) (withConfig, error) {
	d, sealed, err := s.get(ctx, id)
	if err != nil {
		return withConfig{}, err
	}
	c, err := s.open(&d, sealed)
	if err != nil {
		return withConfig{}, err
	}
	return withConfig{d, c}, nil
}

func normTopics(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, k := range in {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		if _, ok := topicByKey(k); !ok {
			return nil, invalid("unknown notification topic %q", k)
		}
		seen[k] = true
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// apply is applyInput plus the rule that a user's own destination carries
// exactly the personal topics.
func (s *Store) apply(d *Destination, c *config, in Input) error {
	if s.owner != 0 {
		in.Topics = nil
		d.Topics = PersonalTopicKeys()
	}
	return applyInput(d, c, in)
}

// applyInput merges in into d and c, validating the result.
func applyInput(d *Destination, c *config, in Input) error {
	if in.Name != nil {
		d.Name = strings.TrimSpace(*in.Name)
	}
	if in.Kind != nil {
		d.Kind = *in.Kind
	}
	if in.Enabled != nil {
		d.Enabled = *in.Enabled
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&c.URL, in.URL)
	set(&c.Server, in.Server)
	set(&c.Topic, in.Topic)
	set(&c.Token, in.Token)
	set(&c.Secret, in.Secret)
	set(&c.Endpoint, in.Endpoint)
	set(&c.P256dh, in.P256dh)
	set(&c.Auth, in.Auth)
	c.Server = strings.TrimRight(c.Server, "/")
	if in.Topics != nil {
		ts, err := normTopics(*in.Topics)
		if err != nil {
			return err
		}
		d.Topics = ts
	}
	if in.DedupMinutes != nil {
		d.DedupMinutes = *in.DedupMinutes
	}
	if in.RatePerMinute != nil {
		d.RatePerMinute = *in.RatePerMinute
	}

	if d.Name == "" || len(d.Name) > 100 {
		return invalid("name is required (at most 100 characters)")
	}
	if !d.Kind.Valid() {
		return invalid("kind must be discord, ntfy, gotify, webhook or webpush")
	}
	if d.Kind == KindNtfy && c.Server == "" {
		c.Server = DefaultNtfyServer
	}
	// Drop fields the kind does not use, so switching kind leaves no stale
	// secrets behind.
	switch d.Kind {
	case KindDiscord:
		*c = config{URL: c.URL}
	case KindWebhook:
		*c = config{URL: c.URL, Secret: c.Secret}
	case KindNtfy:
		*c = config{Server: c.Server, Topic: c.Topic, Token: c.Token}
	case KindGotify:
		*c = config{Server: c.Server, Token: c.Token}
	case KindWebPush:
		*c = config{Endpoint: c.Endpoint, P256dh: c.P256dh, Auth: c.Auth}
	}
	if err := c.validate(d.Kind); err != nil {
		return err
	}
	if d.DedupMinutes < 0 || d.DedupMinutes > MaxDedupMinutes {
		return invalid("dedup_minutes must be between 0 and %d", MaxDedupMinutes)
	}
	if d.RatePerMinute < 1 || d.RatePerMinute > MaxRatePerMinute {
		return invalid("rate_per_minute must be between 1 and %d", MaxRatePerMinute)
	}
	return nil
}

func (s *Store) seal(c config) (string, error) {
	raw, err := json.Marshal(c) //nolint:gosec // sealed right below, never stored or sent in clear
	if err != nil {
		return "", err
	}
	return s.box.Seal(string(raw))
}

// Create adds a destination. Topics default to DefaultTopicKeys; a user's
// own destination always carries the personal topics.
func (s *Store) Create(ctx context.Context, in Input) (Destination, error) {
	d := Destination{Enabled: true, DedupMinutes: DefaultDedupMinutes, RatePerMinute: DefaultRatePerMinute,
		Topics: DefaultTopicKeys()}
	var c config
	if err := s.apply(&d, &c, in); err != nil {
		return d, err
	}
	var owner any
	if s.owner != 0 {
		owner = s.owner
	}
	sealed, err := s.seal(c)
	if err != nil {
		return d, err
	}
	now := s.now().UTC()
	res, err := s.db.ExecContext(ctx, `INSERT INTO notification_destinations
		(name, kind, enabled, config_enc, target, topics, dedup_minutes, rate_per_minute, created_at, updated_at, user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.Name, d.Kind, d.Enabled, sealed, c.target(d.Kind), strings.Join(d.Topics, ","), d.DedupMinutes, d.RatePerMinute, now, now,
		owner)
	if err != nil {
		return d, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return d, err
	}
	s.changed()
	return s.Get(ctx, id)
}

// Update changes a destination.
func (s *Store) Update(ctx context.Context, id int64, in Input) (Destination, error) {
	d, sealed, err := s.get(ctx, id)
	if err != nil {
		return d, err
	}
	c, err := s.open(&d, sealed)
	if err != nil {
		return d, err
	}
	if err := s.apply(&d, &c, in); err != nil {
		return d, err
	}
	sealed, err = s.seal(c)
	if err != nil {
		return d, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE notification_destinations SET name = ?, kind = ?, enabled = ?, config_enc = ?,
		target = ?, topics = ?, dedup_minutes = ?, rate_per_minute = ?, updated_at = ? WHERE id = ?`,
		d.Name, d.Kind, d.Enabled, sealed, c.target(d.Kind), strings.Join(d.Topics, ","), d.DedupMinutes, d.RatePerMinute,
		s.now().UTC(), id)
	if err != nil {
		return d, err
	}
	s.changed()
	return s.Get(ctx, id)
}

// Delete removes a destination.
func (s *Store) Delete(ctx context.Context, id int64) error {
	where, args := s.scope()
	//nolint:gosec // G202: the scope is a constant condition
	res, err := s.db.ExecContext(ctx, `DELETE FROM notification_destinations WHERE id = ? AND `+where,
		append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.changed()
	return nil
}

// disable turns a destination off (a push subscription that is gone).
func (s *Store) disable(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notification_destinations SET enabled = ?, updated_at = ? WHERE id = ?`, false, s.now().UTC(), id)
	if err == nil {
		s.changed()
	}
	return err
}

// recordResult stores the outcome of a delivery.
func (s *Store) recordResult(ctx context.Context, id int64, sendErr error) error {
	now := s.now().UTC()
	if sendErr == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE notification_destinations SET last_sent_at = ?, last_error = ? WHERE id = ?`, now, "", id)
		return err
	}
	msg := sendErr.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	_, err := s.db.ExecContext(ctx, `UPDATE notification_destinations SET last_error = ?, last_error_at = ? WHERE id = ?`, msg, now, id)
	return err
}

// Offered is a shared destination users may choose for a personal topic,
// as listed to any user.
type Offered struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind Kind   `json:"kind"`
}

// Offering lists the enabled shared destinations that carry topic, by name.
func (s *Store) Offering(ctx context.Context, topic string) ([]Offered, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, kind, topics FROM notification_destinations
		WHERE user_id IS NULL AND enabled = ? ORDER BY LOWER(name), id`, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Offered{}
	for rows.Next() {
		var (
			o   Offered
			csv string
		)
		if err := rows.Scan(&o.ID, &o.Name, &o.Kind, &csv); err != nil {
			return nil, err
		}
		if slices.Contains(splitTopics(csv), topic) {
			out = append(out, o)
		}
	}
	return out, rows.Err()
}

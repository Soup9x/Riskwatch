package activity

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/events"
)

// Retention is how long the streaming log keeps rows.
const Retention = 90 * 24 * time.Hour

// SharingPlaces is how many places (see place) one account must stream
// from at the same time to raise a sharing alert.
const SharingPlaces = 3

// sharingEvery limits sharing alerts to one per user per this long.
const sharingEvery = time.Hour

// SharingSuspected is the event type of a sharing alert.
const SharingSuspected = "security.sharing"

// Start describes a viewer that started watching.
type Start struct {
	ViewerID  int64
	UserID    int64
	Username  string
	ChannelID int64
	Channel   string
	Output    string
	Preset    string
	ClientIP  string
	UserAgent string
	At        time.Time
}

type open struct {
	userID   int64
	username string
	place    string
	ip       string
}

type op struct {
	start *Start
	end   int64 // viewer id
	at    time.Time
	bytes int64
}

// Options configure a Store.
type Options struct {
	DB     *sql.DB
	Events *events.Bus
	// Auth, when set, also gets sharing alerts in its security log.
	Auth   *auth.Store
	Logger *slog.Logger
	Now    func() time.Time
}

// Store records stream sessions. StreamStarted and StreamEnded never block
// the proxy: rows are written by one goroutine.
type Store struct {
	db   *sql.DB
	bus  *events.Bus
	auth *auth.Store
	log  *slog.Logger
	now  func() time.Time

	ops  chan op
	done chan struct{}
	once sync.Once

	mu      sync.Mutex
	open    map[int64]open // viewer id -> who and where
	alerted map[int64]time.Time
	dropped int

	rowsMu sync.Mutex
	rowIDs map[int64]int64 // viewer id -> row id, once written
}

// New returns a Store and starts its writer. Call Close on shutdown.
func New(opt Options) *Store {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Logger == nil {
		opt.Logger = slog.New(slog.DiscardHandler)
	}
	s := &Store{db: opt.DB, bus: opt.Events, auth: opt.Auth, log: opt.Logger, now: opt.Now,
		ops: make(chan op, 1024), done: make(chan struct{}),
		open: map[int64]open{}, alerted: map[int64]time.Time{}, rowIDs: map[int64]int64{}}
	go s.writer()
	return s
}

// Close writes what is queued and stops the writer.
func (s *Store) Close() {
	s.once.Do(func() { close(s.ops) })
	<-s.done
}

// place groups addresses that are one location: private and loopback
// addresses are "local" (a TV on the LAN beside a phone coming in through
// Cloudflare), IPv6 addresses count per /64.
func place(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return "local"
	}
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// StreamStarted records a new viewer (internal transcoders aren't viewers).
func (s *Store) StreamStarted(st Start) {
	if st.At.IsZero() {
		st.At = s.now()
	}
	s.mu.Lock()
	s.open[st.ViewerID] = open{userID: st.UserID, username: st.Username, place: place(st.ClientIP), ip: st.ClientIP}
	ips := s.sharingLocked(st.UserID, st.At)
	s.mu.Unlock()
	s.enqueue(op{start: &st})
	if ips != nil {
		s.alert(st, ips)
	}
}

// StreamEnded records that a viewer left.
func (s *Store) StreamEnded(viewerID int64, bytes int64) {
	s.mu.Lock()
	delete(s.open, viewerID)
	s.mu.Unlock()
	s.enqueue(op{end: viewerID, at: s.now(), bytes: bytes})
}

// sharingLocked returns one IP per place when userID now streams from
// SharingPlaces or more places and wasn't alerted about recently.
func (s *Store) sharingLocked(userID int64, now time.Time) []string {
	byPlace := map[string]string{}
	for _, o := range s.open {
		if o.userID == userID {
			byPlace[o.place] = o.ip
		}
	}
	if len(byPlace) < SharingPlaces {
		return nil
	}
	if last, ok := s.alerted[userID]; ok && now.Sub(last) < sharingEvery {
		return nil
	}
	s.alerted[userID] = now
	ips := make([]string, 0, len(byPlace))
	for _, ip := range byPlace {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	return ips
}

func (s *Store) alert(st Start, ips []string) {
	msg := fmt.Sprintf("%s is streaming from %d places at once (%s)", st.Username, len(ips), strings.Join(ips, ", "))
	s.bus.Publish(events.Event{Type: SharingSuspected, Level: events.Warn, Message: msg,
		Data: map[string]any{"user_id": st.UserID, "username": st.Username, "places": len(ips), "client_ips": ips}})
	if s.auth != nil {
		uid := st.UserID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.auth.Log(ctx, auth.LogEntry{UserID: &uid, Username: st.Username, Action: auth.ActSharingSuspected,
				OK: false, ClientIP: st.ClientIP, UserAgent: st.UserAgent, Detail: strings.Join(ips, ", ")}); err != nil {
				s.log.Warn("logging a sharing alert", "err", err)
			}
		}()
	}
}

func (s *Store) enqueue(o op) {
	defer func() {
		// Close raced with a late viewer; nothing to record.
		_ = recover()
	}()
	select {
	case s.ops <- o:
	default:
		s.mu.Lock()
		s.dropped++
		n := s.dropped
		s.mu.Unlock()
		if n == 1 || n%100 == 0 {
			s.log.Warn("streaming log queue full; dropping entries", "dropped", n)
		}
	}
}

func (s *Store) writer() {
	defer close(s.done)
	for o := range s.ops {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := s.write(ctx, o); err != nil {
			s.log.Warn("writing the streaming log", "err", err)
		}
		cancel()
	}
}

func (s *Store) write(ctx context.Context, o op) error {
	if st := o.start; st != nil {
		ua := st.UserAgent
		if len(ua) > 300 {
			ua = ua[:300]
		}
		var uid any
		if st.UserID != 0 {
			uid = st.UserID
		}
		res, err := s.db.ExecContext(ctx, `INSERT INTO stream_sessions (user_id, username, channel_id, channel, output, preset, client_ip, user_agent, started_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, uid, st.Username, st.ChannelID, st.Channel, st.Output, st.Preset, st.ClientIP, ua, st.At.UTC())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		s.rowsMu.Lock()
		s.rowIDs[st.ViewerID] = id
		s.rowsMu.Unlock()
		return nil
	}
	s.rowsMu.Lock()
	id, ok := s.rowIDs[o.end]
	delete(s.rowIDs, o.end)
	s.rowsMu.Unlock()
	if !ok {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE stream_sessions SET ended_at = ?, bytes = ? WHERE id = ?`, o.at.UTC(), o.bytes, id)
	return err
}

// Purge deletes rows older than Retention. Run it periodically.
func (s *Store) Purge(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM stream_sessions WHERE started_at < ?`, s.now().UTC().Add(-Retention))
	return err
}

// ---- Reading ----

// Session is one row of the streaming log.
type Session struct {
	ID        int64      `json:"id"`
	UserID    *int64     `json:"user_id"`
	Username  string     `json:"username"`
	ChannelID int64      `json:"channel_id"`
	Channel   string     `json:"channel"`
	Output    string     `json:"output"`
	Preset    string     `json:"preset"`
	ClientIP  string     `json:"client_ip"`
	Device    Device     `json:"device"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Seconds   int64      `json:"seconds"`
	Bytes     int64      `json:"bytes"`
	// Live is true while the viewer is still connected. A row that is not
	// live and has no end was cut off by a restart.
	Live bool `json:"live"`
}

// Query filters List. Zero values match everything.
type Query struct {
	UserID int64
	Before int64
	Limit  int
}

// List returns stream sessions newest first. Page with Before = last id.
func (s *Store) List(ctx context.Context, q Query) ([]Session, error) {
	where, args := []string{"1 = 1"}, []any{}
	if q.UserID != 0 {
		where, args = append(where, "user_id = ?"), append(args, q.UserID)
	}
	if q.Before > 0 {
		where, args = append(where, "id < ?"), append(args, q.Before)
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	cond := " WHERE " + strings.Join(where, " AND ")
	//nolint:gosec // G202: cond is fixed clauses with ? placeholders
	query := `SELECT id, user_id, username, channel_id, channel, output, preset, client_ip, user_agent, started_at, ended_at, bytes
		FROM stream_sessions` + cond + ` ORDER BY id DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	now := s.now()
	out := []Session{}
	var openRows []int
	for rows.Next() {
		var (
			x     Session
			uid   sql.NullInt64
			ended sql.NullTime
			ua    string
		)
		if err := rows.Scan(&x.ID, &uid, &x.Username, &x.ChannelID, &x.Channel, &x.Output, &x.Preset, &x.ClientIP, &ua,
			&x.StartedAt, &ended, &x.Bytes); err != nil {
			return nil, err
		}
		if uid.Valid {
			v := uid.Int64
			x.UserID = &v
		}
		x.StartedAt = x.StartedAt.UTC()
		x.Device = ParseDevice(ua)
		if ended.Valid {
			t := ended.Time.UTC()
			x.EndedAt = &t
			x.Seconds = int64(t.Sub(x.StartedAt).Seconds())
		} else {
			openRows = append(openRows, len(out))
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(openRows) > 0 {
		live := s.liveRows()
		for _, i := range openRows {
			if live[out[i].ID] {
				out[i].Live = true
				out[i].Seconds = int64(now.Sub(out[i].StartedAt).Seconds())
			}
		}
	}
	return out, nil
}

// liveRows returns the row ids of viewers still connected. The writer may
// not have inserted the newest yet; those simply aren't listed.
func (s *Store) liveRows() map[int64]bool {
	s.mu.Lock()
	viewers := make([]int64, 0, len(s.open))
	for id := range s.open {
		viewers = append(viewers, id)
	}
	s.mu.Unlock()
	out := map[int64]bool{}
	s.rowsMu.Lock()
	for _, v := range viewers {
		if id, ok := s.rowIDs[v]; ok {
			out[id] = true
		}
	}
	s.rowsMu.Unlock()
	return out
}

// DeviceSummary is one device (app + system) at one IP address.
type DeviceSummary struct {
	Device     Device    `json:"device"`
	ClientIP   string    `json:"client_ip"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	Streams    int       `json:"streams"`
	SignIns    int       `json:"sign_ins"`
	Outputs    []string  `json:"outputs"`
	SignedIn   bool      `json:"signed_in"`
	StreamsNow int       `json:"streaming_now"`
}

// Devices sums up where userID signed in and streamed from since, most
// recently seen first.
func (s *Store) Devices(ctx context.Context, userID int64, since time.Time) ([]DeviceSummary, error) {
	type key struct{ label, ip string }
	acc := map[key]*DeviceSummary{}
	get := func(ua, ip string, at time.Time) *DeviceSummary {
		d := ParseDevice(ua)
		k := key{d.Label, ip}
		x := acc[k]
		if x == nil {
			x = &DeviceSummary{Device: d, ClientIP: ip, FirstSeen: at, LastSeen: at, Outputs: []string{}}
			acc[k] = x
		}
		if at.Before(x.FirstSeen) {
			x.FirstSeen = at
		}
		if at.After(x.LastSeen) {
			x.LastSeen = at
		}
		return x
	}
	since = since.UTC()
	rows, err := s.db.QueryContext(ctx, `SELECT user_agent, client_ip, output, started_at, ended_at, id FROM stream_sessions
		WHERE user_id = ? AND started_at >= ?`, userID, since)
	if err != nil {
		return nil, err
	}
	live := s.liveRows()
	for rows.Next() {
		var (
			ua, ip, output string
			at             time.Time
			ended          sql.NullTime
			id             int64
		)
		if err := rows.Scan(&ua, &ip, &output, &at, &ended, &id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		last := at
		if ended.Valid {
			last = ended.Time
		}
		x := get(ua, ip, at.UTC())
		if last.After(x.LastSeen) {
			x.LastSeen = last.UTC()
		}
		x.Streams++
		if live[id] {
			x.StreamsNow++
			x.LastSeen = s.now().UTC()
		}
		if output != "" && !slices.Contains(x.Outputs, output) {
			x.Outputs = append(x.Outputs, output)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT user_agent, client_ip, at FROM auth_log WHERE user_id = ? AND action = ? AND ok = ? AND at >= ?`,
		userID, auth.ActLogin, true, since)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			ua, ip string
			at     time.Time
		)
		if err := rows.Scan(&ua, &ip, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		get(ua, ip, at.UTC()).SignIns++
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT user_agent, client_ip, created_at, last_seen_at FROM sessions WHERE user_id = ? AND expires_at > ?`,
		userID, s.now().UTC())
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			ua, ip        string
			created, seen time.Time
		)
		if err := rows.Scan(&ua, &ip, &created, &seen); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x := get(ua, ip, created.UTC())
		x.SignedIn = true
		if seen.After(x.LastSeen) {
			x.LastSeen = seen.UTC()
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]DeviceSummary, 0, len(acc))
	for _, x := range acc {
		sort.Strings(x.Outputs)
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].LastSeen.After(out[j].LastSeen)
		}
		return out[i].Device.Label+out[i].ClientIP < out[j].Device.Label+out[j].ClientIP
	})
	return out, nil
}

package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/secrets"
)

func ptr[T any](v T) *T { return &v }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newService(t *testing.T, clk *clock) *Service {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New("test-key-test-key-test-key-1234")
	if err != nil {
		t.Fatal(err)
	}
	var now func() time.Time
	if clk != nil {
		now = clk.now
	}
	s := New(Options{DB: conn, Box: box, Now: now, RetryDelay: time.Millisecond})
	t.Cleanup(s.Close)
	return s
}

// hook records requests to a fake notification service.
type hook struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []string
	status []int // answered in order; then 204
	got    chan struct{}
}

func newHook(t *testing.T) (*hook, *httptest.Server) {
	h := &hook{got: make(chan struct{}, 100)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.reqs = append(h.reqs, r)
		h.bodies = append(h.bodies, string(b))
		code := http.StatusNoContent
		if len(h.status) > 0 {
			code, h.status = h.status[0], h.status[1:]
		}
		h.mu.Unlock()
		if code == http.StatusTooManyRequests {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"message":"You are being rate limited.","retry_after":0.001}`)
		} else {
			w.WriteHeader(code)
			if code >= 400 {
				_, _ = io.WriteString(w, `{"message":"Unknown Webhook"}`)
			}
		}
		h.got <- struct{}{}
	}))
	t.Cleanup(srv.Close)
	return h, srv
}

func (h *hook) wait(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-h.got:
		case <-time.After(5 * time.Second):
			t.Fatalf("waited for %d requests, got %d", n, i)
		}
	}
}

func (h *hook) none(t *testing.T) {
	t.Helper()
	select {
	case <-h.got:
		t.Fatal("unexpected request")
	case <-time.After(100 * time.Millisecond):
	}
}

func (h *hook) body(i int) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	var v map[string]any
	_ = json.Unmarshal([]byte(h.bodies[i]), &v)
	return v
}

func TestStoreValidationAndSecrets(t *testing.T) {
	s := newService(t, nil)
	ctx := context.Background()
	cases := []struct {
		name string
		in   Input
		want string
	}{
		{"no name", Input{Kind: ptr(KindDiscord), URL: ptr("https://discord.example/api/webhooks/1/x")}, "name"},
		{"bad kind", Input{Name: ptr("x"), Kind: ptr(Kind("email"))}, "kind"},
		{"discord no url", Input{Name: ptr("x"), Kind: ptr(KindDiscord)}, "url"},
		{"bad scheme", Input{Name: ptr("x"), Kind: ptr(KindWebhook), URL: ptr("ftp://h/x")}, "http(s)"},
		{"ntfy no topic", Input{Name: ptr("x"), Kind: ptr(KindNtfy)}, "topic"},
		{"gotify no token", Input{Name: ptr("x"), Kind: ptr(KindGotify), Server: ptr("https://gotify.example")}, "token"},
		{"unknown topic", Input{Name: ptr("x"), Kind: ptr(KindNtfy), Topic: ptr("t"), Topics: &[]string{"nope"}}, "unknown"},
		{"rate", Input{Name: ptr("x"), Kind: ptr(KindNtfy), Topic: ptr("t"), RatePerMinute: ptr(0)}, "rate_per_minute"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.Store.Create(ctx, tc.in)
			var ve *ValidationError
			if !errors.As(err, &ve) || !strings.Contains(ve.Msg, tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}

	d, err := s.Store.Create(ctx, Input{Name: ptr("Phone"), Kind: ptr(KindNtfy), Topic: ptr("rw-secret-topic"), Token: ptr("tk_abc")})
	if err != nil {
		t.Fatal(err)
	}
	if d.Target != "ntfy.sh" || !d.HasToken || !d.Enabled || d.DedupMinutes != DefaultDedupMinutes ||
		strings.Join(d.Topics, ",") != strings.Join(DefaultTopicKeys(), ",") {
		t.Fatalf("created = %+v", d)
	}
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "tk_abc") || strings.Contains(string(raw), "rw-secret-topic") {
		t.Fatalf("destination JSON leaks secrets: %s", raw)
	}
	var sealed string
	_ = s.Store.db.QueryRowContext(ctx, `SELECT config_enc FROM notification_destinations WHERE id = ?`, d.ID).Scan(&sealed)
	if strings.Contains(sealed, "tk_abc") {
		t.Fatal("config stored in clear")
	}

	// Update keeps write-only fields unless given; switching kind drops them.
	d, err = s.Store.Update(ctx, d.ID, Input{Name: ptr("Phone 2"), Topics: &[]string{events.StreamStarted, events.StreamStarted}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Phone 2" || !d.HasToken || len(d.Topics) != 1 {
		t.Fatalf("updated = %+v", d)
	}
	d, err = s.Store.Update(ctx, d.ID, Input{Kind: ptr(KindDiscord), URL: ptr("https://discord.example/api/webhooks/1/x")})
	if err != nil {
		t.Fatal(err)
	}
	if d.HasToken || d.Target != "discord.example" {
		t.Fatalf("kind switch kept token: %+v", d)
	}
	if err := s.Store.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Get(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
}

func TestPayloads(t *testing.T) {
	h, srv := newHook(t)
	s := newService(t, nil)
	ctx := context.Background()
	e := events.Event{Type: events.StreamStarted, Level: events.Info, Time: time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC),
		Message: "nolan started watching Sports 1 @everyone",
		Data:    map[string]any{"user_id": 1, "username": "nolan", "channel": "Sports 1", "client_ip": "192.0.2.4", "provider": "Prov A"}}
	topic, _ := topicByKey(events.StreamStarted)
	m := newMessage(topic, e)

	cases := []struct {
		kind  Kind
		cfg   config
		check func(t *testing.T, r *http.Request, body string, v map[string]any)
	}{
		{KindDiscord, config{URL: srv.URL + "/api/webhooks/1/tok"}, func(t *testing.T, r *http.Request, _ string, v map[string]any) {
			emb := v["embeds"].([]any)[0].(map[string]any)
			if r.URL.Path != "/api/webhooks/1/tok" || emb["title"] != topic.Label || !strings.Contains(emb["description"].(string), "Sports 1") {
				t.Errorf("discord body = %v", v)
			}
			if am := v["allowed_mentions"].(map[string]any); len(am["parse"].([]any)) != 0 {
				t.Error("mentions not disabled")
			}
			fields := emb["fields"].([]any)
			if f := fields[0].(map[string]any); f["name"] != "User" || f["value"] != "nolan" {
				t.Errorf("first field = %v", f)
			}
		}},
		{KindNtfy, config{Server: srv.URL, Topic: "alerts", Token: "tk_1"}, func(t *testing.T, r *http.Request, _ string, v map[string]any) {
			if r.URL.Path != "/" || v["topic"] != "alerts" || v["priority"] != float64(3) || r.Header.Get("Authorization") != "Bearer tk_1" ||
				!strings.Contains(v["message"].(string), "IP: 192.0.2.4") {
				t.Errorf("ntfy %s %v %v", r.URL.Path, r.Header, v)
			}
		}},
		{KindGotify, config{Server: srv.URL, Token: "app"}, func(t *testing.T, r *http.Request, _ string, v map[string]any) {
			if r.URL.Path != "/message" || r.Header.Get("X-Gotify-Key") != "app" || v["priority"] != float64(4) {
				t.Errorf("gotify %s %v %v", r.URL.Path, r.Header, v)
			}
		}},
		{KindWebhook, config{URL: srv.URL + "/hook", Secret: "shh"}, func(t *testing.T, r *http.Request, body string, v map[string]any) {
			mac := hmac.New(sha256.New, []byte("shh"))
			mac.Write([]byte(body))
			if r.Header.Get("X-Riskwatch-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
				t.Error("bad signature")
			}
			if v["topic"] != events.StreamStarted || v["event"].(map[string]any)["type"] != events.StreamStarted {
				t.Errorf("webhook body = %v", v)
			}
		}},
	}
	for i, tc := range cases {
		t.Run(string(tc.kind), func(t *testing.T) {
			if err := send(ctx, s.client, nil, withConfig{Destination{Kind: tc.kind}, tc.cfg}, m); err != nil {
				t.Fatal(err)
			}
			h.wait(t, 1)
			h.mu.Lock()
			r, body := h.reqs[i], h.bodies[i]
			h.mu.Unlock()
			tc.check(t, r, body, h.body(i))
		})
	}
}

func TestSendErrorsHideURL(t *testing.T) {
	h, srv := newHook(t)
	s := newService(t, nil)
	h.status = []int{http.StatusNotFound}
	err := send(context.Background(), s.client, nil, withConfig{Destination{Kind: KindDiscord}, config{URL: srv.URL + "/api/webhooks/1/SECRET"}}, Message{})
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "Unknown Webhook") {
		t.Fatalf("err = %v", err)
	}
	srv.Close()
	err = send(context.Background(), s.client, nil, withConfig{Destination{Kind: KindDiscord}, config{URL: srv.URL + "/api/webhooks/1/SECRET"}}, Message{})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("connection err = %v", err)
	}
}

func TestRoutingDedupAndRateLimit(t *testing.T) {
	h, srv := newHook(t)
	clk := &clock{t: time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)}
	s := newService(t, clk)
	ctx := context.Background()
	d, err := s.Store.Create(ctx, Input{Name: ptr("Hook"), Kind: ptr(KindWebhook), URL: ptr(srv.URL),
		Topics: &[]string{events.StreamStarted, "provider.refresh.failed"}, RatePerMinute: ptr(2), DedupMinutes: ptr(10)})
	if err != nil {
		t.Fatal(err)
	}
	bus := events.New(10, clk.now)
	defer s.Start(bus)()

	started := func(user, ch int) events.Event {
		return events.Event{Type: events.StreamStarted, Message: "x started watching y",
			Data: map[string]any{"user_id": user, "channel_id": ch}}
	}
	// Not selected: a successful refresh and a stop.
	bus.Publish(events.Event{Type: events.ProviderRefreshed, Level: events.Info, Data: map[string]any{"provider_id": 1}})
	bus.Publish(events.Event{Type: events.StreamStopped})
	// Selected; the second is a duplicate.
	bus.Publish(started(1, 1))
	bus.Publish(started(1, 1))
	h.wait(t, 1)
	h.none(t)
	if v := h.body(0); v["topic"] != events.StreamStarted {
		t.Fatalf("first = %v", v)
	}
	// A failed refresh matches its split topic.
	bus.Publish(events.Event{Type: events.ProviderRefreshed, Level: events.Error, Message: "failed", Data: map[string]any{"provider_id": 1}})
	h.wait(t, 1)
	if v := h.body(1); v["topic"] != "provider.refresh.failed" {
		t.Fatalf("second = %v", v)
	}
	// The bucket (2/min) is empty: these are suppressed...
	bus.Publish(started(2, 1))
	bus.Publish(started(3, 1))
	h.none(t)
	// ...and summarised once capacity returns.
	clk.add(time.Minute)
	s.housekeep()
	h.wait(t, 1)
	if v := h.body(2); v["topic"] != "summary" || !strings.Contains(v["message"].(string), "2 notifications") {
		t.Fatalf("summary = %v", v)
	}
	// After the dedup window the same notification goes out again.
	clk.add(10 * time.Minute)
	bus.Publish(started(1, 1))
	h.wait(t, 1)

	// Disabling the destination stops delivery.
	if _, err := s.Store.Update(ctx, d.ID, Input{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	bus.Publish(started(9, 9))
	h.none(t)
	got, _ := s.Store.Get(ctx, d.ID)
	if got.LastSentAt == nil || got.LastError != "" {
		t.Fatalf("result not recorded: %+v", got)
	}
}

func TestRetryAndTest(t *testing.T) {
	h, srv := newHook(t)
	s := newService(t, nil)
	ctx := context.Background()
	d, err := s.Store.Create(ctx, Input{Name: ptr("Discord"), Kind: ptr(KindDiscord), URL: ptr(srv.URL + "/api/webhooks/1/t")})
	if err != nil {
		t.Fatal(err)
	}
	// A 429 is retried once by the pipeline.
	h.status = []int{http.StatusTooManyRequests}
	dc, _ := s.Store.loadOne(ctx, d.ID)
	s.deliver(ctx, dc, Message{Title: "x", Time: time.Now()})
	h.wait(t, 2)
	if got, _ := s.Store.Get(ctx, d.ID); got.LastError != "" || got.LastSentAt == nil {
		t.Fatalf("after retry: %+v", got)
	}

	if err := s.Test(ctx, d.ID, "nolan"); err != nil {
		t.Fatal(err)
	}
	h.wait(t, 1)
	if emb := h.body(2)["embeds"].([]any)[0].(map[string]any); emb["title"] != "Test notification" {
		t.Fatalf("test body = %v", emb)
	}
	h.status = []int{http.StatusUnauthorized}
	err = s.Test(ctx, d.ID, "nolan")
	var de *DeliveryError
	if !errors.As(err, &de) || !strings.Contains(de.Msg, "401") {
		t.Fatalf("test err = %v", err)
	}
	h.wait(t, 1)
	if got, _ := s.Store.Get(ctx, d.ID); !strings.Contains(got.LastError, "401") || got.LastErrorAt == nil {
		t.Fatalf("error not recorded: %+v", got)
	}
	if err := s.Test(ctx, 999, "nolan"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
}

func TestRegisterTopic(t *testing.T) {
	Register(Topic{Key: "sports.test_game", Label: "Game starting", Group: "Sports",
		Match: func(e events.Event) bool { return e.Type == "sports.game_starting" }})
	t.Cleanup(func() {
		topicsMu.Lock()
		topics = topics[:len(topics)-1]
		topicsMu.Unlock()
	})
	ts := topicsFor(events.Event{Type: "sports.game_starting"})
	if len(ts) != 1 || ts[0].Key != "sports.test_game" {
		t.Fatalf("topics = %+v", ts)
	}
	if _, err := normTopics([]string{"sports.test_game"}); err != nil {
		t.Fatal(err)
	}
}

func TestBuildFields(t *testing.T) {
	f := buildFields(map[string]any{"channel_id": 3, "seconds": 125, "username": "a", "zeta": "z", "bytes": 1, "weird": []int{1}})
	want := []Field{{"User", "a"}, {"Watched", "2m5s"}, {"zeta", "z"}}
	if len(f) != len(want) {
		t.Fatalf("fields = %+v", f)
	}
	for i := range want {
		if f[i] != want[i] {
			t.Fatalf("fields = %+v", f)
		}
	}
}

func TestSportsTopics(t *testing.T) {
	for _, key := range []string{"auto.unresolved", "auto.synced", "sports.starting", "sports.no_stream"} {
		tp, ok := topicByKey(key)
		if !ok || tp.Group != "Sports" || !tp.matches(events.Event{Type: key}) {
			t.Errorf("topic %s = %+v, %v", key, tp, ok)
		}
	}
}

func TestPersonalDestinationsAndReminders(t *testing.T) {
	h, srv := newHook(t)
	s := newService(t, nil)
	ctx := context.Background()
	for _, id := range []int{1, 2} {
		if _, err := s.Store.db.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, output_token,
			created_at, updated_at) VALUES (?, ?, 'x', 'viewer', ?, ?, ?)`, id, "u"+string(rune('0'+id)), "tok"+string(rune('0'+id)),
			time.Now(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	hook := func(st *Store, name string, topics ...string) Destination {
		t.Helper()
		d, err := st.Create(ctx, Input{Name: ptr(name), Kind: ptr(KindWebhook), URL: ptr(srv.URL + "/" + name), Topics: &topics})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	shared := hook(s.Store, "shared", SportsReminder, events.StreamStarted)
	plain := hook(s.Store, "plain", events.StreamStarted)
	mine := hook(s.Store.Owned(1), "mine", events.StreamStarted)
	theirs := hook(s.Store.Owned(2), "theirs")
	if !slices.Equal(mine.Topics, []string{SportsReminder}) {
		t.Errorf("own topics = %v", mine.Topics)
	}

	// Each store sees only its own.
	names := func(st *Store) string {
		list, err := st.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range list {
			out = append(out, d.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(s.Store); got != "plain,shared" {
		t.Errorf("shared list = %s", got)
	}
	if got := names(s.Store.Owned(1)); got != "mine" {
		t.Errorf("own list = %s", got)
	}
	if _, err := s.Store.Owned(1).Get(ctx, theirs.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other user's destination: %v", err)
	}
	if _, err := s.Store.Get(ctx, mine.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("own destination via shared store: %v", err)
	}
	if err := s.Store.Owned(1).Delete(ctx, theirs.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete other user's: %v", err)
	}
	if offered, err := s.Store.Offering(ctx, SportsReminder); err != nil || len(offered) != 1 || offered[0].ID != shared.ID {
		t.Errorf("offering = %+v %v", offered, err)
	}

	bus := events.New(10, nil)
	defer s.Start(bus)()
	// Admin events never reach users' own destinations.
	bus.Publish(events.Event{Type: events.StreamStarted, Message: "x", Data: map[string]any{"user_id": 1, "channel_id": 1}})
	h.wait(t, 2)
	h.none(t)
	paths := func(from int) []string {
		h.mu.Lock()
		defer h.mu.Unlock()
		var out []string
		for _, r := range h.reqs[from:] {
			out = append(out, r.URL.Path)
		}
		slices.Sort(out)
		return out
	}
	if got := paths(0); !slices.Equal(got, []string{"/plain", "/shared"}) {
		t.Fatalf("admin event went to %v", got)
	}
	// User 1's reminder: their own destination, plus the shared one they
	// chose if it carries the topic ("plain" does not).
	bus.Publish(events.Event{Type: SportsReminder, Message: "Hawks at Owls (NBA) at 7:00 PM EST.", Personal: true,
		Data: map[string]any{"user_id": int64(1), "destinations": []int64{shared.ID, plain.ID}, "event_id": int64(5),
			"notify_title": "Hawks tip off in 15 minutes", "url": "https://rw.example.test/watch/9"}})
	h.wait(t, 2)
	h.none(t)
	if got := paths(2); !slices.Equal(got, []string{"/mine", "/shared"}) {
		t.Fatalf("reminder went to %v", got)
	}
	if v := h.body(2); v["title"] != "Hawks tip off in 15 minutes" || v["url"] != "https://rw.example.test/watch/9" {
		t.Errorf("reminder body = %v", v)
	}
	if len(bus.Recent(10)) != 1 {
		t.Error("personal event kept in the dashboard list")
	}
	// Not chosen: only their own.
	bus.Publish(events.Event{Type: SportsReminder, Message: "y", Personal: true,
		Data: map[string]any{"user_id": int64(2), "event_id": int64(6)}})
	h.wait(t, 1)
	h.none(t)
	if got := paths(4); !slices.Equal(got, []string{"/theirs"}) {
		t.Fatalf("second reminder went to %v", got)
	}
}

func TestReminderLinkPayloads(t *testing.T) {
	m := Message{Topic: SportsReminder, Title: "Lions kick off in 15 minutes", Text: "Bears at Lions (NFL) at 1:00 PM EST.",
		Level: events.Info, URL: "https://rw.example.test/watch/9"}
	emb := discordPayload(m)["embeds"].([]map[string]any)[0]
	if emb["url"] != m.URL || !strings.Contains(emb["description"].(string), "[Watch in Riskwatch](https://rw.example.test/watch/9)") {
		t.Errorf("discord = %v", emb)
	}
	if !strings.HasSuffix(plainText(m), "\nhttps://rw.example.test/watch/9") {
		t.Errorf("plain = %q", plainText(m))
	}
	if msg := newMessage(Topic{Key: SportsReminder, Label: "Game reminders"}, events.Event{Message: "x",
		Data: map[string]any{"url": "javascript:alert(1)", "notify_title": "T"}}); msg.URL != "" || msg.Title != "T" {
		t.Errorf("message = %+v", msg)
	}
}

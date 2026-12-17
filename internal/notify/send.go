package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/fetch"
	"github.com/Soup9x/Riskwatch/internal/webpush"
)

// Message is one notification, independent of where it goes.
type Message struct {
	Topic string // topic key
	Title string // topic label
	Text  string // the event's message
	Level string
	Time  time.Time
	// Fields are the event's details, ready to show.
	Fields []Field
	// Event is the original event, sent as-is by generic webhooks.
	Event events.Event
	// URL is an optional link (a game reminder's watch link).
	URL string
}

// Field is one labelled detail.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Data keys shown as fields, in this order, with their labels. Unknown keys
// follow alphabetically; ids and byte counts stay out of the way.
var fieldLabels = []struct{ key, label string }{
	{"username", "User"}, {"league", "League"}, {"starts", "Starts"}, {"channel", "Channel"}, {"provider", "Provider"}, {"stream", "Stream"},
	{"output", "Output"}, {"client_ip", "IP"}, {"source", "Guide source"}, {"status", "Status"},
	{"total", "Streams"}, {"added", "Added"}, {"removed", "Removed"}, {"changed", "Changed"},
	{"channels", "Channels"}, {"programmes", "Programmes"}, {"limit", "Limit"},
	{"from_provider", "From"}, {"to_provider", "To"}, {"seconds", "Watched"}, {"error", "Error"}, {"message", "Detail"},
}

var hiddenFields = map[string]bool{"bytes": true, "from_stream": true, "to_stream": true, "notify_title": true,
	"url": true, "destinations": true}

func buildFields(data map[string]any) []Field {
	var out []Field
	used := map[string]bool{}
	for _, f := range fieldLabels {
		used[f.key] = true
		v, ok := data[f.key]
		if !ok {
			continue
		}
		s := str(v)
		if f.key == "seconds" {
			if n, err := strconv.Atoi(s); err == nil {
				s = (time.Duration(n) * time.Second).String()
			}
		}
		if s != "" {
			out = append(out, Field{Name: f.label, Value: s})
		}
	}
	var rest []string
	for k := range data {
		if !used[k] && !hiddenFields[k] && !strings.HasSuffix(k, "_id") && k != "id" {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		if s := str(data[k]); s != "" {
			out = append(out, Field{Name: k, Value: s})
		}
	}
	return out
}

func str(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case fmt.Stringer:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool, int, int64, int32, uint64, float32:
		return fmt.Sprint(t)
	default:
		return ""
	}
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// sendError is a delivery failure. Retry says whether trying again later may
// help, and After how long the service asked us to wait.
type sendError struct {
	msg   string
	retry bool
	after time.Duration
	// gone: the push subscription no longer exists.
	gone bool
}

func (e *sendError) Error() string { return e.msg }

// send delivers m to d. Errors never contain the URL or token.
func send(ctx context.Context, c *http.Client, push *webpush.VAPID, d withConfig, m Message) error {
	if d.Kind == KindWebPush {
		return sendPush(ctx, c, push, d, m)
	}
	var (
		target  string
		body    []byte
		headers = map[string]string{"Content-Type": "application/json"}
		err     error
	)
	switch d.Kind {
	case KindDiscord:
		target = d.cfg.URL
		body, err = json.Marshal(discordPayload(m))
	case KindNtfy:
		target = d.cfg.Server + "/"
		p := map[string]any{"topic": d.cfg.Topic, "title": "Riskwatch: " + m.Title,
			"message": plainText(m), "priority": ntfyPriority(m.Level), "tags": ntfyTags(m.Level)}
		if m.URL != "" {
			p["click"] = m.URL
			p["actions"] = []map[string]any{{"action": "view", "label": "Watch", "url": m.URL, "clear": true}}
		}
		body, err = json.Marshal(p)
		if d.cfg.Token != "" {
			headers["Authorization"] = "Bearer " + d.cfg.Token
		}
	case KindGotify:
		target = d.cfg.Server + "/message"
		p := map[string]any{"title": "Riskwatch: " + m.Title, "message": plainText(m),
			"priority": gotifyPriority(m.Level)}
		if m.URL != "" {
			p["extras"] = map[string]any{"client::notification": map[string]any{"click": map[string]any{"url": m.URL}}}
		}
		body, err = json.Marshal(p)
		headers["X-Gotify-Key"] = d.cfg.Token
	case KindWebhook:
		target = d.cfg.URL
		body, err = json.Marshal(webhookPayload(m))
		if d.cfg.Secret != "" {
			mac := hmac.New(sha256.New, []byte(d.cfg.Secret))
			mac.Write(body)
			headers["X-Riskwatch-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
		}
	default:
		return &sendError{msg: "unknown destination kind"}
	}
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return &sendError{msg: "invalid destination URL"}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", fetch.DefaultUserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return &sendError{msg: strings.Replace(fetch.Redact(err).Error(), "provider", "destination", 1), retry: true}
	}
	defer func() { _ = resp.Body.Close() }()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	e := &sendError{msg: fmt.Sprintf("destination answered HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		e.retry = true
		e.after = retryAfter(resp.Header.Get("Retry-After"), snippet)
	}
	if detail := errorDetail(snippet); detail != "" && resp.StatusCode != http.StatusTooManyRequests {
		e.msg += ": " + detail
	}
	return e
}

// pushPayload is what the service worker (web/public/sw.js) shows.
type pushPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// URL is the page to open when the notification is tapped; the service
	// worker only opens it on Riskwatch's own origin.
	URL   string `json:"url,omitempty"`
	Tag   string `json:"tag,omitempty"`
	Level string `json:"level,omitempty"`
}

// sendPush delivers m to a browser through its push service. The endpoint is
// a capability URL, so errors name only the push service's host.
func sendPush(ctx context.Context, c *http.Client, push *webpush.VAPID, d withConfig, m Message) error {
	if push == nil {
		return &sendError{msg: "push notifications need RISKWATCH_SECRET_KEY"}
	}
	p := pushPayload{Title: m.Title, Body: truncate(m.Text, 600), URL: m.URL, Tag: m.Topic, Level: m.Level}
	if p.Body == "" {
		p.Body = truncate(plainText(m), 600)
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	// Reminders are worthless after the game starts; admin alerts keep a while.
	o := webpush.Options{TTL: time.Hour, Urgency: "normal"}
	if m.URL != "" || m.Level == "warn" || m.Level == "error" {
		o.Urgency = "high"
	}
	req, err := push.Request(ctx, d.cfg.subscription(), body, o, time.Now())
	if err != nil {
		return &sendError{msg: "push subscription can't be used: " + err.Error()}
	}
	req.Header.Set("User-Agent", fetch.DefaultUserAgent)
	host := req.URL.Host
	resp, err := c.Do(req)
	if err != nil {
		return &sendError{msg: "push service " + host + " unreachable", retry: true}
	}
	defer func() { _ = resp.Body.Close() }()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if webpush.Gone(resp.StatusCode) {
		return &sendError{msg: "this device turned notifications off (push service " + host + " says the subscription is gone)", gone: true}
	}
	e := &sendError{msg: fmt.Sprintf("push service %s answered HTTP %d %s", host, resp.StatusCode, http.StatusText(resp.StatusCode))}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		e.retry = true
		e.after = retryAfter(resp.Header.Get("Retry-After"), snippet)
	}
	if detail := errorDetail(snippet); detail != "" && resp.StatusCode != http.StatusTooManyRequests {
		e.msg += ": " + detail
	}
	return e
}

// retryAfter reads Retry-After (seconds) or Discord's JSON retry_after.
func retryAfter(header string, body []byte) time.Duration {
	if n, err := strconv.ParseFloat(header, 64); err == nil && n > 0 {
		return time.Duration(n * float64(time.Second))
	}
	var v struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &v) == nil && v.RetryAfter > 0 {
		return time.Duration(v.RetryAfter * float64(time.Second))
	}
	return 0
}

// errorDetail pulls a short, safe reason out of a JSON error body (Discord,
// ntfy and Gotify all answer with a "message" or "error" field). Anything
// else is dropped: a body could echo the token.
func errorDetail(body []byte) string {
	var v struct {
		Message          string `json:"message"`
		Error            string `json:"error"`
		ErrorDescription string `json:"errorDescription"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	for _, s := range []string{v.ErrorDescription, v.Message, v.Error} {
		if s != "" {
			return truncate(s, 160)
		}
	}
	return ""
}

func plainText(m Message) string {
	var b strings.Builder
	b.WriteString(m.Text)
	for _, f := range m.Fields {
		fmt.Fprintf(&b, "\n%s: %s", f.Name, f.Value)
	}
	if m.URL != "" {
		b.WriteString("\n" + m.URL)
	}
	return b.String()
}

func ntfyPriority(level string) int {
	switch level {
	case events.Error:
		return 5
	case events.Warn:
		return 4
	}
	return 3
}

func ntfyTags(level string) []string {
	switch level {
	case events.Error:
		return []string{"rotating_light"}
	case events.Warn:
		return []string{"warning"}
	}
	return []string{"tv"}
}

func gotifyPriority(level string) int {
	switch level {
	case events.Error:
		return 8
	case events.Warn:
		return 6
	}
	return 4
}

func discordColor(level string) int {
	switch level {
	case events.Error:
		return 0xE5484D
	case events.Warn:
		return 0xF5A524
	}
	return 0x3B82F6
}

func discordPayload(m Message) map[string]any {
	fields := []map[string]any{}
	for i, f := range m.Fields {
		if i == 10 {
			break
		}
		fields = append(fields, map[string]any{"name": truncate(f.Name, 256), "value": truncate(f.Value, 1024),
			"inline": len(f.Value) <= 40})
	}
	embed := map[string]any{
		"title":       truncate(m.Title, 256),
		"description": truncate(m.Text, 4096),
		"color":       discordColor(m.Level),
		"timestamp":   m.Time.UTC().Format(time.RFC3339),
		"fields":      fields,
		"footer":      map[string]any{"text": "Riskwatch · " + m.Topic},
	}
	if m.URL != "" {
		// The title links to it, and so does a line under the text.
		embed["url"] = m.URL
		embed["description"] = truncate(m.Text, 3900) + "\n\n[Watch in Riskwatch](" + m.URL + ")"
	}
	return map[string]any{
		"username": "Riskwatch",
		// Never let a username or channel name ping @everyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
		"embeds":           []map[string]any{embed},
	}
}

func webhookPayload(m Message) map[string]any {
	return map[string]any{
		"topic":   m.Topic,
		"title":   m.Title,
		"message": m.Text,
		"level":   m.Level,
		"time":    m.Time.UTC(),
		"fields":  m.Fields,
		"url":     m.URL,
		"event":   m.Event,
	}
}

// isGone reports whether err says a push subscription no longer exists.
func isGone(err error) bool {
	var se *sendError
	return errors.As(err, &se) && se.gone
}

func isRetryable(err error) (bool, time.Duration) {
	var se *sendError
	if errors.As(err, &se) {
		return se.retry, se.after
	}
	return false, 0
}

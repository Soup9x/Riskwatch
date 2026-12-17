package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/auto"
	"github.com/Soup9x/Riskwatch/internal/notify"
	"github.com/Soup9x/Riskwatch/internal/sports"
)

func TestNotificationsAPI(t *testing.T) {
	bodies := make(chan string, 10)
	status := http.StatusNoContent
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.WriteHeader(status)
		bodies <- string(b)
	}))
	defer hook.Close()

	env := newEnv(t, "notify-test-key-notify-test-key")
	h := env.asAdmin()
	_, viewer := env.viewer(t, "vic", 0)

	var topics []notify.Topic
	call(t, h, "GET", "/api/v1/notifications/topics", "", 200, &topics)
	if len(topics) < 10 || topics[0].Key != "stream.started" || topics[0].Group != "Streams" {
		t.Fatalf("topics = %+v", topics)
	}
	call(t, viewer, "GET", "/api/v1/notifications/destinations", "", 403, nil)
	call(t, h, "POST", "/api/v1/notifications/destinations", `{"name":"d","kind":"discord"}`, 400, nil)

	var d notify.Destination
	body := `{"name":"Discord","kind":"discord","url":"` + hook.URL + `/api/webhooks/1/SECRET","topics":["auth.login_failed"]}`
	call(t, h, "POST", "/api/v1/notifications/destinations", body, 201, &d)
	if d.Target == "" || len(d.Topics) != 1 {
		t.Fatalf("created = %+v", d)
	}
	rec := send(h, "GET", "/api/v1/notifications/destinations", "", nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "SECRET") {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}

	call(t, h, "POST", "/api/v1/notifications/destinations/"+strconv.FormatInt(d.ID, 10)+"/test", "", 200, nil)
	if b := <-bodies; !strings.Contains(b, "Test notification") || !strings.Contains(b, "admin") {
		t.Fatalf("test body = %s", b)
	}

	// A failed sign-in reaches the destination through the event bus.
	send(env.h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"wrong password"}`, nil)
	select {
	case b := <-bodies:
		if !strings.Contains(b, "failed sign-in") || !strings.Contains(b, "Failed sign-in") {
			t.Fatalf("login alert = %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification for the failed sign-in")
	}

	// A failed test send is stored on the destination. It uses a second
	// destination with no topics, so the sign-in alert's delivery (recorded
	// in the background) can't overwrite the result.
	status = http.StatusNotFound
	var d2 notify.Destination
	body2 := `{"name":"Discord 2","kind":"discord","url":"` + hook.URL + `/api/webhooks/2/SECRET","topics":[]}`
	call(t, h, "POST", "/api/v1/notifications/destinations", body2, 201, &d2)
	var apiErr apiError
	call(t, h, "POST", "/api/v1/notifications/destinations/"+strconv.FormatInt(d2.ID, 10)+"/test", "", 502, &apiErr)
	<-bodies
	if apiErr.Error.Code != "delivery_failed" || strings.Contains(apiErr.Error.Message, "SECRET") {
		t.Fatalf("err = %+v", apiErr)
	}
	call(t, h, "GET", "/api/v1/notifications/destinations/"+strconv.FormatInt(d2.ID, 10), "", 200, &d2)
	if !strings.Contains(d2.LastError, "404") {
		t.Fatalf("last_error = %q", d2.LastError)
	}

	call(t, h, "PATCH", "/api/v1/notifications/destinations/"+strconv.FormatInt(d.ID, 10), `{"enabled":false,"dedup_minutes":0}`, 200, &d)
	if d.Enabled || d.DedupMinutes != 0 {
		t.Fatalf("patched = %+v", d)
	}
	call(t, h, "DELETE", "/api/v1/notifications/destinations/"+strconv.FormatInt(d.ID, 10), "", 204, nil)
	call(t, h, "GET", "/api/v1/notifications/destinations/"+strconv.FormatInt(d.ID, 10), "", 404, nil)
}

func TestNotificationsNeedKey(t *testing.T) {
	env := newEnv(t, "")
	call(t, env.asAdmin(), "POST", "/api/v1/notifications/destinations",
		`{"name":"n","kind":"ntfy","topic":"x"}`, 409, nil)
}

// TestSportsTopicKeys keeps notify's copies of other packages' event types in step.
func TestSportsTopicKeys(t *testing.T) {
	have := map[string]bool{}
	for _, tp := range notify.Topics() {
		have[tp.Key] = true
	}
	for _, k := range []string{auto.EventUnresolved, auto.EventSynced, sports.EventStarting, sports.EventNoStream} {
		if !have[k] {
			t.Errorf("no notification topic for %s", k)
		}
	}
}

func TestMyNotificationsAndReminders(t *testing.T) {
	bodies := make(chan string, 10)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
		bodies <- string(b)
	}))
	defer hook.Close()
	env := newEnv(t, "notify-test-key-notify-test-key")
	admin := env.asAdmin()
	_, viewer := env.viewer(t, "vic", 0)

	// A viewer adds their own destination; it carries only game reminders
	// and admins don't see it.
	var mine notify.Destination
	call(t, viewer, "POST", "/api/v1/me/notifications/destinations",
		`{"name":"My phone","kind":"webhook","url":"`+hook.URL+`/mine","topics":["stream.started"]}`, 201, &mine)
	if len(mine.Topics) != 1 || mine.Topics[0] != notify.SportsReminder {
		t.Fatalf("own destination = %+v", mine)
	}
	var shared []notify.Destination
	call(t, admin, "GET", "/api/v1/notifications/destinations", "", 200, &shared)
	if len(shared) != 0 {
		t.Fatalf("admin sees %+v", shared)
	}
	call(t, viewer, "POST", "/api/v1/me/notifications/destinations/"+strconv.FormatInt(mine.ID, 10)+"/test", "", 200, nil)
	if b := <-bodies; !strings.Contains(b, "Your game reminders will arrive here") {
		t.Fatalf("test body = %s", b)
	}

	// Shared destinations are offered only when they carry the topic.
	var plain, open notify.Destination
	call(t, admin, "POST", "/api/v1/notifications/destinations",
		`{"name":"Admin","kind":"webhook","url":"`+hook.URL+`/admin","topics":["auth.login_failed"]}`, 201, &plain)
	call(t, admin, "POST", "/api/v1/notifications/destinations",
		`{"name":"Family Discord","kind":"webhook","url":"`+hook.URL+`/family","topics":["sports.reminder"]}`, 201, &open)
	call(t, viewer, "GET", "/api/v1/me/notifications/destinations/"+strconv.FormatInt(plain.ID, 10), "", 404, nil)
	var offered []notify.Offered
	call(t, viewer, "GET", "/api/v1/me/notifications/shared", "", 200, &offered)
	if len(offered) != 1 || offered[0].ID != open.ID || offered[0].Name != "Family Discord" {
		t.Fatalf("offered = %+v", offered)
	}

	call(t, viewer, "PATCH", "/api/v1/me/sports",
		`{"reminders":{"enabled":true,"destinations":[`+strconv.FormatInt(plain.ID, 10)+`]}}`, 400, nil)
	call(t, viewer, "PATCH", "/api/v1/me/sports", `{"reminders":{"lead_minutes":0}}`, 400, nil)
	var mySports sports.Follows
	call(t, viewer, "PATCH", "/api/v1/me/sports", `{"reminders":{"enabled":true,"lead_minutes":30,"quiet_start":"23:00",
		"quiet_end":"07:00","time_zone":"America/New_York","destinations":[`+strconv.FormatInt(open.ID, 10)+`],
		"link_base":"https://rw.example.test/teams"}}`, 200, &mySports)
	r := mySports.Reminders
	if !r.Enabled || r.LeadMinutes != 30 || r.QuietStart != "23:00" || len(r.Destinations) != 1 || r.LinkBase != "https://rw.example.test" ||
		!mySports.SpoilerFree {
		t.Fatalf("reminders = %+v", mySports)
	}
	call(t, viewer, "DELETE", "/api/v1/me/notifications/destinations/"+strconv.FormatInt(mine.ID, 10), "", 204, nil)
}

func TestPushKeyAndSubscriptions(t *testing.T) {
	env := newEnv(t, "notify-test-key-notify-test-key")
	_, viewer := env.viewer(t, "vic", 0)
	var key PushKey
	call(t, viewer, "GET", "/api/v1/notifications/push-key", "", 200, &key)
	if len(key.PublicKey) != 87 {
		t.Fatalf("public key = %q", key.PublicKey)
	}
	var again PushKey
	call(t, env.asAdmin(), "GET", "/api/v1/notifications/push-key", "", 200, &again)
	if again.PublicKey != key.PublicKey {
		t.Fatal("push key differs between users")
	}

	// A viewer adds this phone as their own destination; the endpoint never comes back.
	const p256dh = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	body := `{"name":"iPhone","kind":"webpush","endpoint":"https://web.push.apple.com/QSECRET","p256dh":"` + p256dh + `","auth":"BTBZMqHH6r4Tts7J_aSIgg"}`
	var d notify.Destination
	call(t, viewer, "POST", "/api/v1/me/notifications/destinations", body, 201, &d)
	if d.Kind != notify.KindWebPush || d.Target != "web.push.apple.com" || len(d.Topics) == 0 {
		t.Fatalf("created = %+v", d)
	}
	if rec := send(viewer, "GET", "/api/v1/me/notifications/destinations", "", nil); strings.Contains(rec.Body.String(), "QSECRET") {
		t.Fatalf("endpoint leaked: %s", rec.Body)
	}
	call(t, viewer, "POST", "/api/v1/me/notifications/destinations",
		`{"name":"bad","kind":"webpush","endpoint":"https://web.push.apple.com/x","p256dh":"AAAA","auth":"BTBZMqHH6r4Tts7J_aSIgg"}`, 400, nil)

	// Without a secret key there is no push.
	bare := newEnv(t, "")
	var none PushKey
	call(t, bare.asAdmin(), "GET", "/api/v1/notifications/push-key", "", 200, &none)
	if none.PublicKey != "" {
		t.Fatalf("push key without a secret key: %q", none.PublicKey)
	}
}

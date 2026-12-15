package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/notify"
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

	status = http.StatusNotFound
	var apiErr apiError
	call(t, h, "POST", "/api/v1/notifications/destinations/"+strconv.FormatInt(d.ID, 10)+"/test", "", 502, &apiErr)
	<-bodies
	if apiErr.Error.Code != "delivery_failed" || strings.Contains(apiErr.Error.Message, "SECRET") {
		t.Fatalf("err = %+v", apiErr)
	}
	call(t, h, "GET", "/api/v1/notifications/destinations/"+strconv.FormatInt(d.ID, 10), "", 200, &d)
	if !strings.Contains(d.LastError, "404") {
		t.Fatalf("last_error = %q", d.LastError)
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

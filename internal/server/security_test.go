package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/events"
)

const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"

func login(h http.Handler, body string, headers map[string]string) (int, string, map[string]any) {
	rec := send(h, "POST", "/api/v1/auth/login", body, headers)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	cookie := ""
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie && c.Value != "" {
			cookie = SessionCookie + "=" + c.Value
		}
	}
	return rec.Code, cookie, out
}

func TestTwoFactorSignIn(t *testing.T) {
	env := newEnv(t, "secret")
	h := env.h
	ua := map[string]string{"User-Agent": chromeUA}
	code, cookie, _ := login(h, `{"username":"admin","password":"correct horse"}`, ua)
	if code != 200 || cookie == "" {
		t.Fatalf("login = %d", code)
	}
	me := map[string]string{"Cookie": cookie, "User-Agent": chromeUA, "Sec-Fetch-Site": "same-origin"}

	call(t, withKey(h, env.adminKey), "POST", "/api/v1/me/2fa/setup", `{"password":"wrong"}`, 400, nil)
	var setup auth.TOTPSetup
	call(t, withKey(h, env.adminKey), "POST", "/api/v1/me/2fa/setup", `{"password":"correct horse"}`, 200, &setup)
	if !strings.HasPrefix(setup.URL, "otpauth://totp/Riskwatch:admin?") {
		t.Fatalf("setup = %+v", setup)
	}
	c, _ := auth.TOTPCode(setup.Secret, time.Now())
	var rc recoveryCodes
	call(t, withKey(h, env.adminKey), "POST", "/api/v1/me/2fa/enable", fmt.Sprintf(`{"code":%q}`, c), 200, &rc)
	if len(rc.RecoveryCodes) != 10 {
		t.Fatalf("codes = %v", rc)
	}

	// The password alone now gives a challenge, not a session.
	code, cookie2, out := login(h, `{"username":"admin","password":"correct horse"}`, ua)
	if code != 202 || cookie2 != "" || out["challenge"] == "" {
		t.Fatalf("2FA login = %d %v", code, out)
	}
	ch := out["challenge"].(string)
	if rec := send(h, "POST", "/api/v1/auth/login/2fa", fmt.Sprintf(`{"challenge":%q,"code":"000000"}`, ch), ua); rec.Code != 401 {
		t.Fatalf("wrong code = %d", rec.Code)
	}
	rec := send(h, "POST", "/api/v1/auth/login/2fa", fmt.Sprintf(`{"challenge":%q,"code":%q}`, ch, rc.RecoveryCodes[0]), ua)
	if rec.Code != 200 {
		t.Fatalf("recovery code = %d %s", rec.Code, rec.Body)
	}
	sessionCookie(t, rec)
	// The challenge is used up.
	if rec := send(h, "POST", "/api/v1/auth/login/2fa", fmt.Sprintf(`{"challenge":%q,"code":%q}`, ch, rc.RecoveryCodes[1]), ua); rec.Code != 401 {
		t.Fatalf("reused challenge = %d", rec.Code)
	}

	var st securityStatus
	call(t, withKey(h, env.adminKey), "GET", "/api/v1/me/security", "", 200, &st)
	if !st.TwoFactor.Enabled || st.TwoFactor.RecoveryCodes != 9 || !st.SecretKey {
		t.Fatalf("status = %+v", st)
	}

	var sessions []sessionView
	call(t, withKey(h, "unused"), "GET", "/api/v1/me/sessions", "", 401, nil)
	if rec := send(h, "GET", "/api/v1/me/sessions", "", me); rec.Code != 200 {
		t.Fatalf("sessions = %d", rec.Code)
	} else {
		_ = json.Unmarshal(rec.Body.Bytes(), &sessions)
	}
	if len(sessions) != 2 || !sessions[0].Current && !sessions[1].Current || sessions[0].Device.Label != "Chrome on Windows" {
		t.Fatalf("sessions = %+v", sessions)
	}
	if rec := send(h, "POST", "/api/v1/me/sessions/revoke-others", "", me); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"revoked":1`) {
		t.Fatalf("revoke others = %d %s", rec.Code, rec.Body)
	}

	var log []logView
	call(t, withKey(h, env.adminKey), "GET", "/api/v1/me/activity/sign-ins", "", 200, &log)
	actions := []string{}
	for _, e := range log {
		actions = append(actions, e.Action)
	}
	// The first two_factor_enabled (not ok) is the setup with a wrong password.
	want := "sessions_revoked login recovery_code_used two_factor_failed two_factor_enabled two_factor_enabled login"
	if got := strings.Join(actions, " "); got != want {
		t.Fatalf("log = %s\nwant  %s", got, want)
	}

	// Admins can require 2FA; a second admin without it loses admin pages
	// but keeps their account.
	call(t, withKey(h, env.adminKey), "PATCH", "/api/v1/security/settings", `{"require_admin_2fa":true}`, 200, nil)
	name, pass, role := "second", "another password", auth.RoleAdmin
	second, _ := env.auth.CreateUser(context.Background(), auth.UserInput{Username: &name, Password: &pass, Role: &role})
	key2, _, _ := env.auth.CreateAPIKey(context.Background(), second.ID, "t")
	if rec := send(withKey(h, key2), "GET", "/api/v1/users", "", nil); rec.Code != 403 || !strings.Contains(rec.Body.String(), "two_factor_required") {
		t.Fatalf("admin without 2FA = %d %s", rec.Code, rec.Body)
	}
	call(t, withKey(h, key2), "GET", "/api/v1/me/security", "", 200, &st)
	if !st.SetupRequired {
		t.Fatalf("setup not required: %+v", st)
	}
	call(t, withKey(h, env.adminKey), "POST", "/api/v1/me/2fa/disable", `{"password":"correct horse"}`, 409, nil)
	call(t, withKey(h, env.adminKey), "PATCH", "/api/v1/security/settings", `{"require_admin_2fa":false}`, 200, nil)
	call(t, withKey(h, env.adminKey), "DELETE", fmt.Sprintf("/api/v1/users/%d/2fa", env.admin.ID), "", 204, nil)
	code, _, _ = login(h, `{"username":"admin","password":"correct horse"}`, ua)
	if code != 200 {
		t.Fatalf("login after reset = %d", code)
	}
}

func TestSignInBlocksAndNewDevice(t *testing.T) {
	env := newEnv(t, "")
	h := env.h
	var got []events.Event
	env.bus.Subscribe(func(e events.Event) {
		if e.Type == EventNewDevice || e.Type == events.LoginRateLimited {
			got = append(got, e)
		}
	})
	chrome := map[string]string{"User-Agent": chromeUA}
	if code, _, _ := login(h, `{"username":"admin","password":"correct horse"}`, chrome); code != 200 {
		t.Fatal("first login")
	}
	firefox := map[string]string{"User-Agent": "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"}
	if code, _, _ := login(h, `{"username":"admin","password":"correct horse"}`, firefox); code != 200 {
		t.Fatal("second login")
	}
	if len(got) != 1 || got[0].Type != EventNewDevice || got[0].Data["device"] != "Firefox on Linux" {
		t.Fatalf("events = %+v", got)
	}

	// A second address fails 10 times: blocked, saved, announced.
	other := map[string]string(nil)
	h2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "203.0.113.7:5000"
		h.ServeHTTP(w, r)
	})
	for i := range 10 {
		if code, _, _ := login(h2, `{"username":"admin","password":"nope nope"}`, other); code != 401 {
			t.Fatalf("attempt %d = %d", i, code)
		}
	}
	if code, _, _ := login(h2, `{"username":"admin","password":"correct horse"}`, other); code != 429 {
		t.Fatalf("blocked IP = %d", code)
	}
	if blocked, wait := env.auth.IPBlocked(context.Background(), "203.0.113.7"); !blocked || wait < 14*time.Minute {
		t.Fatalf("saved block = %v %v", blocked, wait)
	}
	if got[len(got)-1].Type != events.LoginRateLimited {
		t.Fatalf("no block event: %+v", got)
	}
	// The owner at their usual address still gets in.
	if code, _, _ := login(h, `{"username":"admin","password":"correct horse"}`, chrome); code != 200 {
		t.Fatalf("owner = %d", code)
	}
	var blocks []auth.Block
	call(t, env.asAdmin(), "GET", "/api/v1/security/blocks", "", 200, &blocks)
	if len(blocks) != 1 || blocks[0].ClientIP != "203.0.113.7" || !blocks[0].Active || blocks[0].LastUsername != "admin" {
		t.Fatalf("blocks = %+v", blocks)
	}
	call(t, env.asAdmin(), "DELETE", "/api/v1/security/blocks/203.0.113.7", "", 204, nil)
	if code, _, _ := login(h2, `{"username":"admin","password":"correct horse"}`, other); code != 200 {
		t.Fatalf("after unblock = %d", code)
	}
	var log []logView
	call(t, env.asAdmin(), "GET", "/api/v1/security/log?failed=true&ip=203.0.113.7", "", 200, &log)
	if len(log) != 11 || log[0].Action != auth.ActBlocked {
		t.Fatalf("failed log = %d entries, first %+v", len(log), log[0])
	}
	// Viewers can't read the security log.
	_, vh := env.viewer(t, "kid", 0)
	call(t, vh, "GET", "/api/v1/security/log", "", 403, nil)
	call(t, vh, "GET", "/api/v1/me/activity/sign-ins", "", 200, nil)
	call(t, vh, "GET", "/api/v1/me/devices", "", 200, nil)
}

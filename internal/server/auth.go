package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/events"
)

// SessionCookie is the name of the browser session cookie.
const SessionCookie = "riskwatch_session"

type ctxKey int

const principalKey ctxKey = iota

// principal is who a request is authenticated as.
type principal struct {
	User      auth.User
	SessionID int64 // 0 for API keys
	Method    string
	// NeedsTwoFactor is set for admins without 2FA while the server
	// requires it: they keep their own account pages but not admin ones.
	NeedsTwoFactor bool
}

func principalFrom(ctx context.Context) (principal, bool) {
	p, ok := ctx.Value(principalKey).(principal)
	return p, ok
}

// ---- Client IP and scheme ----

func (s *server) trusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range s.trustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func remoteAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, _ := netip.ParseAddr(host)
	return a.Unmap()
}

// clientIP returns the caller's address. Forwarding headers are believed
// only when the connection comes from a trusted proxy; X-Forwarded-For is
// read right to left, skipping trusted hops.
func (s *server) clientIP(r *http.Request) string {
	remote := remoteAddr(r)
	if !remote.IsValid() {
		return r.RemoteAddr
	}
	if !s.trusted(remote) {
		return remote.String()
	}
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		if a, err := netip.ParseAddr(cf); err == nil {
			return a.Unmap().String()
		}
	}
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		hops := strings.Split(strings.Join(xff, ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			if a = a.Unmap(); !s.trusted(a) || i == 0 {
				return a.String()
			}
		}
	}
	return remote.String()
}

// isHTTPS reports whether the client reached us over HTTPS.
func (s *server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if s.trusted(remoteAddr(r)) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return strings.HasPrefix(s.baseURL, "https://")
}

// publicBase is the URL clients should use to reach this server: the
// configured RISKWATCH_BASE_URL, or the scheme and host of the request.
func (s *server) publicBase(r *http.Request) string {
	if s.baseURL != "" {
		return s.baseURL
	}
	return s.requestBase(r)
}

// requestBase is the scheme and host the client used to reach us, which a
// device on the same network (a TV app) can reach again even when
// RISKWATCH_BASE_URL names an address behind a sign-in page.
func (s *server) requestBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || (s.trusted(remoteAddr(r)) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	host := r.Host
	if s.trusted(remoteAddr(r)) {
		if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
			host = strings.TrimSpace(strings.Split(fh, ",")[0])
		}
	}
	return scheme + "://" + host
}

// ---- Middleware ----

// authenticate requires a session cookie or an API key (Authorization:
// Bearer rwk_... or X-Api-Key). Cookie-authenticated writes must come from
// our own origin.
func (s *server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			notConfigured(w, "sign-in")
			return
		}
		p, err := s.identify(r)
		if err != nil {
			if !errors.Is(err, auth.ErrUnauthorized) {
				s.writeDomainError(w, r, err)
				return
			}
			writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to continue")
			return
		}
		if p.Method == "session" && !safeMethod(r.Method) && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross_origin", "cross-site request refused")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
	})
}

func (s *server) identify(r *http.Request) (principal, error) {
	key := r.Header.Get("X-Api-Key")
	if h := r.Header.Get("Authorization"); key == "" && h != "" {
		scheme, val, _ := strings.Cut(h, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			return principal{}, auth.ErrUnauthorized
		}
		key = strings.TrimSpace(val)
	}
	var p principal
	if key != "" {
		u, err := s.auth.APIKeyUser(r.Context(), key)
		if err != nil {
			return p, err
		}
		p = principal{User: u, Method: "api_key"}
	} else {
		c, err := r.Cookie(SessionCookie)
		if err != nil {
			return principal{}, auth.ErrUnauthorized
		}
		u, sess, err := s.auth.SessionUser(r.Context(), c.Value, s.clientIP(r))
		if err != nil {
			return p, err
		}
		p = principal{User: u, SessionID: sess.ID, Method: "session"}
	}
	p.NeedsTwoFactor = p.User.IsAdmin() && !p.User.TwoFactor && s.auth.RequireAdmin2FA(r.Context())
	return p, nil
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOrigin rejects browser requests sent from another site. Requests
// without Origin or Sec-Fetch-Site (non-browser clients) pass; the session
// cookie is also SameSite=Lax.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

// requireAdmin allows only admins.
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok || !p.User.IsAdmin() {
			writeError(w, http.StatusForbidden, "forbidden", "only admins can do this")
			return
		}
		if p.NeedsTwoFactor {
			writeError(w, http.StatusForbidden, "two_factor_required",
				"this server requires two-factor sign-in for admins: turn it on under Account → Security")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminWrites lets every signed-in user read but only admins change things.
func adminWrites(next http.Handler) http.Handler {
	admin := requireAdmin(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if safeMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		admin.ServeHTTP(w, r)
	})
}

// ---- Sign-in handlers ----

type authStatus struct {
	SetupRequired bool       `json:"setup_required"`
	User          *auth.User `json:"user"`
}

func (s *server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		notConfigured(w, "sign-in")
		return
	}
	n, err := s.auth.CountUsers(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	st := authStatus{SetupRequired: n == 0}
	if p, err := s.identify(r); err == nil {
		st.User = &p.User
	}
	writeJSON(w, http.StatusOK, st)
}

type credentialsInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// tooMany answers 429 with Retry-After.
func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	writeError(w, http.StatusTooManyRequests, "rate_limited",
		fmt.Sprintf("too many failed attempts; try again in %d minutes", int(wait.Minutes())+1))
}

// signInFailed counts a failed password or code against the IP and the
// username, logs it, and gives the IP a saved strike when it trips the
// limit.
func (s *server) signInFailed(r *http.Request, username string, userID int64, action, detail string) {
	ip := s.clientIP(r)
	ipKey, userKey := "ip:"+ip, "user:"+auth.NormalizeUsername(username)
	ipTripped, userTripped := s.loginLimit.Fail(ipKey), s.loginLimit.Fail(userKey)
	s.audit(r, auth.LogEntry{UserID: &userID, Username: username, Action: action, Detail: detail})
	data := map[string]any{"username": auth.NormalizeUsername(username), "client_ip": ip}
	what := "sign-in"
	if action == auth.ActTwoFactorFailed {
		what = "two-factor code"
	}
	s.events.Publish(events.Event{Type: events.LoginFailed, Level: events.Warn,
		Message: fmt.Sprintf("failed %s for %q from %s", what, auth.NormalizeUsername(username), ip), Data: data})
	if ipTripped {
		b, err := s.auth.Strike(r.Context(), ip, username)
		if err != nil {
			s.log.Warn("saving a sign-in block", "err", err)
		}
		s.loginLimit.Reset(ipKey)
		wait := auth.BlockFor(b.Strikes)
		s.audit(r, auth.LogEntry{Username: username, Action: auth.ActBlocked,
			Detail: fmt.Sprintf("IP blocked for %s (strike %d)", humanWait(wait), b.Strikes)})
		data["strikes"], data["minutes"] = b.Strikes, int(wait.Minutes())
		s.events.Publish(events.Event{Type: events.LoginRateLimited, Level: events.Warn,
			Message: fmt.Sprintf("sign-in blocked for %s for %s after repeated failures (strike %d)", ip, humanWait(wait), b.Strikes), Data: data})
	} else if userTripped {
		s.events.Publish(events.Event{Type: events.LoginRateLimited, Level: events.Warn,
			Message: fmt.Sprintf("sign-in for %q paused after repeated failures from several addresses", auth.NormalizeUsername(username)), Data: data})
	}
}

// signInBlocked answers 429 when the caller's IP is blocked, or the
// username is, unless this IP signed in as that user recently (so an
// attack on a username doesn't lock its owner out at home).
func (s *server) signInBlocked(w http.ResponseWriter, r *http.Request, username string) bool {
	ip := s.clientIP(r)
	if blocked, wait := s.loginLimit.Blocked("ip:" + ip); blocked {
		tooMany(w, wait)
		return true
	}
	if blocked, wait := s.auth.IPBlocked(r.Context(), ip); blocked {
		tooMany(w, wait)
		return true
	}
	if username == "" {
		return false
	}
	if blocked, wait := s.loginLimit.Blocked("user:" + auth.NormalizeUsername(username)); blocked {
		id := s.auth.UserID(r.Context(), username)
		if !s.auth.KnownIP(r.Context(), id, ip, s.now().Add(-30*24*time.Hour)) {
			tooMany(w, wait)
			return true
		}
	}
	return false
}

// twoFactorChallenge is the answer to a correct password when the account
// has 2FA: the browser sends the challenge back with a code.
type twoFactorChallenge struct {
	TwoFactorRequired bool      `json:"two_factor_required"`
	Challenge         string    `json:"challenge"`
	ExpiresAt         time.Time `json:"expires_at"`
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in credentialsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if s.signInBlocked(w, r, in.Username) {
		return
	}
	u, err := s.auth.CheckPassword(r.Context(), in.Username, in.Password)
	if errors.Is(err, auth.ErrInvalidLogin) {
		s.signInFailed(r, in.Username, s.auth.UserID(r.Context(), in.Username), auth.ActLoginFailed, "wrong username or password")
		writeError(w, http.StatusUnauthorized, "invalid_login", auth.ErrInvalidLogin.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if u.TwoFactor {
		token, exp, err := s.auth.NewChallenge(u.ID)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		writeJSON(w, http.StatusAccepted, twoFactorChallenge{TwoFactorRequired: true, Challenge: token, ExpiresAt: exp})
		return
	}
	s.completeSignIn(w, r, u, "password")
}

type twoFactorInput struct {
	Challenge string `json:"challenge"`
	Code      string `json:"code"`
}

func (s *server) handleLoginTwoFactor(w http.ResponseWriter, r *http.Request) {
	var in twoFactorInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if s.signInBlocked(w, r, "") {
		return
	}
	id, err := s.auth.ChallengeUser(in.Challenge)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	u, err := s.auth.GetUser(r.Context(), id)
	if err != nil || !u.Enabled {
		s.auth.EndChallenge(in.Challenge)
		writeError(w, http.StatusUnauthorized, "challenge_expired", auth.ErrChallengeGone.Error())
		return
	}
	recovery, err := s.auth.VerifySecondFactor(r.Context(), id, in.Code)
	if errors.Is(err, auth.ErrInvalidCode) {
		gone := s.auth.FailChallenge(in.Challenge)
		s.signInFailed(r, u.Username, u.ID, auth.ActTwoFactorFailed, "wrong two-factor code")
		if gone {
			writeError(w, http.StatusUnauthorized, "challenge_expired", "too many wrong codes; enter your password again")
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid_code", err.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auth.EndChallenge(in.Challenge)
	how := "password + authenticator code"
	if recovery {
		how = "password + recovery code"
		s.audit(r, auth.LogEntry{UserID: &u.ID, Username: u.Username, Action: auth.ActRecoveryUsed, OK: true})
	}
	s.completeSignIn(w, r, u, how)
}

// completeSignIn records a successful sign-in, flags a new device and
// starts the session.
func (s *server) completeSignIn(w http.ResponseWriter, r *http.Request, u auth.User, how string) {
	ip := s.clientIP(r)
	s.loginLimit.Reset("user:" + u.Username)
	s.loginLimit.Reset("ip:" + ip)
	s.checkNewDevice(r, u)
	u, err := s.auth.RecordLogin(r.Context(), u.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.audit(r, auth.LogEntry{UserID: &u.ID, Username: u.Username, Action: auth.ActLogin, OK: true, Detail: how})
	s.startSession(w, r, u)
}

// checkNewDevice logs and announces a sign-in from a device (browser + OS)
// the user hasn't signed in with in 90 days. A user's very first sign-in
// isn't announced.
func (s *server) checkNewDevice(r *http.Request, u auth.User) {
	agents, err := s.auth.SignInAgents(r.Context(), u.ID, s.now().Add(-auth.LogRetention))
	if err != nil || len(agents) == 0 {
		return
	}
	d := activity.ParseDevice(r.UserAgent())
	for _, ua := range agents {
		if activity.ParseDevice(ua).Label == d.Label {
			return
		}
	}
	ip := s.clientIP(r)
	s.audit(r, auth.LogEntry{UserID: &u.ID, Username: u.Username, Action: auth.ActNewDevice, OK: true, Detail: d.Label})
	s.events.Publish(events.Event{Type: EventNewDevice, Level: events.Warn,
		Message: fmt.Sprintf("%s signed in from a new device: %s (%s)", u.Username, d.Label, ip),
		Data:    map[string]any{"user_id": u.ID, "username": u.Username, "device": d.Label, "client_ip": ip}})
}

// EventNewDevice is published when a user signs in from a new device.
const EventNewDevice = "auth.new_device"

// audit writes a security log entry with the request's IP and user agent.
// OK=false entries are failures; UserID 0 means none.
func (s *server) audit(r *http.Request, e auth.LogEntry) {
	if s.auth == nil {
		return
	}
	if e.ClientIP == "" {
		e.ClientIP = s.clientIP(r)
	}
	if e.UserAgent == "" {
		e.UserAgent = r.UserAgent()
	}
	if err := s.auth.Log(r.Context(), e); err != nil {
		s.log.Warn("writing the sign-in log", "err", err)
	}
}

// auditBy logs an action the caller took on their own or another account.
func (s *server) auditBy(r *http.Request, target auth.User, action, detail string) {
	p, _ := principalFrom(r.Context())
	if p.User.ID != 0 && p.User.ID != target.ID {
		if detail != "" {
			detail += "; "
		}
		detail += "by " + p.User.Username
	}
	s.audit(r, auth.LogEntry{UserID: &target.ID, Username: target.Username, Action: action, OK: true, Detail: detail})
}

func (s *server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var in credentialsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	ipKey := "ip:" + s.clientIP(r)
	if blocked, wait := s.loginLimit.Blocked(ipKey); blocked {
		tooMany(w, wait)
		return
	}
	u, err := s.auth.Setup(r.Context(), in.Username, in.Password)
	if errors.Is(err, auth.ErrSetupDone) {
		s.loginLimit.Fail(ipKey)
		writeError(w, http.StatusConflict, "setup_done", err.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.log.Info("first admin created", "username", u.Username)
	s.events.Publish(events.Event{Type: events.UserCreated, Message: fmt.Sprintf("admin %s created during setup", u.Username),
		Data: map[string]any{"user_id": u.ID, "username": u.Username, "role": u.Role}})
	s.audit(r, auth.LogEntry{UserID: &u.ID, Username: u.Username, Action: auth.ActUserCreated, OK: true, Detail: "first admin, during setup"})
	s.completeSignIn(w, r, u, "setup")
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, u auth.User) {
	token, sess, err := s.auth.CreateSession(r.Context(), u.ID, r.UserAgent(), s.clientIP(r))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Secure is set whenever the client reached us over HTTPS; plain HTTP on a
	// LAN still needs a working cookie.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: see above
		Name: SessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.isHTTPS(r), Expires: sess.ExpiresAt, MaxAge: int(auth.SessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, u)
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if p.SessionID != 0 {
		if err := s.auth.DeleteSession(r.Context(), p.SessionID); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		s.audit(r, auth.LogEntry{UserID: &p.User.ID, Username: p.User.Username, Action: auth.ActLogout, OK: true})
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", //nolint:gosec // G124: as in startSession HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.isHTTPS(r), MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

// ---- Own account ----

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	writeJSON(w, http.StatusOK, p.User)
}

type passwordChange struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in passwordChange
	if !decodeJSON(w, r, &in) {
		return
	}
	key := "user:" + p.User.Username
	if blocked, wait := s.loginLimit.Blocked(key); blocked {
		tooMany(w, wait)
		return
	}
	err := s.auth.ChangePassword(r.Context(), p.User.ID, in.CurrentPassword, in.NewPassword, p.SessionID)
	if errors.Is(err, auth.ErrWrongPassword) {
		s.loginLimit.Fail(key)
		s.audit(r, auth.LogEntry{UserID: &p.User.ID, Username: p.User.Username, Action: auth.ActPasswordChanged, Detail: "current password was wrong"})
		writeError(w, http.StatusBadRequest, "wrong_password", err.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, p.User, auth.ActPasswordChanged, "other sessions signed out")
	w.WriteHeader(http.StatusNoContent)
}

// Outputs lists a user's client URLs. They all embed the output token.
type Outputs struct {
	BaseURL        string      `json:"base_url"`
	Token          string      `json:"token"`
	M3UURL         string      `json:"m3u_url"`
	XMLTVURL       string      `json:"xmltv_url"`
	CalendarURL    string      `json:"calendar_url"`
	HDHomeRunURL   string      `json:"hdhomerun_url"`
	StreamTemplate string      `json:"stream_url_template"`
	Xtream         XtreamLogin `json:"xtream"`
}

// XtreamLogin is what to type into an Xtream Codes client.
type XtreamLogin struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *server) outputsFor(r *http.Request, u auth.User, token string) Outputs {
	base := s.publicBase(r)
	o := base + "/o/" + token
	return Outputs{
		BaseURL: base, Token: token,
		M3UURL: o + "/playlist.m3u", XMLTVURL: o + "/guide.xml", HDHomeRunURL: o + "/hdhr",
		CalendarURL:    o + "/sports.ics",
		StreamTemplate: o + "/stream/{channel_id}.ts",
		Xtream:         XtreamLogin{Server: base, Username: u.Username, Password: token},
	}
}

func (s *server) handleMyOutputs(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	token, err := s.auth.OutputToken(r.Context(), p.User.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.outputsFor(r, p.User, token))
}

func (s *server) handleRotateMyOutputs(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	s.rotateOutputs(w, r, p.User)
}

func (s *server) rotateOutputs(w http.ResponseWriter, r *http.Request, u auth.User) {
	token, err := s.auth.RotateOutputToken(r.Context(), u.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.kickUser(u.ID)
	s.auditBy(r, u, auth.ActOutputsRotated, "app URLs revoked")
	writeJSON(w, http.StatusOK, s.outputsFor(r, u, token))
}

func (s *server) kickUser(id int64) {
	if s.cast != nil {
		s.cast.StopUser(id)
	}
	if s.streams != nil {
		s.streams.KickUser(id)
	}
}

type apiKeyInput struct {
	Name string `json:"name"`
}

type createdAPIKey struct {
	auth.APIKey
	Key string `json:"key"`
}

func (s *server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	keys, err := s.auth.ListAPIKeys(r.Context(), p.User.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in apiKeyInput
	if !decodeJSON(w, r, &in) {
		return
	}
	key, k, err := s.auth.CreateAPIKey(r.Context(), p.User.ID, in.Name)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, p.User, auth.ActAPIKeyCreated, k.Name)
	writeJSON(w, http.StatusCreated, createdAPIKey{APIKey: k, Key: key})
}

func (s *server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.auth.DeleteAPIKey(r.Context(), p.User.ID, id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, p.User, auth.ActAPIKeyDeleted, fmt.Sprintf("key %d", id))
	w.WriteHeader(http.StatusNoContent)
}

// ---- User admin ----

func (s *server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.auth.ListUsers(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in auth.UserInput
	if !decodeJSON(w, r, &in) {
		return
	}
	u, err := s.auth.CreateUser(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	p, _ := principalFrom(r.Context())
	s.events.Publish(events.Event{Type: events.UserCreated, Message: fmt.Sprintf("%s created %s %s", p.User.Username, u.Role, u.Username),
		Data: map[string]any{"user_id": u.ID, "username": u.Username, "role": u.Role, "by": p.User.Username}})
	s.auditBy(r, u, auth.ActUserCreated, u.Role)
	writeJSON(w, http.StatusCreated, u)
}

func (s *server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, err := s.auth.GetUser(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in auth.UserInput
	if !decodeJSON(w, r, &in) {
		return
	}
	u, err := s.auth.UpdateUser(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if !u.Enabled || in.Password != nil {
		s.kickUser(id)
	}
	if in.Password != nil {
		s.auditBy(r, u, auth.ActPasswordReset, "signed out everywhere")
	}
	if in.Enabled != nil && !*in.Enabled {
		s.auditBy(r, u, auth.ActUserDisabled, "")
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if p, _ := principalFrom(r.Context()); p.User.ID == id {
		writeError(w, http.StatusBadRequest, "invalid", "you can't delete your own account")
		return
	}
	target, _ := s.auth.GetUser(r.Context(), id)
	if err := s.auth.DeleteUser(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// The user row is gone, so the entry keeps only the name.
	p, _ := principalFrom(r.Context())
	s.audit(r, auth.LogEntry{Username: target.Username, Action: auth.ActUserDeleted, OK: true, Detail: "by " + p.User.Username})
	s.kickUser(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleRotateUserOutputs(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, err := s.auth.GetUser(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.rotateOutputs(w, r, u)
}

// humanWait says a block length the way people do: "15 minutes", "1 hour".
func humanWait(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return plural(int(d/(24*time.Hour)), "day")
	case d >= time.Hour && d%time.Hour == 0:
		return plural(int(d/time.Hour), "hour")
	default:
		return plural(int(d.Round(time.Minute)/time.Minute), "minute")
	}
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

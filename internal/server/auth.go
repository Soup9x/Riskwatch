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
	scheme := "http"
	if s.isHTTPS(r) {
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
	if key != "" {
		u, err := s.auth.APIKeyUser(r.Context(), key)
		return principal{User: u, Method: "api_key"}, err
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return principal{}, auth.ErrUnauthorized
	}
	u, sess, err := s.auth.SessionUser(r.Context(), c.Value)
	return principal{User: u, SessionID: sess.ID, Method: "session"}, err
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
		if p, ok := principalFrom(r.Context()); !ok || !p.User.IsAdmin() {
			writeError(w, http.StatusForbidden, "forbidden", "only admins can do this")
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

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in credentialsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	ip := s.clientIP(r)
	ipKey, userKey := "ip:"+ip, "user:"+auth.NormalizeUsername(in.Username)
	for _, k := range []string{ipKey, userKey} {
		if blocked, wait := s.loginLimit.Blocked(k); blocked {
			tooMany(w, wait)
			return
		}
	}
	u, err := s.auth.Authenticate(r.Context(), in.Username, in.Password)
	if errors.Is(err, auth.ErrInvalidLogin) {
		b1, b2 := s.loginLimit.Fail(ipKey), s.loginLimit.Fail(userKey)
		data := map[string]any{"username": auth.NormalizeUsername(in.Username), "client_ip": ip}
		s.events.Publish(events.Event{Type: events.LoginFailed, Level: events.Warn,
			Message: fmt.Sprintf("failed sign-in for %q from %s", auth.NormalizeUsername(in.Username), ip), Data: data})
		if b1 || b2 {
			s.events.Publish(events.Event{Type: events.LoginRateLimited, Level: events.Warn,
				Message: fmt.Sprintf("sign-in blocked for %s after repeated failures", ip), Data: data})
		}
		writeError(w, http.StatusUnauthorized, "invalid_login", auth.ErrInvalidLogin.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.loginLimit.Reset(userKey)
	s.loginLimit.Reset(ipKey)
	s.startSession(w, r, u)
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
	s.startSession(w, r, u)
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
		writeError(w, http.StatusBadRequest, "wrong_password", err.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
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
	if err := s.auth.DeleteUser(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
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

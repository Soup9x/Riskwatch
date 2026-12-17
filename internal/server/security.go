package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/activity"
	"github.com/Soup9x/Riskwatch/internal/auth"
)

// Account security: two-factor sign-in, signed-in devices, the sign-in log,
// the streaming log and saved IP blocks.

// routesMySecurity are every user's own security pages.
func (s *server) routesMySecurity(r chi.Router) {
	r.Get("/me/security", s.handleMySecurity)
	r.Post("/me/2fa/setup", s.handleBeginTwoFactor)
	r.Post("/me/2fa/enable", s.handleEnableTwoFactor)
	r.Post("/me/2fa/disable", s.handleDisableTwoFactor)
	r.Post("/me/2fa/recovery-codes", s.handleRecoveryCodes)
	r.Get("/me/sessions", s.handleMySessions)
	r.Delete("/me/sessions/{id}", s.handleDeleteMySession)
	r.Post("/me/sessions/revoke-others", s.handleRevokeOtherSessions)
	r.Get("/me/activity/sign-ins", s.handleMySignIns)
	r.Get("/me/activity/streams", s.handleMyStreams)
	r.Get("/me/devices", s.handleMyDevices)
}

// routesSecurity are the admin's views of every account.
func (s *server) routesSecurity(r chi.Router) {
	r.Get("/users/{id}/security", s.handleUserSecurity)
	r.Get("/users/{id}/sessions", s.handleUserSessions)
	r.Delete("/users/{id}/sessions", s.handleRevokeUserSessions)
	r.Delete("/users/{id}/2fa", s.handleResetUserTwoFactor)
	r.Get("/users/{id}/devices", s.handleUserDevices)
	r.Get("/security/log", s.handleSecurityLog)
	r.Get("/security/streams", s.handleSecurityStreams)
	r.Get("/security/blocks", s.handleListBlocks)
	r.Delete("/security/blocks/{ip}", s.handleUnblock)
	r.Get("/security/settings", s.handleGetSecuritySettings)
	r.Patch("/security/settings", s.handleUpdateSecuritySettings)
}

// ---- Two-factor ----

type securityStatus struct {
	TwoFactor       auth.TwoFactor `json:"two_factor"`
	RequireAdmin2FA bool           `json:"require_admin_2fa"`
	// SetupRequired: an admin who must turn on 2FA before admin pages work.
	SetupRequired bool `json:"setup_required"`
	// SecretKey is false when RISKWATCH_SECRET_KEY is missing (no 2FA).
	SecretKey bool `json:"secret_key"`
}

func (s *server) securityStatusOf(r *http.Request, u auth.User) (securityStatus, error) {
	tf, err := s.auth.TwoFactorStatus(r.Context(), u.ID)
	req := s.auth.RequireAdmin2FA(r.Context())
	return securityStatus{TwoFactor: tf, RequireAdmin2FA: req, SetupRequired: req && u.IsAdmin() && !tf.Enabled,
		SecretKey: s.auth.Box.HasKey()}, err
}

func (s *server) handleMySecurity(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	st, err := s.securityStatusOf(r, p.User)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type passwordInput struct {
	Password string `json:"password"`
}

type codeInput struct {
	Code string `json:"code"`
}

type recoveryCodes struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// checkingPassword runs fn, counting a wrong password like a failed
// sign-in for this user (so these forms can't be used to guess it).
func (s *server) checkingPassword(w http.ResponseWriter, r *http.Request, action string, fn func() error) bool {
	p, _ := principalFrom(r.Context())
	key := "user:" + p.User.Username
	if blocked, wait := s.loginLimit.Blocked(key); blocked {
		tooMany(w, wait)
		return false
	}
	err := fn()
	if errors.Is(err, auth.ErrWrongPassword) {
		s.loginLimit.Fail(key)
		s.audit(r, auth.LogEntry{UserID: &p.User.ID, Username: p.User.Username, Action: action, Detail: "password was wrong"})
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return false
	}
	return true
}

func (s *server) handleBeginTwoFactor(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in passwordInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var setup auth.TOTPSetup
	if s.checkingPassword(w, r, auth.ActTwoFactorOn, func() (err error) {
		setup, err = s.auth.BeginTOTP(r.Context(), p.User, in.Password)
		return err
	}) {
		writeJSON(w, http.StatusOK, setup)
	}
}

func (s *server) handleEnableTwoFactor(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in codeInput
	if !decodeJSON(w, r, &in) {
		return
	}
	codes, err := s.auth.EnableTOTP(r.Context(), p.User.ID, in.Code)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, p.User, auth.ActTwoFactorOn, "authenticator app")
	writeJSON(w, http.StatusOK, recoveryCodes{RecoveryCodes: codes})
}

func (s *server) handleDisableTwoFactor(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in passwordInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if p.User.IsAdmin() && s.auth.RequireAdmin2FA(r.Context()) {
		writeError(w, http.StatusConflict, "two_factor_required", "this server requires two-factor sign-in for admins")
		return
	}
	if s.checkingPassword(w, r, auth.ActTwoFactorOff, func() error { return s.auth.DisableTOTP(r.Context(), p.User.ID, in.Password) }) {
		s.auditBy(r, p.User, auth.ActTwoFactorOff, "")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) handleRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in passwordInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var codes []string
	if s.checkingPassword(w, r, auth.ActRecoveryRenewed, func() (err error) {
		codes, err = s.auth.RegenerateRecoveryCodes(r.Context(), p.User.ID, in.Password)
		return err
	}) {
		s.auditBy(r, p.User, auth.ActRecoveryRenewed, "")
		writeJSON(w, http.StatusOK, recoveryCodes{RecoveryCodes: codes})
	}
}

// ---- Sessions ----

type sessionView struct {
	auth.SessionInfo
	Device  activity.Device `json:"device"`
	Current bool            `json:"current"`
}

func (s *server) sessionsOf(w http.ResponseWriter, r *http.Request, userID, current int64) {
	list, err := s.auth.ListSessions(r.Context(), userID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	out := make([]sessionView, 0, len(list))
	for _, x := range list {
		out = append(out, sessionView{SessionInfo: x, Device: activity.ParseDevice(x.UserAgent), Current: x.ID == current})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleMySessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	s.sessionsOf(w, r, p.User.ID, p.SessionID)
}

func (s *server) handleDeleteMySession(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.auth.DeleteUserSession(r.Context(), p.User.ID, id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, p.User, auth.ActSessionRevoked, fmt.Sprintf("session %d", id))
	w.WriteHeader(http.StatusNoContent)
}

type revoked struct {
	Revoked int64 `json:"revoked"`
}

func (s *server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	n, err := s.auth.DeleteSessions(r.Context(), p.User.ID, p.SessionID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, p.User, auth.ActSessionsRevoked, fmt.Sprintf("%d other sessions", n))
	writeJSON(w, http.StatusOK, revoked{Revoked: n})
}

// ---- Logs ----

type logView struct {
	auth.LogEntry
	Device activity.Device `json:"device"`
}

func logViews(list []auth.LogEntry) []logView {
	out := make([]logView, 0, len(list))
	for _, e := range list {
		out = append(out, logView{LogEntry: e, Device: activity.ParseDevice(e.UserAgent)})
	}
	return out
}

func (s *server) signIns(w http.ResponseWriter, r *http.Request, q auth.LogQuery) {
	q.Before, q.Limit = queryInt64(r, "before"), queryInt(r, "limit")
	if a := strings.TrimSpace(r.URL.Query().Get("action")); a != "" {
		q.Actions = strings.Split(a, ",")
	}
	q.Failed = queryBool(r, "failed")
	list, err := s.auth.ListLog(r.Context(), q)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, logViews(list))
}

func (s *server) handleMySignIns(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	s.signIns(w, r, auth.LogQuery{UserID: p.User.ID})
}

func (s *server) handleSecurityLog(w http.ResponseWriter, r *http.Request) {
	s.signIns(w, r, auth.LogQuery{UserID: queryInt64(r, "user_id"), ClientIP: strings.TrimSpace(r.URL.Query().Get("ip"))})
}

func (s *server) streamLog(w http.ResponseWriter, r *http.Request, userID int64) {
	if s.activity == nil {
		notConfigured(w, "the streaming log")
		return
	}
	list, err := s.activity.List(r.Context(), activity.Query{UserID: userID, Before: queryInt64(r, "before"), Limit: queryInt(r, "limit")})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleMyStreams(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	s.streamLog(w, r, p.User.ID)
}

func (s *server) handleSecurityStreams(w http.ResponseWriter, r *http.Request) {
	s.streamLog(w, r, queryInt64(r, "user_id"))
}

func (s *server) devices(w http.ResponseWriter, r *http.Request, userID int64) {
	if s.activity == nil {
		notConfigured(w, "the streaming log")
		return
	}
	days := queryInt(r, "days")
	if days <= 0 || days > 90 {
		days = 30
	}
	list, err := s.activity.Devices(r.Context(), userID, s.now().Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleMyDevices(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	s.devices(w, r, p.User.ID)
}

// ---- Admin: one user ----

func (s *server) pathUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return auth.User{}, false
	}
	u, err := s.auth.GetUser(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return u, false
	}
	return u, true
}

func (s *server) handleUserSecurity(w http.ResponseWriter, r *http.Request) {
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	st, err := s.securityStatusOf(r, u)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) handleUserSessions(w http.ResponseWriter, r *http.Request) {
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	s.sessionsOf(w, r, u.ID, p.SessionID)
}

func (s *server) handleRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	// An admin signing themselves out everywhere keeps this session.
	keep := int64(0)
	if p, _ := principalFrom(r.Context()); p.User.ID == u.ID {
		keep = p.SessionID
	}
	n, err := s.auth.DeleteSessions(r.Context(), u.ID, keep)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, u, auth.ActSessionsRevoked, fmt.Sprintf("%d sessions", n))
	writeJSON(w, http.StatusOK, revoked{Revoked: n})
}

func (s *server) handleResetUserTwoFactor(w http.ResponseWriter, r *http.Request) {
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	if err := s.auth.ResetTOTP(r.Context(), u.ID); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auditBy(r, u, auth.ActTwoFactorReset, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleUserDevices(w http.ResponseWriter, r *http.Request) {
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	s.devices(w, r, u.ID)
}

// ---- Admin: blocks and settings ----

func (s *server) handleListBlocks(w http.ResponseWriter, r *http.Request) {
	list, err := s.auth.ListBlocks(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleUnblock(w http.ResponseWriter, r *http.Request) {
	a, err := netip.ParseAddr(chi.URLParam(r, "ip"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "not an IP address")
		return
	}
	ip := a.Unmap().String()
	if err := s.auth.Unblock(r.Context(), ip); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.loginLimit.Reset("ip:" + ip)
	p, _ := principalFrom(r.Context())
	s.audit(r, auth.LogEntry{UserID: &p.User.ID, Username: p.User.Username, Action: auth.ActUnblocked, OK: true, Detail: ip})
	w.WriteHeader(http.StatusNoContent)
}

// SecuritySettings are the server-wide sign-in settings.
type SecuritySettings struct {
	RequireAdmin2FA bool `json:"require_admin_2fa"`
	// Read-only facts shown beside the settings.
	SecretKey      bool     `json:"secret_key"`
	TrustedProxies []string `json:"trusted_proxies"`
	SharingPlaces  int      `json:"sharing_places"`
	BlockMinutes   []int    `json:"block_minutes"`
}

func (s *server) securitySettings(r *http.Request) SecuritySettings {
	st := SecuritySettings{RequireAdmin2FA: s.auth.RequireAdmin2FA(r.Context()), SecretKey: s.auth.Box.HasKey(),
		SharingPlaces: activity.SharingPlaces, TrustedProxies: []string{}}
	for _, p := range s.trustedProxies {
		st.TrustedProxies = append(st.TrustedProxies, p.String())
	}
	for i := 1; i <= 3; i++ {
		st.BlockMinutes = append(st.BlockMinutes, int(auth.BlockFor(i).Minutes()))
	}
	return st
}

func (s *server) handleGetSecuritySettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.securitySettings(r))
}

type securitySettingsInput struct {
	RequireAdmin2FA *bool `json:"require_admin_2fa"`
}

func (s *server) handleUpdateSecuritySettings(w http.ResponseWriter, r *http.Request) {
	var in securitySettingsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	p, _ := principalFrom(r.Context())
	if in.RequireAdmin2FA != nil {
		if err := s.auth.SetRequireAdmin2FA(r.Context(), p.User, *in.RequireAdmin2FA); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		s.audit(r, auth.LogEntry{UserID: &p.User.ID, Username: p.User.Username, Action: auth.ActSettingChanged, OK: true,
			Detail: fmt.Sprintf("require 2FA for admins: %v", *in.RequireAdmin2FA)})
	}
	writeJSON(w, http.StatusOK, s.securitySettings(r))
}

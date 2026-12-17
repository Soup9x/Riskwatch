package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Soup9x/Riskwatch/internal/auth"
)

// TV pairing (see auth.Pairings): the TV starts a pairing and shows the
// code, its owner approves the code on the website, and the TV's next poll
// receives an API key named "TV: <device name>".

type pairStartInput struct {
	Name string `json:"name"`
}

// PairStart is what a TV shows while it waits.
type PairStart struct {
	Code        string    `json:"code"`
	DeviceToken string    `json:"device_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	Interval    int       `json:"interval"`
	// PairURL opens the approval page with the code filled in (for a QR).
	PairURL string `json:"pair_url"`
}

type pairPollInput struct {
	DeviceToken string `json:"device_token"`
}

// PairPoll answers a TV's poll.
type PairPoll struct {
	Status string     `json:"status"` // pending | approved
	APIKey string     `json:"api_key,omitempty"`
	User   *auth.User `json:"user,omitempty"`
}

type pairApproveInput struct {
	Code string `json:"code"`
}

// PairApproved names the TV that was just approved.
type PairApproved struct {
	DeviceName string `json:"device_name"`
}

func (s *server) handlePairStart(w http.ResponseWriter, r *http.Request) {
	ipKey := s.clientIP(r)
	if blocked, wait := s.pairStarts.Blocked(ipKey); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many pairing codes from this address; try again later")
		return
	}
	var in pairStartInput
	if !decodeJSON(w, r, &in) {
		return
	}
	s.pairStarts.Fail(ipKey)
	x, device, err := s.pairings.Start(in.Name)
	if errors.Is(err, auth.ErrPairingFull) {
		writeError(w, http.StatusServiceUnavailable, "busy", err.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, PairStart{
		Code: auth.DisplayCode(x.Code), DeviceToken: device, ExpiresAt: x.ExpiresAt.UTC(),
		Interval: int(auth.PairingPoll / time.Second), PairURL: s.publicBase(r) + "/pair?code=" + x.Code,
	})
}

func (s *server) handlePairPoll(w http.ResponseWriter, r *http.Request) {
	var in pairPollInput
	if !decodeJSON(w, r, &in) {
		return
	}
	ipKey := "ip:" + s.clientIP(r)
	if blocked, wait := s.tokenLimit.Blocked(ipKey); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many invalid requests")
		return
	}
	x, status := s.pairings.Poll(in.DeviceToken)
	switch status {
	case auth.PollPending:
		writeJSON(w, http.StatusAccepted, PairPoll{Status: "pending"})
		return
	case auth.PollUnknown:
		s.tokenLimit.Fail(ipKey)
		writeError(w, http.StatusNotFound, "expired", "this pairing code expired; show a new one")
		return
	}
	u, err := s.auth.GetUser(r.Context(), x.UserID)
	if err != nil || !u.Enabled {
		writeError(w, http.StatusNotFound, "expired", "the account that approved this TV is no longer available")
		return
	}
	key, k, err := s.auth.CreateAPIKey(r.Context(), u.ID, "TV: "+x.DeviceName)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.audit(r, auth.LogEntry{UserID: &u.ID, Username: u.Username, Action: auth.ActTVPaired, OK: true, Detail: k.Name})
	writeJSON(w, http.StatusOK, PairPoll{Status: "approved", APIKey: key, User: &u})
}

func (s *server) handlePairApprove(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	userKey := strconv.FormatInt(p.User.ID, 10)
	if blocked, wait := s.pairCodes.Blocked(userKey); blocked {
		tooMany(w, wait)
		return
	}
	var in pairApproveInput
	if !decodeJSON(w, r, &in) {
		return
	}
	x, err := s.pairings.Approve(in.Code, p.User.ID)
	if err != nil {
		if s.pairCodes.Fail(userKey) {
			_, wait := s.pairCodes.Blocked(userKey)
			tooMany(w, wait)
			return
		}
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, PairApproved{DeviceName: x.DeviceName})
}

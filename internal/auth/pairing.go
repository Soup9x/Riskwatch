package auth

import (
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"
)

// TV pairing: a TV app has no keyboard worth typing a password (or a 2FA
// code) with, so it asks for a short code, shows it on screen, and polls
// with a secret device token while its owner approves the code on the
// website, where they are already signed in. Approval hands the TV an API
// key named after it, so it shows up (and is revoked) like any other key.
//
// Pairings live in memory: a restart only means pairing again.

const (
	// PairingTTL is how long a code can be approved.
	PairingTTL = 10 * time.Minute
	// PairingPoll is how often a TV should ask whether it was approved.
	PairingPoll = 3 * time.Second
	// maxPairings bounds pending pairings across all clients.
	maxPairings = 1000
	// pairCodeLen characters, shown as two groups of four.
	pairCodeLen = 8
)

// pairAlphabet has no vowels (no words), no 0/O or 1/I/L.
const pairAlphabet = "BCDFGHJKMNPQRSTVWXZ23456789"

// Pairing errors.
var (
	ErrPairingUnknown = errors.New("no TV is waiting for that code; check the code on the TV, or start again there")
	ErrPairingFull    = errors.New("too many TVs are pairing right now; try again in a few minutes")
)

// Pairing is one TV waiting for approval.
type Pairing struct {
	Code       string // normalised, without the dash
	DeviceName string
	ExpiresAt  time.Time
	UserID     int64 // set once approved
	deviceHash string
}

// DisplayCode formats a code as XXXX-XXXX.
func DisplayCode(code string) string {
	if len(code) != pairCodeLen {
		return code
	}
	return code[:4] + "-" + code[4:]
}

// NormalizePairCode upper-cases a typed code and drops spaces and dashes.
func NormalizePairCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if strings.ContainsRune(pairAlphabet, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Pairings holds pending TV pairings.
type Pairings struct {
	mu       sync.Mutex
	now      func() time.Time
	byCode   map[string]*Pairing
	byDevice map[string]*Pairing
}

// NewPairings returns an empty set.
func NewPairings(now func() time.Time) *Pairings {
	if now == nil {
		now = time.Now
	}
	return &Pairings{now: now, byCode: map[string]*Pairing{}, byDevice: map[string]*Pairing{}}
}

func (p *Pairings) sweep(now time.Time) {
	for code, x := range p.byCode {
		if !now.Before(x.ExpiresAt) {
			delete(p.byCode, code)
			delete(p.byDevice, x.deviceHash)
		}
	}
}

func randomCode() (string, error) {
	raw := make([]byte, pairCodeLen)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	b := make([]byte, pairCodeLen)
	for i, c := range raw {
		// 256 % 27 bias is negligible for a 10-minute, signed-in-only code.
		b[i] = pairAlphabet[int(c)%len(pairAlphabet)]
	}
	return string(b), nil
}

// Start registers a TV and returns its code and the secret device token it
// polls with.
func (p *Pairings) Start(deviceName string) (Pairing, string, error) {
	name := clip(deviceName, 60)
	if name == "" {
		name = "TV"
	}
	device, err := randomToken(24)
	if err != nil {
		return Pairing{}, "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.sweep(now)
	if len(p.byCode) >= maxPairings {
		return Pairing{}, "", ErrPairingFull
	}
	var code string
	for {
		if code, err = randomCode(); err != nil {
			return Pairing{}, "", err
		}
		if p.byCode[code] == nil {
			break
		}
	}
	x := &Pairing{Code: code, DeviceName: name, ExpiresAt: now.Add(PairingTTL), deviceHash: digest(device)}
	p.byCode[code] = x
	p.byDevice[x.deviceHash] = x
	return *x, device, nil
}

// Approve marks the TV showing code as paired to userID and returns it.
func (p *Pairings) Approve(code string, userID int64) (Pairing, error) {
	code = NormalizePairCode(code)
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.byCode[code]
	if x == nil || !p.now().Before(x.ExpiresAt) || (x.UserID != 0 && x.UserID != userID) {
		return Pairing{}, ErrPairingUnknown
	}
	x.UserID = userID
	return *x, nil
}

// PollStatus is what a TV learns when it polls.
type PollStatus int

// Poll results.
const (
	PollUnknown  PollStatus = iota // bad or expired device token
	PollPending                    // not approved yet
	PollApproved                   // approved: the pairing is removed
)

// Poll reports whether the TV with this device token was approved. An
// approved pairing is handed out once and removed.
func (p *Pairings) Poll(device string) (Pairing, PollStatus) {
	h := digest(device)
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.byDevice[h]
	if x == nil || !p.now().Before(x.ExpiresAt) {
		return Pairing{}, PollUnknown
	}
	if x.UserID == 0 {
		return *x, PollPending
	}
	delete(p.byDevice, h)
	delete(p.byCode, x.Code)
	return *x, PollApproved
}

package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPairings(t *testing.T) {
	now := time.Date(2026, 12, 17, 5, 0, 0, 0, time.UTC)
	p := NewPairings(func() time.Time { return now })

	x, device, err := p.Start("  Living room Roku  ")
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Code) != pairCodeLen || x.DeviceName != "Living room Roku" || device == "" {
		t.Fatalf("start = %+v %q", x, device)
	}
	for _, c := range x.Code {
		if !strings.ContainsRune(pairAlphabet, c) {
			t.Fatalf("code %q has %q", x.Code, c)
		}
	}
	if _, st := p.Poll(device); st != PollPending {
		t.Fatalf("poll before approval = %v", st)
	}
	if _, st := p.Poll("nope"); st != PollUnknown {
		t.Fatalf("bad token = %v", st)
	}
	if _, err := p.Approve("ZZZZ-ZZZZ", 1); !errors.Is(err, ErrPairingUnknown) {
		t.Fatalf("wrong code = %v", err)
	}
	// Typed with a dash, spaces and lower case.
	typed := strings.ToLower(DisplayCode(x.Code)[:5] + " " + DisplayCode(x.Code)[5:])
	if got, err := p.Approve(typed, 7); err != nil || got.UserID != 7 {
		t.Fatalf("approve = %+v %v", got, err)
	}
	if _, err := p.Approve(x.Code, 8); !errors.Is(err, ErrPairingUnknown) {
		t.Fatalf("another user approving = %v", err)
	}
	got, st := p.Poll(device)
	if st != PollApproved || got.UserID != 7 {
		t.Fatalf("poll = %+v %v", got, st)
	}
	if _, st := p.Poll(device); st != PollUnknown {
		t.Fatalf("second poll = %v", st)
	}

	// Codes expire.
	_, device, _ = p.Start("")
	now = now.Add(PairingTTL)
	if _, st := p.Poll(device); st != PollUnknown {
		t.Fatalf("expired poll = %v", st)
	}
}

func TestNormalizePairCode(t *testing.T) {
	for in, want := range map[string]string{
		"bcdf-gh23":   "BCDFGH23",
		"bc df gh 23": "BCDFGH23",
		"AEIO-U01L":   "", // letters never used in codes are dropped
	} {
		if got := NormalizePairCode(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

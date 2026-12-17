package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/secrets"
)

func TestTOTPVectors(t *testing.T) {
	// RFC 6238 appendix B (SHA1), last six digits.
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for _, tt := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {2000000000, "279037"}} {
		got, err := totpCode(secret, totpStep(time.Unix(tt.unix, 0)))
		if err != nil || got != tt.want {
			t.Errorf("code at %d = %q, %v; want %q", tt.unix, got, err, tt.want)
		}
	}
}

func TestMatchTOTP(t *testing.T) {
	secret, _ := newTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	cur, _ := totpCode(secret, totpStep(now))
	prev, _ := totpCode(secret, totpStep(now)-1)
	old, _ := totpCode(secret, totpStep(now)-3)
	for _, tt := range []struct {
		name  string
		code  string
		after int64
		ok    bool
	}{
		{"current", cur, 0, true},
		{"spaced", cur[:3] + " " + cur[3:], 0, true},
		{"previous step", prev, 0, true},
		{"too old", old, 0, false},
		{"already used", cur, totpStep(now), false},
		{"garbage", "12ab56", 0, false},
	} {
		if _, ok := matchTOTP(secret, tt.code, now, tt.after); ok != tt.ok {
			t.Errorf("%s: ok = %v", tt.name, ok)
		}
	}
	if u := otpauthURL("Riskwatch", "nolan", secret); !strings.HasPrefix(u, "otpauth://totp/Riskwatch:nolan?") || !strings.Contains(u, "secret="+secret) {
		t.Errorf("url = %s", u)
	}
}

func TestTwoFactorFlow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	st := newStore(t, func() time.Time { return now })
	u, err := st.CreateUser(ctx, UserInput{Username: ptr("nolan"), Password: ptr("longenough")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginTOTP(ctx, u, "longenough"); !errors.Is(err, ErrNoSecretKey) {
		t.Fatalf("no key: %v", err)
	}
	st.Box, _ = secrets.New("test key")
	if _, err := st.BeginTOTP(ctx, u, "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	setup, err := st.BeginTOTP(ctx, u, "longenough")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnableTOTP(ctx, u.ID, "000000"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("bad code: %v", err)
	}
	code, _ := totpCode(setup.Secret, totpStep(now))
	codes, err := st.EnableTOTP(ctx, u.ID, code)
	if err != nil || len(codes) != 10 {
		t.Fatalf("enable: %v %v", codes, err)
	}
	if u, _ = st.GetUser(ctx, u.ID); !u.TwoFactor {
		t.Fatal("user not flagged")
	}
	// The code that enabled it can't sign in again; the next one can, once.
	if _, err := st.VerifySecondFactor(ctx, u.ID, code); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("reused code: %v", err)
	}
	now = now.Add(30 * time.Second)
	next, _ := totpCode(setup.Secret, totpStep(now))
	if rec, err := st.VerifySecondFactor(ctx, u.ID, next); err != nil || rec {
		t.Fatalf("next code: %v %v", rec, err)
	}
	if _, err := st.VerifySecondFactor(ctx, u.ID, next); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("replay: %v", err)
	}
	// Recovery codes work once, in any case and with or without the dash.
	if rec, err := st.VerifySecondFactor(ctx, u.ID, strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))); err != nil || !rec {
		t.Fatalf("recovery: %v %v", rec, err)
	}
	if _, err := st.VerifySecondFactor(ctx, u.ID, codes[0]); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("recovery reuse: %v", err)
	}
	if tf, _ := st.TwoFactorStatus(ctx, u.ID); !tf.Enabled || tf.RecoveryCodes != 9 {
		t.Fatalf("status = %+v", tf)
	}
	// Admins can only require 2FA once they have it.
	if err := st.SetRequireAdmin2FA(ctx, User{}, true); err == nil {
		t.Fatal("required 2FA without having it")
	}
	if err := st.SetRequireAdmin2FA(ctx, u, true); err != nil || !st.RequireAdmin2FA(ctx) {
		t.Fatalf("require: %v", err)
	}
	if err := st.DisableTOTP(ctx, u.ID, "longenough"); err != nil {
		t.Fatal(err)
	}
	if tf, _ := st.TwoFactorStatus(ctx, u.ID); tf.Enabled || tf.RecoveryCodes != 0 {
		t.Fatalf("after disable %+v", tf)
	}
}

func TestChallenges(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	st := newStore(t, func() time.Time { return now })
	tok, _, err := st.NewChallenge(7)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := st.ChallengeUser(tok); err != nil || id != 7 {
		t.Fatalf("challenge: %d %v", id, err)
	}
	for i := range challengeTries {
		if gone := st.FailChallenge(tok); gone != (i == challengeTries-1) {
			t.Fatalf("try %d gone=%v", i, gone)
		}
	}
	if _, err := st.ChallengeUser(tok); !errors.Is(err, ErrChallengeGone) {
		t.Fatal("challenge survived 5 wrong codes")
	}
	tok, _, _ = st.NewChallenge(7)
	now = now.Add(ChallengeTTL + time.Second)
	if _, err := st.ChallengeUser(tok); !errors.Is(err, ErrChallengeGone) {
		t.Fatal("challenge outlived its TTL")
	}
}

func TestStrikesAndLog(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	st := newStore(t, func() time.Time { return now })
	for i, want := range []time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour, 24 * time.Hour} {
		b, err := st.Strike(ctx, "203.0.113.9", "nolan")
		if err != nil || b.Strikes != i+1 || b.BlockedUntil.Sub(now) != want {
			t.Fatalf("strike %d: %+v %v", i+1, b, err)
		}
	}
	if blocked, _ := st.IPBlocked(ctx, "203.0.113.9"); !blocked {
		t.Fatal("not blocked")
	}
	// A week without strikes starts over.
	now = now.Add(8 * 24 * time.Hour)
	if b, _ := st.Strike(ctx, "203.0.113.9", "nolan"); b.Strikes != 1 {
		t.Fatalf("strikes after a week = %d", b.Strikes)
	}
	if list, _ := st.ListBlocks(ctx); len(list) != 1 || !list[0].Active {
		t.Fatalf("blocks = %+v", list)
	}
	if err := st.Unblock(ctx, "203.0.113.9"); err != nil {
		t.Fatal(err)
	}
	if blocked, _ := st.IPBlocked(ctx, "203.0.113.9"); blocked {
		t.Fatal("still blocked")
	}

	u, _ := st.CreateUser(ctx, UserInput{Username: ptr("nolan"), Password: ptr("longenough")})
	_ = st.Log(ctx, LogEntry{UserID: &u.ID, Username: "Nolan", Action: ActLogin, OK: true, ClientIP: "198.51.100.1", UserAgent: "Firefox/140"})
	_ = st.Log(ctx, LogEntry{Username: "ghost", Action: ActLoginFailed, ClientIP: "203.0.113.9"})
	if !st.KnownIP(ctx, u.ID, "198.51.100.1", now.Add(-time.Hour)) || st.KnownIP(ctx, u.ID, "203.0.113.9", now.Add(-time.Hour)) {
		t.Fatal("KnownIP")
	}
	all, _ := st.ListLog(ctx, LogQuery{})
	failed, _ := st.ListLog(ctx, LogQuery{Failed: true})
	mine, _ := st.ListLog(ctx, LogQuery{UserID: u.ID})
	if len(all) != 2 || len(failed) != 1 || failed[0].UserID != nil || len(mine) != 1 || mine[0].Username != "nolan" {
		t.Fatalf("log: all=%d failed=%+v mine=%+v", len(all), failed, mine)
	}
	now = now.Add(LogRetention + time.Hour)
	if err := st.PurgeLog(ctx); err != nil {
		t.Fatal(err)
	}
	if all, _ = st.ListLog(ctx, LogQuery{}); len(all) != 0 {
		t.Fatalf("not purged: %d", len(all))
	}
}

package auth

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
)

func newStore(t *testing.T, now func() time.Time) *Store {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	st := NewStore(conn, now)
	st.Iterations = 1000
	return st
}

func ptr[T any](v T) *T { return &v }

func TestPasswordHash(t *testing.T) {
	h, err := hashPassword("hunter2hunter2", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$1000$") || strings.Contains(h, "hunter2") {
		t.Fatalf("hash = %q", h)
	}
	for _, tt := range []struct {
		pw   string
		want bool
	}{{"hunter2hunter2", true}, {"hunter2hunter3", false}, {"", false}} {
		if ok, err := verifyPassword(tt.pw, h); err != nil || ok != tt.want {
			t.Errorf("verify(%q) = %v, %v", tt.pw, ok, err)
		}
	}
	if _, err := verifyPassword("x", "md5$abc"); err == nil {
		t.Error("unknown scheme accepted")
	}
	h2, _ := hashPassword("hunter2hunter2", 1000)
	if h == h2 {
		t.Error("salt not random")
	}
}

func TestSetupOnlyOnce(t *testing.T) {
	st := newStore(t, nil)
	ctx := context.Background()
	if _, err := st.Setup(ctx, "bad name!", "longenough"); err == nil {
		t.Fatal("invalid username accepted")
	}
	u, err := st.Setup(ctx, "  Nolan ", "longenough")
	if err != nil || u.Username != "nolan" || !u.IsAdmin() {
		t.Fatalf("setup = %+v, %v", u, err)
	}
	if _, err := st.Setup(ctx, "other", "longenough"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second setup err = %v", err)
	}
	if _, err := st.Authenticate(ctx, "NOLAN", "longenough"); err != nil {
		t.Fatalf("login: %v", err)
	}
	for _, c := range [][2]string{{"nolan", "wrong"}, {"ghost", "longenough"}} {
		if _, err := st.Authenticate(ctx, c[0], c[1]); !errors.Is(err, ErrInvalidLogin) {
			t.Errorf("login %v err = %v", c, err)
		}
	}
}

func TestSessionsExpireAndSlide(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	st := newStore(t, func() time.Time { return now })
	ctx := context.Background()
	u, _ := st.Setup(ctx, "admin", "longenough")
	token, _, err := st.CreateSession(ctx, u.ID, "ua", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(SessionTTL - time.Hour)
	if _, _, err := st.SessionUser(ctx, token, ""); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	// Use slid the expiry forward.
	now = now.Add(2 * time.Hour)
	if _, _, err := st.SessionUser(ctx, token, ""); err != nil {
		t.Fatalf("after slide: %v", err)
	}
	now = now.Add(SessionTTL + time.Minute)
	if _, _, err := st.SessionUser(ctx, token, ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired session err = %v", err)
	}
	if err := st.PurgeExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SessionUser(ctx, "nope", ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("unknown token accepted")
	}
}

func TestUserGuardsAndTokens(t *testing.T) {
	st := newStore(t, nil)
	ctx := context.Background()
	admin, _ := st.Setup(ctx, "admin", "longenough")
	if _, err := st.UpdateUser(ctx, admin.ID, UserInput{Role: ptr(RoleViewer)}); err == nil {
		t.Fatal("last admin demoted")
	}
	if err := st.DeleteUser(ctx, admin.ID); err == nil {
		t.Fatal("last admin deleted")
	}
	v, err := st.CreateUser(ctx, UserInput{Username: ptr("kid"), Password: ptr("longenough")})
	if err != nil || v.Role != RoleViewer {
		t.Fatalf("create = %+v %v", v, err)
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: ptr("KID"), Password: ptr("longenough")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate err = %v", err)
	}

	tok, err := st.OutputToken(ctx, v.ID)
	if err != nil || len(tok) != 40 {
		t.Fatalf("token = %q %v", tok, err)
	}
	if u, err := st.OutputUser(ctx, tok); err != nil || u.ID != v.ID {
		t.Fatalf("output user = %+v %v", u, err)
	}
	if u, err := st.XtreamUser(ctx, "Kid", tok); err != nil || u.ID != v.ID {
		t.Fatalf("xtream user = %+v %v", u, err)
	}
	if _, err := st.XtreamUser(ctx, "kid", "longenough"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("login password accepted as Xtream password")
	}
	newTok, _ := st.RotateOutputToken(ctx, v.ID)
	if _, err := st.OutputUser(ctx, tok); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("old token still works")
	}
	if _, err := st.UpdateUser(ctx, v.ID, UserInput{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OutputUser(ctx, newTok); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("disabled user's token works")
	}
	if _, err := st.Authenticate(ctx, "kid", "longenough"); !errors.Is(err, ErrInvalidLogin) {
		t.Fatal("disabled user signed in")
	}
}

func TestAPIKeys(t *testing.T) {
	st := newStore(t, nil)
	ctx := context.Background()
	u, _ := st.Setup(ctx, "admin", "longenough")
	key, k, err := st.CreateAPIKey(ctx, u.ID, "home assistant")
	if err != nil || !strings.HasPrefix(key, APIKeyPrefix) || !strings.HasPrefix(key, k.Prefix) {
		t.Fatalf("key = %q %+v %v", key, k, err)
	}
	if got, err := st.APIKeyUser(ctx, key); err != nil || got.ID != u.ID {
		t.Fatalf("lookup = %+v %v", got, err)
	}
	if _, err := st.APIKeyUser(ctx, key+"x"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("wrong key accepted")
	}
	if err := st.DeleteAPIKey(ctx, u.ID+1, k.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted someone else's key")
	}
	if err := st.DeleteAPIKey(ctx, u.ID, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.APIKeyUser(ctx, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked key works")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := NewLimiter(3, time.Minute, func() time.Time { return now })
	for i := 0; i < 2; i++ {
		if l.Fail("ip:a") {
			t.Fatalf("blocked after %d", i+1)
		}
	}
	if !l.Fail("ip:a") {
		t.Fatal("not blocked after 3")
	}
	if b, wait := l.Blocked("ip:a"); !b || wait != time.Minute {
		t.Fatalf("blocked = %v %v", b, wait)
	}
	if b, _ := l.Blocked("ip:b"); b {
		t.Fatal("other key blocked")
	}
	now = now.Add(time.Minute)
	if b, _ := l.Blocked("ip:a"); b {
		t.Fatal("still blocked after window")
	}
	l.Fail("ip:c")
	l.Reset("ip:c")
	if b, _ := l.Blocked("ip:c"); b {
		t.Fatal("reset ignored")
	}
}

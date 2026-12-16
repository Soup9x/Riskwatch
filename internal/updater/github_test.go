package updater

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
)

// A main branch with a merged PR (two commits inside it) and a direct commit.
const compareJSON = `{"status":"ahead","ahead_by":4,"behind_by":0,"html_url":"https://github.com/x/y/compare/aaa...main",
 "base_commit":{"sha":"aaa","commit":{"committer":{"date":"2026-12-15T19:12:00Z"}}},
 "commits":[
  {"sha":"p1","commit":{"message":"wip","author":{"name":"A"},"committer":{"date":"2026-12-15T20:00:00Z"}},"parents":[{"sha":"aaa"}]},
  {"sha":"p2","commit":{"message":"more","author":{"name":"A"},"committer":{"date":"2026-12-15T20:10:00Z"}},"parents":[{"sha":"p1"}]},
  {"sha":"m1","commit":{"message":"Merge pull request #191 from x/fix\n\nFix half-drawn logos","author":{"name":"A"},"committer":{"date":"2026-12-15T21:00:00Z"}},"author":{"login":"Soup9x"},"parents":[{"sha":"aaa"},{"sha":"p2"}]},
  {"sha":"d1","commit":{"message":"Tweak docs","author":{"name":"B"},"committer":{"date":"2026-12-15T22:26:00Z"}},"parents":[{"sha":"m1"}]}
 ]}`

func ghServer(t *testing.T, status int, body string, hits *[]string) *GitHub {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			*hits = append(*hits, r.URL.Path)
		}
		if status == http.StatusForbidden {
			w.Header().Set("X-RateLimit-Reset", "1797400000")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return &GitHub{Client: srv.Client(), BaseURL: srv.URL}
}

func TestGitHubCheck(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	var hits []string
	rc := ghServer(t, 200, compareJSON, &hits).Check(context.Background(), "x/y", "main", "aaa1234", now)
	if rc.Error != "" || rc.Behind != 2 || rc.Commits != 4 || rc.Latest.SHA != "d1" || rc.CompareURL == "" || rc.Running.Date == nil {
		t.Fatalf("check = %+v", rc)
	}
	if hits[0] != "/repos/x/y/compare/aaa1234...main" {
		t.Fatalf("path %v", hits)
	}
	if c := rc.Changelog; c[0].Title != "Tweak docs" || c[0].URL != "https://github.com/x/y/commit/d1" ||
		c[1].PR != 191 || c[1].Title != "Fix half-drawn logos" || c[1].Author != "Soup9x" {
		t.Fatalf("changelog = %+v", c)
	}

	for _, tc := range []struct {
		status int
		want   string
	}{
		{404, "doesn't know"},
		{403, "rate limit"},
		{500, "HTTP 500"},
	} {
		rc := ghServer(t, tc.status, `{}`, nil).Check(context.Background(), "x/y", "main", "aaa1234", now)
		if !strings.Contains(rc.Error, tc.want) {
			t.Errorf("%d: error %q", tc.status, rc.Error)
		}
	}
	if rc := (&GitHub{}).Check(context.Background(), "x/../y", "main", "aaa1234", now); rc.Error == "" {
		t.Error("bad repo accepted")
	}

	// A build without a commit gets the branch's latest only.
	hits = nil
	rc = ghServer(t, 200, `{"sha":"d1","commit":{"committer":{"date":"2026-12-15T22:26:00Z"}}}`, &hits).Check(context.Background(), "x/y", "main", "", now)
	if rc.Latest.SHA != "d1" || rc.Error == "" || hits[0] != "/repos/x/y/commits/main" {
		t.Fatalf("dev build: %+v %v", rc, hits)
	}
}

func TestServiceChecksAndHistory(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := db.Migrate(ctx, conn, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	var hits []string
	gh := ghServer(t, 200, compareJSON, &hits)
	svc := NewService(Options{DB: conn, GitHub: gh, Repo: "x/y", Commit: "aaa1234", Version: "v1", Now: clock})
	if err := svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.Tick(ctx); err != nil || len(hits) != 1 {
		t.Fatalf("second tick checked again: %d %v", len(hits), err)
	}
	st := svc.Status()
	if !st.UpdateAvailable || st.Repo != "x/y" || st.Branch != "main" || len(st.Changelog) != 2 {
		t.Fatalf("status = %+v", st)
	}

	// A restart of the same build reads the saved check.
	again := NewService(Options{DB: conn, GitHub: gh, Repo: "x/y", Commit: "aaa1234", Now: clock})
	if r := again.Remote(ctx); r == nil || r.Latest.SHA != "d1" {
		t.Fatalf("saved check: %+v", r)
	}
	// Another build ignores it.
	if r := NewService(Options{DB: conn, Commit: "d1"}).Remote(ctx); r != nil {
		t.Fatalf("other build: %+v", r)
	}

	if err := svc.RecordBuild(ctx); err != nil {
		t.Fatal(err)
	}
	_ = svc.RecordBuild(ctx) // same build: no new entry
	now = now.Add(time.Hour)
	if err := NewService(Options{DB: conn, Commit: "d1", Version: "v2", Now: clock}).RecordBuild(ctx); err != nil {
		t.Fatal(err)
	}
	h := svc.History(ctx)
	if len(h) != 2 || h[0].Commit != "d1" || h[1].Commit != "aaa1234" {
		t.Fatalf("history = %+v", h)
	}
}

func TestParseHistory(t *testing.T) {
	got := ParseHistory("2026-12-16T07:00:00Z\tsucceeded\tweb\tadmin\taaa\tbbb\tUpdated\nbad line\n2026-12-16T08:00:00Z\trolled_back\tshell\t\tbbb\tbbb\tnot healthy\n")
	if len(got) != 2 || got[0].Via != "web" || got[1].State != "rolled_back" || got[1].RequestedBy != "" {
		t.Fatalf("%+v", got)
	}
}

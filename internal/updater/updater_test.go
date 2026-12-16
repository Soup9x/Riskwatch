package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newHost makes an updater folder like install.sh does.
func newHost(t *testing.T) (string, *Service) {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"inbox", "state"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, "state/updater.env", "enabled=1\nref=main\nrepo=https://github.com/example/riskwatch.git\nffmpeg=1\ndir=/opt/riskwatch\ninstalled_at=2026-12-16T06:00:00Z\n")
	now := time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC)
	return dir, New(dir, func() time.Time { return now })
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStatusUnavailable(t *testing.T) {
	if st := New("", nil).Status(); st.Available || st.Problem == "" {
		t.Fatalf("no dir: %+v", st)
	}
	if st := New(t.TempDir(), nil).Status(); st.Available || !strings.Contains(st.Problem, "one-time setup") {
		t.Fatalf("no updater: %+v", st)
	}
	dir, svc := newHost(t)
	write(t, dir, "state/updater.env", "enabled=0\n")
	if st := svc.Status(); st.Available || !strings.Contains(st.Problem, "RISKWATCH_UPDATER") {
		t.Fatalf("disabled: %+v", st)
	}
	if _, err := svc.RequestUpdate("admin"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("request when disabled: %v", err)
	}
}

func TestStatusCheckAndChangelog(t *testing.T) {
	dir, svc := newHost(t)
	write(t, dir, "state/check.env", "checked_at=2026-12-16T06:30:00Z\ncurrent=aaa\nremote=bbb\nbehind=2\nlatest_tag=v1.0.0\nnew_tags=v1.1.0 v1.0.1\n")
	write(t, dir, "state/commits.log",
		"c2\x1f1797400000\x1fNolan\x1fMerge pull request #13 from example/branch\x1fMatcher, stutter and Live Events fixes\n\nmore\n\x1e\n"+
			"c1\x1f1797300000\x1fBot\x1fFix typo (#12)\x1f\x1e\n")
	st := svc.Status()
	if !st.Available || st.Host.Ref != "main" || !st.Host.FFmpeg || st.Host.RepoURL != "https://github.com/example/riskwatch" {
		t.Fatalf("host: %+v %+v", st, st.Host)
	}
	if st.Check.Behind != 2 || st.Check.LatestTag != "v1.0.0" || len(st.Check.NewTags) != 2 || st.Check.CheckedAt == nil {
		t.Fatalf("check: %+v", st.Check)
	}
	if len(st.Changelog) != 2 {
		t.Fatalf("changelog: %+v", st.Changelog)
	}
	if c := st.Changelog[0]; c.PR != 13 || c.Title != "Matcher, stutter and Live Events fixes" || c.URL != "https://github.com/example/riskwatch/pull/13" || c.Author != "Nolan" {
		t.Fatalf("merge entry: %+v", c)
	}
	if c := st.Changelog[1]; c.PR != 12 || c.Title != "Fix typo" {
		t.Fatalf("squash entry: %+v", c)
	}
}

func TestParseChangelogDirectCommit(t *testing.T) {
	got := ParseChangelog("abc\x1f1797300000\x1fA\x1fTweak README\x1f\x1e", "https://github.com/x/y")
	if len(got) != 1 || got[0].PR != 0 || got[0].URL != "https://github.com/x/y/commit/abc" {
		t.Fatalf("%+v", got)
	}
	if got := ParseChangelog("abc\x1f1\x1fA\x1fMerge pull request #4 from x/y\x1f\x1e", ""); got[0].Title != "Merge pull request #4 from x/y" || got[0].URL != "" {
		t.Fatalf("no body, no repo: %+v", got)
	}
}

func TestWebURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/Soup9x/Riskwatch.git":          "https://github.com/Soup9x/Riskwatch",
		"https://user:tok@github.com/Soup9x/Riskwatch.git": "https://github.com/Soup9x/Riskwatch",
		"git@github.com:Soup9x/Riskwatch.git":              "https://github.com/Soup9x/Riskwatch",
		"https://gitlab.com/x/y.git":                       "",
		"https://github.com/Soup9x/Riskwatch/../../evil":   "",
	} {
		if got := webURL(in); got != want {
			t.Errorf("webURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRequestUpdate(t *testing.T) {
	dir, svc := newHost(t)
	id, err := svc.RequestUpdate("ad\nmin;rm -rf")
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "inbox", "update"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "id="+id+"\n") || !strings.Contains(string(body), "requested_by=adminrm-rf\n") {
		t.Fatalf("request body: %q", body)
	}
	if r := svc.Status().Update; r == nil || r.State != StateQueued || r.ID != id {
		t.Fatalf("queued: %+v", r)
	}
	if _, err := svc.RequestUpdate("admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second request: %v", err)
	}

	// The updater picks it up and reports progress.
	if err := os.Remove(filepath.Join(dir, "inbox", "update")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "state/status.env", "id="+id+"\nstate=running\nstarted_at=2026-12-16T06:59:00Z\nfrom_commit=aaa\n")
	write(t, dir, "state/phase", "Building image\n")
	r := svc.Status().Update
	if r.State != StateRunning || r.Phase != "Building image" {
		t.Fatalf("running: %+v", r)
	}
	if _, err := svc.RequestUpdate("admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("request while running: %v", err)
	}

	write(t, dir, "state/status.env", "id="+id+"\nstate=rolled_back\nstarted_at=2026-12-16T06:59:00Z\nfinished_at=2026-12-16T07:00:00Z\nmessage=health check failed\nbackup=/data/backups/x.db\n")
	if r := svc.Status().Update; r.State != StateRolledBack || r.Backup == "" || r.FinishedAt == nil {
		t.Fatalf("finished: %+v", r)
	}
	if _, err := svc.RequestUpdate("admin"); err != nil {
		t.Fatalf("request after finish: %v", err)
	}
}

func TestStaleRun(t *testing.T) {
	dir, svc := newHost(t)
	write(t, dir, "state/status.env", "id=x\nstate=running\nstarted_at=2026-12-16T04:00:00Z\n")
	if r := svc.Status().Update; r.State != StateFailed || r.Message == "" {
		t.Fatalf("stale: %+v", r)
	}
}

func TestRequestCheck(t *testing.T) {
	dir, svc := newHost(t)
	if err := svc.RequestCheck("admin"); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestCheck("admin"); err != nil {
		t.Fatal(err)
	}
	if !svc.Status().Check.Pending {
		t.Fatal("check not pending")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "inbox"))
	if len(entries) != 1 {
		t.Fatalf("inbox: %v", entries)
	}
}

func TestLog(t *testing.T) {
	dir, svc := newHost(t)
	if c, err := svc.Log(0); err != nil || c.Text != "" {
		t.Fatalf("no log: %+v %v", c, err)
	}
	write(t, dir, "state/update.log", "\x1b[1;32m==>\x1b[0m Building\nStep 1/3\rStep 2/3\rStep 3/3\n")
	c, err := svc.Log(0)
	if err != nil {
		t.Fatal(err)
	}
	if c.Text != "==> Building\nStep 3/3\n" || c.Next != 51 {
		t.Fatalf("log: %q next %d", c.Text, c.Next)
	}
	if c, _ := svc.Log(c.Next); c.Text != "" || c.Reset {
		t.Fatalf("at end: %+v", c)
	}
	write(t, dir, "state/update.log", "new run\n")
	if c, _ := svc.Log(51); !c.Reset || c.Text != "new run\n" {
		t.Fatalf("reset: %+v", c)
	}
}

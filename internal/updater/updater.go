// Package updater lets admins update Riskwatch from the web UI.
//
// The container cannot rebuild itself, and it is never given the Docker
// socket. Instead deploy/install.sh sets up a small host-side updater
// (deploy/updater.sh, run by systemd) and mounts two folders into the
// container:
//
//	<dir>/inbox  writable by Riskwatch: it drops "update" or "check" request
//	             files here; systemd notices them and runs the updater.
//	<dir>/state  read-only for Riskwatch: the updater writes what it found
//	             and how an update is going (key=value files and a log).
//
// The updater treats a request as a bare signal. It always deploys the branch
// configured on the host through install.sh, so a compromised Riskwatch can at
// most ask for the official code to be rebuilt.
package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors returned by the request methods.
var (
	// ErrUnavailable means no host updater is installed (or the folder is not
	// configured), so requests would never be picked up.
	ErrUnavailable = errors.New("the host updater is not installed")
	// ErrBusy means an update is already queued or running.
	ErrBusy = errors.New("an update is already queued or running")
)

// staleRun is how long a "running" status is believed. The host updater gives
// install.sh 45 minutes; after that the run was killed without a final status.
const staleRun = 90 * time.Minute

// Service reads the updater's state and writes requests for it.
type Service struct {
	dir string
	now func() time.Time

	db                            *sql.DB
	gh                            *GitHub
	repo, branch, commit, version string
	checking                      sync.Mutex

	mu           sync.Mutex
	checkAskedAt time.Time
	remote       *RemoteCheck
}

// New returns a Service for dir (the folder holding inbox/ and state/). An
// empty dir disables updates from the UI.
func New(dir string, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{dir: dir, now: now, repo: DefaultRepo, branch: DefaultBranch}
}

// Host describes the host updater, as install.sh last recorded it.
type Host struct {
	Ref         string     `json:"ref"`
	RepoURL     string     `json:"repo_url,omitempty"`
	FFmpeg      bool       `json:"ffmpeg"`
	Dir         string     `json:"dir"`
	InstalledAt *time.Time `json:"installed_at,omitempty"`
}

// Check is the result of the last look for new code.
type Check struct {
	CheckedAt     *time.Time `json:"checked_at,omitempty"`
	CurrentCommit string     `json:"current_commit"`
	RemoteCommit  string     `json:"remote_commit"`
	Behind        int        `json:"behind"`
	LatestTag     string     `json:"latest_tag,omitempty"`
	NewTags       []string   `json:"new_tags"`
	Error         string     `json:"error,omitempty"`
	Pending       bool       `json:"pending"`
}

// Change is one entry of the changelog: a merged pull request or a commit
// pushed straight to the branch.
type Change struct {
	SHA    string    `json:"sha"`
	PR     int       `json:"pr,omitempty"`
	Title  string    `json:"title"`
	Author string    `json:"author"`
	Date   time.Time `json:"date"`
	URL    string    `json:"url,omitempty"`
}

// Run states.
const (
	StateQueued     = "queued"
	StateRunning    = "running"
	StateSucceeded  = "succeeded"
	StateFailed     = "failed"
	StateRolledBack = "rolled_back"
)

// Run is the current or last update.
type Run struct {
	ID          string     `json:"id"`
	State       string     `json:"state"`
	Phase       string     `json:"phase,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	FromCommit  string     `json:"from_commit,omitempty"`
	ToCommit    string     `json:"to_commit,omitempty"`
	Backup      string     `json:"backup,omitempty"`
	Message     string     `json:"message,omitempty"`
}

// Status is everything the Updates page shows.
type Status struct {
	// Repo ("owner/name"), Branch and RepoURL are what this server follows.
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	RepoURL string `json:"repo_url,omitempty"`
	// Remote is the last check against GitHub, made by Riskwatch itself
	// (works without the host updater).
	Remote *RemoteCheck `json:"remote,omitempty"`
	// UpdateAvailable is true when GitHub or the host updater saw newer
	// commits on the branch.
	UpdateAvailable bool `json:"update_available"`
	// Available is true when a host updater is installed and reachable, so
	// an update can be started from here.
	Available bool `json:"available"`
	// Problem explains why it is not.
	Problem   string   `json:"problem,omitempty"`
	Host      *Host    `json:"host,omitempty"`
	Check     *Check   `json:"check,omitempty"`
	Changelog []Change `json:"changelog"`
	Update    *Run     `json:"update,omitempty"`
}

func (s *Service) inbox() string         { return filepath.Join(s.dir, "inbox") }
func (s *Service) state(n string) string { return filepath.Join(s.dir, "state", n) }

// Status reads the last GitHub check and the host updater's files.
func (s *Service) Status() Status {
	st := s.hostStatus()
	st.Repo, st.Branch = s.Source()
	if repoRe.MatchString(st.Repo) {
		st.RepoURL = "https://github.com/" + st.Repo
	}
	st.Remote = s.Remote(context.Background())
	if r := st.Remote; r != nil && r.Error == "" {
		st.Changelog = r.Changelog
		st.UpdateAvailable = r.Behind > 0
	}
	if st.Check != nil && st.Check.Behind > 0 {
		st.UpdateAvailable = true
	}
	return st
}

// hostStatus reads the host updater's files.
func (s *Service) hostStatus() Status {
	st := Status{Changelog: []Change{}}
	if s.dir == "" {
		st.Problem = "This server wasn't started by install.sh with the update folder (RISKWATCH_UPDATE_DIR), so it can't install updates itself. Checking for updates still works."
		return st
	}
	hostEnv, err := readEnv(s.state("updater.env"))
	if err != nil {
		st.Problem = "The one-time setup on the server hasn't been done yet, so updates can't be installed from here. Checking for updates works already."
		return st
	}
	if hostEnv["enabled"] == "0" {
		st.Problem = "Updates from the web UI are turned off on this server (RISKWATCH_UPDATER=0). Re-run install.sh with RISKWATCH_UPDATER=1 to turn them on."
		return st
	}
	if !s.inboxWritable() {
		st.Problem = "Riskwatch can't write to the update folder. Running the install script again on the server fixes its permissions."
		return st
	}
	st.Available = true
	st.Host = &Host{Ref: hostEnv["ref"], RepoURL: webURL(hostEnv["repo"]), FFmpeg: hostEnv["ffmpeg"] == "1",
		Dir: hostEnv["dir"], InstalledAt: parseTime(hostEnv["installed_at"])}

	chk := &Check{NewTags: []string{}}
	if c, err := readEnv(s.state("check.env")); err == nil {
		chk.CheckedAt = parseTime(c["checked_at"])
		chk.CurrentCommit = c["current"]
		chk.RemoteCommit = c["remote"]
		chk.Behind, _ = strconv.Atoi(c["behind"])
		chk.LatestTag = c["latest_tag"]
		chk.NewTags = strings.Fields(c["new_tags"])
		chk.Error = c["error"]
		if chk.Behind > 0 {
			st.Changelog = s.changelog(st.Host.RepoURL)
		}
	}
	chk.Pending = exists(filepath.Join(s.inbox(), "check"))
	if chk.Pending {
		s.mu.Lock()
		asked := s.checkAskedAt
		s.mu.Unlock()
		// A request nobody picked up in 10 minutes means the path unit is
		// not running.
		if !asked.IsZero() && s.now().Sub(asked) > 10*time.Minute {
			chk.Error = "The host updater has not picked up the check request. Is riskwatch-updater.path running? (systemctl status riskwatch-updater.path)"
		}
	}
	st.Check = chk
	st.Update = s.run()
	return st
}

// run reads the update status, with a queued request taking precedence.
func (s *Service) run() *Run {
	if p := filepath.Join(s.inbox(), "update"); exists(p) {
		req, _ := readEnv(p)
		return &Run{ID: req["id"], State: StateQueued, RequestedBy: req["requested_by"], Phase: "Waiting for the host updater"}
	}
	r, err := readEnv(s.state("status.env"))
	if err != nil {
		return nil
	}
	run := &Run{ID: r["id"], State: r["state"], RequestedBy: r["requested_by"], StartedAt: parseTime(r["started_at"]),
		FinishedAt: parseTime(r["finished_at"]), FromCommit: r["from_commit"], ToCommit: r["to_commit"],
		Backup: r["backup"], Message: r["message"]}
	if run.State == StateRunning {
		if p, err := readSmall(s.state("phase"), 512); err == nil {
			run.Phase = strings.TrimSpace(firstLine(p))
		}
		if run.StartedAt != nil && s.now().Sub(*run.StartedAt) > staleRun {
			run.State = StateFailed
			run.Message = "The update stopped without reporting a result. See the log, and `journalctl -u riskwatch-updater` on the server."
		}
	}
	return run
}

// busy reports whether an update is queued or running.
func (s *Service) busy() bool {
	r := s.run()
	return r != nil && (r.State == StateQueued || r.State == StateRunning)
}

// RequestUpdate queues an update and returns its id.
func (s *Service) RequestUpdate(requestedBy string) (string, error) {
	if !s.Status().Available {
		return "", ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy() {
		return "", ErrBusy
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	body := fmt.Sprintf("id=%s\nrequested_by=%s\nrequested_at=%s\n", id, cleanName(requestedBy), s.now().UTC().Format(time.RFC3339))
	if err := writeAtomic(s.inbox(), "update", body); err != nil {
		return "", fmt.Errorf("queue update: %w", err)
	}
	return id, nil
}

// RequestCheck asks the updater to look for new code now.
func (s *Service) RequestCheck(requestedBy string) error {
	if !s.Status().Available {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if exists(filepath.Join(s.inbox(), "check")) {
		return nil
	}
	body := fmt.Sprintf("requested_by=%s\n", cleanName(requestedBy))
	if err := writeAtomic(s.inbox(), "check", body); err != nil {
		return fmt.Errorf("queue check: %w", err)
	}
	s.checkAskedAt = s.now()
	return nil
}

// LogChunk is part of the update log.
type LogChunk struct {
	// Text is the log from Offset on, with terminal colour codes removed.
	Text string `json:"text"`
	// Offset is where Text starts; Next is where the following call starts.
	Offset int64 `json:"offset"`
	Next   int64 `json:"next"`
	// Reset is true when the log was replaced by a newer run (the caller's
	// offset was past its end), so the caller should drop what it has.
	Reset bool `json:"reset"`
}

// maxLogChunk bounds one Log call.
const maxLogChunk = 64 << 10

// Log returns the update log from offset on.
func (s *Service) Log(offset int64) (LogChunk, error) {
	if s.dir == "" {
		return LogChunk{}, ErrUnavailable
	}
	f, err := os.Open(s.state("update.log"))
	if errors.Is(err, os.ErrNotExist) {
		return LogChunk{Offset: 0, Next: 0, Reset: offset > 0}, nil
	}
	if err != nil {
		return LogChunk{}, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return LogChunk{}, err
	}
	out := LogChunk{Offset: offset}
	if offset < 0 || offset > fi.Size() {
		out.Offset, out.Reset = 0, true
	}
	buf := make([]byte, maxLogChunk)
	n, err := f.ReadAt(buf, out.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return LogChunk{}, err
	}
	buf = buf[:n]
	// Stop after the last full line so a line is never split between calls,
	// unless a single line fills the whole chunk.
	if i := bytes.LastIndexByte(buf, '\n'); i >= 0 && n == maxLogChunk {
		buf = buf[:i+1]
	}
	out.Next = out.Offset + int64(len(buf))
	out.Text = CleanLog(string(buf))
	return out, nil
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// CleanLog removes terminal colour codes and carriage-return progress lines.
func CleanLog(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	if !strings.Contains(s, "\r") {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			l = l[j+1:]
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

// changelog reads commits.log: one record per first-parent commit, fields
// separated by 0x1f and records by 0x1e (git log --format).
func (s *Service) changelog(repoURL string) []Change {
	data, err := readSmall(s.state("commits.log"), 4<<20)
	if err != nil {
		return []Change{}
	}
	return ParseChangelog(data, repoURL)
}

var (
	mergePRRe  = regexp.MustCompile(`^Merge pull request #(\d+) from \S+`)
	squashPRRe = regexp.MustCompile(`^(.*\S)\s+\(#(\d+)\)$`)
)

// ParseChangelog turns git log records into changelog entries, newest first.
// Merge commits of pull requests become the PR's title (GitHub puts it in the
// commit body); squash merges "Title (#12)" keep their title.
func ParseChangelog(data, repoURL string) []Change {
	out := []Change{}
	for _, rec := range strings.Split(data, "\x1e") {
		rec = strings.TrimLeft(rec, "\n")
		if strings.TrimSpace(rec) == "" {
			continue
		}
		f := strings.SplitN(rec, "\x1f", 5)
		if len(f) < 4 {
			continue
		}
		c := Change{SHA: strings.TrimSpace(f[0]), Author: f[2], Title: strings.TrimSpace(f[3])}
		if sec, err := strconv.ParseInt(strings.TrimSpace(f[1]), 10, 64); err == nil {
			c.Date = time.Unix(sec, 0).UTC()
		}
		body := ""
		if len(f) == 5 {
			body = f[4]
		}
		if m := mergePRRe.FindStringSubmatch(c.Title); m != nil {
			c.PR, _ = strconv.Atoi(m[1])
			if t := firstLine(strings.TrimSpace(body)); t != "" {
				c.Title = t
			}
		} else if m := squashPRRe.FindStringSubmatch(c.Title); m != nil {
			c.PR, _ = strconv.Atoi(m[2])
			c.Title = m[1]
		}
		switch {
		case repoURL == "":
		case c.PR > 0:
			c.URL = repoURL + "/pull/" + strconv.Itoa(c.PR)
		case c.SHA != "":
			c.URL = repoURL + "/commit/" + c.SHA
		}
		out = append(out, c)
	}
	return out
}

var (
	githubHTTPSRe = regexp.MustCompile(`^https://(?:[^@/]+@)?github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
	githubSSHRe   = regexp.MustCompile(`^(?:ssh://)?git@github\.com[:/]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
)

// webURL turns a GitHub clone URL into its web address (without any
// credentials). Other hosts get no links.
func webURL(repo string) string {
	for _, re := range []*regexp.Regexp{githubHTTPSRe, githubSSHRe} {
		if m := re.FindStringSubmatch(strings.TrimSpace(repo)); m != nil {
			return "https://github.com/" + m[1] + "/" + m[2]
		}
	}
	return ""
}

func (s *Service) inboxWritable() bool {
	f, err := os.CreateTemp(s.inbox(), ".probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// writeAtomic writes name in dir through a temporary file, so the updater
// never sees half a request.
func writeAtomic(dir, name, body string) error {
	f, err := os.CreateTemp(dir, ".req-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.WriteString(body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

var nameRe = regexp.MustCompile(`[^A-Za-z0-9._@-]`)

func cleanName(s string) string {
	s = nameRe.ReplaceAllString(s, "")
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func readSmall(p string, limit int64) (string, error) {
	f, err := os.Open(p) //nolint:gosec // G304: fixed names under the configured update folder
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit))
	return string(b), err
}

// readEnv reads a key=value file (one pair per line, # comments).
func readEnv(p string) (map[string]string, error) {
	data, err := readSmall(p, 64<<10)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, nil
}

func parseTime(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

package updater

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// Settings keys (the settings table) for what must survive a restart.
const (
	keyRemoteCheck = "update.remote_check"
	keyBuilds      = "update.builds"
)

// checkEvery is how often the server asks GitHub by itself; manual checks
// are allowed every minCheckGap.
const (
	checkEvery  = 6 * time.Hour
	minCheckGap = 15 * time.Second
	keepBuilds  = 50
)

// Options configures a Service.
type Options struct {
	// Dir holds the host updater's inbox/ and state/ (empty: no updater).
	Dir string
	// DB keeps the last GitHub check and the builds this server ran. Nil
	// keeps them in memory only.
	DB *sql.DB
	// GitHub answers checks. Nil disables them.
	GitHub *GitHub
	// Repo ("owner/name") and Branch are followed when the host updater
	// doesn't name its own.
	Repo, Branch string
	// Commit and Version describe the running build.
	Commit, Version string
	Now             func() time.Time
}

// NewService returns a Service with GitHub checks and build history.
func NewService(o Options) *Service {
	s := New(o.Dir, o.Now)
	s.db, s.gh, s.repo, s.branch, s.commit, s.version = o.DB, o.GitHub, o.Repo, o.Branch, o.Commit, o.Version
	if s.repo == "" {
		s.repo = DefaultRepo
	}
	if s.branch == "" {
		s.branch = DefaultBranch
	}
	return s
}

// Source is the repository and branch this server follows.
func (s *Service) Source() (repo, branch string) {
	repo, branch = s.repo, s.branch
	if s.dir != "" {
		if h, err := readEnv(s.state("updater.env")); err == nil {
			if r := strings.TrimPrefix(webURL(h["repo"]), "https://github.com/"); r != "" {
				repo = r
			}
			if h["ref"] != "" {
				branch = h["ref"]
			}
		}
	}
	return repo, branch
}

// Remote returns the last GitHub check, if any.
func (s *Service) Remote(ctx context.Context) *RemoteCheck {
	s.mu.Lock()
	r := s.remote
	s.mu.Unlock()
	if r != nil || s.db == nil {
		return r
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyRemoteCheck).Scan(&raw); err != nil {
		return nil
	}
	var rc RemoteCheck
	if json.Unmarshal([]byte(raw), &rc) != nil {
		return nil
	}
	// A check made by another build says nothing about this one.
	if rc.Running.SHA != s.commit {
		return nil
	}
	s.mu.Lock()
	s.remote = &rc
	s.mu.Unlock()
	return &rc
}

// CheckNow asks GitHub what is new (at most every few seconds; a repeat
// returns the last result) and nudges the host updater to fetch too.
func (s *Service) CheckNow(ctx context.Context) (*RemoteCheck, error) {
	if s.dir != "" {
		if st := s.Status(); st.Available {
			_ = s.RequestCheck("")
		}
	}
	if s.gh == nil {
		return nil, errors.New("checking GitHub is turned off on this server (RISKWATCH_UPDATE_REPO=off)")
	}
	if last := s.Remote(ctx); last != nil && s.now().Sub(last.CheckedAt) < minCheckGap {
		return last, nil
	}
	s.checking.Lock()
	defer s.checking.Unlock()
	repo, branch := s.Source()
	rc := s.gh.Check(ctx, repo, branch, s.commit, s.now())
	s.mu.Lock()
	s.remote = &rc
	s.mu.Unlock()
	if s.db != nil {
		if b, err := json.Marshal(rc); err == nil {
			_, _ = s.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, keyRemoteCheck, string(b), s.now().UTC())
		}
	}
	return &rc, nil
}

// Tick is the updates.check job: it checks when the last check is older
// than checkEvery. It never updates.
func (s *Service) Tick(ctx context.Context) error {
	if s.gh == nil {
		return nil
	}
	if last := s.Remote(ctx); last != nil && s.now().Sub(last.CheckedAt) < checkEvery {
		return nil
	}
	_, err := s.CheckNow(ctx)
	return err
}

// Build is a build this server ran.
type Build struct {
	Commit    string    `json:"commit"`
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
}

// RecordBuild notes the running build when it differs from the last one
// recorded, so History can show when each version started.
func (s *Service) RecordBuild(ctx context.Context) error {
	if s.db == nil || s.commit == "" {
		return nil
	}
	builds := s.builds(ctx)
	if len(builds) > 0 && builds[len(builds)-1].Commit == s.commit {
		return nil
	}
	builds = append(builds, Build{Commit: s.commit, Version: s.version, StartedAt: s.now().UTC()})
	if len(builds) > keepBuilds {
		builds = builds[len(builds)-keepBuilds:]
	}
	b, err := json.Marshal(builds)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, keyBuilds, string(b), s.now().UTC())
	return err
}

func (s *Service) builds(ctx context.Context) []Build {
	if s.db == nil {
		return nil
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyBuilds).Scan(&raw); err != nil {
		return nil
	}
	var out []Build
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// HistoryEntry is one line of the History tab: a build starting, or an
// update run (from the web UI or a shell).
type HistoryEntry struct {
	At          time.Time `json:"at"`
	Kind        string    `json:"kind"` // "started" or "update"
	Commit      string    `json:"commit,omitempty"`
	Version     string    `json:"version,omitempty"`
	FromCommit  string    `json:"from_commit,omitempty"`
	ToCommit    string    `json:"to_commit,omitempty"`
	State       string    `json:"state,omitempty"`
	RequestedBy string    `json:"requested_by,omitempty"`
	Via         string    `json:"via,omitempty"` // "web" or "shell"
	Message     string    `json:"message,omitempty"`
}

// History lists builds and update runs, newest first.
func (s *Service) History(ctx context.Context) []HistoryEntry {
	out := []HistoryEntry{}
	for _, b := range s.builds(ctx) {
		out = append(out, HistoryEntry{At: b.StartedAt, Kind: "started", Commit: b.Commit, Version: b.Version})
	}
	if s.dir != "" {
		if data, err := readSmall(s.state("history.log"), 1<<20); err == nil {
			out = append(out, ParseHistory(data)...)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

// ParseHistory reads the host's history.log: one run per line, tab-separated
// fields: finished_at, state, via, requested_by, from_commit, to_commit,
// message.
func ParseHistory(data string) []HistoryEntry {
	var out []HistoryEntry
	sc := bufio.NewScanner(strings.NewReader(data))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 7 {
			continue
		}
		at := parseTime(f[0])
		if at == nil {
			continue
		}
		out = append(out, HistoryEntry{At: *at, Kind: "update", State: f[1], Via: f[2], RequestedBy: f[3],
			FromCommit: f[4], ToCommit: f[5], Message: f[6]})
	}
	return out
}

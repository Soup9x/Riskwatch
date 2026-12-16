package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// GitHub checks run inside Riskwatch, so "Check now" works whether or not the
// host updater is installed. They use the public REST API without a token
// (60 requests an hour per IP), or RISKWATCH_GITHUB_TOKEN when set (private
// repositories, higher limits).

// DefaultRepo and DefaultBranch are what a server follows when the host
// updater has not said otherwise.
const (
	DefaultRepo   = "Soup9x/Riskwatch"
	DefaultBranch = "main"
)

// Commit is a commit and when it was made.
type Commit struct {
	SHA  string     `json:"sha"`
	Date *time.Time `json:"date,omitempty"`
}

// RemoteCheck is the result of asking GitHub what is new.
type RemoteCheck struct {
	CheckedAt  time.Time `json:"checked_at"`
	Repo       string    `json:"repo"`
	Branch     string    `json:"branch"`
	Running    Commit    `json:"running"`
	Latest     Commit    `json:"latest"`
	Behind     int       `json:"behind"`
	Commits    int       `json:"commits"`
	CompareURL string    `json:"compare_url,omitempty"`
	Changelog  []Change  `json:"changelog"`
	Error      string    `json:"error,omitempty"`
}

var repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var refRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
var shaRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// GitHub asks the GitHub REST API about a repository.
type GitHub struct {
	Client *http.Client
	Token  string
	// BaseURL is https://api.github.com unless a test overrides it.
	BaseURL string
}

type ghCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name string    `json:"name"`
			Date time.Time `json:"date"`
		} `json:"author"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

func (c ghCommit) date() *time.Time {
	d := c.Commit.Committer.Date
	if d.IsZero() {
		d = c.Commit.Author.Date
	}
	if d.IsZero() {
		return nil
	}
	d = d.UTC()
	return &d
}

type ghCompare struct {
	Status     string     `json:"status"`
	AheadBy    int        `json:"ahead_by"`
	BehindBy   int        `json:"behind_by"`
	HTMLURL    string     `json:"html_url"`
	BaseCommit ghCommit   `json:"base_commit"`
	Commits    []ghCommit `json:"commits"`
}

// Check compares the running commit with the branch. With no running commit
// (a dev build) it reports only the branch's latest commit.
func (g *GitHub) Check(ctx context.Context, repo, branch, running string, now time.Time) RemoteCheck {
	out := RemoteCheck{CheckedAt: now.UTC(), Repo: repo, Branch: branch, Running: Commit{SHA: running}, Changelog: []Change{}}
	if !repoRe.MatchString(repo) || !refRe.MatchString(branch) || strings.Contains(branch, "..") {
		out.Error = "the repository or branch name is not valid"
		return out
	}
	web := "https://github.com/" + repo
	if !shaRe.MatchString(running) {
		var head ghCommit
		if err := g.get(ctx, "/repos/"+repo+"/commits/"+url.PathEscape(branch), &head); err != nil {
			out.Error = err.Error()
			return out
		}
		out.Latest = Commit{SHA: head.SHA, Date: head.date()}
		out.Error = "This build doesn't know its commit, so what's new can't be listed. Update once to fix that."
		return out
	}
	var cmp ghCompare
	if err := g.get(ctx, "/repos/"+repo+"/compare/"+running+"..."+url.PathEscape(branch), &cmp); err != nil {
		out.Error = err.Error()
		return out
	}
	out.Running.Date = cmp.BaseCommit.date()
	out.CompareURL = cmp.HTMLURL
	out.Commits = cmp.AheadBy
	if len(cmp.Commits) == 0 {
		out.Latest = Commit{SHA: cmp.BaseCommit.SHA, Date: cmp.BaseCommit.date()}
		if cmp.Status == "behind" {
			// The running build is newer than the branch (e.g. a PR build).
			out.Latest = Commit{SHA: running, Date: out.Running.Date}
		}
		return out
	}
	head := cmp.Commits[len(cmp.Commits)-1]
	out.Latest = Commit{SHA: head.SHA, Date: head.date()}
	out.Changelog = firstParent(cmp.Commits, web)
	out.Behind = len(out.Changelog)
	if cmp.Status == "diverged" {
		out.Error = fmt.Sprintf("This build has %d commits that aren't on %s; updating replaces them with %s.", cmp.BehindBy, branch, branch)
	}
	return out
}

// firstParent lists the branch's own history (merges and direct commits, not
// the commits inside merged pull requests), newest first, as changelog
// entries. GitHub returns compare commits oldest first.
func firstParent(commits []ghCommit, web string) []Change {
	by := make(map[string]ghCommit, len(commits))
	for _, c := range commits {
		by[c.SHA] = c
	}
	var b strings.Builder
	for c, ok := commits[len(commits)-1], true; ok; {
		author := c.Commit.Author.Name
		if c.Author != nil && c.Author.Login != "" {
			author = c.Author.Login
		}
		var sec int64
		if d := c.date(); d != nil {
			sec = d.Unix()
		}
		subject, body, _ := strings.Cut(c.Commit.Message, "\n")
		fmt.Fprintf(&b, "%s\x1f%d\x1f%s\x1f%s\x1f%s\x1e", c.SHA, sec, clean(author), clean(subject), strings.ReplaceAll(body, "\x1e", ""))
		if len(c.Parents) == 0 {
			break
		}
		c, ok = by[c.Parents[0].SHA]
	}
	return ParseChangelog(b.String(), web)
}

func clean(s string) string { return strings.NewReplacer("\x1f", " ", "\x1e", " ").Replace(s) }

func (g *GitHub) get(ctx context.Context, path string, v any) error {
	base := g.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return errors.New("could not build the GitHub request")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Riskwatch-updater")
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	c := g.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return errors.New("could not reach GitHub (api.github.com); check the server's internet access")
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return errors.New("GitHub doesn't know this repository, branch or commit (a private repository needs RISKWATCH_GITHUB_TOKEN)")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		msg := "GitHub's rate limit was reached; try again later"
		if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
			var sec int64
			if _, err := fmt.Sscan(reset, &sec); err == nil {
				msg += " (after " + time.Unix(sec, 0).UTC().Format("15:04 UTC") + ")"
			}
		}
		return errors.New(msg)
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(v); err != nil {
		return errors.New("GitHub sent an answer Riskwatch couldn't read")
	}
	return nil
}

// Package pr resolves a GitHub pull request into a collectible ref range. It
// asks gh for the PR's branch names, fetches the PR head and the base tip from
// origin into temporary refs under refs/adiff/, and hands the range to
// gitdiff.CollectRange, keeping gitdiff itself gh-free. The local worktree is
// never touched: PR mode has no Unstaged section by construction.
package pr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// Collect resolves pull request number in the repository at dir (empty means
// the current directory) and collects its commits: gh supplies the base and
// head branch names, both tips are fetched from origin into temporary refs
// (GitHub serves PR heads at refs/pull/<n>/head, which also covers cross-fork
// PRs), and the walkthrough range is merge-base(base, head)..head. The
// returned Branch is relabeled for display: Name is "<head> (PR #<n>)" and
// BaseRef is the base branch name. opts is forwarded to gitdiff.CollectRange
// unchanged. stderr receives a progress note (nil means discard).
//
// On success the returned cleanup deletes the temporary refs; call it once
// the Branch is no longer needed. On error the refs are already cleaned up
// and cleanup is nil. Requires gh on PATH and a GitHub origin; a missing gh,
// a failed resolution, or a failed fetch is an error with the underlying
// message attached.
func Collect(dir string, number int, stderr io.Writer, opts gitdiff.DiffOptions) (*gitdiff.Branch, func(), error) {
	return collect(dir, number, stderr, opts, "gh", "git")
}

// collect is Collect with injectable gh and git binary names so tests can
// stub gh (git is always real in tests) or simulate a missing gh.
func collect(dir string, number int, stderr io.Writer, opts gitdiff.DiffOptions, ghBin, gitBin string) (*gitdiff.Branch, func(), error) {
	if dir == "" {
		dir = "."
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if number <= 0 {
		return nil, nil, fmt.Errorf("pull request number must be positive, got %d", number)
	}
	if _, err := exec.LookPath(ghBin); err != nil {
		return nil, nil, fmt.Errorf("gh is required for pr mode but was not found on PATH: %w", err)
	}

	info, err := resolvePR(dir, ghBin, number)
	if err != nil {
		return nil, nil, err
	}

	headRef := fmt.Sprintf("refs/adiff/pr/%d/head", number)
	baseRef := fmt.Sprintf("refs/adiff/pr/%d/base", number)
	cleanup := func() {
		// Best-effort: a leftover ref is harmless and the next run
		// force-updates it, so deletion failures are ignored.
		for _, ref := range []string{headRef, baseRef} {
			cmd := exec.Command(gitBin, "update-ref", "-d", ref)
			cmd.Dir = dir
			_ = cmd.Run()
		}
	}

	fmt.Fprintf(stderr, "adiff: fetching PR #%d (head %s, base %s) from origin\n",
		number, info.HeadRefName, info.BaseRefName)
	fetch := exec.Command(gitBin, "fetch", "--quiet", "--no-tags", "origin",
		fmt.Sprintf("+refs/pull/%d/head:%s", number, headRef),
		fmt.Sprintf("+refs/heads/%s:%s", info.BaseRefName, baseRef))
	fetch.Dir = dir
	var fetchErr bytes.Buffer
	fetch.Stderr = &fetchErr
	if err := fetch.Run(); err != nil {
		cleanup() // a failed fetch can leave one of the two refs behind
		return nil, nil, fmt.Errorf("fetching PR #%d from origin: %w: %s",
			number, err, strings.TrimSpace(fetchErr.String()))
	}

	branch, err := gitdiff.CollectRange(dir, baseRef, headRef, opts)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	branch.Name = fmt.Sprintf("%s (PR #%d)", info.HeadRefName, number)
	branch.BaseRef = info.BaseRefName
	return branch, cleanup, nil
}

// prInfo is the subset of `gh pr view --json` output adiff consumes.
type prInfo struct {
	BaseRefName string `json:"baseRefName"`
	HeadRefName string `json:"headRefName"`
	Number      int    `json:"number"`
}

// resolvePR asks gh for the PR's branch names. gh scopes itself to the origin
// of the repository at dir, so no explicit repo flag is needed; a non-GitHub
// origin or an unknown PR number surfaces as gh's own error message.
func resolvePR(dir, ghBin string, number int) (prInfo, error) {
	cmd := exec.Command(ghBin, "pr", "view", strconv.Itoa(number),
		"--json", "baseRefName,headRefName,number")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return prInfo{}, fmt.Errorf("resolving pull request #%d via gh: %w: %s", number, err, msg)
	}
	var info prInfo
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		return prInfo{}, fmt.Errorf("parsing gh pr view output for #%d: %w", number, err)
	}
	if info.BaseRefName == "" || info.HeadRefName == "" {
		return prInfo{}, fmt.Errorf("gh pr view #%d returned no branch names (base %q, head %q)",
			number, info.BaseRefName, info.HeadRefName)
	}
	return info, nil
}

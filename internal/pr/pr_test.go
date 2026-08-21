package pr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// gitT runs one git command pinned to dir with fully isolated config, the
// same helper shape the gitdiff tests use.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{
		"-C", dir,
		"-c", "user.name=Test",
		"-c", "user.email=test@example.com",
		"-c", "init.defaultBranch=main",
	}
	cmd := exec.Command("git", append(base, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// isolateGitEnv makes collect's own git invocations ignore host config.
func isolateGitEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
}

// installGH writes a fake gh executable (a shell script) to a fresh dir
// prepended to PATH, mirroring the stub-claude pattern in internal/annotate.
// The script body follows the shebang verbatim; use recordDir to capture
// argv and cwd for assertions.
func installGH(t *testing.T, script string) {
	t.Helper()
	binDir := t.TempDir()
	path := filepath.Join(binDir, "gh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// prFixture builds a local "origin" bare repo carrying refs/pull/7/head the
// way GitHub serves PR heads (bare repos accept arbitrary ref pushes), plus a
// work clone checked out on main with a dirty worktree. The PR branch
// "feature" holds two commits on top of main.
func prFixture(t *testing.T, withPullRef bool) (work string) {
	t.Helper()
	tmp := t.TempDir()
	origin := filepath.Join(tmp, "origin.git")
	work = filepath.Join(tmp, "work")
	for _, d := range []string{origin, work} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, origin, "init", "-q", "--bare")
	gitT(t, work, "init", "-q")
	writeFile(t, filepath.Join(work, "f.txt"), "one\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "base")
	gitT(t, work, "remote", "add", "origin", origin)
	gitT(t, work, "push", "-q", "origin", "main")

	gitT(t, work, "switch", "-q", "-c", "feature")
	writeFile(t, filepath.Join(work, "f.txt"), "one\ntwo\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "first on feature")
	writeFile(t, filepath.Join(work, "g.txt"), "hello\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "second on feature")
	if withPullRef {
		gitT(t, work, "push", "-q", "origin", "HEAD:refs/pull/7/head")
	}

	// Back to main with a dirty worktree; PR mode must ignore both. The
	// local feature branch is deleted so the commits are only reachable
	// through the fetched refs, proving the fetch really happened.
	gitT(t, work, "switch", "-q", "main")
	gitT(t, work, "branch", "-q", "-D", "feature")
	writeFile(t, filepath.Join(work, "scratch.txt"), "untracked noise\n")
	return work
}

// adiffRefs lists refs under refs/adiff/ in the work repo.
func adiffRefs(t *testing.T, work string) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", work, "for-each-ref", "--format=%(refname)", "refs/adiff/").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(out))
}

// ghJSON is the canned resolution for PR #7 in the fixture.
const ghJSON = `{"baseRefName":"main","headRefName":"feature","number":7}`

// TestCollect covers the happy path: gh resolution, the fetch into temporary
// refs, range collection, display relabeling, and ref deletion on cleanup.
func TestCollect(t *testing.T) {
	isolateGitEnv(t)
	work := prFixture(t, true)
	record := t.TempDir()
	installGH(t, `printf '%s\n' "$PWD" > "`+record+`/pwd"
printf '%s ' "$@" > "`+record+`/args"
printf '%s' '`+ghJSON+`'
`)

	var stderr strings.Builder
	b, cleanup, err := Collect(work, 7, &stderr, gitdiff.DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cleanup == nil {
		t.Fatal("cleanup func is nil on success")
	}

	if b.Name != "feature (PR #7)" {
		t.Errorf("Name = %q, want %q", b.Name, "feature (PR #7)")
	}
	if b.BaseRef != "main" {
		t.Errorf("BaseRef = %q, want %q", b.BaseRef, "main")
	}
	if len(b.Unstaged) != 0 {
		t.Errorf("Unstaged = %+v, want empty despite dirty worktree", b.Unstaged)
	}
	if len(b.Commits) != 2 {
		t.Fatalf("got %d commits, want 2: %+v", len(b.Commits), b.Commits)
	}
	if b.Commits[0].Subject != "first on feature" || b.Commits[1].Subject != "second on feature" {
		t.Errorf("commit order wrong: %q, %q", b.Commits[0].Subject, b.Commits[1].Subject)
	}

	// gh ran pinned to the repo dir with the expected arguments.
	pwd, err := os.ReadFile(filepath.Join(record, "pwd"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(pwd)); got != work {
		t.Errorf("gh ran in %q, want %q", got, work)
	}
	args, err := os.ReadFile(filepath.Join(record, "args"))
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := "pr view 7 --json baseRefName,headRefName,number"
	if got := strings.TrimSpace(string(args)); got != wantArgs {
		t.Errorf("gh argv = %q, want %q", got, wantArgs)
	}

	// The temporary refs exist until cleanup deletes them.
	want := []string{"refs/adiff/pr/7/base", "refs/adiff/pr/7/head"}
	if got := adiffRefs(t, work); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("refs during run = %v, want %v", got, want)
	}
	cleanup()
	if got := adiffRefs(t, work); len(got) != 0 {
		t.Errorf("refs after cleanup = %v, want none", got)
	}
}

// TestCollectGHFailure surfaces gh's own stderr when resolution fails.
func TestCollectGHFailure(t *testing.T) {
	isolateGitEnv(t)
	work := prFixture(t, true)
	installGH(t, `echo 'GraphQL: Could not resolve to a PullRequest with the number of 7.' >&2
exit 1
`)

	_, cleanup, err := Collect(work, 7, nil, gitdiff.DiffOptions{})
	if err == nil {
		t.Fatal("want error when gh fails")
	}
	if cleanup != nil {
		t.Error("cleanup should be nil on error")
	}
	if !strings.Contains(err.Error(), "Could not resolve to a PullRequest") {
		t.Errorf("error %q should surface gh's stderr", err)
	}
	if !strings.Contains(err.Error(), "pull request #7") {
		t.Errorf("error %q should name the PR number", err)
	}
}

// TestCollectGHMissing reports a clear error when gh is not on PATH.
func TestCollectGHMissing(t *testing.T) {
	isolateGitEnv(t)
	work := prFixture(t, true)

	_, _, err := collect(work, 7, nil, gitdiff.DiffOptions{}, "gh-definitely-not-installed", "git")
	if err == nil {
		t.Fatal("want error when gh is missing")
	}
	if !strings.Contains(err.Error(), "gh is required for pr mode") {
		t.Errorf("error = %q, want it to say gh is required for pr mode", err)
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("error = %q, want it to wrap exec.ErrNotFound", err)
	}
}

// TestCollectFetchFailure covers an origin that lacks refs/pull/7/head: the
// fetch fails, the error surfaces git's message, and no temporary refs leak.
func TestCollectFetchFailure(t *testing.T) {
	isolateGitEnv(t)
	work := prFixture(t, false)
	installGH(t, `printf '%s' '`+ghJSON+`'
`)

	_, cleanup, err := Collect(work, 7, nil, gitdiff.DiffOptions{})
	if err == nil {
		t.Fatal("want error when origin lacks the pull ref")
	}
	if cleanup != nil {
		t.Error("cleanup should be nil on error")
	}
	if !strings.Contains(err.Error(), "fetching PR #7 from origin") {
		t.Errorf("error = %q, want a fetch error naming the PR", err)
	}
	if got := adiffRefs(t, work); len(got) != 0 {
		t.Errorf("refs left behind after failed fetch = %v, want none", got)
	}
}

// TestCollectBadJSON covers gh emitting something that is not the requested
// JSON object.
func TestCollectBadJSON(t *testing.T) {
	isolateGitEnv(t)
	work := prFixture(t, true)
	installGH(t, `printf 'not json at all'
`)

	_, _, err := Collect(work, 7, nil, gitdiff.DiffOptions{})
	if err == nil {
		t.Fatal("want error on unparseable gh output")
	}
	if !strings.Contains(err.Error(), "parsing gh pr view output") {
		t.Errorf("error = %q, want a parse error", err)
	}
}

// TestCollectInvalidNumber rejects non-positive PR numbers before any
// subprocess runs.
func TestCollectInvalidNumber(t *testing.T) {
	if _, _, err := Collect(t.TempDir(), 0, nil, gitdiff.DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "must be positive") {
		t.Errorf("number 0: err = %v", err)
	}
	if _, _, err := Collect(t.TempDir(), -3, nil, gitdiff.DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "must be positive") {
		t.Errorf("number -3: err = %v", err)
	}
}

// TestCollectDiffOptions checks that pr mode forwards DiffOptions to
// CollectRange: a pathspec matching only the second commit's file leaves that
// commit alone in the walkthrough.
func TestCollectDiffOptions(t *testing.T) {
	isolateGitEnv(t)
	work := prFixture(t, true)
	installGH(t, `printf '%s' '`+ghJSON+`'`)

	b, cleanup, err := Collect(work, 7, nil, gitdiff.DiffOptions{Pathspecs: []string{"g.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if len(b.Commits) != 1 {
		t.Fatalf("got %d commits, want 1: %+v", len(b.Commits), b.Commits)
	}
	if b.Commits[0].Subject != "second on feature" {
		t.Errorf("kept commit = %q, want %q", b.Commits[0].Subject, "second on feature")
	}
	if len(b.Commits[0].Files) != 1 || b.Commits[0].Files[0].Path != "g.txt" {
		t.Errorf("files = %+v, want g.txt alone", b.Commits[0].Files)
	}
}

package gitdiff

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// rangeFixture builds a repo whose collected range is not checked out: main
// has one base commit, branch A adds two commits, then the worktree switches
// back to main and picks up an untracked file. Returns the repo dir.
func rangeFixture(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	gitT(t, work, "init", "-q")
	writeFile(t, filepath.Join(work, "f.txt"), "one\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "base")

	gitT(t, work, "switch", "-q", "-c", "A")
	writeFile(t, filepath.Join(work, "f.txt"), "one\ntwo\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "first on A")
	writeFile(t, filepath.Join(work, "g.txt"), "hello\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "second on A")

	// Back to main with a dirty worktree: CollectRange must ignore both.
	gitT(t, work, "switch", "-q", "main")
	writeFile(t, filepath.Join(work, "scratch.txt"), "untracked noise\n")
	return work
}

// TestCollectRange collects main..A while main is checked out and the
// worktree is dirty: the commits come from A oldest first, Unstaged stays
// empty, and Name/BaseRef pass through verbatim.
func TestCollectRange(t *testing.T) {
	isolateGitEnv(t)
	work := rangeFixture(t)

	b, err := CollectRange(work, "main", "A", DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "A" {
		t.Errorf("Name = %q, want %q", b.Name, "A")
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
	c1, c2 := b.Commits[0], b.Commits[1]
	if c1.Subject != "first on A" || c2.Subject != "second on A" {
		t.Fatalf("commit order wrong: %q, %q", c1.Subject, c2.Subject)
	}
	f := findFile(t, c1.Files, "f.txt")
	if f.Status != StatusModified || !containsLine(f, Line{'+', "two"}) {
		t.Errorf("commit 1 f.txt = %+v", f)
	}
	g := findFile(t, c2.Files, "g.txt")
	if g.Status != StatusAdded {
		t.Errorf("commit 2 g.txt status = %v, want added", g.Status)
	}
}

// TestCollectRangeDetachedRefs collects between refs created with update-ref
// under refs/adiff/, which no branch points to and nothing has checked out,
// mirroring how PR mode wires temporary refs.
func TestCollectRangeDetachedRefs(t *testing.T) {
	isolateGitEnv(t)
	work := rangeFixture(t)
	baseSHA := strings.TrimSpace(gitT(t, work, "rev-parse", "main"))
	headSHA := strings.TrimSpace(gitT(t, work, "rev-parse", "A"))
	gitT(t, work, "update-ref", "refs/adiff/test/base", baseSHA)
	gitT(t, work, "update-ref", "refs/adiff/test/head", headSHA)

	b, err := CollectRange(work, "refs/adiff/test/base", "refs/adiff/test/head", DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "refs/adiff/test/head" || b.BaseRef != "refs/adiff/test/base" {
		t.Errorf("refs not passed through verbatim: Name=%q BaseRef=%q", b.Name, b.BaseRef)
	}
	if len(b.Commits) != 2 {
		t.Fatalf("got %d commits, want 2: %+v", len(b.Commits), b.Commits)
	}
	if b.Commits[0].Subject != "first on A" || b.Commits[1].Subject != "second on A" {
		t.Errorf("commits = %q, %q", b.Commits[0].Subject, b.Commits[1].Subject)
	}
	if len(b.Unstaged) != 0 {
		t.Errorf("Unstaged = %+v, want empty", b.Unstaged)
	}
}

// TestCollectRangeErrors covers the required-argument checks, unresolvable
// refs, and the non-repo guard.
func TestCollectRangeErrors(t *testing.T) {
	isolateGitEnv(t)
	work := rangeFixture(t)

	if _, err := CollectRange(work, "", "A", DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "base ref is required") {
		t.Errorf("empty base: err = %v", err)
	}
	if _, err := CollectRange(work, "main", "", DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "head ref is required") {
		t.Errorf("empty head: err = %v", err)
	}
	if _, err := CollectRange(work, "main", "no-such-ref", DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "cannot resolve ref no-such-ref") {
		t.Errorf("bad head: err = %v", err)
	}
	if _, err := CollectRange(work, "no-such-base", "A", DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "cannot resolve ref no-such-base") {
		t.Errorf("bad base: err = %v", err)
	}
	if _, err := CollectRange(t.TempDir(), "main", "A", DiffOptions{}); err == nil ||
		!strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("non-repo: err = %v", err)
	}
}

// TestCollectRangeArgv pins CollectRange's command lines: the same log and
// show forms Collect emits, and no diff or status command, since a range has
// no unstaged section.
func TestCollectRangeArgv(t *testing.T) {
	opts := DiffOptions{
		Unified: 3, UnifiedSet: true,
		IgnoreSpaceChange: true,
		Pathspecs:         []string{"internal/"},
	}
	r := &argvRunner{out: map[string]string{"log": oneCommitLog}}
	if _, err := collectRange(r, "main", "feature", opts); err != nil {
		t.Fatal(err)
	}
	wantLog := []string{"log", "--reverse", "--format=%h%x1f%s%x1f%b%x1e", "..feature", "--", "internal/"}
	if got := r.first(t, "log"); !reflect.DeepEqual(got, wantLog) {
		t.Errorf("log argv =\n %v\nwant\n %v", got, wantLog)
	}
	wantShow := []string{"show", "--format=", "--no-color", "-M", "-U3", "-b", "abc1234", "--", "internal/"}
	if got := r.first(t, "show"); !reflect.DeepEqual(got, wantShow) {
		t.Errorf("show argv =\n %v\nwant\n %v", got, wantShow)
	}
	for _, args := range r.seen {
		if args[0] == "diff" || args[0] == "status" {
			t.Errorf("range collection ran %v, which belongs to the unstaged section", args)
		}
	}
}

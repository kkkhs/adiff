package gitdiff

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runner executes a git subcommand and returns its stdout. It exists so tests
// can inject canned output where a real repo is overkill.
type runner interface {
	run(args ...string) (string, error)
}

// gitRunner shells out to the git binary, pinned to a working directory.
type gitRunner struct {
	dir string
}

func (g gitRunner) run(args ...string) (string, error) {
	full := append([]string{"--no-pager", "-c", "core.quotepath=off"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = g.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s",
			strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Collect gathers the current branch's changes in the repository at dir
// (empty means the current directory). base is the ref to diff against; empty
// means detect the default branch from origin. opts passes git diff options
// and pathspecs through to every command that produces a diff. The result
// covers every commit in merge_base..HEAD, oldest first, plus uncommitted and
// untracked work.
func Collect(dir, base string, opts DiffOptions) (*Branch, error) {
	if dir == "" {
		dir = "."
	}
	return collect(gitRunner{dir: dir}, base, opts)
}

func collect(r runner, base string, opts DiffOptions) (*Branch, error) {
	// Surface "not a git repository" directly; resolveBase swallows the
	// errors of its fallback chain and would mask it.
	if _, err := r.run("rev-parse", "--git-dir"); err != nil {
		return nil, err
	}
	baseRef := base
	if baseRef == "" {
		var err error
		baseRef, err = resolveBase(r)
		if err != nil {
			return nil, err
		}
	}
	mergeBase, err := r.run("merge-base", baseRef, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("resolving merge base with %s: %w", baseRef, err)
	}
	mergeBase = strings.TrimSpace(mergeBase)

	name, err := r.run("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return nil, err
	}

	b := &Branch{Name: strings.TrimSpace(name), BaseRef: baseRef}
	if b.Commits, err = collectCommits(r, mergeBase, "HEAD", opts); err != nil {
		return nil, err
	}
	if b.Unstaged, err = collectUnstaged(r, opts); err != nil {
		return nil, err
	}
	return b, nil
}

// resolveBase detects the default branch: origin's HEAD via symbolic-ref,
// falling back to origin/main then origin/master.
func resolveBase(r runner) (string, error) {
	if out, err := r.run("symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		ref := strings.TrimSpace(out)
		if name := strings.TrimPrefix(ref, "refs/remotes/"); name != ref && name != "" {
			return name, nil
		}
	}
	for _, cand := range []string{"origin/main", "origin/master"} {
		if _, err := r.run("rev-parse", "--verify", "--quiet", cand); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("cannot determine base branch: no origin/HEAD, origin/main, or origin/master (pass a base ref explicitly)")
}

// collectCommits enumerates mergeBase..head oldest first and parses each
// commit's diff. Pathspecs narrow which commits git lists, but git log
// selects by TREESAME rather than by diff content, so a filtered run can list
// a commit whose patch is empty; those are dropped to keep the k/N numbering
// contiguous and to stop adiff annotating nothing.
func collectCommits(r runner, mergeBase, head string, opts DiffOptions) ([]Commit, error) {
	logArgs := append([]string{"log", "--reverse", "--format=%h%x1f%s%x1f%b%x1e", mergeBase + ".." + head},
		opts.pathspecArgs()...)
	out, err := r.run(logArgs...)
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(out, "\x1e") {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\x1f", 3)
		if len(parts) != 3 {
			return nil, fmt.Errorf("unexpected git log record: %q", rec)
		}
		c := Commit{
			ShortSHA: parts[0],
			Subject:  parts[1],
			Body:     strings.TrimRight(parts[2], "\n"),
		}
		showArgs := append([]string{"show", "--format=", "--no-color", "-M"}, opts.diffArgs()...)
		showArgs = append(showArgs, c.ShortSHA)
		showArgs = append(showArgs, opts.pathspecArgs()...)
		diff, err := r.run(showArgs...)
		if err != nil {
			return nil, err
		}
		c.Files = parseDiff(diff)
		for i := range c.Files {
			detectGenerated(&c.Files[i])
		}
		if len(c.Files) == 0 && opts.FiltersContent() {
			continue
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// collectUnstaged gathers uncommitted work: staged and unstaged edits to
// tracked files (git diff HEAD), then untracked files as added files whose
// content comes from the worktree.
func collectUnstaged(r runner, opts DiffOptions) ([]File, error) {
	diffArgs := append([]string{"diff", "--no-color", "-M"}, opts.diffArgs()...)
	diffArgs = append(diffArgs, "HEAD")
	diffArgs = append(diffArgs, opts.pathspecArgs()...)
	out, err := r.run(diffArgs...)
	if err != nil {
		return nil, err
	}
	files := parseDiff(out)

	// git status rejects the diff options, so it takes pathspecs only.
	statusArgs := append([]string{"status", "--porcelain", "-z", "--untracked-files=all"},
		opts.pathspecArgs()...)
	status, err := r.run(statusArgs...)
	if err != nil {
		return nil, err
	}
	if paths := untrackedPaths(status); len(paths) > 0 {
		// Status paths are repo-root-relative, not relative to the
		// invocation directory.
		top, err := r.run("rev-parse", "--show-toplevel")
		if err != nil {
			return nil, err
		}
		root := strings.TrimSpace(top)
		for _, p := range paths {
			f, err := untrackedFile(root, p)
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}
	}
	for i := range files {
		detectGenerated(&files[i])
	}
	return files, nil
}

// untrackedPaths extracts untracked ("??") paths from NUL-terminated
// `git status --porcelain -z` output. Rename entries carry a second
// NUL-terminated path that must be skipped.
func untrackedPaths(out string) []string {
	var paths []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		xy, p := e[:2], e[3:]
		if xy[0] == 'R' || xy[0] == 'C' {
			i++ // skip the rename/copy origin path
		}
		if xy == "??" {
			paths = append(paths, p)
		}
	}
	return paths
}

// untrackedFile represents an untracked file as an added file, its single
// hunk synthesized from the worktree content.
func untrackedFile(dir, p string) (File, error) {
	data, err := os.ReadFile(filepath.Join(dir, p))
	if err != nil {
		return File{}, fmt.Errorf("reading untracked file: %w", err)
	}
	f := File{Path: p, OldPath: p, Status: StatusAdded}
	if isBinary(data) {
		f.Binary = true
		return f, nil
	}
	if len(data) == 0 {
		return f, nil
	}
	text := string(data)
	noEOL := !strings.HasSuffix(text, "\n")
	body := strings.Split(strings.TrimSuffix(text, "\n"), "\n")

	h := Hunk{
		Header:   fmt.Sprintf("@@ -0,0 +1,%d @@", len(body)),
		OldStart: 0, OldLines: 0,
		NewStart: 1, NewLines: len(body),
	}
	var content strings.Builder
	for _, line := range body {
		h.Lines = append(h.Lines, Line{Origin: '+', Content: line})
		content.WriteByte('+')
		content.WriteString(line)
		content.WriteByte('\n')
	}
	if noEOL {
		h.Lines = append(h.Lines, Line{Origin: '\\', Content: " No newline at end of file"})
		content.WriteString("\\ No newline at end of file\n")
	}
	h.Content = content.String()
	f.Hunks = []Hunk{h}
	return f, nil
}

// isBinary applies git's heuristic: a NUL byte in the first 8000 bytes.
func isBinary(data []byte) bool {
	if len(data) > 8000 {
		data = data[:8000]
	}
	return bytes.IndexByte(data, 0) >= 0
}

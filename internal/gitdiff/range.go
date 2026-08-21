package gitdiff

import (
	"errors"
	"fmt"
	"strings"
)

// CollectRange gathers the changes between two explicit refs in the
// repository at dir (empty means the current directory). It is Collect with
// an explicit head instead of HEAD and no unstaged collection: the result
// covers every commit in merge_base(base, head)..head, oldest first, and
// Unstaged is always empty. Neither ref needs to be checked out; PR mode
// passes temporary refs that never touch the worktree. opts passes git diff
// options and pathspecs through, as in Collect. Both refs are
// required, and the returned Branch carries them verbatim (Name = head,
// BaseRef = base); callers relabel for display.
func CollectRange(dir, base, head string, opts DiffOptions) (*Branch, error) {
	if dir == "" {
		dir = "."
	}
	return collectRange(gitRunner{dir: dir}, base, head, opts)
}

func collectRange(r runner, base, head string, opts DiffOptions) (*Branch, error) {
	if base == "" {
		return nil, errors.New("base ref is required")
	}
	if head == "" {
		return nil, errors.New("head ref is required")
	}
	// Surface "not a git repository" directly, as collect does.
	if _, err := r.run("rev-parse", "--git-dir"); err != nil {
		return nil, err
	}
	for _, ref := range []string{base, head} {
		if _, err := r.run("rev-parse", "--verify", ref+"^{commit}"); err != nil {
			return nil, fmt.Errorf("cannot resolve ref %s: %w", ref, err)
		}
	}
	mergeBase, err := r.run("merge-base", base, head)
	if err != nil {
		return nil, fmt.Errorf("resolving merge base of %s and %s: %w", base, head, err)
	}
	mergeBase = strings.TrimSpace(mergeBase)

	b := &Branch{Name: head, BaseRef: base}
	if b.Commits, err = collectCommits(r, mergeBase, head, opts); err != nil {
		return nil, err
	}
	return b, nil
}

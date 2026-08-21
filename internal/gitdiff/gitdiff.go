// Package gitdiff collects a branch's changes from git and parses them into a
// typed model. It shells out to the git binary; nothing here talks to the
// network or imports outside the stdlib.
package gitdiff

import "strconv"

// DiffOptions carries the git diff options adiff passes through to the git
// commands it runs. The zero value adds no arguments, so git applies its own
// defaults, including the user's configured diff.context.
type DiffOptions struct {
	// Unified is the number of context lines (-U<n>). It is passed only
	// when UnifiedSet is true, so a zero value stays distinguishable from
	// an explicit -U0.
	Unified int
	// UnifiedSet reports whether Unified was chosen explicitly.
	UnifiedSet bool
	// IgnoreAllSpace is -w.
	IgnoreAllSpace bool
	// IgnoreSpaceChange is -b.
	IgnoreSpaceChange bool
	// IgnoreBlankLines is --ignore-blank-lines.
	IgnoreBlankLines bool
	// Pathspecs limit the diff to matching paths, in git pathspec syntax.
	Pathspecs []string
}

// diffArgs renders the options git's diff-producing commands accept.
func (o DiffOptions) diffArgs() []string {
	var args []string
	if o.UnifiedSet {
		args = append(args, "-U"+strconv.Itoa(o.Unified))
	}
	if o.IgnoreAllSpace {
		args = append(args, "-w")
	}
	if o.IgnoreSpaceChange {
		args = append(args, "-b")
	}
	if o.IgnoreBlankLines {
		args = append(args, "--ignore-blank-lines")
	}
	return args
}

// pathspecArgs renders the pathspecs as a trailing "-- <spec>..." group, or
// nil when there are none. It always goes last, after any rev.
func (o DiffOptions) pathspecArgs() []string {
	if len(o.Pathspecs) == 0 {
		return nil
	}
	return append([]string{"--"}, o.Pathspecs...)
}

// FiltersContent reports whether the options can leave a commit git listed
// with an empty patch: pathspecs select paths, and the whitespace options can
// reduce a whole commit to nothing. Callers use it to say so when a run finds
// nothing to show.
func (o DiffOptions) FiltersContent() bool {
	return len(o.Pathspecs) > 0 || o.IgnoreAllSpace || o.IgnoreSpaceChange || o.IgnoreBlankLines
}

// Branch is the full collected model for one adiff run: every commit between
// the merge base and the head (oldest first), plus uncommitted work when the
// head is HEAD.
type Branch struct {
	// Name is the current branch name (`git rev-parse --abbrev-ref HEAD`)
	// for Collect, or the head argument verbatim for CollectRange.
	Name string
	// BaseRef is the resolved base ref the branch is compared against,
	// e.g. "origin/main" or whatever the caller passed explicitly.
	BaseRef string
	// Commits are the commits in merge_base..head, oldest first.
	Commits []Commit
	// Unstaged holds uncommitted work: staged and unstaged edits to tracked
	// files (git diff HEAD) followed by untracked files represented as
	// added files. Empty when the worktree is clean, and always empty for
	// CollectRange. ParseStream reuses it for the files a stream carries
	// outside any commit.
	Unstaged []File
	// Title overrides the walkthrough's heading line. Empty means the
	// branch-against-base heading built from Name, BaseRef, and the commit
	// count.
	Title string
	// UnstagedLabel overrides the heading of the Unstaged section. Empty
	// means "Unstaged".
	UnstagedLabel string
}

// Commit is one commit and its parsed diff.
type Commit struct {
	// ShortSHA is the abbreviated commit hash (%h).
	ShortSHA string
	// Subject is the first line of the commit message (%s).
	Subject string
	// Body is the rest of the commit message (%b), trailing newline trimmed.
	Body string
	// Files are the files the commit touches, in git's diff order.
	Files []File
}

// FileStatus classifies how a file changed.
type FileStatus int

// File statuses, from the diff extended headers.
const (
	StatusModified FileStatus = iota
	StatusAdded
	StatusDeleted
	StatusRenamed
)

// String returns the lowercase status name.
func (s FileStatus) String() string {
	switch s {
	case StatusAdded:
		return "added"
	case StatusDeleted:
		return "deleted"
	case StatusRenamed:
		return "renamed"
	default:
		return "modified"
	}
}

// File is one file's change within a commit or the unstaged section.
type File struct {
	// Path is the file's current path (the old path for deletions).
	Path string
	// OldPath is the pre-change path. It differs from Path only for
	// renames; otherwise it equals Path.
	OldPath string
	// Status is the change classification.
	Status FileStatus
	// Binary is true when git reported binary content ("Binary files ...
	// differ" or a "GIT binary patch"). Binary files carry no hunks.
	Binary bool
	// Generated is true when adiff's deterministic detection classified
	// the file as generated (lockfile name, generated-code marker, or
	// vendored path).
	Generated bool
	// GeneratedReason says why Generated is true, empty otherwise.
	GeneratedReason string
	// Hunks are the file's hunks in order.
	Hunks []Hunk
}

// Hunk is one @@-delimited hunk.
type Hunk struct {
	// Header is the full @@ line, verbatim.
	Header string
	// OldStart and OldLines are the old-file range from the header.
	OldStart, OldLines int
	// NewStart and NewLines are the new-file range from the header.
	NewStart, NewLines int
	// Lines are the hunk body lines in order.
	Lines []Line
	// Content is the hunk body verbatim (everything after the header
	// line), in unified format, ending with a newline.
	Content string
}

// Line is one line of a hunk body.
type Line struct {
	// Origin is the unified-diff marker: ' ' (context), '+' (addition),
	// '-' (removal), or '\\' ("\ No newline at end of file").
	Origin byte
	// Content is the line's text after the marker, without the newline.
	Content string
}

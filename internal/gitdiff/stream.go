package gitdiff

import (
	"fmt"
	"io"
	"regexp"
	"strings"
)

// commitHeaderRE matches a `git log -p` commit header at column 0. Hunk body
// lines always carry an origin byte and message lines are indented four
// spaces, so nothing inside a patch can match it. The optional trailing group
// absorbs what --decorate and `log -m` append to the hash.
var commitHeaderRE = regexp.MustCompile(`^commit ([0-9a-f]{7,40})(?:[ \t].*)?$`)

// ParseStream parses a unified diff or `git log -p` stream into a Branch.
// Commit headers, when present, reconstruct per-commit sections; files that
// precede the first header (or a stream with no headers at all, e.g. plain
// `git diff` output) land in the patch section. The whole stream is read
// before parsing. A nil error always yields a non-nil Branch, possibly empty:
// "no diff here" is the caller's judgement, not an error.
//
// Unsupported input: `--graph` decoration, a custom `--format=`, and the
// combined diffs `git show` emits for a merge, which are dropped rather than
// rendered.
func ParseStream(r io.Reader) (*Branch, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading the diff: %w", err)
	}
	return parsePatch(string(data)), nil
}

// section is one commit header's text: the hash, and everything up to the
// next header.
type section struct {
	sha  string
	rest []string
}

// parsePatch splits the stream into the leading patch and the commit
// sections, and parses each one. The branch is labeled for standard input:
// Name reaches the model as the branch under review, BaseRef stays empty
// because a patch names no base, and the commit-less section is a patch
// rather than uncommitted work.
func parsePatch(text string) *Branch {
	var (
		leading  []string
		sections []*section
		cur      *section
	)
	for _, line := range strings.Split(dropCombinedDiffs(text), "\n") {
		if m := commitHeaderRE.FindStringSubmatch(line); m != nil {
			cur = &section{sha: m[1]}
			sections = append(sections, cur)
			continue
		}
		if cur == nil {
			leading = append(leading, line)
			continue
		}
		cur.rest = append(cur.rest, line)
	}

	b := &Branch{Name: "standard input", UnstagedLabel: "Patch"}
	b.Unstaged = parseFiles(strings.Join(leading, "\n"))
	shas := shortSHAs(sections)
	for i, s := range sections {
		subject, body, diff := s.split()
		b.Commits = append(b.Commits, Commit{
			ShortSHA: shas[i],
			Subject:  subject,
			Body:     body,
			Files:    parseFiles(diff),
		})
	}
	b.Title = streamTitle(b)
	return b
}

// parseFiles parses diff text and classifies generated files, which the
// collect paths do for every file they parse.
func parseFiles(diff string) []File {
	files := parseDiff(diff)
	for i := range files {
		detectGenerated(&files[i])
	}
	return files
}

// split divides a section into its commit message and its patch. Header
// lines (Author:, Date:, Merge:, Notes:, anything else unindented) run until
// the first blank line; the message is the four-space-indented block after
// it; the patch is everything from the first unindented line onward. Subject
// and body are cut the way %s and %b cut them.
func (s *section) split() (subject, body, diff string) {
	i := 0
	for ; i < len(s.rest); i++ {
		if strings.HasPrefix(s.rest[i], "diff --git ") {
			break
		}
		if strings.TrimSpace(s.rest[i]) == "" {
			i++
			break
		}
	}
	var msg []string
	for ; i < len(s.rest); i++ {
		line := s.rest[i]
		if line == "" {
			msg = append(msg, "")
			continue
		}
		if !strings.HasPrefix(line, "    ") {
			break
		}
		msg = append(msg, line[4:])
	}
	for len(msg) > 0 && msg[len(msg)-1] == "" {
		msg = msg[:len(msg)-1]
	}
	if len(msg) > 0 {
		subject, msg = msg[0], msg[1:]
	}
	for len(msg) > 0 && msg[0] == "" {
		msg = msg[1:]
	}
	return subject, strings.Join(msg, "\n"), strings.Join(s.rest[i:], "\n")
}

// shortSHAs abbreviates each section's hash to seven characters, matching
// git's %h and the SHAs Collect produces. Two sections whose prefixes collide
// send every section back to its full hash, so no two commits share a key.
func shortSHAs(sections []*section) []string {
	out := make([]string, len(sections))
	seen := make(map[string]bool, len(sections))
	collision := false
	for i, s := range sections {
		short := s.sha
		if len(short) > 7 {
			short = short[:7]
		}
		if seen[short] {
			collision = true
		}
		seen[short] = true
		out[i] = short
	}
	if collision {
		for i, s := range sections {
			out[i] = s.sha
		}
	}
	return out
}

// dropCombinedDiffs removes `diff --cc` and `diff --combined` blocks, which
// git emits for merges. Their ---/+++ lines look like an ordinary file header
// to parseDiff and would overwrite the paths of the file before them, so the
// blocks are cut rather than half-parsed.
func dropCombinedDiffs(text string) string {
	if !strings.Contains(text, "\ndiff --cc ") && !strings.HasPrefix(text, "diff --cc ") &&
		!strings.Contains(text, "\ndiff --combined ") && !strings.HasPrefix(text, "diff --combined ") {
		return text
	}
	var kept []string
	dropping := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --cc ") || strings.HasPrefix(line, "diff --combined "):
			dropping = true
			continue
		case strings.HasPrefix(line, "diff --git ") || commitHeaderRE.MatchString(line):
			dropping = false
		}
		if !dropping {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// streamTitle names what the stream turned out to hold, since a patch has no
// branch and no base ref to compare against.
func streamTitle(b *Branch) string {
	var parts []string
	if n := len(b.Commits); n > 0 {
		noun := "commits"
		if n == 1 {
			noun = "commit"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, noun))
	}
	if len(b.Unstaged) > 0 {
		parts = append(parts, "patch")
	}
	title := "Annotated diff: " + b.Name
	if len(parts) > 0 {
		title += " (" + strings.Join(parts, ", ") + ")"
	}
	return title
}

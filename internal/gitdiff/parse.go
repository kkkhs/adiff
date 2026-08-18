package gitdiff

import (
	"regexp"
	"strconv"
	"strings"
)

var hunkHeaderRE = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// parseDiff parses `git show --format=” <sha>` / `git diff HEAD` output into
// files. It is a pure function over the command output.
func parseDiff(out string) []File {
	var (
		files []File
		cur   *fileState
	)
	lines := strings.Split(out, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		switch {
		case strings.HasPrefix(line, "diff --git "):
			if cur != nil {
				files = append(files, cur.finalize())
			}
			cur = &fileState{}
			cur.gitOld, cur.gitNew = splitDiffGitPaths(strings.TrimPrefix(line, "diff --git "))
		case cur == nil:
			// Preamble before the first file header (e.g. combined
			// diffs we do not model); skip.
		case strings.HasPrefix(line, "new file mode "):
			cur.status = StatusAdded
		case strings.HasPrefix(line, "deleted file mode "):
			cur.status = StatusDeleted
		case strings.HasPrefix(line, "rename from "):
			cur.status = StatusRenamed
			cur.oldPath = unquotePath(strings.TrimPrefix(line, "rename from "))
		case strings.HasPrefix(line, "rename to "):
			cur.status = StatusRenamed
			cur.newPath = unquotePath(strings.TrimPrefix(line, "rename to "))
		case strings.HasPrefix(line, "copy from "):
			cur.status = StatusAdded
			cur.oldPath = unquotePath(strings.TrimPrefix(line, "copy from "))
		case strings.HasPrefix(line, "copy to "):
			cur.newPath = unquotePath(strings.TrimPrefix(line, "copy to "))
		case strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ"):
			cur.binary = true
		case line == "GIT binary patch":
			cur.binary = true
		case strings.HasPrefix(line, "--- "):
			cur.oldPath = stripPathPrefix(strings.TrimPrefix(line, "--- "), "a/")
		case strings.HasPrefix(line, "+++ "):
			cur.newPath = stripPathPrefix(strings.TrimPrefix(line, "+++ "), "b/")
		case strings.HasPrefix(line, "@@ "):
			h, consumed := parseHunk(line, lines[i+1:])
			cur.hunks = append(cur.hunks, h)
			i += consumed
		}
	}
	if cur != nil {
		files = append(files, cur.finalize())
	}
	return files
}

// fileState accumulates one file's headers and hunks during parsing.
type fileState struct {
	gitOld, gitNew   string // fallback paths from the "diff --git" line
	oldPath, newPath string // from ---/+++ or rename/copy headers; "" if /dev/null
	status           FileStatus
	binary           bool
	hunks            []Hunk
}

func (s *fileState) finalize() File {
	oldP, newP := s.oldPath, s.newPath
	if oldP == "" && newP == "" {
		// Binary files have no ---/+++ lines; fall back to the
		// "diff --git" paths.
		oldP, newP = s.gitOld, s.gitNew
		if s.status == StatusAdded {
			oldP = ""
		}
		if s.status == StatusDeleted {
			newP = ""
		}
	}
	f := File{Status: s.status, Binary: s.binary, Hunks: s.hunks}
	switch {
	case newP == "": // deleted
		f.Path, f.OldPath = oldP, oldP
	case oldP == "": // added
		f.Path, f.OldPath = newP, newP
	default:
		f.Path, f.OldPath = newP, oldP
	}
	return f
}

// parseHunk parses a hunk starting at its @@ header line, consuming body lines
// from rest until the header's line counts are exhausted. It returns the hunk
// and the number of body lines consumed.
func parseHunk(header string, rest []string) (Hunk, int) {
	h := Hunk{Header: header}
	m := hunkHeaderRE.FindStringSubmatch(header)
	if m == nil {
		return h, 0
	}
	h.OldStart = atoiDefault(m[1], 0)
	h.OldLines = atoiDefault(m[2], 1)
	h.NewStart = atoiDefault(m[3], 0)
	h.NewLines = atoiDefault(m[4], 1)

	var content strings.Builder
	oldLeft, newLeft := h.OldLines, h.NewLines
	consumed := 0
	for consumed < len(rest) {
		if oldLeft <= 0 && newLeft <= 0 {
			// Counts exhausted; only a trailing "\ No newline"
			// marker may still belong to this hunk.
			if !strings.HasPrefix(rest[consumed], `\`) {
				break
			}
		}
		line := rest[consumed]
		var l Line
		if line == "" {
			// git always emits at least the origin marker, but be
			// lenient: treat a bare empty line as empty context.
			l = Line{Origin: ' ', Content: ""}
		} else {
			l = Line{Origin: line[0], Content: line[1:]}
		}
		switch l.Origin {
		case ' ':
			oldLeft--
			newLeft--
		case '-':
			oldLeft--
		case '+':
			newLeft--
		case '\\':
			// "\ No newline at end of file": counts unaffected.
		default:
			// Not a hunk body line; the hunk ended early.
			h.Content = content.String()
			return h, consumed
		}
		h.Lines = append(h.Lines, l)
		content.WriteString(line)
		content.WriteByte('\n')
		consumed++
	}
	h.Content = content.String()
	return h, consumed
}

// stripPathPrefix handles a ---/+++ header path: /dev/null becomes "", the
// a/ or b/ prefix is dropped, and quoted paths are unquoted. Git appends a
// tab to unquoted paths containing spaces; strip it.
func stripPathPrefix(p, prefix string) string {
	p = unquotePath(strings.TrimSuffix(p, "\t"))
	if p == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(p, prefix)
}

// splitDiffGitPaths splits the remainder of a "diff --git a/X b/Y" line into
// X and Y. Paths containing spaces make the split ambiguous; prefer a split
// where both sides are equal (the common non-rename case), otherwise fall
// back to the first " b/" occurrence.
func splitDiffGitPaths(rest string) (string, string) {
	if strings.HasPrefix(rest, `"`) {
		oldP, remainder := readQuoted(rest)
		newP, _ := readQuoted(strings.TrimPrefix(remainder, " "))
		return strings.TrimPrefix(oldP, "a/"), strings.TrimPrefix(newP, "b/")
	}
	first := -1
	for i := 0; i+3 <= len(rest); i++ {
		if !strings.HasPrefix(rest[i:], " b/") {
			continue
		}
		if first < 0 {
			first = i
		}
		oldP, newP := strings.TrimPrefix(rest[:i], "a/"), rest[i+3:]
		if oldP == newP {
			return oldP, newP
		}
	}
	if first < 0 {
		return rest, rest
	}
	return strings.TrimPrefix(rest[:first], "a/"), rest[first+3:]
}

// readQuoted reads a leading C-quoted token, returning the unquoted value and
// the rest of the string.
func readQuoted(s string) (string, string) {
	if !strings.HasPrefix(s, `"`) {
		return s, ""
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			return unquotePath(s[:i+1]), s[i+1:]
		}
	}
	return s, ""
}

// unquotePath undoes git's C-style path quoting (used for paths with special
// characters even when core.quotepath is off). Non-quoted paths pass through.
func unquotePath(p string) string {
	if !strings.HasPrefix(p, `"`) || !strings.HasSuffix(p, `"`) || len(p) < 2 {
		return p
	}
	if u, err := strconv.Unquote(p); err == nil {
		return u
	}
	return p
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

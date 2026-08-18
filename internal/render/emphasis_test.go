package render

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// emphBranch wraps one file's hunks in a minimal single-commit branch.
func emphBranch(path string, hunks ...gitdiff.Hunk) *gitdiff.Branch {
	return &gitdiff.Branch{
		Name:    "pr/will/emphasis",
		BaseRef: "origin/main",
		Commits: []gitdiff.Commit{
			{
				ShortSHA: "aaa1111",
				Subject:  "feat: emphasis fixture",
				Files: []gitdiff.File{
					{Path: path, OldPath: path, Status: gitdiff.StatusModified, Hunks: hunks},
				},
			},
		},
	}
}

func renderEmph(t *testing.T, b *gitdiff.Branch, mode ColorMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, b, nil, Options{Color: mode, Width: 100}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return buf.Bytes()
}

// bodyLine returns the first rendered line whose plain text contains needle.
func bodyLine(t *testing.T, out []byte, needle string) string {
	t.Helper()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(stripSGR(l), needle) {
			return l
		}
	}
	t.Fatalf("no rendered line contains %q", needle)
	return ""
}

// stripSGR removes ANSI SGR sequences.
func stripSGR(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// TestEmphasisPairedGolden renders a pair differing in one token: the bright
// backgrounds must appear on both sides.
func TestEmphasisPairedGolden(t *testing.T) {
	b := emphBranch("emph/pair.go", gitdiff.Hunk{
		Header:   "@@ -1,4 +1,4 @@",
		OldStart: 1, OldLines: 4,
		NewStart: 1, NewLines: 4,
		Lines: mkLines(
			" func f() int {",
			"-\tx := 1",
			"+\tx := 2",
			" }",
		),
	})
	got := renderEmph(t, b, ColorAlways)
	if !bytes.Contains(got, []byte(bgDelEmph)) {
		t.Error("no bright removal background in paired one-token change")
	}
	if !bytes.Contains(got, []byte(bgAddEmph)) {
		t.Error("no bright addition background in paired one-token change")
	}
	checkGolden(t, "emph_pair.golden", got)
}

// TestEmphasisRewriteGolden renders a mostly-rewritten pair: over 60% of the
// tokens changed, so no bright background may appear anywhere.
func TestEmphasisRewriteGolden(t *testing.T) {
	b := emphBranch("notes.txt", gitdiff.Hunk{
		Header:   "@@ -1,3 +1,3 @@",
		OldStart: 1, OldLines: 3,
		NewStart: 1, NewLines: 3,
		Lines: mkLines(
			" heading",
			"-alpha beta gamma delta",
			"+epsilon zeta eta theta iota",
			" trailer",
		),
	})
	got := renderEmph(t, b, ColorAlways)
	if bytes.Contains(got, []byte(bgDelEmph)) || bytes.Contains(got, []byte(bgAddEmph)) {
		t.Error("mostly-rewritten pair must render uniformly dark")
	}
	checkGolden(t, "emph_rewrite.golden", got)
}

// TestEmphasisUnequalRunsGolden renders two removals against one addition:
// the paired first removal is emphasized, the tail removal is not.
func TestEmphasisUnequalRunsGolden(t *testing.T) {
	b := emphBranch("emph/tail.go", gitdiff.Hunk{
		Header:   "@@ -1,4 +1,3 @@",
		OldStart: 1, OldLines: 4,
		NewStart: 1, NewLines: 3,
		Lines: mkLines(
			" func g() {",
			"-\tcount := old + 1",
			"-\ttail := unpaired",
			"+\tcount := new + 1",
			" }",
		),
	})
	got := renderEmph(t, b, ColorAlways)
	if l := bodyLine(t, got, "count := old"); !strings.Contains(l, bgDelEmph) {
		t.Errorf("paired removal lacks bright background: %q", l)
	}
	if l := bodyLine(t, got, "tail := unpaired"); strings.Contains(l, bgDelEmph) {
		t.Errorf("unpaired tail removal has bright background: %q", l)
	}
	if l := bodyLine(t, got, "count := new"); !strings.Contains(l, bgAddEmph) {
		t.Errorf("paired addition lacks bright background: %q", l)
	}
	checkGolden(t, "emph_unequal.golden", got)
}

// TestEmphasisBlockGolden renders a multi-line paired block: both index-wise
// pairs get their own emphasis.
func TestEmphasisBlockGolden(t *testing.T) {
	b := emphBranch("emph/block.go", gitdiff.Hunk{
		Header:   "@@ -1,5 +1,5 @@",
		OldStart: 1, OldLines: 5,
		NewStart: 1, NewLines: 5,
		Lines: mkLines(
			" func h(a, b int) int {",
			"-\tsum := a + b",
			"-\treturn sum * 2",
			"+\tsum := a - b",
			"+\treturn sum * 3",
			" }",
		),
	})
	got := renderEmph(t, b, ColorAlways)
	for _, needle := range []string{"a + b", "sum * 2"} {
		if l := bodyLine(t, got, needle); !strings.Contains(l, bgDelEmph) {
			t.Errorf("paired removal %q lacks bright background: %q", needle, l)
		}
	}
	for _, needle := range []string{"a - b", "sum * 3"} {
		if l := bodyLine(t, got, needle); !strings.Contains(l, bgAddEmph) {
			t.Errorf("paired addition %q lacks bright background: %q", needle, l)
		}
	}
	checkGolden(t, "emph_block.golden", got)
}

// TestEmphasisSyntaxGolden puts the changed token inside a syntax-highlighted
// Go expression: the bright background must combine with a chroma foreground
// in a single SGR sequence, proving highlight colors survive emphasis.
func TestEmphasisSyntaxGolden(t *testing.T) {
	b := emphBranch("emph/syntax.go", gitdiff.Hunk{
		Header:   "@@ -1,4 +1,4 @@",
		OldStart: 1, OldLines: 4,
		NewStart: 1, NewLines: 4,
		Lines: mkLines(
			" func msg(a, b int) string {",
			"-\treturn fmt.Sprintf(\"v=%d\", a)",
			"+\treturn fmt.Sprintf(\"v=%d\", b)",
			" }",
		),
	})
	got := renderEmph(t, b, ColorAlways)
	if !bytes.Contains(got, []byte("\x1b[0;"+bgAddEmph+";38;2;")) {
		t.Error("no SGR combining bright addition background with a highlight foreground")
	}
	if !bytes.Contains(got, []byte("\x1b[0;"+bgDelEmph+";38;2;")) {
		t.Error("no SGR combining bright removal background with a highlight foreground")
	}
	checkGolden(t, "emph_syntax.golden", got)
}

// TestEmphasisColorNeverUnchanged asserts the plain path stays byte-identical
// for a fixture that would be emphasized with color on.
func TestEmphasisColorNeverUnchanged(t *testing.T) {
	b := emphBranch("emph/pair.go", gitdiff.Hunk{
		Header:   "@@ -1,4 +1,4 @@",
		OldStart: 1, OldLines: 4,
		NewStart: 1, NewLines: 4,
		Lines: mkLines(
			" func f() int {",
			"-\tx := 1",
			"+\tx := 2",
			" }",
		),
	})
	got := renderEmph(t, b, ColorNever)
	if bytes.ContainsRune(got, 0x1b) {
		t.Fatal("color=never output contains an escape sequence")
	}
}

func TestTokenizeWords(t *testing.T) {
	toks := tokenizeWords("ab1 +(cd")
	var texts []string
	for _, tok := range toks {
		texts = append(texts, tok.text)
	}
	want := []string{"ab1", " +(", "cd"}
	if !reflect.DeepEqual(texts, want) {
		t.Errorf("tokenizeWords = %q, want %q", texts, want)
	}
	if toks[2].start != 6 || toks[2].end != 8 {
		t.Errorf("byte offsets = [%d,%d), want [6,8)", toks[2].start, toks[2].end)
	}
	if tokenizeWords("") != nil {
		t.Error("tokenizeWords(\"\") must be nil")
	}
}

func TestPairRangesGate(t *testing.T) {
	// One changed token out of five stays under the gate.
	if del, add := pairRanges("a = 1", "a = 2"); del == nil || add == nil {
		t.Error("small change must be emphasized")
	}
	// A full rewrite exceeds 60% on both sides.
	if del, add := pairRanges("aa bb cc", "xx yy zz"); del != nil || add != nil {
		t.Error("full rewrite must not be emphasized")
	}
	// Empty sides never emphasize.
	if del, add := pairRanges("", "a"); del != nil || add != nil {
		t.Error("empty side must not be emphasized")
	}
}

func TestChangedTokenRangesMergesAdjacent(t *testing.T) {
	toks := []token{{"a", 0, 1}, {" ", 1, 2}, {"b", 2, 3}}
	got := changedTokenRanges(toks, []bool{true, true, false})
	want := []byteRange{{start: 0, end: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("changedTokenRanges = %v, want %v", got, want)
	}
}

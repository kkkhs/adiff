package render

import (
	"bufio"
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/gitdiff"
)

var update = flag.Bool("update", false, "rewrite golden files")

// mkLines builds hunk body lines from raw diff lines (origin marker first).
func mkLines(raw ...string) []gitdiff.Line {
	lines := make([]gitdiff.Line, len(raw))
	for i, s := range raw {
		if s == "" {
			lines[i] = gitdiff.Line{Origin: ' '}
			continue
		}
		lines[i] = gitdiff.Line{Origin: s[0], Content: s[1:]}
	}
	return lines
}

// fixtureBranch covers every rendering path: modified hunks with splits, a
// hunk with no annotation, new file, deleted file, rename, binary, generated
// files (both detection sources), and an unstaged section. The Go and Python
// sources include multi-line comments and docstrings so cross-line highlight
// state carry is exercised.
func fixtureBranch() *gitdiff.Branch {
	return &gitdiff.Branch{
		Name:    "pr/will/adder",
		BaseRef: "origin/main",
		Commits: []gitdiff.Commit{
			{
				ShortSHA: "abc1234",
				Subject:  "feat(math): add Add",
				Files: []gitdiff.File{
					{
						Path:    "internal/math/adder.go",
						OldPath: "internal/math/adder.go",
						Status:  gitdiff.StatusModified,
						Hunks: []gitdiff.Hunk{
							{
								Header:   "@@ -1,3 +1,11 @@",
								OldStart: 1, OldLines: 3,
								NewStart: 1, NewLines: 11,
								Lines: mkLines(
									" package math",
									" ",
									"+/*",
									"+Add returns the sum of two ints.",
									"+The comment spans several lines to",
									"+prove cross-line state carry works.",
									"+*/",
									"+func Add(a, b int) int {",
									"+\treturn a + b",
									"+}",
									" // Sub subtracts b from a.",
								),
							},
							{
								Header:   "@@ -20,3 +28,3 @@",
								OldStart: 20, OldLines: 3,
								NewStart: 28, NewLines: 3,
								Lines: mkLines(
									" func Sub(a, b int) int {",
									"-\treturn a - b - 0",
									"+\treturn a - b",
									" }",
								),
							},
						},
					},
				},
			},
			{
				ShortSHA: "def5678",
				Subject:  "chore: assets and codegen",
				Files: []gitdiff.File{
					{
						Path:    "cmd/tool/main.go",
						OldPath: "cmd/tool/main.go",
						Status:  gitdiff.StatusAdded,
						Hunks: []gitdiff.Hunk{
							{
								Header:   "@@ -0,0 +1,8 @@",
								OldStart: 0, OldLines: 0,
								NewStart: 1, NewLines: 8,
								Lines: mkLines(
									"+// Command tool prints a greeting.",
									"+package main",
									"+",
									"+import \"fmt\"",
									"+",
									"+func main() {",
									"+\tfmt.Println(\"hello\")",
									"+}",
								),
							},
						},
					},
					{
						Path:    "scripts/old.py",
						OldPath: "scripts/old.py",
						Status:  gitdiff.StatusDeleted,
						Hunks: []gitdiff.Hunk{
							{
								Header:   "@@ -1,6 +0,0 @@",
								OldStart: 1, OldLines: 6,
								NewStart: 0, NewLines: 0,
								Lines: mkLines(
									"-\"\"\"Legacy helper.",
									"-",
									"-Kept only for reference.",
									"-\"\"\"",
									"-def old():",
									"-    return 1",
								),
							},
						},
					},
					{
						Path:    "pkg/util/strings.go",
						OldPath: "pkg/util/str.go",
						Status:  gitdiff.StatusRenamed,
						Hunks: []gitdiff.Hunk{
							{
								Header:   "@@ -3,3 +3,3 @@",
								OldStart: 3, OldLines: 3,
								NewStart: 3, NewLines: 3,
								Lines: mkLines(
									" func Upper(s string) string {",
									"-\treturn strings.ToUpper(s)",
									"+\treturn strings.ToUpper(strings.TrimSpace(s))",
									" }",
								),
							},
						},
					},
					{
						Path:    "assets/logo.png",
						OldPath: "assets/logo.png",
						Status:  gitdiff.StatusModified,
						Binary:  true,
					},
					{
						Path:            "go.sum",
						OldPath:         "go.sum",
						Status:          gitdiff.StatusModified,
						Generated:       true,
						GeneratedReason: "well-known lockfile name",
						Hunks: []gitdiff.Hunk{
							{
								Header:   "@@ -1,3 +1,4 @@",
								OldStart: 1, OldLines: 3,
								NewStart: 1, NewLines: 4,
								Lines: mkLines(
									" example.com/a v1.0.0 h1:aaaa",
									"-example.com/b v1.0.0 h1:bbbb",
									"+example.com/b v1.1.0 h1:cccc",
									"+example.com/c v0.2.0 h1:dddd",
									" example.com/d v2.0.0 h1:eeee",
								),
							},
						},
					},
					{
						Path:    "gen/api/v1/api.pb.go",
						OldPath: "gen/api/v1/api.pb.go",
						Status:  gitdiff.StatusModified,
						Hunks: []gitdiff.Hunk{
							{
								Header:   "@@ -10,4 +10,4 @@",
								OldStart: 10, OldLines: 4,
								NewStart: 10, NewLines: 4,
								Lines: mkLines(
									" type Msg struct {",
									"-\tOld int",
									"+\tNew int",
									" }",
								),
							},
						},
					},
				},
			},
		},
		Unstaged: []gitdiff.File{
			{
				Path:    "README.md",
				OldPath: "README.md",
				Status:  gitdiff.StatusModified,
				Hunks: []gitdiff.Hunk{
					{
						Header:   "@@ -1,2 +1,2 @@",
						OldStart: 1, OldLines: 2,
						NewStart: 1, NewLines: 2,
						Lines: mkLines(
							" # adiff",
							"-old tagline",
							"+new tagline",
							`\ No newline at end of file`,
						),
					},
				},
			},
		},
	}
}

func fixtureWalkthrough() *adiffv1.Walkthrough {
	return &adiffv1.Walkthrough{
		Overview: "This branch introduces an Add helper alongside housekeeping: a small greeting command, " +
			"removal of a legacy script, a rename in pkg/util, and regenerated lockfile and protobuf code.",
		Commits: []*adiffv1.CommitAnnotation{
			{
				ShortSha: "abc1234",
				Intent:   "Adds the Add function with a documenting block comment. The second hunk simplifies Sub.",
				Files: []*adiffv1.FileAnnotation{
					{
						Path:      "internal/math/adder.go",
						Treatment: adiffv1.FileTreatment_FILE_TREATMENT_RENDER,
						Hunks: []*adiffv1.HunkAnnotation{
							{
								HunkIndex: 0,
								Segments: []*adiffv1.Segment{
									{EndLine: 7, Annotation: "A block comment documents Add; it spans several lines so the highlighter must carry comment state across line boundaries."},
									{EndLine: 0, Annotation: "The implementation itself is a one-liner."},
								},
							},
							// Hunk 1 deliberately unannotated: the dim
							// no-annotation marker must appear.
						},
					},
				},
			},
			{
				ShortSha:    "def5678",
				Intent:      "Housekeeping: a new command, a deleted script, a rename, binary and generated churn.",
				Discrepancy: "The message says chore, but cmd/tool/main.go adds new user-facing behavior.",
				Files: []*adiffv1.FileAnnotation{
					{
						Path:      "cmd/tool/main.go",
						Treatment: adiffv1.FileTreatment_FILE_TREATMENT_RENDER,
						Note:      "New entry point; prints a greeting and nothing else.",
					},
					{
						Path:      "pkg/util/strings.go",
						Treatment: adiffv1.FileTreatment_FILE_TREATMENT_RENDER,
						Hunks: []*adiffv1.HunkAnnotation{
							{
								HunkIndex: 0,
								Segments: []*adiffv1.Segment{
									{Annotation: "Trims whitespace before uppercasing."},
								},
							},
						},
					},
					{
						Path:       "go.sum",
						Treatment:  adiffv1.FileTreatment_FILE_TREATMENT_SKIP_GENERATED,
						SkipReason: "dependency bump for example.com/b and a new example.com/c",
					},
					{
						Path:       "gen/api/v1/api.pb.go",
						Treatment:  adiffv1.FileTreatment_FILE_TREATMENT_SKIP_GENERATED,
						SkipReason: "regenerated after the Msg field rename in the proto",
					},
					// scripts/old.py deliberately unannotated: whole-file
					// no-annotation marker must appear.
				},
			},
		},
		Unstaged: &adiffv1.CommitAnnotation{
			ShortSha: "",
			Intent:   "Rewords the README tagline.",
			Files: []*adiffv1.FileAnnotation{
				{
					Path:      "README.md",
					Treatment: adiffv1.FileTreatment_FILE_TREATMENT_RENDER,
					Hunks: []*adiffv1.HunkAnnotation{
						{
							HunkIndex: 0,
							Segments:  []*adiffv1.Segment{{Annotation: "Tagline only; note the missing trailing newline."}},
						},
					},
				},
			},
		},
	}
}

// invalidSegmentsWalkthrough returns annotations whose splits are all
// invalid in different ways, plus one valid leading segment.
func invalidSegmentsWalkthrough() *adiffv1.Walkthrough {
	return &adiffv1.Walkthrough{
		Commits: []*adiffv1.CommitAnnotation{
			{
				ShortSha: "abc1234",
				Files: []*adiffv1.FileAnnotation{
					{
						Path:      "internal/math/adder.go",
						Treatment: adiffv1.FileTreatment_FILE_TREATMENT_RENDER,
						Hunks: []*adiffv1.HunkAnnotation{
							{
								HunkIndex: 0,
								Segments: []*adiffv1.Segment{
									{EndLine: 5, Annotation: "Valid first segment."},
									{EndLine: 3, Annotation: "Dropped: not strictly increasing."},
									{EndLine: 99, Annotation: "Dropped: past the end of the hunk."},
								},
							},
							{
								HunkIndex: 1,
								Segments: []*adiffv1.Segment{
									// Zero end on a non-final segment is
									// invalid; both get dropped, so the hunk
									// renders whole with the marker.
									{EndLine: 0, Annotation: "Dropped: zero end before the final segment."},
									{EndLine: 2, Annotation: ""},
								},
							},
						},
					},
				},
			},
		},
	}
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v (run: go test ./internal/render/... -update)", err)
	}
	if !bytes.Equal(got, want) {
		i := 0
		for i < len(got) && i < len(want) && got[i] == want[i] {
			i++
		}
		lo, hi := i-40, i+40
		if lo < 0 {
			lo = 0
		}
		clip := func(b []byte) []byte {
			end := hi
			if end > len(b) {
				end = len(b)
			}
			if lo > len(b) {
				return nil
			}
			return b[lo:end]
		}
		t.Fatalf("output differs from %s at byte %d\n got: %q\nwant: %q\n(run: go test ./internal/render/... -update)",
			path, i, clip(got), clip(want))
	}
}

func render(t *testing.T, wt *adiffv1.Walkthrough, mode ColorMode) []byte {
	t.Helper()
	return renderBranch(t, fixtureBranch(), wt, mode)
}

func renderBranch(t *testing.T, b *gitdiff.Branch, wt *adiffv1.Walkthrough, mode ColorMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	err := Write(&buf, b, wt, Options{Color: mode, Width: 100})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	return buf.Bytes()
}

// patchBranch is what gitdiff.ParseStream builds from a headerless stream: a
// title of its own, no commits, and the files in the patch section under its
// own label.
func patchBranch() *gitdiff.Branch {
	return &gitdiff.Branch{
		Name:          "standard input",
		Title:         "Annotated diff: standard input (patch)",
		UnstagedLabel: "Patch",
		Unstaged: []gitdiff.File{
			{
				Path:    "internal/math/adder.go",
				OldPath: "internal/math/adder.go",
				Status:  gitdiff.StatusModified,
				Hunks: []gitdiff.Hunk{
					{
						Header:   "@@ -20,3 +20,3 @@",
						OldStart: 20, OldLines: 3,
						NewStart: 20, NewLines: 3,
						Lines: mkLines(
							" func Sub(a, b int) int {",
							"-\treturn a - b - 0",
							"+\treturn a - b",
							" }",
						),
					},
				},
			},
			{
				Path:    "README.md",
				OldPath: "README.md",
				Status:  gitdiff.StatusModified,
				Hunks: []gitdiff.Hunk{
					{
						Header:   "@@ -1,2 +1,2 @@",
						OldStart: 1, OldLines: 2,
						NewStart: 1, NewLines: 2,
						Lines: mkLines(
							" # adiff",
							"-old tagline",
							"+new tagline",
						),
					},
				},
			},
		},
	}
}

// patchWalkthrough annotates the patch section the way annotate does for a
// commit-less request: an overview, an empty short SHA, and one of the two
// files left unannotated.
func patchWalkthrough() *adiffv1.Walkthrough {
	return &adiffv1.Walkthrough{
		Overview: "A patch on standard input: one arithmetic simplification and a README tagline.",
		Unstaged: &adiffv1.CommitAnnotation{
			ShortSha: "",
			Intent:   "Drops a redundant term from Sub and rewords the tagline.",
			Files: []*adiffv1.FileAnnotation{
				{
					Path:      "internal/math/adder.go",
					Treatment: adiffv1.FileTreatment_FILE_TREATMENT_RENDER,
					Hunks: []*adiffv1.HunkAnnotation{
						{
							HunkIndex: 0,
							Segments:  []*adiffv1.Segment{{Annotation: "Subtracting zero was a no-op."}},
						},
					},
				},
			},
		},
	}
}

// TestWriteGoldenStdinPatch renders the stream-parsed shape: the title and the
// section label both come from the Branch instead of the commit-count default.
// Plain mode only; both new paths go through sgrBold, which full_color.golden
// already covers.
func TestWriteGoldenStdinPatch(t *testing.T) {
	got := renderBranch(t, patchBranch(), patchWalkthrough(), ColorNever)
	if !bytes.Contains(got, []byte("Annotated diff: standard input (patch)")) {
		t.Fatalf("title missing from output:\n%s", got)
	}
	checkGolden(t, "stdin_patch.golden", got)
}

func TestWriteGoldenColor(t *testing.T) {
	checkGolden(t, "full_color.golden", render(t, fixtureWalkthrough(), ColorAlways))
}

func TestWriteGoldenNever(t *testing.T) {
	got := render(t, fixtureWalkthrough(), ColorNever)
	if bytes.ContainsRune(got, 0x1b) {
		t.Fatal("color=never output contains an escape sequence")
	}
	checkGolden(t, "full_plain.golden", got)
}

func TestWriteGoldenNilWalkthrough(t *testing.T) {
	got := render(t, nil, ColorAlways)
	if bytes.Contains(got, []byte("(no annotation)")) {
		t.Fatal("nil walkthrough must not spray no-annotation markers")
	}
	checkGolden(t, "nil_walkthrough.golden", got)
}

func TestWriteGoldenInvalidSegments(t *testing.T) {
	checkGolden(t, "invalid_segments.golden", render(t, invalidSegmentsWalkthrough(), ColorAlways))
}

func TestParseColorMode(t *testing.T) {
	for in, want := range map[string]ColorMode{"auto": ColorAuto, "": ColorAuto, "always": ColorAlways, "never": ColorNever} {
		got, err := ParseColorMode(in)
		if err != nil || got != want {
			t.Errorf("ParseColorMode(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseColorMode("sometimes"); err == nil {
		t.Error("ParseColorMode(\"sometimes\") did not error")
	}
}

func TestWrap(t *testing.T) {
	got := wrap("alpha beta gamma", 5)
	// Width floors at 20, so everything fits on one line here.
	if len(got) != 1 {
		t.Fatalf("wrap floored width: got %d lines %q", len(got), got)
	}
	got = wrap("one two three four five six seven eight nine", 20)
	for _, l := range got {
		if len(l) > 20 {
			t.Errorf("wrapped line exceeds width: %q", l)
		}
	}
}

func TestExpandTabs(t *testing.T) {
	if got := expandTabs("\tx"); got != "        x" {
		t.Errorf("expandTabs(\\tx) = %q", got)
	}
	if got := expandTabs("ab\tc"); got != "ab      c" {
		t.Errorf("expandTabs(ab\\tc) = %q", got)
	}
}

func TestAnnotationBlockQuote(t *testing.T) {
	long := strings.Repeat("word ", 60)
	for _, width := range []int{80, 200} {
		var buf bytes.Buffer
		r := &renderer{w: bufio.NewWriter(&buf), width: width}
		r.annotation(11, long)
		if err := r.w.Flush(); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
		if len(lines) < 2 {
			t.Fatalf("width %d: annotation did not wrap: %q", width, lines)
		}
		for _, l := range lines {
			if !strings.HasPrefix(l, strings.Repeat(" ", 11)+annotationRail+" ") {
				t.Errorf("width %d: line missing rail: %q", width, l)
			}
			if n := utf8.RuneCountInString(l); n > maxAnnotationWidth+13 {
				t.Errorf("width %d: line runs to %d columns: %q", width, n, l)
			}
		}
	}
}

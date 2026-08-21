package gitdiff

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestParsePatchTestdata parses captured `git log -p` and `git diff` output
// (real git 2.53 output committed under testdata/) and checks the sections it
// reconstructs.
func TestParsePatchTestdata(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		wantTitle   string
		wantPatch   []string // paths in the patch section
		wantCommits []Commit // ShortSHA, Subject, Body, and file paths only
		wantFiles   [][]string
	}{
		{
			name:      "three commits",
			in:        readTestdata(t, "log_three_commits.log"),
			wantTitle: "Annotated diff: standard input (3 commits)",
			wantCommits: []Commit{
				{
					ShortSHA: "bc36e0f",
					Subject:  "feat: change beta",
					Body:     "Body paragraph explaining the change.",
				},
				{ShortSHA: "1903ab7", Subject: "chore: add go.sum"},
				{
					ShortSHA: "49552c0",
					Subject:  "docs: show an indented example",
					Body: "Run it like this:\n\n" +
						"    adiff --annotate=never -- internal/\n\n" +
						"That prints the walkthrough with no model call.",
				},
			},
			wantFiles: [][]string{{"f.txt"}, {"go.sum"}, {"f.txt"}},
		},
		{
			name:      "plain diff with no commit headers",
			in:        readTestdata(t, "modify_add.diff"),
			wantTitle: "Annotated diff: standard input (patch)",
			wantPatch: []string{"a.txt", "b.txt", "gen.go"},
		},
		{
			name:      "decorated header",
			in:        readTestdata(t, "log_decorate.log"),
			wantTitle: "Annotated diff: standard input (1 commit)",
			wantCommits: []Commit{{
				ShortSHA: "49552c0",
				Subject:  "docs: show an indented example",
				Body: "Run it like this:\n\n" +
					"    adiff --annotate=never -- internal/\n\n" +
					"That prints the walkthrough with no model call.",
			}},
			wantFiles: [][]string{{"f.txt"}},
		},
		{
			name:      "merge commit contributing no files",
			in:        readTestdata(t, "log_merge.log"),
			wantTitle: "Annotated diff: standard input (1 commit)",
			wantCommits: []Commit{{
				ShortSHA: "517b944",
				Subject:  "Merge branch 'side' into feature",
			}},
			wantFiles: [][]string{nil},
		},
		{
			name:      "files before the first commit header",
			in:        readTestdata(t, "modify_add.diff") + "\n" + readTestdata(t, "log_decorate.log"),
			wantTitle: "Annotated diff: standard input (1 commit, patch)",
			wantPatch: []string{"a.txt", "b.txt", "gen.go"},
			wantCommits: []Commit{{
				ShortSHA: "49552c0",
				Subject:  "docs: show an indented example",
				Body: "Run it like this:\n\n" +
					"    adiff --annotate=never -- internal/\n\n" +
					"That prints the walkthrough with no model call.",
			}},
			wantFiles: [][]string{{"f.txt"}},
		},
		{
			name:      "graph output carries no parsable headers",
			in:        readTestdata(t, "log_graph.log"),
			wantTitle: "Annotated diff: standard input",
		},
		{
			name:      "empty input",
			in:        "",
			wantTitle: "Annotated diff: standard input",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := parsePatch(tt.in)
			if b.Name != "standard input" {
				t.Errorf("Name = %q, want %q", b.Name, "standard input")
			}
			if b.BaseRef != "" {
				t.Errorf("BaseRef = %q, want empty: a patch names no base", b.BaseRef)
			}
			if b.UnstagedLabel != "Patch" {
				t.Errorf("UnstagedLabel = %q, want %q", b.UnstagedLabel, "Patch")
			}
			if b.Title != tt.wantTitle {
				t.Errorf("Title = %q, want %q", b.Title, tt.wantTitle)
			}
			if got := paths(b.Unstaged); !reflect.DeepEqual(got, tt.wantPatch) {
				t.Errorf("patch section = %v, want %v", got, tt.wantPatch)
			}
			if len(b.Commits) != len(tt.wantCommits) {
				t.Fatalf("got %d commits, want %d: %+v", len(b.Commits), len(tt.wantCommits), b.Commits)
			}
			for i, want := range tt.wantCommits {
				got := b.Commits[i]
				if got.ShortSHA != want.ShortSHA || got.Subject != want.Subject || got.Body != want.Body {
					t.Errorf("commit %d = {%q, %q, %q}, want {%q, %q, %q}",
						i, got.ShortSHA, got.Subject, got.Body,
						want.ShortSHA, want.Subject, want.Body)
				}
				if p := paths(got.Files); !reflect.DeepEqual(p, tt.wantFiles[i]) {
					t.Errorf("commit %d files = %v, want %v", i, p, tt.wantFiles[i])
				}
			}
		})
	}
}

// TestParsePatchGeneratedAndContent guards two properties the rest of adiff
// depends on: stream-parsed files go through generated detection, as the
// collect paths do, and every hunk carries the verbatim body that annotate's
// per-commit cache key hashes.
func TestParsePatchGeneratedAndContent(t *testing.T) {
	b := parsePatch(readTestdata(t, "log_three_commits.log"))
	var found bool
	for _, c := range b.Commits {
		for _, f := range c.Files {
			if f.Path == "go.sum" {
				found = true
				if !f.Generated {
					t.Errorf("go.sum Generated = false, want true (%q)", f.GeneratedReason)
				}
			}
			for i, h := range f.Hunks {
				if h.Content == "" {
					t.Errorf("%s hunk %d has empty Content", f.Path, i)
				}
			}
		}
	}
	if !found {
		t.Fatal("no go.sum in the parsed stream")
	}
}

// TestParsePatchCollidingSHAs falls back to full hashes when two sections
// share a seven-character prefix, so no two commits collapse onto one key.
func TestParsePatchCollidingSHAs(t *testing.T) {
	in := "commit abc1234000000000000000000000000000000001\n" +
		"Author: Test <test@example.com>\n\n    first\n\n" +
		"commit abc1234000000000000000000000000000000002\n" +
		"Author: Test <test@example.com>\n\n    second\n\n"
	b := parsePatch(in)
	if len(b.Commits) != 2 {
		t.Fatalf("got %d commits, want 2", len(b.Commits))
	}
	want := []string{
		"abc1234000000000000000000000000000000001",
		"abc1234000000000000000000000000000000002",
	}
	got := []string{b.Commits[0].ShortSHA, b.Commits[1].ShortSHA}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SHAs = %v, want the full hashes %v", got, want)
	}
}

// TestParsePatchCombinedDiffs checks that the combined diffs git emits for a
// merge are dropped rather than half-parsed: their ---/+++ lines look like an
// ordinary file header and would otherwise rewrite the paths of the file
// before them.
func TestParsePatchCombinedDiffs(t *testing.T) {
	b := parsePatch(readTestdata(t, "log_cc.log"))
	if len(b.Commits) != 3 {
		t.Fatalf("got %d commits, want 3: %+v", len(b.Commits), b.Commits)
	}
	if p := paths(b.Commits[0].Files); !reflect.DeepEqual(p, []string{"f.txt"}) {
		t.Errorf("first commit files = %v, want [f.txt]", p)
	}
	for _, c := range b.Commits[1:] {
		if len(c.Files) != 0 {
			t.Errorf("merge %s carries %v, want no files", c.ShortSHA, paths(c.Files))
		}
	}

	// The same capture's combined block moved in behind a real file, which
	// is the arrangement that would corrupt the file before it.
	cc := readTestdata(t, "log_cc.log")
	combined := cc[strings.Index(cc, "diff --cc f.txt"):]
	plain := readTestdata(t, "modify_add.diff")
	files := parsePatch(plain + combined).Unstaged
	if p := paths(files); !reflect.DeepEqual(p, []string{"a.txt", "b.txt", "gen.go"}) {
		t.Fatalf("files = %v, want the three real files untouched", p)
	}
	last := files[len(files)-1]
	if last.Path != "gen.go" || last.OldPath != "gen.go" {
		t.Errorf("last file = {%q, %q}, want gen.go on both sides", last.Path, last.OldPath)
	}
}

// TestStreamMatchesCollect is the parity check: the commits ParseStream
// reconstructs from `git log -p` are the commits Collect builds from the same
// history, field for field.
func TestStreamMatchesCollect(t *testing.T) {
	isolateGitEnv(t)
	work := t.TempDir()
	gitT(t, work, "init", "-q")
	writeFile(t, filepath.Join(work, "main.txt"), twentyLines)
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "base")

	gitT(t, work, "switch", "-q", "-c", "feature")
	edited := strings.Replace(twentyLines, "beta\n", "beta changed\n", 1)
	edited = strings.Replace(edited, "sigma\n", "sigma changed\n", 1)
	writeFile(t, filepath.Join(work, "main.txt"), edited)
	writeFile(t, filepath.Join(work, "gen.go"), "// Code generated by adiff-test. DO NOT EDIT.\npackage gen\n")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "feat: change lines", "-m", "Body paragraph.")
	gitT(t, work, "mv", "main.txt", "moved.txt")
	writeFile(t, filepath.Join(work, "moved.txt"), strings.Replace(edited, "epsilon", "epsilon moved", 1))
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "rename and edit")

	collected, err := Collect(work, "main", DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	logOut := gitT(t, work, "log", "-p", "--reverse", "-M", "main..HEAD")
	streamed := parsePatch(logOut)

	if len(streamed.Unstaged) != 0 {
		t.Errorf("patch section = %v, want empty: every file belongs to a commit", paths(streamed.Unstaged))
	}
	if !reflect.DeepEqual(streamed.Commits, collected.Commits) {
		t.Errorf("stream commits differ from collected:\nstream:    %+v\ncollected: %+v",
			streamed.Commits, collected.Commits)
	}
}

// paths lists the files' current paths, nil for none, for compact assertions.
func paths(files []File) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

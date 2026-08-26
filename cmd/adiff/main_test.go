package main

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// TestParseOptionsModes covers the mode arguments: the default branch form,
// an explicit base ref, two-dot ranges and their rejections, pr mode and its
// argument validation, and the reservation of a bare "-" for standard input.
// parseOptions runs no git command, so every case is hermetic.
func TestParseOptionsModes(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    options
		wantErr string // substring; empty means the parse must succeed
	}{
		{
			name: "no arguments",
			args: nil,
			want: options{annotate: "auto", color: "auto"},
		},
		{
			name: "base ref",
			args: []string{"origin/main"},
			want: options{baseRef: "origin/main", annotate: "auto", color: "auto"},
		},
		{
			name: "two-dot range",
			args: []string{"v0.1.0..HEAD"},
			want: options{baseRef: "v0.1.0", headRef: "HEAD", annotate: "auto", color: "auto"},
		},
		{
			name:    "three-dot range",
			args:    []string{"main...HEAD"},
			wantErr: "three-dot ranges are not supported",
		},
		{
			name:    "range missing head",
			args:    []string{"main.."},
			wantErr: "must name both sides",
		},
		{
			name:    "range missing base",
			args:    []string{"..HEAD"},
			wantErr: "must name both sides",
		},
		{
			name: "pr mode",
			args: []string{"pr", "1234"},
			want: options{prNumber: 1234, annotate: "auto", color: "auto"},
		},
		{
			name:    "pr without a number",
			args:    []string{"pr"},
			wantErr: "exactly one pull request number",
		},
		{
			name:    "pr with two numbers",
			args:    []string{"pr", "1", "2"},
			wantErr: "exactly one pull request number",
		},
		{
			name:    "pr with a non-numeric argument",
			args:    []string{"pr", "seven"},
			wantErr: "invalid pull request number",
		},
		{
			name:    "pr with a zero number",
			args:    []string{"pr", "0"},
			wantErr: "invalid pull request number",
		},
		{
			name:    "two base refs",
			args:    []string{"main", "other"},
			wantErr: "at most one base ref",
		},
		{
			name:    "negative jobs",
			args:    []string{"--jobs=-1"},
			wantErr: "invalid --jobs value -1",
		},
		{
			name: "backend flag",
			args: []string{"--backend=claude"},
			want: options{annotate: "auto", backend: "claude", color: "auto"},
		},
		{
			name:    "single-dash long flag",
			args:    []string{"-annotate=never"},
			wantErr: "write --annotate with two dashes",
		},
		{
			name:    "unknown flag",
			args:    []string{"--nope"},
			wantErr: "unknown flag",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOptions(tt.args, io.Discard)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("want error containing %q, got options %+v", tt.wantErr, got)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %q, want it to contain %q", err, tt.wantErr)
				}
				var ue *usageError
				if !errors.As(err, &ue) {
					t.Errorf("error %v is not a *usageError, so run would not print usage", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseOptions: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseOptions = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestParseOptionsInterspersed pins the behaviour that replaced
// parseInterleaved: a flag after a positional argument parses the same as one
// before it, in every mode.
func TestParseOptionsInterspersed(t *testing.T) {
	pairs := [][2][]string{
		{{"--no-pager", "pr", "7"}, {"pr", "7", "--no-pager"}},
		{{"--annotate=never", "origin/main"}, {"origin/main", "--annotate=never"}},
		{{"--jobs", "2", "a..b"}, {"a..b", "--jobs", "2"}},
	}
	for _, p := range pairs {
		before, err := parseOptions(p[0], io.Discard)
		if err != nil {
			t.Fatalf("parseOptions(%v): %v", p[0], err)
		}
		after, err := parseOptions(p[1], io.Discard)
		if err != nil {
			t.Fatalf("parseOptions(%v): %v", p[1], err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Errorf("%v parsed as %+v, %v as %+v", p[0], before, p[1], after)
		}
	}
}

// TestParseOptionsStdinReserved checks that "-" is a mode of its own: it
// takes no other argument, and it never falls through to base ref handling.
func TestParseOptionsStdinReserved(t *testing.T) {
	tests := [][]string{
		{"-", "origin/main"},
		{"origin/main", "-"},
		{"pr", "7", "-"},
		{"-", "--", "internal/render/"},
	}
	for _, args := range tests {
		if _, err := parseOptions(args, io.Discard); err == nil ||
			!strings.Contains(err.Error(), "takes no other arguments") {
			t.Errorf("parseOptions(%v) err = %v, want the standard input reservation", args, err)
		}
	}
	// A bare "-" selects stdin mode and is never read as a base ref.
	got, err := parseOptions([]string{"-"}, io.Discard)
	if err != nil {
		t.Fatalf("parseOptions(-): %v", err)
	}
	if !got.stdin || got.baseRef != "" {
		t.Errorf("parseOptions(-) = %+v, want stdin mode with no base ref", got)
	}
}

// TestRunExitCodes covers the exit codes run owns before any git command
// runs: version and help succeed, a bad command line is 2.
func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"version", []string{"--version"}, 0},
		{"help", []string{"--help"}, 0},
		{"unknown flag", []string{"--nope"}, 2},
		{"two positionals", []string{"main", "other"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(tt.args, strings.NewReader(""), &stdout, &stderr)
			if got != tt.want {
				t.Errorf("run(%v) = %d, want %d (stderr: %s)", tt.args, got, tt.want, stderr.String())
			}
			if tt.want == 2 && !strings.Contains(stderr.String(), "usage: adiff") {
				t.Errorf("run(%v) stderr = %q, want the usage block", tt.args, stderr.String())
			}
		})
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("--version = %d", code)
	}
	if !strings.HasPrefix(stdout.String(), "adiff ") {
		t.Errorf("--version stdout = %q, want a version line", stdout.String())
	}
}

// TestParseOptionsDiffFlags covers the git-native pass-through flags: the
// three spellings of a context count agree, an absent -U leaves the count
// unset so git's own default (and the user's diff.context) survives,
// shorthands cluster, and everything after -- is a pathspec even when it
// looks like a flag.
func TestParseOptionsDiffFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want gitdiff.DiffOptions
	}{
		{
			name: "attached shorthand",
			args: []string{"-U10"},
			want: gitdiff.DiffOptions{Unified: 10, UnifiedSet: true},
		},
		{
			name: "separated shorthand",
			args: []string{"-U", "10"},
			want: gitdiff.DiffOptions{Unified: 10, UnifiedSet: true},
		},
		{
			name: "long form",
			args: []string{"--unified=10"},
			want: gitdiff.DiffOptions{Unified: 10, UnifiedSet: true},
		},
		{
			name: "zero context",
			args: []string{"-U0"},
			want: gitdiff.DiffOptions{Unified: 0, UnifiedSet: true},
		},
		{
			name: "no context flag",
			args: nil,
			want: gitdiff.DiffOptions{},
		},
		{
			name: "clustered shorthands",
			args: []string{"-wb"},
			want: gitdiff.DiffOptions{IgnoreAllSpace: true, IgnoreSpaceChange: true},
		},
		{
			name: "blank lines and a pathspec",
			args: []string{"--ignore-blank-lines", "--", "internal/render/"},
			want: gitdiff.DiffOptions{IgnoreBlankLines: true, Pathspecs: []string{"internal/render/"}},
		},
		{
			name: "a pathspec that looks like a flag",
			args: []string{"--", "-w"},
			want: gitdiff.DiffOptions{Pathspecs: []string{"-w"}},
		},
		{
			name: "base ref with pathspecs",
			args: []string{"origin/main", "--", "cmd/", "internal/"},
			want: gitdiff.DiffOptions{Pathspecs: []string{"cmd/", "internal/"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOptions(tt.args, io.Discard)
			if err != nil {
				t.Fatalf("parseOptions(%v): %v", tt.args, err)
			}
			if !reflect.DeepEqual(got.diff, tt.want) {
				t.Errorf("diff options = %+v, want %+v", got.diff, tt.want)
			}
		})
	}
}

// TestParseOptionsDiffFlagErrors covers the two rejections: a negative
// context count, and diff options paired with standard input, where no git
// command runs to receive them.
func TestParseOptionsDiffFlagErrors(t *testing.T) {
	tests := []struct {
		args    []string
		wantErr string
	}{
		{[]string{"-U", "-2"}, "invalid -U value -2"},
		{[]string{"-", "-w"}, "git diff options do not apply"},
		{[]string{"-", "-U5"}, "git diff options do not apply"},
	}
	for _, tt := range tests {
		if _, err := parseOptions(tt.args, io.Discard); err == nil ||
			!strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("parseOptions(%v) err = %v, want %q", tt.args, err, tt.wantErr)
		}
	}
}

// TestParseOptionsAnnotateLast checks the encounter-order tracking that makes
// --ai and --annotate resolve last-wins, and that --ai=false chooses nothing.
func TestParseOptionsAnnotateLast(t *testing.T) {
	tests := []struct {
		args     []string
		wantLast string
		wantFlag string
	}{
		{nil, "", "auto"},
		{[]string{"--ai"}, "ai", "auto"},
		{[]string{"--annotate=never"}, "annotate", "never"},
		{[]string{"--ai", "--annotate=never"}, "annotate", "never"},
		{[]string{"--annotate=never", "--ai"}, "ai", "never"},
		{[]string{"--ai=false"}, "", "auto"},
		{[]string{"--annotate=auto"}, "annotate", "auto"},
	}
	for _, tt := range tests {
		got, err := parseOptions(tt.args, io.Discard)
		if err != nil {
			t.Fatalf("parseOptions(%v): %v", tt.args, err)
		}
		if got.annotateLast != tt.wantLast || got.annotate != tt.wantFlag {
			t.Errorf("parseOptions(%v) last = %q, --annotate = %q; want %q, %q",
				tt.args, got.annotateLast, got.annotate, tt.wantLast, tt.wantFlag)
		}
	}
}

// TestResolveAnnotate covers the precedence rule: whichever flag came last
// wins, an explicit flag beats the environment, and neither choosing leaves
// the mode to the caller as "".
func TestResolveAnnotate(t *testing.T) {
	tests := []struct {
		name            string
		flag, last, env string
		want            string
		wantErr         string
	}{
		{name: "nothing chosen", flag: "auto", want: ""},
		{name: "ai", flag: "auto", last: "ai", want: "always"},
		{name: "explicit never", flag: "never", last: "annotate", want: "never"},
		{name: "explicit auto", flag: "auto", last: "annotate", want: "auto"},
		{name: "ai after annotate", flag: "never", last: "ai", want: "always"},
		{name: "annotate after ai", flag: "never", last: "annotate", want: "never"},
		{name: "environment alone", flag: "auto", env: "never", want: "never"},
		{name: "flag beats environment", flag: "always", last: "annotate", env: "never", want: "always"},
		{name: "ai beats environment", flag: "auto", last: "ai", env: "never", want: "always"},
		{name: "invalid environment", flag: "auto", env: "alway", wantErr: "$ADIFF_ANNOTATE"},
		{name: "invalid flag", flag: "alway", last: "annotate", wantErr: "--annotate value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveAnnotate(tt.flag, tt.last, tt.env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to name %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("resolveAnnotate(%q, %q, %q) = %q, want %q",
					tt.flag, tt.last, tt.env, got, tt.want)
			}
		})
	}
}

func TestResolveBackend(t *testing.T) {
	tests := []struct {
		name      string
		flag, env string
		want      string
		wantErr   string
	}{
		{name: "default", want: "claude"},
		{name: "environment", env: "claude", want: "claude"},
		{name: "flag beats environment", flag: "claude", env: "bogus", want: "claude"},
		{name: "invalid environment", env: "codex", wantErr: "$ADIFF_BACKEND"},
		{name: "invalid flag", flag: "codex", wantErr: "--backend value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveBackend(tt.flag, tt.env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to name %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("resolveBackend(%q, %q) = %q, want %q", tt.flag, tt.env, got, tt.want)
			}
		})
	}
}

// TestRunAnnotateEnvExitCode checks that a bad $ADIFF_ANNOTATE stops the run
// with the same exit code an invalid --annotate gets, before any git command.
func TestRunAnnotateEnvExitCode(t *testing.T) {
	t.Setenv("ADIFF_ANNOTATE", "alway")
	var stdout, stderr bytes.Buffer
	if code := run(nil, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Errorf("run = %d, want 2 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "ADIFF_ANNOTATE") {
		t.Errorf("stderr = %q, want it to name the environment variable", stderr.String())
	}
}

// TestRunBackendEnvExitCode checks that a bad $ADIFF_BACKEND stops the run
// before any git command.
func TestRunBackendEnvExitCode(t *testing.T) {
	t.Setenv("ADIFF_BACKEND", "codex")
	var stdout, stderr bytes.Buffer
	if code := run(nil, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Errorf("run = %d, want 2 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "ADIFF_BACKEND") {
		t.Errorf("stderr = %q, want it to name the environment variable", stderr.String())
	}
}

// canned is `git log -p` output for two commits, the shape stdin mode parses.
const canned = `commit 1111111111111111111111111111111111111111
Author: Test <test@example.com>
Date:   Thu Aug 20 12:00:00 2026 -0400

    feat: first commit

diff --git a/f.txt b/f.txt
index 600d48a..c901fc1 100644
--- a/f.txt
+++ b/f.txt
@@ -1,2 +1,2 @@
 alpha
-beta
+beta changed

commit 2222222222222222222222222222222222222222
Author: Test <test@example.com>
Date:   Thu Aug 20 12:00:00 2026 -0400

    docs: second commit

diff --git a/README.md b/README.md
new file mode 100644
index 0000000..9c6f821
--- /dev/null
+++ b/README.md
@@ -0,0 +1 @@
+hello
`

// TestRunStdin renders a diff read from the injected reader. No git command
// runs, and the absent skip note is what proves stdin resolved the annotation
// default to never rather than to auto.
func TestRunStdin(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-", "--no-pager", "--color=never"}, strings.NewReader(canned), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0 (stderr: %s)", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"Annotated diff: standard input (2 commits)",
		"Commit 1/2 -- 1111111 feat: first commit",
		"Commit 2/2 -- 2222222 docs: second commit",
		"+  beta changed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(stderr.String(), "skipping annotation") {
		t.Errorf("stderr = %q, want no auto-mode skip note: stdin defaults to never", stderr.String())
	}
}

// TestRunStdinEmpty exits 1 on input that carries no diff, naming what the
// mode expects to be fed.
func TestRunStdinEmpty(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-", "--no-pager"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run = %d, want 1 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "no diff on standard input") {
		t.Errorf("stderr = %q, want the empty-input message", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing rendered", stdout.String())
	}
}

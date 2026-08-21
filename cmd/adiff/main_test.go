package main

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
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
	// A bare "-" is a usage error only because stdin mode is unimplemented;
	// what matters here is that it is never read as a base ref.
	got, err := parseOptions([]string{"-"}, io.Discard)
	if err == nil {
		t.Fatalf("parseOptions(-) = %+v, want an error until stdin mode lands", got)
	}
	if got.baseRef == "-" {
		t.Errorf("- resolved as a base ref")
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

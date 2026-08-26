package annotate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// The ordered stub in stub_test.go replays responses by arrival order, which
// is nondeterministic once the per-commit pool runs concurrently. keyedStub
// is the concurrency-safe variant: each call picks its response by searching
// the prompt for the first matching key, so calls can arrive and complete in
// any order. Every prompt lands in a uniquely named file, so recording never
// races either.
type keyedStub struct {
	t   *testing.T
	dir string
}

// keyedResponse arms one keyed reply. An empty response makes the stub exit
// nonzero for that key (a backend failure); a nonzero delay makes it sleep
// before answering, forcing completion order to differ from request order.
type keyedResponse struct {
	key      string
	response string
	delay    time.Duration
}

// newKeyedStub installs the keyed stub binary ahead of the real PATH. Keys
// are checked in the order given, so put the most specific first (the
// overview prompt contains every commit's SHA; match it on "messages only"
// before any SHA key).
func newKeyedStub(t *testing.T, responses []keyedResponse) *keyedStub {
	t.Helper()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var keys strings.Builder
	for i, r := range responses {
		idx := fmt.Sprintf("%d", i)
		if r.response == "" {
			idx = "FAIL"
		} else {
			name := filepath.Join(dir, fmt.Sprintf("keyed-%d.json", i))
			if err := os.WriteFile(name, []byte(r.response), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		delay := "0"
		if r.delay > 0 {
			delay = fmt.Sprintf("%.3f", r.delay.Seconds())
		}
		fmt.Fprintf(&keys, "%s|%s|%s\n", r.key, idx, delay)
	}
	if err := os.WriteFile(filepath.Join(dir, "keys.txt"), []byte(keys.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	script := fmt.Sprintf(`#!/bin/sh
dir=%q
p=$(mktemp "$dir/promptXXXXXXXX")
cat > "$p"
mv "$p" "$p.prompt"
p="$p.prompt"
while IFS='|' read -r key idx delay; do
  if grep -qF -- "$key" "$p"; then
    if [ "$delay" != "0" ]; then sleep "$delay"; fi
    if [ "$idx" = "FAIL" ]; then exit 3; fi
    exec cat "$dir/keyed-$idx.json"
  fi
done < "$dir/keys.txt"
echo "no key matched" >&2
exit 4
`, dir)
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &keyedStub{t: t, dir: dir}
}

// calls is the number of stub invocations, counted by recorded prompt files.
func (s *keyedStub) calls() int {
	s.t.Helper()
	return len(s.prompts())
}

// prompts returns every recorded prompt, in no particular order.
func (s *keyedStub) prompts() []string {
	s.t.Helper()
	matches, err := filepath.Glob(filepath.Join(s.dir, "*.prompt"))
	if err != nil {
		s.t.Fatal(err)
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		raw, err := os.ReadFile(m)
		if err != nil {
			s.t.Fatal(err)
		}
		out = append(out, string(raw))
	}
	return out
}

// sixCommitBranch is a six-commit fixture for pool tests. Each commit's hunk
// carries a unique marker ("func F<i>") that appears only in that commit's
// per-commit prompt, never in the stripped overview prompt.
func sixCommitBranch() *gitdiff.Branch {
	b := &gitdiff.Branch{Name: "pr/will/parallel", BaseRef: "origin/main"}
	for i := 1; i <= 6; i++ {
		b.Commits = append(b.Commits, gitdiff.Commit{
			ShortSHA: parallelSHA(i),
			Subject:  fmt.Sprintf("feat: step %d", i),
			Files: []gitdiff.File{{
				Path: fmt.Sprintf("f%d.go", i), OldPath: fmt.Sprintf("f%d.go", i), Status: gitdiff.StatusAdded,
				Hunks: []gitdiff.Hunk{{
					Header:  "@@ -0,0 +1,1 @@",
					Content: fmt.Sprintf("+func F%d() {}\n", i),
				}},
			}},
		})
	}
	return b
}

func parallelSHA(i int) string {
	return fmt.Sprintf("aaa000%d", i)
}

// parallelResponses arms one keyed reply per sixCommitBranch commit plus the
// overview. delays maps commit number to an answer delay; failing marks
// commit numbers whose calls exit nonzero.
func parallelResponses(delays map[int]time.Duration, failing map[int]bool) []keyedResponse {
	// The overview key goes first: its prompt contains every SHA, so a SHA
	// key must never get the chance to claim it.
	out := []keyedResponse{{key: "messages only", response: envelope(`{"overview": "parallel overview"}`)}}
	for i := 1; i <= 6; i++ {
		r := keyedResponse{key: fmt.Sprintf("%q", parallelSHA(i)), delay: delays[i]}
		if !failing[i] {
			r.response = envelope(fmt.Sprintf(`{"commits": [{"shortSha": %q, "intent": "intent %d"}]}`, parallelSHA(i), i))
		}
		out = append(out, r)
	}
	return out
}

// lowerChunkThreshold forces the per-commit path for the test's duration.
func lowerChunkThreshold(t *testing.T) {
	t.Helper()
	old := chunkThreshold
	chunkThreshold = 1
	t.Cleanup(func() { chunkThreshold = old })
}

// assertCommitOrder checks the walkthrough carries exactly the given commit
// numbers, in request order, each with its armed intent.
func assertCommitOrder(t *testing.T, commits []string, want []int) {
	t.Helper()
	if len(commits) != len(want) {
		t.Fatalf("commits = %v, want %d entries", commits, len(want))
	}
	for i, n := range want {
		if commits[i] != parallelSHA(n) {
			t.Errorf("commit %d = %q, want %q", i, commits[i], parallelSHA(n))
		}
	}
}

func TestParallelAnnotatesAllChunks(t *testing.T) {
	lowerChunkThreshold(t)
	s := newKeyedStub(t, parallelResponses(nil, nil))
	opts, stderr := runOpts(t)
	opts.Jobs = 4

	w, err := Run(context.Background(), sixCommitBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 7 {
		t.Fatalf("calls = %d, want 6 commits + overview", got)
	}

	// Set assertion over the recorded prompts: exactly one per-commit
	// request per commit (identified by its hunk marker, which the stripped
	// overview prompt never contains) and exactly one overview request.
	prompts := s.prompts()
	count := func(marker string) int {
		n := 0
		for _, p := range prompts {
			if strings.Contains(p, marker) {
				n++
			}
		}
		return n
	}
	for i := 1; i <= 6; i++ {
		if got := count(fmt.Sprintf("func F%d()", i)); got != 1 {
			t.Errorf("commit %d hunk marker appears in %d prompts, want 1", i, got)
		}
	}
	if got := count("messages only"); got != 1 {
		t.Errorf("overview prompt appears %d times, want 1", got)
	}

	if got := w.GetOverview(); got != "parallel overview" {
		t.Errorf("overview = %q", got)
	}
	var shas []string
	for _, ca := range w.GetCommits() {
		shas = append(shas, ca.GetShortSha())
	}
	assertCommitOrder(t, shas, []int{1, 2, 3, 4, 5, 6})

	// Completion counter lines, one per finished job, on the non-TTY buffer.
	notes := stderr.String()
	for k := 0; k <= 7; k++ {
		line := fmt.Sprintf("adiff: annotating commits (%d/7 done)\n", k)
		if got := strings.Count(notes, line); got != 1 {
			t.Errorf("counter line %q appears %d times, want 1:\n%s", line, got, notes)
		}
	}
}

func TestParallelAssemblyOrderIndependent(t *testing.T) {
	lowerChunkThreshold(t)
	// The first two commits answer slowly, so under 4 workers they complete
	// after the later commits and the overview; assembly must still emit
	// request order.
	s := newKeyedStub(t, parallelResponses(map[int]time.Duration{
		1: 400 * time.Millisecond,
		2: 200 * time.Millisecond,
	}, nil))
	opts, _ := runOpts(t)
	opts.Jobs = 4

	w, err := Run(context.Background(), sixCommitBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 7 {
		t.Fatalf("calls = %d, want 7", got)
	}

	var shas []string
	for _, ca := range w.GetCommits() {
		shas = append(shas, ca.GetShortSha())
	}
	assertCommitOrder(t, shas, []int{1, 2, 3, 4, 5, 6})
	for i, ca := range w.GetCommits() {
		if want := fmt.Sprintf("intent %d", i+1); ca.GetIntent() != want {
			t.Errorf("commit %d intent = %q, want %q", i, ca.GetIntent(), want)
		}
	}
	if got := w.GetOverview(); got != "parallel overview" {
		t.Errorf("overview = %q", got)
	}
}

func TestParallelSingleFailureLeavesOthersAnnotated(t *testing.T) {
	lowerChunkThreshold(t)
	// Commit 3's calls exit nonzero, both the original and the retried
	// resend, while every other chunk succeeds concurrently.
	s := newKeyedStub(t, parallelResponses(nil, map[int]bool{3: true}))
	opts, stderr := runOpts(t)
	opts.Jobs = 4

	w, err := Run(context.Background(), sixCommitBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want partial walkthrough", w, err)
	}
	if got := s.calls(); got != 8 {
		t.Fatalf("calls = %d, want 7 + 1 retry for the failing commit", got)
	}

	var shas []string
	for _, ca := range w.GetCommits() {
		shas = append(shas, ca.GetShortSha())
	}
	assertCommitOrder(t, shas, []int{1, 2, 4, 5, 6})
	if got := w.GetOverview(); got != "parallel overview" {
		t.Errorf("overview = %q, want it to survive the commit failure", got)
	}
	want := fmt.Sprintf("annotation for commit %s failed after retry", parallelSHA(3))
	if !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr missing %q:\n%s", want, stderr.String())
	}
}

func TestJobsOneSerialInvocationSequence(t *testing.T) {
	lowerChunkThreshold(t)
	// The ordered stub is safe here precisely because Jobs=1 serializes the
	// pool: one worker drains the feed in request order.
	responses := make([]string, 0, 7)
	for i := 1; i <= 6; i++ {
		responses = append(responses, envelope(fmt.Sprintf(`{"commits": [{"shortSha": %q, "intent": "intent %d"}]}`, parallelSHA(i), i)))
	}
	responses = append(responses, envelope(`{"overview": "serial overview"}`))
	s := newStub(t, responses...)
	opts, _ := runOpts(t)
	opts.Jobs = 1

	w, err := Run(context.Background(), sixCommitBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 7 {
		t.Fatalf("calls = %d, want 7", got)
	}

	for i := 1; i <= 6; i++ {
		p := s.prompt(i)
		if !strings.Contains(p, parallelSHA(i)) || !strings.Contains(p, "single commit") {
			t.Errorf("call %d is not the per-commit request for %s", i, parallelSHA(i))
		}
		for j := 1; j <= 6; j++ {
			if j != i && strings.Contains(p, fmt.Sprintf("func F%d()", j)) {
				t.Errorf("call %d leaked commit %d's hunk content", i, j)
			}
		}
	}
	if p := s.prompt(7); !strings.Contains(p, "messages only") {
		t.Error("call 7 is not the overview request")
	}

	var shas []string
	for _, ca := range w.GetCommits() {
		shas = append(shas, ca.GetShortSha())
	}
	assertCommitOrder(t, shas, []int{1, 2, 3, 4, 5, 6})
}

func TestJobsNormalization(t *testing.T) {
	for _, tc := range []struct{ in, want int }{
		{0, 4},
		{-3, 1},
		{1, 1},
		{8, 8},
	} {
		o := Options{Stderr: &bytes.Buffer{}, Jobs: tc.in}
		if err := o.applyDefaults(); err != nil {
			t.Fatalf("applyDefaults: %v", err)
		}
		if o.Jobs != tc.want {
			t.Errorf("Jobs %d normalizes to %d, want %d", tc.in, o.Jobs, tc.want)
		}
	}
}

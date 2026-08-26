package annotate

import (
	"context"
	"strings"
	"testing"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// Tests use buffer writers for Options.Stderr, which is never os.Stderr, so
// progress always runs in plain mode: one "adiff: <phase>" line per phase
// and no spinner escapes.

func TestPlainProgressPhasesChunked(t *testing.T) {
	old := chunkThreshold
	chunkThreshold = 1
	t.Cleanup(func() { chunkThreshold = old })

	branch := testBranch()
	branch.Unstaged = []gitdiff.File{{
		Path: "wip.go", OldPath: "wip.go", Status: gitdiff.StatusModified,
		Hunks: []gitdiff.Hunk{{
			Header:  "@@ -1,1 +1,1 @@",
			Content: "-old\n+new\n",
		}},
	}}

	newStub(t,
		envelope(`{"commits": [{"shortSha": "abc1234", "intent": "chunked foo"}]}`),
		envelope(`{"commits": [{"shortSha": "def5678", "intent": "chunked bar"}]}`),
		envelope(`{"unstaged": {"shortSha": "", "intent": "wip"}}`),
		envelope(`{"overview": "chunked overview"}`),
	)
	opts, stderr := runOpts(t)
	// Serial pool: the stub replays responses in arrival order.
	opts.Jobs = 1

	w, err := Run(context.Background(), branch, opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}

	// The pool covers 4 jobs: two commits, the unstaged pseudo-commit, and
	// the overview, all folded into one completion counter.
	notes := stderr.String()
	for _, phase := range []string{
		"adiff: annotating commits (0/4 done)\n",
		"adiff: annotating commits (1/4 done)\n",
		"adiff: annotating commits (2/4 done)\n",
		"adiff: annotating commits (3/4 done)\n",
		"adiff: annotating commits (4/4 done)\n",
	} {
		if got := strings.Count(notes, phase); got != 1 {
			t.Errorf("phase %q appears %d times, want 1:\n%s", phase, got, notes)
		}
	}
	if strings.Contains(notes, "\r") || strings.Contains(notes, "\x1b[") {
		t.Errorf("plain mode must not emit spinner escapes: %q", notes)
	}
	if !strings.Contains(notes, "adiff: annotation cost: $0.0400 (4 claude calls)\n") {
		t.Errorf("stderr missing cost line for 4 calls:\n%s", notes)
	}
}

func TestCostSummedAcrossRetry(t *testing.T) {
	newStub(t,
		envelopeWithCost("this is not json", 0.02),
		envelopeWithCost(validWalkthrough, 0.03),
	)
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough after retry", w, err)
	}

	notes := stderr.String()
	if got := strings.Count(notes, "adiff: annotating branch...\n"); got != 1 {
		t.Errorf("single-shot phase appears %d times, want 1 (retry adds no phase):\n%s", got, notes)
	}
	if !strings.Contains(notes, "adiff: annotation cost: $0.0500 (2 claude calls)\n") {
		t.Errorf("stderr missing summed cost across the retry:\n%s", notes)
	}
}

func TestCostLineNamesSelectedBackend(t *testing.T) {
	backend := &fixedBackend{text: validWalkthrough, cost: 0.07}
	opts, stderr := runOpts(t)
	opts.BackendName = "codex"
	opts.Backend = backend

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}

	if !strings.Contains(stderr.String(), "adiff: annotation cost: $0.0700 (1 codex call)\n") {
		t.Errorf("stderr missing backend-named cost line:\n%s", stderr.String())
	}
}

func TestCachedReplayCostLine(t *testing.T) {
	cacheDir := t.TempDir()
	s := newStub(t, envelope(validWalkthrough))
	opts, stderr := runOptsWithCache(t, cacheDir)

	if w, err := Run(context.Background(), testBranch(), opts); err != nil || w == nil {
		t.Fatalf("warm-up Run = (%v, %v)", w, err)
	}
	if !strings.Contains(stderr.String(), "adiff: annotation cost: $0.0100 (1 claude call)\n") {
		t.Errorf("warm-up stderr missing singular cost line:\n%s", stderr.String())
	}

	s.arm() // any further invocation would fail loudly
	opts2, stderr2 := runOptsWithCache(t, cacheDir)
	if w, err := Run(context.Background(), testBranch(), opts2); err != nil || w == nil {
		t.Fatalf("replay Run = (%v, %v), want cached walkthrough", w, err)
	}

	notes := stderr2.String()
	if !strings.Contains(notes, "adiff: annotation cost: $0.0000 (replayed from cache)\n") {
		t.Errorf("replay stderr missing cached cost line:\n%s", notes)
	}
	if strings.Contains(notes, "annotating") || strings.Contains(notes, "generating overview") {
		t.Errorf("cache replay must show no phases:\n%s", notes)
	}
}

func TestPartialCacheReuseCountsFreshCalls(t *testing.T) {
	cacheDir := t.TempDir()
	s := newStub(t, envelope(validWalkthrough))
	opts, _ := runOptsWithCache(t, cacheDir)
	if w, err := Run(context.Background(), testBranch(), opts); err != nil || w == nil {
		t.Fatalf("warm-up Run = (%v, %v)", w, err)
	}

	extended := testBranch()
	extended.Commits = append(extended.Commits, gitdiff.Commit{
		ShortSHA: "aaa1111",
		Subject:  "feat: add baz",
		Files: []gitdiff.File{{
			Path: "baz.go", OldPath: "baz.go", Status: gitdiff.StatusAdded,
			Hunks: []gitdiff.Hunk{{
				Header:  "@@ -0,0 +1,1 @@",
				Content: "+package baz\n",
			}},
		}},
	})

	s.arm(
		envelopeWithCost(`{"commits": [{"shortSha": "aaa1111", "intent": "new baz package"}]}`, 0.04),
		envelopeWithCost(`{"overview": "regenerated overview"}`, 0.02),
	)
	opts2, stderr := runOptsWithCache(t, cacheDir)
	// Serial pool: the stub replays responses in arrival order.
	opts2.Jobs = 1
	w, err := Run(context.Background(), extended, opts2)
	if err != nil || w == nil {
		t.Fatalf("second Run = (%v, %v), want walkthrough", w, err)
	}

	notes := stderr.String()
	// The k/N counter covers only the pool's jobs (the one fresh commit plus
	// the overview); cached reuse is invisible to it, and the cost line
	// covers only the two fresh calls.
	if !strings.Contains(notes, "adiff: annotating commits (2/2 done)\n") {
		t.Errorf("stderr missing 2/2 completion for fresh commit + overview:\n%s", notes)
	}
	if strings.Contains(notes, "abc1234") || strings.Contains(notes, "def5678") {
		t.Errorf("cached commits must not appear as phases:\n%s", notes)
	}
	if !strings.Contains(notes, "adiff: annotation cost: $0.0600 (2 claude calls)\n") {
		t.Errorf("stderr missing fresh-calls-only cost line:\n%s", notes)
	}
}

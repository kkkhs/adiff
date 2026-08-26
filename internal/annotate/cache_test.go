package annotate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

func TestCacheExactHit(t *testing.T) {
	// Exercise the $ADIFF_CACHE_DIR fallback instead of Options.CacheDir.
	cacheDir := t.TempDir()
	t.Setenv("ADIFF_CACHE_DIR", cacheDir)
	s := newStub(t, envelope(validWalkthrough))
	opts, _ := runOptsWithCache(t, "")

	first, err := Run(context.Background(), testBranch(), opts)
	if err != nil || first == nil {
		t.Fatalf("first Run = (%v, %v), want walkthrough", first, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("first run calls = %d, want 1", got)
	}

	s.arm() // any further invocation would fail loudly
	opts2, stderr := runOptsWithCache(t, "")
	second, err := Run(context.Background(), testBranch(), opts2)
	if err != nil || second == nil {
		t.Fatalf("second Run = (%v, %v), want cached walkthrough", second, err)
	}
	if got := s.calls(); got != 0 {
		t.Fatalf("second run calls = %d, want 0 (exact cache hit)", got)
	}
	if !proto.Equal(first, second) {
		t.Errorf("cached walkthrough differs:\nfirst:  %v\nsecond: %v", first, second)
	}
	if !strings.Contains(stderr.String(), "--refresh") {
		t.Errorf("cache-hit note must name --refresh: %q", stderr.String())
	}
}

func TestCacheKeysIncludeBackend(t *testing.T) {
	cacheDir := t.TempDir()

	firstBackend := &fixedBackend{text: validWalkthrough, cost: 0.01}
	opts, _ := runOptsWithCache(t, cacheDir)
	opts.BackendName = "claude"
	opts.Backend = firstBackend
	if w, err := Run(context.Background(), testBranch(), opts); err != nil || w == nil {
		t.Fatalf("first Run = (%v, %v), want walkthrough", w, err)
	}
	if firstBackend.calls != 1 {
		t.Fatalf("first backend calls = %d, want 1", firstBackend.calls)
	}

	secondBackend := &fixedBackend{text: validWalkthrough, cost: 0.01}
	opts2, _ := runOptsWithCache(t, cacheDir)
	opts2.BackendName = "codex"
	opts2.Backend = secondBackend
	if w, err := Run(context.Background(), testBranch(), opts2); err != nil || w == nil {
		t.Fatalf("second Run = (%v, %v), want walkthrough", w, err)
	}
	if secondBackend.calls != 1 {
		t.Fatalf("second backend calls = %d, want 1 because backend identities do not share cache", secondBackend.calls)
	}

	thirdBackend := &fixedBackend{text: validWalkthrough, cost: 0.01}
	opts3, _ := runOptsWithCache(t, cacheDir)
	opts3.BackendName = "claude"
	opts3.Backend = thirdBackend
	if w, err := Run(context.Background(), testBranch(), opts3); err != nil || w == nil {
		t.Fatalf("third Run = (%v, %v), want walkthrough", w, err)
	}
	if thirdBackend.calls != 0 {
		t.Fatalf("third backend calls = %d, want cached replay for original backend", thirdBackend.calls)
	}
}

func TestCacheIncrementalNewCommit(t *testing.T) {
	cacheDir := t.TempDir()
	s := newStub(t, envelope(validWalkthrough))
	opts, _ := runOptsWithCache(t, cacheDir)

	first, err := Run(context.Background(), testBranch(), opts)
	if err != nil || first == nil {
		t.Fatalf("first Run = (%v, %v), want walkthrough", first, err)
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
		envelope(`{"commits": [{"shortSha": "aaa1111", "intent": "new baz package"}]}`),
		envelope(`{"overview": "regenerated overview"}`),
	)
	opts2, stderr := runOptsWithCache(t, cacheDir)
	// Serial pool: the stub replays responses in arrival order and the
	// prompt(n) assertions below rely on it.
	opts2.Jobs = 1
	w, err := Run(context.Background(), extended, opts2)
	if err != nil || w == nil {
		t.Fatalf("second Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want new-commit request + overview request only", got)
	}
	if !strings.Contains(stderr.String(), "reusing 2 cached commit annotation") {
		t.Errorf("stderr missing reuse note: %q", stderr.String())
	}

	// Call 1 annotates only the new commit; the cached ones stay untouched.
	if p := s.prompt(1); !strings.Contains(p, "aaa1111") || !strings.Contains(p, "single commit") ||
		strings.Contains(p, "abc1234") || strings.Contains(p, "def5678") {
		t.Errorf("call 1 is not a per-commit request for only aaa1111")
	}
	// Call 2 regenerates the overview across all commits, metadata only.
	if p := s.prompt(2); !strings.Contains(p, "messages only") ||
		!strings.Contains(p, "abc1234") || !strings.Contains(p, "aaa1111") ||
		strings.Contains(p, "func Foo()") {
		t.Errorf("call 2 is not a stripped overview request over the whole branch")
	}

	if got := w.GetOverview(); got != "regenerated overview" {
		t.Errorf("overview = %q, want regenerated", got)
	}
	if len(w.GetCommits()) != 3 {
		t.Fatalf("commits = %d, want 3", len(w.GetCommits()))
	}
	if got := w.GetCommits()[0].GetIntent(); got != "Introduces the foo package." {
		t.Errorf("cached commit intent = %q", got)
	}
	if got := w.GetCommits()[2].GetIntent(); got != "new baz package" {
		t.Errorf("new commit intent = %q", got)
	}
}

func TestCacheRefreshBypassesReads(t *testing.T) {
	cacheDir := t.TempDir()
	s := newStub(t, envelope(validWalkthrough))
	opts, _ := runOptsWithCache(t, cacheDir)
	if w, err := Run(context.Background(), testBranch(), opts); err != nil || w == nil {
		t.Fatalf("warm-up Run = (%v, %v)", w, err)
	}

	s.arm(envelope(validWalkthrough))
	opts2, stderr := runOptsWithCache(t, cacheDir)
	opts2.Refresh = true
	w, err := Run(context.Background(), testBranch(), opts2)
	if err != nil || w == nil {
		t.Fatalf("refresh Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want full re-annotation despite warm cache", got)
	}
	if strings.Contains(stderr.String(), "replaying cached") || strings.Contains(stderr.String(), "reusing") {
		t.Errorf("refresh run must not read the cache: %q", stderr.String())
	}
}

func TestCacheCorruptEntriesIgnoredAndOverwritten(t *testing.T) {
	cacheDir := t.TempDir()
	s := newStub(t, envelope(validWalkthrough))
	opts, _ := runOptsWithCache(t, cacheDir)
	if w, err := Run(context.Background(), testBranch(), opts); err != nil || w == nil {
		t.Fatalf("warm-up Run = (%v, %v)", w, err)
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("warm-up wrote no cache entries")
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(cacheDir, e.Name()), []byte("{corrupt"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s.arm(envelope(validWalkthrough))
	opts2, _ := runOptsWithCache(t, cacheDir)
	w, err := Run(context.Background(), testBranch(), opts2)
	if err != nil || w == nil {
		t.Fatalf("Run over corrupt cache = (%v, %v), want re-annotation", w, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want 1 (corrupt entries read as misses)", got)
	}

	// The corrupt entries were overwritten: a third run hits the cache.
	s.arm()
	opts3, _ := runOptsWithCache(t, cacheDir)
	w3, err := Run(context.Background(), testBranch(), opts3)
	if err != nil || w3 == nil {
		t.Fatalf("third Run = (%v, %v), want cache hit", w3, err)
	}
	if got := s.calls(); got != 0 {
		t.Fatalf("third run calls = %d, want 0 after overwrite", got)
	}
}

func TestCacheUnstagedChangedReannotatesOnlyUnstaged(t *testing.T) {
	cacheDir := t.TempDir()
	withUnstaged := func(content string) *gitdiff.Branch {
		b := testBranch()
		b.Unstaged = []gitdiff.File{{
			Path: "wip.go", OldPath: "wip.go", Status: gitdiff.StatusModified,
			Hunks: []gitdiff.Hunk{{
				Header:  "@@ -1,1 +1,1 @@",
				Content: content,
			}},
		}}
		return b
	}
	firstReply := strings.TrimSuffix(strings.TrimSpace(validWalkthrough), "}") +
		`, "unstaged": {"shortSha": "", "intent": "old wip"}}`

	s := newStub(t, envelope(firstReply))
	opts, _ := runOptsWithCache(t, cacheDir)
	if w, err := Run(context.Background(), withUnstaged("-old\n+new\n"), opts); err != nil || w == nil {
		t.Fatalf("warm-up Run = (%v, %v)", w, err)
	}

	s.arm(
		envelope(`{"unstaged": {"shortSha": "", "intent": "fresh wip"}}`),
		envelope(`{"overview": "overview after wip change"}`),
	)
	opts2, _ := runOptsWithCache(t, cacheDir)
	// Serial pool: the stub replays responses in arrival order and the
	// prompt(1) assertion below relies on it.
	opts2.Jobs = 1
	w, err := Run(context.Background(), withUnstaged("-old\n+newer\n"), opts2)
	if err != nil || w == nil {
		t.Fatalf("second Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want unstaged request + overview request only", got)
	}
	if p := s.prompt(1); !strings.Contains(p, "+newer") || strings.Contains(p, "abc1234") {
		t.Errorf("call 1 is not an unstaged-only request")
	}
	if got := w.GetUnstaged().GetIntent(); got != "fresh wip" {
		t.Errorf("unstaged intent = %q, want re-annotated", got)
	}
	if got := w.GetCommits()[0].GetIntent(); got != "Introduces the foo package." {
		t.Errorf("commit intent = %q, want cached", got)
	}
	if got := w.GetOverview(); got != "overview after wip change" {
		t.Errorf("overview = %q, want regenerated", got)
	}
}

func TestCachePrunesOldEntries(t *testing.T) {
	cacheDir := t.TempDir()
	stale := filepath.Join(cacheDir, "commit-stale.json")
	if err := os.WriteFile(stale, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	newStub(t, envelope(validWalkthrough))
	opts, _ := runOptsWithCache(t, cacheDir)
	if w, err := Run(context.Background(), testBranch(), opts); err != nil || w == nil {
		t.Fatalf("Run = (%v, %v)", w, err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale entry survived the write-time prune: %v", err)
	}
	fresh, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) == 0 {
		t.Error("prune removed fresh entries too")
	}
}

// runOptsWithCache is runOpts with an explicit cache directory ("" leaves
// resolution to $ADIFF_CACHE_DIR).
func runOptsWithCache(t *testing.T, cacheDir string) (Options, *strings.Builder) {
	t.Helper()
	stderr := &strings.Builder{}
	return Options{Stderr: stderr, CacheDir: cacheDir}, stderr
}

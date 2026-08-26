package annotate

import (
	"bytes"
	"context"
	"strings"
	"testing"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/gitdiff"
)

type fixedBackend struct {
	text  string
	cost  float64
	calls int
}

func (b *fixedBackend) Complete(context.Context, string) (Result, error) {
	b.calls++
	return Result{Text: b.text, CostUSD: b.cost}, nil
}

// runOpts returns Options wired for tests: captured stderr and a throwaway
// cache directory so nothing touches the real user cache.
func runOpts(t *testing.T) (Options, *bytes.Buffer) {
	t.Helper()
	stderr := &bytes.Buffer{}
	return Options{Stderr: stderr, CacheDir: t.TempDir()}, stderr
}

func TestRunValidWalkthrough(t *testing.T) {
	s := newStub(t, envelope(validWalkthrough))
	opts, _ := runOpts(t)
	opts.Model = "opus"

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if w == nil {
		t.Fatal("Run returned nil walkthrough")
	}
	if got := w.GetOverview(); got != "Adds foo and wires in bar." {
		t.Errorf("overview = %q", got)
	}
	if len(w.GetCommits()) != 2 || w.GetCommits()[0].GetShortSha() != "abc1234" {
		t.Errorf("commits = %v", w.GetCommits())
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}

	argv := s.argv(1)
	for _, want := range []string{"-p", "--output-format json", "--model opus"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q missing %q", argv, want)
		}
	}

	prompt := s.prompt(1)
	for _, want := range []string{
		"Editorial rules:",           // editorial-voice section
		`"abc1234"`,                  // protojson request
		"exactly one JSON object",    // response contract
		"message Walkthrough",        // embedded .proto schema
		"Annotate the entire branch", // full-branch instruction
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
}

func TestUnsupportedBuiltInBackend(t *testing.T) {
	opts, _ := runOpts(t)
	opts.BackendName = "codex"

	w, err := Run(context.Background(), testBranch(), opts)
	if err == nil || !strings.Contains(err.Error(), `unsupported annotation backend "codex"`) {
		t.Fatalf("Run err = %v, want unsupported backend", err)
	}
	if w != nil {
		t.Fatalf("Run returned walkthrough %v, want nil", w)
	}
}

func TestRetryOnMalformedReply(t *testing.T) {
	s := newStub(t, envelope("this is not json"), envelope(validWalkthrough))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}

	_, parseErr := parseWalkthrough("this is not json")
	if parseErr == nil {
		t.Fatal("expected parse error for fixture")
	}
	second := s.prompt(2)
	if !strings.Contains(second, "previous reply did not parse") {
		t.Error("retry prompt missing repair preamble")
	}
	if !strings.Contains(second, parseErr.Error()) {
		t.Errorf("retry prompt missing first error %q", parseErr.Error())
	}
	if !strings.Contains(stderr.String(), "repairing the malformed reply") {
		t.Errorf("stderr missing repair note: %q", stderr.String())
	}
}

func TestTwiceInvalidReturnsNil(t *testing.T) {
	s := newStub(t, envelope("nope"), envelope("still nope"))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if w != nil {
		t.Fatalf("Run = %v, want nil after two invalid replies", w)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}
	if !strings.Contains(stderr.String(), "annotation failed after retry") {
		t.Errorf("stderr missing failure warning: %q", stderr.String())
	}
}

func TestCodeFencedReplyParses(t *testing.T) {
	s := newStub(t, envelope("```json\n"+validWalkthrough+"\n```"))
	opts, _ := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
	if got := w.GetOverview(); got != "Adds foo and wires in bar." {
		t.Errorf("overview = %q", got)
	}
}

func TestUnknownReferencesDropped(t *testing.T) {
	reply := `{
	  "overview": "o",
	  "commits": [
	    {"shortSha": "zzz9999", "intent": "ghost"},
	    {"shortSha": "abc1234", "intent": "real", "files": [
	      {"path": "nope.go", "note": "ghost file"},
	      {"path": "foo.go", "hunks": [
	        {"hunkIndex": 5, "segments": [{"annotation": "ghost hunk"}]},
	        {"hunkIndex": 0, "segments": [{"annotation": "real hunk"}]}
	      ]}
	    ]},
	    {"shortSha": "def5678", "intent": "also real"}
	  ]
	}`
	s := newStub(t, envelope(reply))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want 1 (drops must not trigger the retry)", got)
	}

	if len(w.GetCommits()) != 2 {
		t.Fatalf("commits = %d, want 2 survivors", len(w.GetCommits()))
	}
	files := w.GetCommits()[0].GetFiles()
	if len(files) != 1 || files[0].GetPath() != "foo.go" {
		t.Fatalf("files = %v, want only foo.go", files)
	}
	hunks := files[0].GetHunks()
	if len(hunks) != 1 || hunks[0].GetHunkIndex() != 0 {
		t.Fatalf("hunks = %v, want only index 0", hunks)
	}

	notes := stderr.String()
	for _, want := range []string{`unknown commit "zzz9999"`, `unknown path "nope.go"`, "unknown hunk index 5"} {
		if !strings.Contains(notes, want) {
			t.Errorf("stderr missing %q: %q", want, notes)
		}
	}
}

func TestSegmentClampingAndOrdering(t *testing.T) {
	// foo.go's hunk has 3 body lines: 99 clamps to 3, then 1 is
	// non-increasing and drops, and the unset final end_line survives.
	reply := `{
	  "commits": [{"shortSha": "abc1234", "files": [{"path": "foo.go", "hunks": [
	    {"hunkIndex": 0, "segments": [
	      {"endLine": 2, "annotation": "a"},
	      {"endLine": 99, "annotation": "b"},
	      {"endLine": 1, "annotation": "c"},
	      {"annotation": "d"}
	    ]}
	  ]}]}]
	}`
	s := newStub(t, envelope(reply))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}

	segs := w.GetCommits()[0].GetFiles()[0].GetHunks()[0].GetSegments()
	if len(segs) != 3 {
		t.Fatalf("segments = %v, want 3 survivors", segs)
	}
	wantEnds := []int32{2, 3, 0}
	wantNotes := []string{"a", "b", "d"}
	for i, seg := range segs {
		if seg.GetEndLine() != wantEnds[i] || seg.GetAnnotation() != wantNotes[i] {
			t.Errorf("segment %d = (%d, %q), want (%d, %q)",
				i, seg.GetEndLine(), seg.GetAnnotation(), wantEnds[i], wantNotes[i])
		}
	}
	if !strings.Contains(stderr.String(), "non-increasing") {
		t.Errorf("stderr missing non-increasing note: %q", stderr.String())
	}
}

func TestSkipGeneratedRequiresReason(t *testing.T) {
	branch := testBranch()
	branch.Commits[0].Files = append(branch.Commits[0].Files,
		gitdiff.File{Path: "with-reason.pb.go", OldPath: "with-reason.pb.go", Status: gitdiff.StatusModified},
		gitdiff.File{Path: "no-reason.pb.go", OldPath: "no-reason.pb.go", Status: gitdiff.StatusModified},
		gitdiff.File{Path: "detected.pb.go", OldPath: "detected.pb.go", Status: gitdiff.StatusModified,
			Generated: true, GeneratedReason: "generated-code marker"},
	)
	reply := `{
	  "commits": [{"shortSha": "abc1234", "files": [
	    {"path": "with-reason.pb.go", "treatment": "FILE_TREATMENT_SKIP_GENERATED", "skipReason": "protoc output"},
	    {"path": "no-reason.pb.go", "treatment": "FILE_TREATMENT_SKIP_GENERATED"},
	    {"path": "detected.pb.go", "treatment": "FILE_TREATMENT_SKIP_GENERATED"}
	  ]}]
	}`
	s := newStub(t, envelope(reply))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), branch, opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}

	got := map[string]adiffv1.FileTreatment{}
	for _, fa := range w.GetCommits()[0].GetFiles() {
		got[fa.GetPath()] = fa.GetTreatment()
	}
	if got["with-reason.pb.go"] != adiffv1.FileTreatment_FILE_TREATMENT_SKIP_GENERATED {
		t.Errorf("with-reason treatment = %v, want SKIP_GENERATED honored", got["with-reason.pb.go"])
	}
	if got["no-reason.pb.go"] != adiffv1.FileTreatment_FILE_TREATMENT_RENDER {
		t.Errorf("no-reason treatment = %v, want downgrade to RENDER", got["no-reason.pb.go"])
	}
	if got["detected.pb.go"] != adiffv1.FileTreatment_FILE_TREATMENT_SKIP_GENERATED {
		t.Errorf("detected treatment = %v, want SKIP_GENERATED honored without reason", got["detected.pb.go"])
	}
	if !strings.Contains(stderr.String(), `SKIP_GENERATED without skip_reason on undetected file "no-reason.pb.go"`) {
		t.Errorf("stderr missing downgrade note: %q", stderr.String())
	}
}

func TestUnknownFieldsRejectedThenRetried(t *testing.T) {
	withExtra := strings.TrimSuffix(strings.TrimSpace(validWalkthrough), "}") + `, "banana": "x"}`
	s := newStub(t, envelope(withExtra), envelope(validWalkthrough))
	opts, _ := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want 2 (unknown field must reject the first reply)", got)
	}
	if !strings.Contains(s.prompt(2), "banana") {
		t.Errorf("retry prompt missing the unknown-field error: %q", s.prompt(2))
	}
}

func TestChunkingOverThreshold(t *testing.T) {
	old := chunkThreshold
	chunkThreshold = 1
	t.Cleanup(func() { chunkThreshold = old })

	s := newStub(t,
		envelope(`{"commits": [{"shortSha": "abc1234", "intent": "chunked foo"}]}`),
		envelope(`{"commits": [{"shortSha": "def5678", "intent": "chunked bar"}]}`),
		envelope(`{"overview": "chunked overview"}`),
	)
	opts, stderr := runOpts(t)
	// The stub replays responses in arrival order, so the assertions below
	// on which call carried which prompt need the serial pool.
	opts.Jobs = 1

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 3 {
		t.Fatalf("calls = %d, want per-commit x2 + overview", got)
	}
	if !strings.Contains(stderr.String(), "annotating per-commit") {
		t.Errorf("stderr missing chunking note: %q", stderr.String())
	}

	if p := s.prompt(1); !strings.Contains(p, "abc1234") || strings.Contains(p, "def5678") ||
		!strings.Contains(p, "single commit") {
		t.Errorf("call 1 is not a per-commit request for abc1234")
	}
	if p := s.prompt(2); !strings.Contains(p, "def5678") || strings.Contains(p, `"abc1234"`) {
		t.Errorf("call 2 is not a per-commit request for def5678")
	}
	// The overview request carries commit metadata but no hunk content.
	if p := s.prompt(3); !strings.Contains(p, "messages only") ||
		!strings.Contains(p, "abc1234") || !strings.Contains(p, "def5678") ||
		strings.Contains(p, "func Foo()") {
		t.Errorf("call 3 is not a stripped overview request")
	}

	if got := w.GetOverview(); got != "chunked overview" {
		t.Errorf("overview = %q", got)
	}
	if len(w.GetCommits()) != 2 || w.GetCommits()[1].GetIntent() != "chunked bar" {
		t.Errorf("commits = %v", w.GetCommits())
	}
}

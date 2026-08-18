package annotate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// brokenWalkthrough is validWalkthrough with its closing brace cut off: the
// editorial content is intact, only the serialization is broken.
var brokenWalkthrough = strings.TrimSuffix(strings.TrimSpace(validWalkthrough), "}")

func TestRepairPromptOmitsRequest(t *testing.T) {
	s := newStub(t, envelope(brokenWalkthrough), envelope(validWalkthrough))
	opts, _ := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough from repaired reply", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want original + repair", got)
	}

	_, parseErr := parseWalkthrough(brokenWalkthrough)
	if parseErr == nil {
		t.Fatal("expected parse error for fixture")
	}

	second := s.prompt(2)
	if !strings.Contains(second, "Introduces the foo package.") {
		t.Error("repair prompt missing the broken reply verbatim")
	}
	if !strings.Contains(second, parseErr.Error()) {
		t.Errorf("repair prompt missing parse error %q", parseErr.Error())
	}
	if !strings.Contains(second, "message Walkthrough") {
		t.Error("repair prompt missing the .proto schema")
	}
	// The whole point: no request re-send. The diff's hunk content and the
	// full-prompt sections must be absent.
	for _, banned := range []string{
		"func Foo()",                 // hunk content from testBranch
		"+package foo",               // hunk content from testBranch
		"The AnnotationRequest",      // protojson request section
		"Editorial rules:",           // editorial-voice section
		"Annotate the entire branch", // task instruction
	} {
		if strings.Contains(second, banned) {
			t.Errorf("repair prompt must not contain %q", banned)
		}
	}

	if got := w.GetOverview(); got != "Adds foo and wires in bar." {
		t.Errorf("overview = %q, want the repaired reply's content", got)
	}
	if len(w.GetCommits()) != 2 {
		t.Errorf("commits = %d, want 2 from the repaired reply", len(w.GetCommits()))
	}
}

func TestRepairedReplyStillValidated(t *testing.T) {
	repaired := `{
	  "overview": "repaired overview",
	  "commits": [
	    {"shortSha": "zzz9999", "intent": "ghost"},
	    {"shortSha": "abc1234", "intent": "real"}
	  ]
	}`
	s := newStub(t, envelope(brokenWalkthrough), envelope(repaired))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want original + repair", got)
	}

	if len(w.GetCommits()) != 1 || w.GetCommits()[0].GetShortSha() != "abc1234" {
		t.Fatalf("commits = %v, want only abc1234 after validation", w.GetCommits())
	}
	if !strings.Contains(stderr.String(), `unknown commit "zzz9999"`) {
		t.Errorf("stderr missing validation drop note: %q", stderr.String())
	}
}

func TestRepairFailureReturnsNil(t *testing.T) {
	s := newStub(t, envelope(brokenWalkthrough), envelope("still not json"))
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if w != nil {
		t.Fatalf("Run = %v, want nil after failed repair", w)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want original + repair only", got)
	}

	notes := stderr.String()
	if !strings.Contains(notes, "annotation failed after retry") {
		t.Errorf("stderr missing failure warning: %q", notes)
	}
	if !strings.Contains(notes, "(2 claude calls)") {
		t.Errorf("stderr must account for both calls: %q", notes)
	}
}

func TestBackendErrorResendsOriginalPrompt(t *testing.T) {
	// No response is armed for call 1, so the stub exits nonzero there: a
	// backend failure with no reply to repair. Call 2 gets a valid response.
	s := newStub(t)
	name := filepath.Join(s.dir, "response-2.json")
	if err := os.WriteFile(name, []byte(envelope(validWalkthrough)), 0o644); err != nil {
		t.Fatal(err)
	}
	opts, stderr := runOpts(t)

	w, err := Run(context.Background(), testBranch(), opts)
	if err != nil || w == nil {
		t.Fatalf("Run = (%v, %v), want walkthrough from the resent request", w, err)
	}
	if got := s.calls(); got != 2 {
		t.Fatalf("calls = %d, want failed call + resend", got)
	}

	if s.prompt(2) != s.prompt(1) {
		t.Error("backend failure must re-send the original prompt unchanged")
	}
	if !strings.Contains(s.prompt(2), "The AnnotationRequest") {
		t.Error("resent prompt missing the request section")
	}
	if !strings.Contains(stderr.String(), "retrying once") {
		t.Errorf("stderr missing full-retry note: %q", stderr.String())
	}
}

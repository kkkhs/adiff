package annotate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// stub is a fake claude executable: a shell script on PATH that replays
// canned responses in order and records every invocation (argv and the
// prompt read from stdin) so tests can assert call counts and arguments.
type stub struct {
	t   *testing.T
	dir string
}

// newStub installs the stub binary ahead of the real PATH and arms it with
// the given raw stdout responses (use envelope() to wrap reply text in the
// claude --output-format json envelope). A call past the armed responses
// exits nonzero, which surfaces as a backend error.
func newStub(t *testing.T, responses ...string) *stub {
	t.Helper()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
dir=%q
n=$(cat "$dir/count" 2>/dev/null || echo 0)
n=$((n+1))
printf '%%s' "$n" > "$dir/count"
{ printf 'CALL %%s:' "$n"; for a in "$@"; do printf ' %%s' "$a"; done; printf '\n'; } >> "$dir/invocations.log"
cat > "$dir/prompt-$n.txt"
exec cat "$dir/response-$n.json"
`, dir)
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := &stub{t: t, dir: dir}
	s.arm(responses...)
	return s
}

// arm resets the invocation counter and log and installs a fresh response
// sequence, so one test can observe several Run calls independently.
func (s *stub) arm(responses ...string) {
	s.t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, e.Name())); err != nil {
			s.t.Fatal(err)
		}
	}
	for i, r := range responses {
		name := filepath.Join(s.dir, fmt.Sprintf("response-%d.json", i+1))
		if err := os.WriteFile(name, []byte(r), 0o644); err != nil {
			s.t.Fatal(err)
		}
	}
}

// calls is the number of stub invocations since the last arm.
func (s *stub) calls() int {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.dir, "count"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		s.t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		s.t.Fatal(err)
	}
	return n
}

// argv returns the recorded argument line of the nth call (1-based).
func (s *stub) argv(n int) string {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.dir, "invocations.log"))
	if err != nil {
		s.t.Fatal(err)
	}
	prefix := fmt.Sprintf("CALL %d:", n)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	s.t.Fatalf("no recorded call %d in %q", n, raw)
	return ""
}

// prompt returns the prompt the nth call (1-based) received on stdin.
func (s *stub) prompt(n int) string {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.dir, fmt.Sprintf("prompt-%d.txt", n)))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(raw)
}

// stubCallCost is the total_cost_usd every envelope() fixture carries, so
// any test can predict a run's summed cost from its call count.
const stubCallCost = 0.01

// envelope wraps reply text in the claude --output-format json result
// envelope, matching the shape the real CLI emits, with stubCallCost as the
// call's cost.
func envelope(result string) string {
	return envelopeWithCost(result, stubCallCost)
}

// envelopeWithCost is envelope with an explicit total_cost_usd, for tests
// that assert cost summing across calls.
func envelopeWithCost(result string, costUSD float64) string {
	raw, err := json.Marshal(map[string]any{
		"type":           "result",
		"subtype":        "success",
		"is_error":       false,
		"result":         result,
		"total_cost_usd": costUSD,
	})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// testBranch is a two-commit fixture. Hunk bodies are three lines long,
// which segment-clamping tests rely on.
func testBranch() *gitdiff.Branch {
	return &gitdiff.Branch{
		Name:    "pr/will/feature",
		BaseRef: "origin/main",
		Commits: []gitdiff.Commit{
			{
				ShortSHA: "abc1234",
				Subject:  "feat: add foo",
				Files: []gitdiff.File{{
					Path: "foo.go", OldPath: "foo.go", Status: gitdiff.StatusAdded,
					Hunks: []gitdiff.Hunk{{
						Header:  "@@ -0,0 +1,3 @@",
						Content: "+package foo\n+\n+func Foo() {}\n",
					}},
				}},
			},
			{
				ShortSHA: "def5678",
				Subject:  "feat: add bar",
				Body:     "Wires bar into foo.",
				Files: []gitdiff.File{{
					Path: "bar.go", OldPath: "bar.go", Status: gitdiff.StatusModified,
					Hunks: []gitdiff.Hunk{{
						Header:  "@@ -1,3 +1,3 @@",
						Content: " package foo\n-func bar() {}\n+func Bar() {}\n",
					}},
				}},
			},
		},
	}
}

// validWalkthrough annotates both testBranch commits.
const validWalkthrough = `{
  "overview": "Adds foo and wires in bar.",
  "commits": [
    {"shortSha": "abc1234", "intent": "Introduces the foo package."},
    {"shortSha": "def5678", "intent": "Exports bar so foo can call it."}
  ]
}`

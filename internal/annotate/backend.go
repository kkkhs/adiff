package annotate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Backend produces a raw reply for an assembled prompt. Implementations must
// return the reply text only (not any transport envelope); the caller parses
// it as a Walkthrough. The interface is call-shaped, not branch-shaped, so it
// serves single-shot, per-commit, and overview requests alike.
type Backend interface {
	Complete(ctx context.Context, prompt string) (string, error)
}

// claudeBackend shells out to `claude -p` (Claude Code headless), reusing the
// user's existing subscription and auth. The prompt goes in on stdin so large
// requests never hit argv length limits.
type claudeBackend struct {
	binary  string
	model   string
	timeout time.Duration
}

// claudeEnvelope is the subset of the `--output-format json` result object
// that adiff consumes. Observed shape (claude CLI, 2026-08): a single JSON
// object with "type":"result", "subtype":"success", "is_error", and the reply
// text in "result", alongside usage metadata adiff ignores.
type claudeEnvelope struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

func (b *claudeBackend) Complete(ctx context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()

	args := []string{"-p", "--output-format", "json"}
	if b.model != "" {
		args = append(args, "--model", b.model)
	}
	cmd := exec.CommandContext(ctx, b.binary, args...)
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s timed out after %s: %w", b.binary, b.timeout, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("running %s: %w: %s", b.binary, err, msg)
	}

	var env claudeEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		return "", fmt.Errorf("parsing %s output envelope: %w", b.binary, err)
	}
	if env.IsError {
		return "", fmt.Errorf("%s reported an error result (subtype %q): %s", b.binary, env.Subtype, env.Result)
	}
	if env.Result == "" {
		return "", fmt.Errorf("%s returned an empty result", b.binary)
	}
	return env.Result, nil
}

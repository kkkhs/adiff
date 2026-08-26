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

// DefaultBackend is the annotation backend used when the caller does not
// choose one explicitly.
const DefaultBackend = "claude"

// SupportedBackends returns the backend names accepted by the built-in
// registry.
func SupportedBackends() []string {
	return []string{DefaultBackend}
}

// IsSupportedBackend reports whether name is a built-in annotation backend.
func IsSupportedBackend(name string) bool {
	_, err := newBackend(name, "", "", 0)
	return err == nil
}

func newBackend(name, binary, model string, timeout time.Duration) (Backend, error) {
	if name == "" {
		name = DefaultBackend
	}
	switch name {
	case DefaultBackend:
		if binary == "" {
			binary = "claude"
		}
		return &claudeBackend{binary: binary, model: model, timeout: timeout}, nil
	default:
		return nil, fmt.Errorf("unsupported annotation backend %q (supported: %s)", name, strings.Join(SupportedBackends(), ", "))
	}
}

// Result is one backend call's outcome: the reply text plus what the call
// cost. Cost is reported even alongside an error when the transport got far
// enough to price the call (a failed call may still have been paid for).
type Result struct {
	// Text is the raw reply, without any transport envelope.
	Text string
	// CostUSD is the call's cost in US dollars. Zero when the backend could
	// not report one.
	CostUSD float64
}

// Backend produces a raw reply for an assembled prompt. Implementations must
// return the reply text only (not any transport envelope); the caller parses
// it as a Walkthrough. The interface is call-shaped, not branch-shaped, so it
// serves single-shot, per-commit, and overview requests alike.
type Backend interface {
	Complete(ctx context.Context, prompt string) (Result, error)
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
// object with "type":"result", "subtype":"success", "is_error", the reply
// text in "result", and the call's cost in "total_cost_usd" (present on both
// success and error envelopes), alongside usage metadata adiff ignores.
type claudeEnvelope struct {
	Type         string  `json:"type"`
	Subtype      string  `json:"subtype"`
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
}

func (b *claudeBackend) Complete(ctx context.Context, prompt string) (Result, error) {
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
			return Result{}, fmt.Errorf("%s timed out after %s: %w", b.binary, b.timeout, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return Result{}, fmt.Errorf("running %s: %w: %s", b.binary, err, msg)
	}

	var env claudeEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		return Result{}, fmt.Errorf("parsing %s output envelope: %w", b.binary, err)
	}
	// From here the envelope parsed, so its cost is real spend even on error
	// paths; return it alongside the error so the caller can account for it.
	cost := Result{CostUSD: env.TotalCostUSD}
	if env.IsError {
		return cost, fmt.Errorf("%s reported an error result (subtype %q): %s", b.binary, env.Subtype, env.Result)
	}
	if env.Result == "" {
		return cost, fmt.Errorf("%s returned an empty result", b.binary)
	}
	return Result{Text: env.Result, CostUSD: env.TotalCostUSD}, nil
}

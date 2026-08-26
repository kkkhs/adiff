# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

- `make build` / `make test` / `make lint` / `make fmt`; test runs `go test -race ./...` and lint is golangci-lint.
- Single test: `go test -race -run TestName ./internal/gitdiff/`
- `make generate` regenerates `gen/` from the proto via a version-pinned `go run` of buf. Never invoke the `buf` on PATH directly; on this machine it is a docker-wrapped work alias.
- Golden updates: `go test ./internal/render/ -update`, then review with `less -R` (goldens are raw ANSI bytes and are compared exactly).
- The `go` directive in go.mod stays at 1.25.0: the installed golangci-lint is built with go1.25 and refuses newer targets.

## Architecture

PLAN.md is the authoritative specification; PROGRESS.md tracks per-task verification evidence and DECISIONS.md logs judgment calls. Scope changes get specced in PLAN.md before implementation, and both tracking files stay truthful.

Data flow: `gitdiff.Collect(dir, base, opts)` / `gitdiff.CollectRange(dir, base, head, opts)` / `pr.Collect(dir, n, stderr, opts)` produce a `Branch` (commits with parsed hunks; only Collect adds the unstaged section), and `gitdiff.ParseStream` builds the same `Branch` from a `git diff` or `git log -p` stream, reusing `Unstaged` for files outside any commit and setting `Title` and `UnstagedLabel`; `annotate.Run` returns an `adiffv1.Walkthrough` or nil (nil after a failed retry is the warning-banner path, never an error); `render.Write` draws the walkthrough. The `opts` is a `gitdiff.DiffOptions` carrying `-U<n>`, `-w`, `-b`, `--ignore-blank-lines`, and pathspecs; its zero value reproduces the argv adiff emitted before the options existed. `cmd/adiff` parses with pflag and wires mode selection (base ref, `a..b` range, `pr <n>`, `-` for standard input), the annotation default (TTY-gated `auto` for every ref-based mode, `never` for standard input, both overridable by `--ai`, `--annotate`, and `$ADIFF_ANNOTATE`), and exit codes (0 output, 1 unusable or nothing to show, 2 usage).

The core trust property: the renderer draws the real diff from gitdiff, and the walkthrough is editorial metadata keyed to hunks adiff already discovered. Validation in internal/annotate drops entries that reference unknown SHAs, paths, or hunk indexes and clamps segment offsets, but nothing an LLM reply contains can suppress or alter diff content (a SKIP_GENERATED treatment on an undetected file needs a non-empty skip_reason or it downgrades to RENDER). Any change that lets annotation hide content is wrong by design.

The LLM contract is `proto/adiff/v1/annotations.proto`, whose doc comments are the API reference embedded verbatim in prompts (via the go:embed shim in `proto/proto.go`), so comment quality there is prompt quality. Replies parse with strict protojson, unknown fields rejected. Generated code is committed under `gen/`; buf lint runs the STANDARD rules, hence the prefixed enum names.

internal/annotate specifics worth knowing before touching it: requests over roughly 200KB of diff, and partially-cached runs, go through the per-commit path, a bounded worker pool of `Options.Jobs` (default 4; 1 is exactly serial) that assembles results in request order. Retry is failure-class dependent: a parse failure sends a repair prompt carrying only the broken reply, the error, and the schema, never the diff again, while a backend failure re-sends the original prompt. The cache (UserCacheDir/adiff, `$ADIFF_CACHE_DIR`) has exact entries keyed by request plus backend plus model plus prompt-schema version, and per-commit entries keyed by the SHA-less CommitInput plus backend plus model so unmodified commits survive rebases within the same backend; bump `promptSchemaVersion` on any prompt or reply-shape change. All stderr goes through the run-scoped `progress` struct (spinner erase discipline, cost accounting of every call including paid failures).

internal/render emits ANSI directly from chroma tokens rather than using chroma's formatter, for two load-bearing reasons: every span's SGR opens with a reset immediately followed by the line background so backgrounds survive highlighter sequences, and hunk lines are tokenized as one stream with multi-line tokens split per line so block comments keep their style. Word-level emphasis pairs adjacent removal/addition runs, LCS-diffs their tokens, and skips pairs where more than 60% of non-whitespace tokens changed. `--color=never` output must contain zero escape bytes (a golden asserts this).

## Test conventions

Tests never invoke the real `claude` or `gh` binaries: stub executables written to t.TempDir() and prepended to PATH replay canned JSON envelopes (see internal/annotate/stub_test.go and internal/pr/pr_test.go; parallel tests use the keyed stub in parallel_test.go because the ordered stub is arrival-order based). Fixture repos are built with real git, but every git invocation must pin its working directory (`git -C` or cmd.Dir) with `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_SYSTEM=/dev/null`, and explicit user config; a bare `git` relying on CWD once committed to and reset this repository. errcheck excludes the fmt.Fprint family; writers whose errors matter check once at flush.

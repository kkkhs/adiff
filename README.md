# adiff

adiff renders a git branch's changes as an annotated, per-commit walkthrough in the
terminal: every commit between the merge base and HEAD, oldest first, with
syntax-highlighted hunks, line-number gutters, and an editorial layer supplied by Claude
(a branch overview, an intent paragraph per commit, and short annotations beneath each
hunk). The diff itself is always complete and comes straight from git; Claude only adds
metadata keyed to hunks adiff already discovered, so nothing the model sends can omit,
truncate, or alter diff content. The tool exists to help humans review LLM-generated
code, and that trust property is the point.

## Install

```
go install github.com/willfindlay/adiff/cmd/adiff@latest
```

This installs the `adiff` binary into `$(go env GOBIN)` (defaulting to
`$(go env GOPATH)/bin`, usually `~/go/bin`); make sure that directory is on PATH. Pin a
release with `@v0.1.0` instead of `@latest` if you want a specific version. Go 1.25 or
newer is required to build.

To build from a checkout instead:

```
make build        # go build -o adiff ./cmd/adiff
```

adiff shells out to `git` for diff collection and to the `claude` CLI for annotation, so
both should be on PATH; only `git` is required when annotation is off.

## Usage

Run it from a branch:

```
adiff                 # walk the branch against the auto-detected default branch
adiff origin/main     # explicit base ref
adiff --annotate=never --no-pager   # fast plain walkthrough, no model call
```

With no argument the base is detected the way sibling tooling does it: origin's HEAD via
`git symbolic-ref refs/remotes/origin/HEAD`, falling back to `origin/main` then
`origin/master`. The commits shown are exactly `merge-base..HEAD`. Uncommitted work
(staged, unstaged, and untracked) renders last as an Unstaged section; a branch with no
commits but a dirty worktree renders just that section. When there are no commits and
the worktree is clean, adiff prints a message saying there is nothing to show and exits 1.

| Flag | Default | Meaning |
|------|---------|---------|
| `--annotate` | `auto` | Annotate via Claude: `auto`, `always`, or `never` |
| `--model` | | Model passed through to `claude --model` |
| `--color` | `auto` | Colorize output: `auto`, `always`, or `never` |
| `--no-pager` | `false` | Do not pipe output through a pager |
| `--refresh` | `false` | Re-annotate even when a cached walkthrough exists |

Output goes through a pager when stdout is a TTY: `$ADIFF_PAGER`, then `$PAGER`, then
`less -RFX`. Exit codes: 0 on rendered output (including the unannotated fallback), 1
when the repo state is unusable or there is nothing to show, 2 on flag or usage errors.

## Annotation modes

`--annotate=auto` (the default) annotates only when stdout is a TTY. A non-TTY consumer
is a script or an agent that can read the raw structure itself; spawning a nested
`claude -p` there wastes a model call and, under an agent's command timeout, likely gets
killed mid-run. When auto skips for this reason, adiff prints one stderr line saying so
and naming `--annotate=always` to force. Color and paging follow the same TTY detection,
so agent-invoked runs get plain, uncolored, unpaged text by default.

`--annotate=always` forces the Claude call even without a TTY (nested `claude -p` from
inside a Claude Code session works; it is a child process with its own auth).
`--annotate=never` skips the call entirely, which is also the fast path for rendering
development.

Annotation failure is never fatal. If the Claude call fails or returns something that
does not parse after one retry, adiff renders the full unannotated walkthrough anyway
with a warning banner at the top. Hunks the model failed to annotate still render.

## Caching

Validated annotations are cached so re-running adiff on an unchanged diff never spends a
model call. The cache lives in `os.UserCacheDir()/adiff` (typically
`~/.cache/adiff` on Linux), overridable with `$ADIFF_CACHE_DIR`. Two kinds of entries
are kept: an exact-match entry for the whole run, keyed by a hash of the annotation
request, the model, and a prompt-schema version; and one entry per commit, keyed by the
commit's patch content rather than its SHA, so an unmodified commit survives a rebase.
Extending a branch by a commit re-annotates only the new commit and regenerates the
branch overview. `--refresh` skips all cache reads (writes still happen). Entries older
than 30 days are pruned opportunistically, and cache writes are best-effort: a failed
write is a stderr note, never an error.

## The protobuf contract

The Claude-facing API is defined in `proto/adiff/v1/annotations.proto`, with generated
Go committed under `gen/adiff/v1`. Both directions are proto-defined: adiff builds an
`adiff.v1.AnnotationRequest` (branch, base, commits with their messages and full hunk
content), serializes it with protojson, and embeds it in the prompt along with the
editorial rules and the .proto text itself as the schema reference. Claude must reply
with exactly one JSON object that parses as an `adiff.v1.Walkthrough` under strict
protojson (unknown fields rejected). A reply that does not parse triggers one retry with
the parse error appended to the prompt; a second failure falls back to the unannotated
rendering.

Validation in `internal/annotate` then reconciles the walkthrough against the request:
annotations referencing unknown SHAs, paths, or hunk indexes are dropped with a stderr
note, segment split offsets are clamped to hunk bounds and must be increasing, and a
`SKIP_GENERATED` treatment on a file adiff did not itself detect as generated is honored
only when a reason is given, and is always noted in the output. Nothing in the reply can
remove a hunk from the rendered walkthrough; the worst a bad reply can do is leave
content unannotated.

Requests over roughly 200KB of diff are split into per-commit requests plus a separate
overview request, noted on stderr.

## Development

```
make build      # build the binary
make test       # go test -race ./...
make lint       # golangci-lint run ./...
make fmt        # gofmt -w .
make generate   # regenerate gen/ from the .proto via buf (version-pinned go run)
```

Rendering is covered by golden-file tests; after an intentional rendering change, run
`go test ./internal/render/... -update` and review the new goldens with `less -R` (they
are raw ANSI bytes). The annotate tests never invoke the real `claude`: they install a
stub shell script on PATH that replays canned responses, which is also a convenient
pattern for exercising adiff end to end without spending model calls.

## Not in v1

PR-number arguments resolved via `gh`, a direct Anthropic API backend, parallel
per-commit annotation for very large branches, and side-by-side or word-level diff
layouts are follow-ups tracked in PLAN.md.

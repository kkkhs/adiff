# adiff

[![CI](https://github.com/willfindlay/adiff/actions/workflows/ci.yml/badge.svg)](https://github.com/willfindlay/adiff/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/willfindlay/adiff.svg)](https://pkg.go.dev/github.com/willfindlay/adiff) [![Latest Release](https://img.shields.io/github/v/release/willfindlay/adiff)](https://github.com/willfindlay/adiff/releases/latest)

adiff renders a git branch's changes as an annotated, per-commit walkthrough in the
terminal: every commit between the merge base and HEAD, oldest first, with
syntax-highlighted hunks, line-number gutters, and an editorial layer supplied by Claude
(a branch overview, an intent paragraph per commit, and short annotations beneath each
hunk). The diff itself is always complete and comes straight from git; Claude only adds
metadata keyed to hunks adiff already discovered, so nothing the model sends can omit,
truncate, or alter diff content. The tool exists to help humans review LLM-generated
code, and that trust property is the point.

![An annotated walkthrough of four adiff commits: a branch overview referencing
commit SHAs, an intent paragraph, and syntax-highlighted hunks with line-number
gutters](docs/img/walkthrough.png)

## Examples

All of these are real adiff output over this repository's own history.

Changed words within modified lines get a brighter background, delta-style; here
the word-level highlighting feature's own commit annotates itself, with segment
annotations in dim italics beneath the hunks they describe:

![Word-level intra-line highlighting on the commit that introduced it, with
annotations beneath each hunk segment](docs/img/word-level.png)

PR mode walks a pull request without touching your worktree; this is
`adiff pr 1353` against a real upstream PR, splitting a long hunk at logical
seams with an annotation per segment:

![An annotated pull request walkthrough with segment-split hunks and word-level
emphasis on changed regex tokens](docs/img/pr-mode.png)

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

adiff shells out to `git` for diff collection and to the selected annotation backend
(currently `claude`), so both should be on PATH; only `git` is required when annotation is off. PR mode
additionally needs the `gh` CLI.

## Usage

Run it from a branch:

```
adiff                 # walk the branch against the auto-detected default branch
adiff origin/main     # explicit base ref
adiff v0.1.0..HEAD    # explicit range: head vs its merge base with v0.1.0
adiff pr 1234         # walk a pull request resolved via gh
adiff -- internal/    # limit the walkthrough to one directory
adiff -w -U10 origin/main           # ignore whitespace, ten lines of context
git diff | adiff -                  # render a diff from standard input
adiff --annotate=never --no-pager   # fast plain walkthrough, no model call
```

With no argument the base is detected the way sibling tooling does it: origin's HEAD via
`git symbolic-ref refs/remotes/origin/HEAD`, falling back to `origin/main` then
`origin/master`. The commits shown are exactly `merge-base..HEAD`. Uncommitted work
(staged, unstaged, and untracked) renders last as an Unstaged section; a branch with no
commits but a dirty worktree renders just that section. When there are no commits and
the worktree is clean, adiff prints a message saying there is nothing to show and exits 1.

`adiff <a>..<b>` renders an explicit range: head `b` against `merge-base(a, b)`, the
same branch-vs-base semantics as `adiff <base>` with the head named explicitly rather
than raw `git rev-list a..b`. Neither ref needs to be checked out, and there is no
Unstaged section: the range names committed history, so the local worktree is
irrelevant. Three-dot syntax is rejected; use two dots.

`adiff pr <number>` renders a pull request instead of the local branch. The PR's base
and head branches are resolved with `gh pr view`, both tips are fetched from origin into
temporary refs under `refs/adiff/` (GitHub serves every PR head at
`refs/pull/<n>/head`, so cross-fork PRs work too), and the walkthrough covers
`merge-base(base, head)..head`. The local worktree is never touched or consulted: no
branch is checked out, and there is no Unstaged section. The temporary refs are deleted
when the run ends. This mode requires the `gh` CLI and a GitHub origin; a missing gh, a
failed resolution, or a non-GitHub remote exits 1 with the underlying message. The
walkthrough title uses the PR's branch names and notes the PR number.

| Flag | Default | Meaning |
|------|---------|---------|
| `--annotate` | `auto` (`never` for `-`) | Annotate through the selected backend: `auto`, `always`, or `never` |
| `--ai` | `false` | Shorthand for `--annotate=always` |
| `--backend` | `$ADIFF_BACKEND` or `claude` | Annotation backend to use |
| `--model` | `$ADIFF_MODEL` | Model passed through to the annotation backend |
| `--color` | `auto` | Colorize output: `auto`, `always`, or `never` |
| `--no-pager` | `false` | Do not pipe output through a pager |
| `--refresh` | `false` | Re-annotate even when a cached walkthrough exists |
| `--jobs` | `0` | Concurrent annotation requests in per-commit mode (`0` means the default of 4, `1` is serial) |
| `-U`, `--unified` | git's `diff.context` | Lines of context in each hunk |
| `-w`, `--ignore-all-space` | `false` | Ignore whitespace when comparing lines |
| `-b`, `--ignore-space-change` | `false` | Ignore changes in the amount of whitespace |
| `--ignore-blank-lines` | `false` | Ignore changes whose lines are all blank |

Anything after `--` is a git pathspec, so `adiff origin/main -- internal/render/ '*.go'`
narrows the walkthrough the way `git diff` would. The four diff flags pass straight
through to the `git show`, `git diff`, and `git log` commands adiff runs; leave `-U` off
and your configured `diff.context` applies. A filter that matches nothing exits 1 and
says the filter is why. Git's output-format flags (`--stat`, `--name-only`, `--raw`) are
not accepted: they replace the output adiff exists to produce.

Output goes through a pager when stdout is a TTY: `$ADIFF_PAGER`, then `$PAGER`, then
`less -RFX`. Exit codes: 0 on rendered output (including the unannotated fallback), 1
when the repo state is unusable or there is nothing to show, 2 on flag or usage errors.

Within modified lines, the words that actually changed are emphasized with a brighter
background than the rest of the line, the way delta renders diffs, so a one-token edit
stands out from its surroundings. A mostly-rewritten line stays uniformly dark, where
per-word emphasis would just be noise.

## Annotation modes

The default is per mode. Ref-based modes (`adiff`, `adiff <base>`, `adiff <a>..<b>`,
`adiff pr <n>`) default to `auto`, because running one is a deliberate act performed
once per branch and the walkthrough is the reason the tool exists. Standard input
defaults to `never`, because it sits behind `git config core.pager` and fires on every
`git diff` typed. `--ai` is shorthand for `--annotate=always`, and the later of the two
on the command line wins, so `alias ad='adiff --ai'` stays overridable with
`ad --annotate=never`. `$ADIFF_ANNOTATE` supplies the mode when no flag names one, in
either direction (`ADIFF_ANNOTATE=never adiff`, `ADIFF_ANNOTATE=auto git diff | adiff -`);
an invalid value exits 2 rather than leaving you silently un-annotated.

`--annotate=auto` annotates only when stdout is a TTY. A non-TTY consumer
is a script or an agent that can read the raw structure itself; spawning a nested
`claude -p` there wastes a model call and, under an agent's command timeout, likely gets
killed mid-run. When auto skips for this reason, adiff prints one stderr line saying so
and naming `--ai` to force. Color and paging follow the same TTY detection,
so agent-invoked runs get plain, uncolored, unpaged text by default.

`--annotate=always` forces the backend call even without a TTY (nested `claude -p` from
inside a Claude Code session works for the default backend; it is a child process with
its own auth).
`--annotate=never` skips the call entirely, which is also the fast path for rendering
development.

Annotation failure is never fatal. If the backend call fails or returns something that
does not parse after one retry, adiff renders the full unannotated walkthrough anyway
with a warning banner at the top. Hunks the model failed to annotate still render.

## Reading a diff from standard input

`adiff -` renders a diff someone else produced:

```
git diff | adiff -
git diff --cached | adiff -
git log -p --reverse origin/main..HEAD | adiff -
git show HEAD | adiff -
```

Git parses the arguments, so every `git diff` flag works, including the ones adiff does
not implement itself. A `git log -p` stream reconstructs its per-commit sections from
the `commit <sha>` headers; a plain diff has no headers and renders as a single Patch
section. A merge commit that `git log -p` lists without a diff keeps its heading with
nothing under it, which is the truthful statement that the merge contributed nothing to
this view.

This is also how adiff works as a pager:

```
git config core.pager 'adiff -'
```

Every `git diff`, `git show`, and `git log -p` then renders through adiff, with syntax
highlighting, line-number gutters, and word-level emphasis, and without annotation or a
model call. Pass `--ai` (`git diff | adiff - --ai`) or set `ADIFF_ANNOTATE=auto` when you
want the editorial layer on a piped diff.

Standard input mode is the explicit `-` argument, never inferred from a pipe: adiff runs
with stdin redirected under CI and agent harnesses, and inferring would silently turn
those runs into "no diff on standard input". It takes no other argument, and the git diff
flags do not apply, since no git command runs. Three inputs are unsupported: `--graph`
decoration (its prefixes hide the headers, so nothing parses), a custom `--format=`, and
the combined diffs `git show` emits for a merge, which are dropped rather than rendered.

## Annotation backend

`--backend` selects the annotation backend. It currently accepts `claude`, which shells
out to `claude -p --output-format json`. When the flag is unset, `$ADIFF_BACKEND`
supplies the default; when neither is set, adiff uses `claude`.

Backend support lives behind `internal/annotate.Backend`. A new backend should follow
the `claudeBackend` shape in `internal/annotate/backend.go` and the stub-binary tests in
`internal/annotate/stub_test.go`: prompt in, raw reply text out, cost if the harness
reports one, context deadline honored, and no tests invoking a real harness binary.

## Model selection

`--model` passes straight through to the selected backend; when the flag is unset,
`$ADIFF_MODEL` supplies the default, and when neither is set the backend picks its own
default. The flag always wins over the environment. The effective backend and model are
part of every cache key, so switching either re-annotates rather than replaying a
walkthrough written by a different harness or model.

## Progress and cost

While annotation runs, stderr shows what is happening: on a TTY a single-line spinner
updates in place naming the current phase (annotating the branch, annotating commit
k/N, generating the overview), and without a TTY each phase prints as one plain line
instead. The spinner erases itself before any other stderr note, so warnings never
interleave with animation frames.

After annotation, one stderr line totals the spend across every backend call, retries
and failures included, taken from each call's reported cost:

```
adiff: annotation cost: $0.0312 (3 claude calls)
```

Large branches (over roughly 200KB of diff) and partially-cached runs annotate per
commit rather than in one request, and those per-commit requests now run up to 4 at a
time. `--jobs` tunes the concurrency (`--jobs 1` restores serial annotation), and the
progress line shows completions as they land ("annotating commits (k/N done)"). Results
assemble in commit order regardless of which request finishes first, so the output is
identical either way.

A cache replay costs nothing and says so: `annotation cost: $0.0000 (replayed from
cache)`. Under subscription
auth the figure is the notional API-equivalent cost of the calls, not extra dollars
billed; it exists to show what a run would cost at API prices.

## Caching

Validated annotations are cached so re-running adiff on an unchanged diff never spends a
backend call. The cache lives in `os.UserCacheDir()/adiff` (typically
`~/.cache/adiff` on Linux), overridable with `$ADIFF_CACHE_DIR`. Two kinds of entries
are kept: an exact-match entry for the whole run, keyed by a hash of the annotation
request, backend, model, and a prompt-schema version; and one entry per commit, keyed
by the commit's patch content rather than its SHA, so an unmodified commit survives a
rebase.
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
protojson (unknown fields rejected). A reply that does not parse triggers one cheap
repair retry carrying only the broken reply, the parse error, and the schema, never the
diff again, so a serialization mistake costs the reply's size rather than a second full
request; a second failure falls back to the unannotated rendering.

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

## Follow-ups

A `--max-cost` spend cap, a direct Anthropic API backend, and a side-by-side diff
layout are follow-ups tracked in PLAN.md.

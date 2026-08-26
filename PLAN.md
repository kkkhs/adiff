# adiff: annotated diff CLI

A Go CLI that renders a branch's changes as an editorialized, per-commit walkthrough in
the terminal. Claude supplies the editorial layer (annotations, hunk split points, file
treatments) through a well-defined protobuf API; adiff owns everything else: git data,
diff parsing, syntax highlighting, and ANSI rendering. Running `adiff` with no arguments
walks the current branch against its merge base with the default branch.

This tool replaces an earlier attempt to do the same thing inside a Claude Code skill.
Two approaches failed there: Claude Code strips ANSI escape codes from assistant text
(anthropics/claude-code#16668, #30534), and replaying hunks through the Edit tool hid
every diff behind collapsed tool-call blocks. A standalone CLI owns its terminal output,
so neither problem applies.

## Design principles

1. **Complete by construction.** adiff parses and renders the real diff itself. Claude's
   output is metadata only, keyed to hunks adiff already discovered. Claude cannot omit,
   truncate, or alter diff content; the worst it can do is fail to annotate a hunk, which
   still renders (with a visible "no annotation" marker). This is the core trust
   property: the tool exists to help humans review LLM-generated code, so the LLM must
   not be able to hide anything.
2. **Fail loudly, degrade visibly.** If the Claude call fails or returns garbage after
   one retry, render the full unannotated walkthrough anyway with a prominent warning
   banner at the top. Never silently degrade; never die without output when the diff
   itself is renderable.
3. **Deterministic core, replaceable brain.** Everything except the annotation call is
   pure and testable. The Claude backend sits behind a small interface so a different
   backend (direct API, different model) can be swapped in later.

## Product requirements

These carry over design decisions already settled during the skill iterations. They are
requirements, not suggestions.

### Scope and ordering

- Resolve the base like the sibling skills: no argument means detect the default branch
  (`git symbolic-ref refs/remotes/origin/HEAD`, falling back to `origin/main` then
  `origin/master`) and compute `git merge-base <base> HEAD`. The branch's commits are
  exactly `merge_base..HEAD`.
- A positional argument is an explicit base ref. (PR-number resolution via `gh` is a
  follow-up, not v1.)
- Commits render in chronological order, oldest first, numbered `1/N` through `N/N`.
- Uncommitted work renders last as an "Unstaged" section (`git diff HEAD`, covering
  staged and unstaged edits, plus untracked files). No commits at all is fine: the
  output is then just the Unstaged section.
- Every hunk of every commit renders. Generated files are the one exception: they get a
  heading, a diffstat, the reason they're considered generated, and what caused them to
  change, but no hunk content. Binary files get a heading and a one-line note.

### Rendering (delta-style, validated during the skill work)

- Modified-file hunk lines: the `+`/`-` marker alone is colored (green `\e[1;32m`, red
  `\e[1;31m`), followed by two spaces of padding, then the line body syntax-highlighted
  over a dark background (256-color `48;5;22` for additions, `48;5;52` for removals).
  Context lines get three leading spaces (to stay column-aligned with the padded
  markers) and plain syntax highlighting with no background. Hunk headers (`@@`) render
  dim cyan. Line numbers in a dim gutter, old and new columns, like Claude Code's
  native diff view.
- Syntax highlighting via chroma (the Go pygments port), lexer inferred from filename,
  with a dark-terminal default style. When laying a background under highlighted text,
  re-assert the background after every SGR sequence the highlighter emits, and carry
  fg/bg/attribute state across line boundaries so multi-line tokens (docstrings, block
  comments) stay styled. Both of these were bugs found and fixed in the prototype;
  don't rediscover them.
- Annotations render in dim italics (`\e[2;3m`) behind a dim `│` block-quote rail,
  wrapped to the terminal width less the rail and capped at 80 columns, placed directly
  beneath the hunk (or hunk segment) they describe. The rail sits in the change-marker
  column, past the line-number gutter, and added or deleted files put it the same three
  columns left of their content. Overview, commit intent, and the discrepancy line stay
  unquoted prose at the full width.
- Brand-new files do not render as a wall of `+` lines: the file heading gets a green
  `+` beside the filename and a `(new file)` note, and the body renders fully
  syntax-highlighted with no markers and no background. Deleted files are symmetric: a
  red `-` beside the filename, `(deleted)`, content dimmed.
- Headings: a top-level title line (`Annotated diff: <branch> (<N> commits vs <base>)`),
  a bold commit heading per commit (`Commit k/N -- <short-sha> <subject>`), a file
  heading per file. Each commit also gets a short intent paragraph (from Claude)
  rendered as normal-weight text before its files.
- Long hunks are split into segments at the points Claude chooses (logical seams,
  roughly every 35 lines), with the segment's annotation between them. adiff validates
  split offsets fall inside the hunk and never mid-line; invalid splits are dropped
  (the hunk renders whole) rather than guessed at.
- Output goes through a pager when stdout is a TTY and the output exceeds one screen:
  respect `$ADIFF_PAGER` then `$PAGER`, default `less -RFX` (the same convention git
  uses). `--no-pager` disables. `--color=auto|always|never` with auto detecting TTY.

### Editorial voice (encoded in the prompt, not in Go)

- Annotations describe and connect; they do not judge. What the hunk does, why it is
  necessary, what other hunks or commits it relates to (named by file or short SHA,
  forward and backward). Trivial hunks get one short sentence.
- Each commit gets an intent paragraph drawn from its message and diff, placing it in
  the arc of the branch.
- If a commit message claims something its diff does not do (or vice versa), the
  commit paragraph notes the discrepancy. Mismatches are signal for reviewers of
  LLM-generated work.
- A branch-level overview paragraph opens the walkthrough.

## Architecture

```
cmd/adiff/main.go        CLI entry: flags, orchestration
internal/gitdiff/        git plumbing + unified-diff parsing into a typed model
internal/annotate/       Claude invocation, protojson parsing, validation, retry
internal/render/         ANSI walkthrough renderer (chroma, pager, wrapping)
proto/adiff/v1/          annotations.proto (the Claude-facing API)
gen/adiff/v1/            generated Go (protoc-gen-go via buf)
```

Data flow:

```
gitdiff.Collect()  -> Branch{Commits[]{Files[]{Hunks[]}}, Unstaged}
annotate.Run(req)  -> adiffv1.Walkthrough (or nil + warning on failure)
render.Write(out, branch, walkthrough, opts)
```

### Git layer (internal/gitdiff)

Shell out to the `git` binary rather than using go-git: the skill logic already proved
out the exact commands, go-git is a heavy dependency with known edge-case gaps, and
adiff always runs where git exists. Commands used: `symbolic-ref`, `merge-base`,
`log --reverse --format=...`, `show --format='' <sha>`, `diff HEAD`,
`status --porcelain`, `show <sha>:<path>` (only if needed for context lines).

Parse unified diff output into a typed model: file status (added, deleted, modified,
renamed, binary) from the diff headers, hunks with old/new start lines and line lists
(each line: origin marker, content). Detect generated files deterministically here:
well-known lockfile names (package-lock.json, Cargo.lock, go.sum, poetry.lock, ...),
`Code generated ... DO NOT EDIT` / `@generated` markers in content, vendored paths.
Claude can additionally flag a file as generated via the API, but adiff's own detection
does not depend on it.

### Protobuf API (proto/adiff/v1/annotations.proto)

The contract Claude programs against. Both directions are proto-defined: adiff builds an
`AnnotationRequest`, serializes it to JSON (protojson), and embeds it in the prompt;
Claude replies with a single JSON object that must parse as a `Walkthrough` via strict
`protojson.Unmarshal`. Sketch (field-level docs in the real file; every message
documented, since the .proto doubles as the API reference shown to Claude):

```proto
syntax = "proto3";
package adiff.v1;

message AnnotationRequest {
  string branch = 1;
  string base_ref = 2;
  repeated CommitInput commits = 3;      // oldest first
  UnstagedInput unstaged = 4;
}

message CommitInput {
  string short_sha = 1;
  string subject = 2;
  string body = 3;
  repeated FileInput files = 4;
}

message FileInput {
  string path = 1;
  FileStatus status = 2;                 // ADDED | DELETED | MODIFIED | RENAMED | BINARY
  bool detected_generated = 3;
  repeated HunkInput hunks = 4;          // numbered; content included verbatim
}

message HunkInput {
  int32 index = 1;
  string header = 2;                     // the @@ line
  string content = 3;                    // full hunk text, unified format
}

message Walkthrough {
  string overview = 1;                   // branch-level paragraph
  repeated CommitAnnotation commits = 2;
  CommitAnnotation unstaged = 3;
}

message CommitAnnotation {
  string short_sha = 1;                  // must match a CommitInput ("" for unstaged)
  string intent = 2;                     // the commit paragraph
  string discrepancy = 3;                // non-empty only when message and diff disagree
  repeated FileAnnotation files = 4;
}

message FileAnnotation {
  string path = 1;
  FileTreatment treatment = 2;           // RENDER | SKIP_GENERATED
  string skip_reason = 3;                // required when SKIP_GENERATED
  string note = 4;                       // optional whole-file annotation (new files)
  repeated HunkAnnotation hunks = 5;
}

message HunkAnnotation {
  int32 hunk_index = 1;                  // must match a HunkInput
  repeated Segment segments = 2;         // in order, covering the hunk
}

message Segment {
  int32 end_line = 1;                    // 1-based line offset into the hunk body where
                                         // this segment ends; last segment may omit it
  string annotation = 2;                 // dim-italic text rendered after the segment
}
```

Validation in `internal/annotate`: unknown SHAs, paths, or hunk indexes are dropped
with a stderr note; segment offsets are clamped to hunk bounds and must be increasing;
a `SKIP_GENERATED` treatment on a file adiff did not detect as generated is honored
only if `skip_reason` is non-empty (and always noted in output). Nothing Claude sends
can remove a hunk from the rendered output.

### Claude invocation (internal/annotate)

v1 backend: shell out to `claude -p` (Claude Code headless), which reuses the user's
existing subscription and auth. The prompt contains: a short role preamble, the
editorial-voice rules from this plan, the protojson-rendered `AnnotationRequest`, the
response contract ("reply with exactly one JSON object valid as adiff.v1.Walkthrough,
no prose, no code fences"), and the .proto text itself as the schema reference. Use
`--output-format json` and extract the result text; strip a stray code fence if one
appears anyway.

On unmarshal failure, do not re-send the request: the diff did not change and the
editorial work is already done, only the serialization is broken. Retry once with a
repair prompt containing only the broken reply verbatim, the parse error, and the
.proto schema, instructing the model to return the same content as one corrected JSON
object (no AnnotationRequest, no diff content), so the retry's input cost is the reply
plus the schema instead of the whole diff. The repaired reply goes through the same
strict parse and validation as any other. On second failure, return nil and let main
render unannotated with the warning banner. (Repair-based retry replaced full-resend
retry on 2026-08-18 after a real-world proto syntax error showed a one-character
mistake doubling a run's input cost.) Configurable timeout (default generous, several minutes for large branches;
the run is interactive but the user asked for this). `--model` passes through to
`claude --model`. `--annotate=never` skips the call entirely (fast plain walkthrough,
also the rendering-development workflow).

### Running under an agent

adiff will sometimes be run by Claude itself from inside a Claude Code session (the
Bash tool, a skill, a script). Design for it explicitly:

- `--annotate=auto|always|never`, default auto, mirroring `--color`: auto annotates
  only when stdout is a TTY. A non-TTY consumer is a script or an agent that can read
  the raw structure itself; spawning a nested `claude -p` there wastes a model call
  and, under the Bash tool's default timeout, likely gets killed mid-run. When auto
  skips, print one stderr line saying so and naming `--annotate=always` to force.
- Color and pager already follow TTY detection, so agent-invoked runs get plain
  uncolored, unpaged text.
- Nested `claude -p` from within a session does work (child process, own auth), so
  `--annotate=always` under an agent is allowed, just never the silent default.

v1 sends the whole branch in one request so cross-commit references come out well.
Guard: if the total diff exceeds a size threshold (~200KB), fall back to per-commit
requests plus one overview request, and say so in a stderr note. The threshold and
chunking details can be tuned later; the interface (`annotate.Backend`) should not
assume single-shot.

### Annotation cache (internal/annotate)

Annotation output is cached so re-running adiff on an unchanged diff never spends a
model call, and extending a branch only pays for what changed. Added to v1 scope with
user approval on 2026-08-18.

- Location: `os.UserCacheDir()/adiff/`, overridable with `$ADIFF_CACHE_DIR`. Cache
  writes are best-effort: a failed write is a stderr note, never fatal.
- Exact match: the key is a SHA-256 over the protojson `AnnotationRequest`, the model,
  and a prompt-schema version constant; the value is the validated `Walkthrough`
  JSON. A hit replays the walkthrough with no Claude call and one stderr note naming
  `--refresh`.
- Incremental reuse: alongside the whole-run entry, each validated `CommitAnnotation`
  is cached keyed by a content hash of its commit's patch bytes (not the SHA, so an
  unmodified commit survives rebase). When some commits hit and some miss, only the
  misses are annotated, through the same per-commit request path the size-based
  chunking uses, and the branch overview is always regenerated on a partial hit so it
  reflects the whole branch. Cached annotations keep whatever cross-commit references
  they were written with; they are not rewritten to mention newer commits.
- The unstaged section is reused only when its diff bytes hash identically; otherwise
  it alone is re-annotated.
- `--refresh` skips all cache reads (writes still happen), forcing full
  re-annotation. Entries carry the prompt-schema version, so bumping it invalidates
  stale entries; entries older than 30 days are pruned opportunistically on write.

### Progress and cost reporting (internal/annotate)

Added to scope pre-release with user approval on 2026-08-18.

- While annotation runs, stderr shows progress: with a TTY, a single-line spinner
  updated in place naming the phase ("annotating branch...", "annotating commit k/N
  (<sha>)", "generating overview..."); without a TTY, one plain stderr line per phase.
  The spinner erases itself before any other stderr note so notes never interleave
  with animation frames.
- Every backend call reports its own cost; the claude implementation reads the
  envelope's total_cost_usd. Costs are summed across all calls including retries and
  failures. After annotation one stderr line reports it: "annotation cost: $<amount>
  (<n> <backend> call(s))". A cache replay reports $0.00 and says cached. Under
  subscription auth the figure is the notional API-equivalent cost, not extra dollars
  billed; the README says so.
- Backend.Complete returns the reply text plus the call's cost.

### Model selection

`--model` passes through to `claude --model` (existing). When the flag is unset,
`$ADIFF_MODEL` supplies the default. The effective model remains part of cache keys.

### Backend selection

Issue #1 adds `--backend` with `$ADIFF_BACKEND`, defaulting to `claude`. The first
change only introduces the selection surface and registry; `claude` remains the only
built-in backend until separate issues add Codex or Gemini implementations. Cache keys
include backend name as well as model, and cost reporting names the selected backend.

### PR mode (adiff pr <number>)

Added to scope pre-release at the user's request on 2026-08-18 (was a follow-up).

- `adiff pr 1234` renders that pull request: the base branch is resolved via
  `gh pr view 1234 --json baseRefName,headRefName,number`, the PR head and base tip
  are fetched from origin into temporary refs under refs/adiff/ (GitHub serves PR
  heads at refs/pull/<n>/head, which also covers cross-fork PRs), the walkthrough
  covers merge-base(base, head)..head, and there is no Unstaged section: the local
  worktree is irrelevant to a PR. Temporary refs are deleted after the run.
- Requires gh and a GitHub origin; a missing gh, a failed resolution, or a non-GitHub
  remote is exit 1 with a clear message. The title uses the PR's branch names and
  notes the PR number.
- internal/gitdiff grows CollectRange(dir, base, head) (like Collect but explicit
  head and no unstaged collection); the gh and fetch orchestration lives in a small
  internal/pr package so gitdiff stays gh-free. Spend limits were considered and
  deliberately deferred (see Follow-ups).

## v0.2.0 scope (approved 2026-08-18)

Three features; spend limits explicitly excluded until the user has more usage
experience.

### Word-level intra-line highlighting (internal/render)

- Within a hunk, an adjacent run of removals followed by a run of additions is
  paired line-by-line by index. Each pair is tokenized (alternating runs of
  alphanumerics and non-alphanumerics) and diffed with an LCS; tokens the diff
  marks as changed render with a brighter background (256-color `48;5;88` on
  removal lines, `48;5;28` on addition lines) while unchanged tokens keep the
  base `48;5;52`/`48;5;22`. Syntax-highlighted foregrounds are preserved on
  both.
- Emphasis is skipped for a pair when more than 60% of either line's tokens
  changed: a mostly-rewritten line reads better uniformly dark. Unpaired lines
  (unequal run lengths' tails) render as today. `--color=never` output is
  byte-identical to v0.1.0.

### Parallel per-commit annotation (internal/annotate)

- The per-commit path annotates up to Options.Jobs commits concurrently
  (default 4; 1 restores serial). The unstaged pseudo-commit and the overview
  request join the same pool; results assemble in request order regardless of
  completion order, so output is deterministic.
- Progress shows completions ("annotating commits (k/N done)"); notes and cost
  accounting already serialize through the progress mutex. Failure semantics
  are unchanged: a failed chunk renders unannotated with a note and only
  blocks the exact-entry cache write.

### Commit ranges (cmd/adiff)

- `adiff <a>..<b>` renders head b against merge-base(a, b) via CollectRange:
  the same branch-vs-base semantics as `adiff <base>` with an explicit head,
  not raw `git rev-list a..b`. No Unstaged section (like PR mode). A
  positional containing ".." is a range; three-dot syntax is rejected with a
  hint to use two dots; everything else stays a base ref. `--jobs` wires
  Options.Jobs through main.

## v0.3.0 scope (approved 2026-08-21)

Three features that expose the renderer's standalone value and give adiff a way to
accept a diff from anywhere. Git's output-format flags (`--stat`, `--numstat`,
`--name-only`, `--raw`, `-y`, `-c`) are out of scope, since they replace the output
adiff exists to produce, as is `diff(1)` parity proper (two file paths, `-e`,
`--label`), which is a different program.

### Per-mode annotation default (cmd/adiff)

- Ref-based modes keep `--annotate=auto`: `adiff` with no arguments is a deliberate
  act performed once per branch, and the walkthrough is why the tool exists. Stdin
  mode defaults to `never`, because it exists to sit behind
  `git config core.pager 'adiff -'` and fire on every `git diff` typed.
- `--ai` is shorthand for `--annotate=always`; the later of the two on the command
  line wins, so an alias stays overridable. `$ADIFF_ANNOTATE` supplies the mode when
  no flag names one, in either direction. An invalid value is exit 2, matching an
  invalid `--annotate`.

### Stdin mode (cmd/adiff, internal/gitdiff)

- `git diff <any flags> | adiff -` and `git log -p --reverse main..HEAD | adiff -`
  render through the existing walkthrough renderer. Git does the argument parsing,
  which buys complete git-diff parity for free.
- `gitdiff.ParseStream` splits a stream on `commit <sha>` headers at column 0,
  reconstructing per-commit sections; files before the first header, and a stream
  with no headers at all, land in the patch section, which reuses `Branch.Unstaged`
  under the label "Patch". A commit `git log -p` lists with no files (a merge) is
  kept: the heading with nothing under it is the truthful statement that the merge
  contributed nothing to this view.
- Stdin mode is the explicit `-` argument, never inferred from a piped stdin, and no
  git command runs in it. Unsupported input: `--graph`, custom `--format=`, and the
  combined diffs `git show <merge>` emits.

### Git-native diff flags (cmd/adiff, internal/gitdiff, internal/pr)

- Pathspecs after `--`, plus `-U<n>`, `-w`, `-b`, and `--ignore-blank-lines`, pass
  through to the `git show`, `git diff`, and `git log` invocations. A zero
  `DiffOptions` reproduces today's argv byte for byte, so the user's configured
  `diff.context` is never silently overridden.
- `git log -- <spec>` filters by TREESAME rather than by diff content, so a filter
  can leave a listed commit with an empty patch. Commits emptied by a filter are
  dropped, but only when a filter is active, which keeps `k/N` numbering contiguous
  and stops adiff paying for an annotation request over an empty patch.

## Implementation plan (by commit)

Follow COMMITTING.md conventions (conventional commits, one concern per commit, commit
each unit as it lands). Tests get their own commits after the unit they cover. Check
current library versions before adding dependencies (chroma, protobuf runtime, buf);
do not trust remembered versions.

1. `chore: scaffold module and build tooling`
   `go mod init github.com/willfindlay/adiff`, `cmd/adiff/main.go` printing a stub,
   Makefile with `build`, `test`, `lint` (golangci-lint), `fmt`, `generate` targets,
   .gitignore, stdlib `flag` for CLI parsing (single command, few flags; cobra is not
   needed). Flags wired but inert: `--base`, `--annotate`, `--model`, `--color`,
   `--no-pager`.

2. `feat(gitdiff): collect branch data and parse unified diffs`
   `internal/gitdiff`: base resolution, merge-base, commit enumeration, `git show`
   parsing into the typed model (files, statuses, hunks, renames, binary detection),
   unstaged + untracked collection, deterministic generated-file detection. Pure
   functions over command output; the git runner is an interface so tests can inject
   canned output where a real repo is overkill.

3. `test(gitdiff): fixture-repo and parser tests`
   Table tests for the diff parser over captured `git show` output (committed as
   testdata), plus an integration test that builds a throwaway repo in `t.TempDir()`
   with real git commands (commits, a rename, a binary file, an untracked file) and
   asserts the collected model. Set `GIT_CONFIG_GLOBAL=/dev/null` and explicit user
   config in the fixture so host gitconfig cannot leak in.

4. `feat(proto): define the adiff.v1 annotation API`
   `proto/adiff/v1/annotations.proto` as sketched above, `buf.yaml` +
   `buf.gen.yaml`, generated code committed under `gen/`. Every message and field
   carries doc comments; the file is the schema reference embedded in the prompt, so
   write the comments for Claude as much as for Go readers.

5. `feat(render): ANSI walkthrough renderer`
   `internal/render`: the full rendering spec from Product requirements. Takes the
   gitdiff model plus an optional Walkthrough; annotations absent means the structure
   still renders (this is also the `--annotate=never` path). Chroma for highlighting with
   the background re-assertion and cross-line SGR state carry described above. Width
   detection (`golang.org/x/term`), annotation wrapping, pager spawn, color mode.

6. `test(render): golden-file rendering tests`
   Golden ANSI outputs under `testdata/golden/` with an `-update` flag, covering:
   modified hunks with splits, new file, deleted file, binary, generated skip, rename,
   unstaged section, no-annotation fallback, `--color=never`. Goldens are bytes;
   review them with `less -R` when updating.

7. `feat(annotate): Claude backend with protojson contract`
   `internal/annotate`: Backend interface, `claude -p` implementation, prompt
   assembly (editorial rules + request JSON + proto text), strict protojson parse,
   validation/clamping as specced, single retry with error feedback, size-based
   chunking fallback, timeout, model passthrough.

8. `test(annotate): stub-binary backend tests`
   Tests inject a fake `claude` executable (a shell script written to `t.TempDir()`,
   prepended to PATH) that replays canned responses: valid walkthrough, malformed
   JSON then valid on retry, twice-invalid, references to unknown hunks. Assert
   validation drops and warnings.

9. `feat(annotate): annotation cache with incremental reuse`
   The cache specced above: exact-match walkthrough replay, per-commit reuse keyed by
   patch-content hash, overview regeneration on partial hits, version-stamped
   entries, opportunistic pruning.

10. `test(annotate): cache behavior tests`
    With the stub claude binary: an exact hit makes zero claude invocations; a branch
    extended by one commit annotates only that commit and regenerates the overview;
    `--refresh` bypasses reads; a corrupted cache entry is ignored and overwritten.

11. `feat: wire the pipeline in main`
    Orchestrate collect, annotate, render; the `--refresh` flag; the warning banner on
    annotation failure; exit codes (0 with output, 1 on unusable repo state, distinct
    message when there is nothing at all to show).

12. `docs: README with usage and the API contract`
    Usage, flag reference, how the protobuf contract works, annotation modes, caching,
    development workflow (`make generate`, goldens).

13. `feat(annotate): progress display and cost reporting`
    The spinner/plain progress phases and summed total_cost_usd reporting specced
    above; Backend.Complete returns text plus cost.

14. `test(annotate): progress and cost tests`
    Stub-binary tests asserting per-phase progress lines in non-TTY mode, cost
    summing across calls and retries, and the cached-replay $0.00 line.

15. `feat(gitdiff): collect explicit ranges`
    CollectRange(dir, base, head): Collect generalized to an explicit head with no
    unstaged collection.

16. `test(gitdiff): range collection tests`
    Fixture-repo coverage for CollectRange, including head detached from the current
    branch and the no-unstaged guarantee.

17. `feat(pr): resolve pull requests via gh`
    internal/pr: gh pr view resolution, fetch into refs/adiff/ temp refs, cleanup,
    label assembly. gh runner behind an interface for stubbing.

18. `test(pr): stub-gh resolution tests`
    Tests with stub gh and git binaries covering resolution, fetch ref wiring,
    cleanup, and error surfaces (no gh, bad PR number).

19. `feat: wire pr mode, model env, and annotation reporting in main`
    `adiff pr <n>` argument form, $ADIFF_MODEL default, progress/cost options
    plumbed, README-facing stderr behavior.

20. `docs: README for pr mode, progress, cost, and model selection`

21. `feat(annotate): repair-based retry`
    The repair prompt specced above: parse failures retry with the broken reply, the
    error, and the schema only, never the full request.

22. `test(annotate): repair retry tests`
    Stub tests asserting the second call's prompt contains the broken reply and error
    but not the request JSON or hunk content, that a repaired reply parses/validates
    normally, and that a failed repair still falls back to nil.

23. `feat(render): word-level intra-line highlighting`
24. `test(render): word-level goldens`
    New goldens for paired edits (small change emphasized, mostly-rewritten
    pair unemphasized, unequal run tails), plus the assertion that
    `--color=never` output is unchanged from v0.1.0.
25. `feat(annotate): parallel per-commit annotation`
26. `test(annotate): parallel annotation tests`
    Order-independent assertions (sets and counts, not sequence), Jobs=1
    serial equivalence, deterministic assembly order, failure isolation
    under concurrency.
27. `feat: commit-range arguments and --jobs flag`
28. `docs: README for ranges, parallel annotation, and word-level highlighting`

## Follow-ups (explicitly not v1)

- Commit-range arguments (`adiff a..b`).
- Spend limits: a --max-cost cap enforced at call boundaries from actual reported
  costs (first call always allowed, later calls gated by the accumulated total).
  Considered pre-release on 2026-08-18 and deliberately deferred by the user.
- Direct Anthropic API backend with structured outputs (remember: json_schema requests
  400 unless `additionalProperties: false` is set on every nested object).
- Per-commit parallel annotation for very large branches.
- Retiring or thinning the `/annotated-diff` Claude Code skill to shell out to adiff.
- Side-by-side layout, word-level intra-line diff highlighting.

# Decisions

One line per judgment call: what was decided, why, what was rejected.

- 2026-08-18: Commit directly on main. Local-only repo with no remote; a PR branch flow
  has nothing to merge into. Revisit when a GitHub remote exists.
- 2026-08-18: User instructed autonomous end-to-end orchestration ("set up the remaining
  scaffolding you need. then orchestrate the full implementation of the plan"), so the
  work breakdown is recorded in PROGRESS.md rather than pre-approved interactively.
- 2026-08-18: The `buf` on PATH is a docker-wrapped work shell function (isovalent
  builder image). Rejected using it; buf runs pinned via `go run
  github.com/bufbuild/buf/cmd/buf@v1.72.0` from the Makefile, protoc-gen-go pinned the
  same way in buf.gen.yaml, keeping the module graph free of buf's dependencies.
- 2026-08-18: Dependency versions verified against proxy.golang.org today, not memory:
  chroma/v2 v2.27.0, google.golang.org/protobuf v1.36.12, golang.org/x/term v0.45.0,
  buf v1.72.0.
- 2026-08-18: Annotation caching (exact-match walkthrough replay plus incremental
  per-commit reuse) added to v1 scope at the user's request, user chose "both in v1".
  Bypass flag named --refresh, not --force, because --force reads as forcing
  annotation on, which --annotate=always already means.
- 2026-08-18: Proto deviations from the PLAN.md sketch, accepted after review: enum
  values use buf STANDARD prefixed naming (FILE_STATUS_ADDED, ...); the request's
  unstaged field is a CommitInput with short_sha "" because the sketch referenced an
  UnstagedInput message it never defined; HunkInput.index is 0-based; buf lint
  category is STANDARD because DEFAULT is deprecated in buf 1.72.
- 2026-08-18: Incident: the gitdiff agent's fixture git commands ran without an
  isolated working directory and committed to / reset the real repo, destroying two
  landed commits (recovered from the reflog; final history re-created cleanly). Rule
  going forward: every fixture git invocation in agent prompts and tests must pin its
  working directory explicitly (git -C or cmd.Dir).
- 2026-08-18: gitdiff models binary as a bool orthogonal to the four-way status
  instead of the spec's fifth status value: a binary file is also
  added/deleted/renamed, and annotate can map the flag to the proto BINARY status.
- 2026-08-18: `git show <sha>:<path>` from the spec's command list went unused; the
  parsed diff already carries everything downstream layers need.
- 2026-08-18: annotate.Backend takes an assembled prompt rather than a request, so
  the retry can append the previous error and the full/per-commit/overview prompt
  variants share one implementation. Prompts go in on stdin to dodge argv limits.
- 2026-08-18: Per-commit cache keys hash the commit's SHA-less CommitInput (message
  included) rather than raw patch bytes alone: a rebase without content change still
  hits, while rewording re-annotates since intent draws on the message.
- 2026-08-18: SKIP_GENERATED without a skip_reason on an undetected file is
  downgraded to RENDER (annotation kept) instead of dropping the file annotation:
  the least destructive reading of the spec rule.
- 2026-08-18: Renderer emits ANSI directly from chroma tokens (no chroma formatter),
  style monokai as the dark default; pager runs the configured command via sh -c,
  matching git's convention.
- 2026-08-18: Pre-release scope additions at the user's request: annotation progress
  indicator, cost display from the claude envelope's total_cost_usd, $ADIFF_MODEL
  default, and PR mode (adiff pr <n>). Spend limits explicitly deferred by the user
  ("no limit for now"); the call-boundary design is recorded in Follow-ups.
- 2026-08-18: PR mode fetches refs/pull/<n>/head into temporary refs/adiff/ refs
  rather than checking anything out: the local worktree is never touched and
  cross-fork PRs work through the same ref namespace.
- 2026-08-18: Retry on parse failure became a repair call (broken reply + error +
  schema, no request) after the user hit a real proto syntax error and observed the
  full-resend retry doubling input cost. User approved fixing pre-release. Rejected:
  local unknown-field stripping (weakens the strict contract for little gain) and
  deferring to v0.1.1.
- 2026-08-18: v0.2.0 scope set by the user: word-level highlighting, commit ranges,
  parallel per-commit annotation. Spend limit explicitly held back until the user has
  more real usage. Range semantics are branch-vs-base with an explicit head
  (merge-base(a,b)..b), matching the tool's model rather than raw git rev-list; the
  60% changed-token threshold turns off intra-line emphasis where a line is mostly
  rewritten.
- 2026-08-18: Base ref is a positional argument only; no separate --base flag. The
  plan's product requirements specify a positional arg while the commit list mentions a
  --base flag; one knob avoids duplicate configuration. Rejected supporting both.
- 2026-08-21: The annotation default is per invocation mode, not global. `adiff` and
  `adiff <ref>` keep auto; `adiff -` defaults to never. One global default cannot serve
  both a once-per-branch walkthrough and a pager that fires on every `git diff`, and the
  exact-match cache replays an unchanged branch for $0.00, so spend lands only where the
  diff changed. Rejected: a global flip to never, which would break existing users and
  hide the feature the tool exists for on first run.
- 2026-08-21: `--ai` is sugar for `--annotate=always`, not a third knob. The later of
  the two on the command line wins, so `alias ad='adiff --ai'` stays overridable by
  `ad --annotate=never`. `--ai=false` is a no-op rather than an override.
- 2026-08-21: An invalid `$ADIFF_ANNOTATE` is exit 2, matching an invalid `--annotate`.
  Silent fallback would leave someone who typed `ADIFF_ANNOTATE=alway` permanently
  un-annotated with no signal.
- 2026-08-21: pflag replaces stdlib flag. `ArgsLenAtDash()` splits refs from pathspecs,
  interspersed parsing deletes parseInterleaved outright, `-U10` parses as an attached
  shorthand where stdlib reads the name as `U10`, and ContinueOnError makes `run`
  testable instead of calling os.Exit inside the parser. Rejected: hand-rolling roughly
  70 lines of argv normalization to reimplement a stable zero-dependency library. The
  break to own is that single-dash long flags (`-annotate=never`) no longer parse.
- 2026-08-21: Stdin mode is the explicit `-` argument, never inferred from a piped
  stdin. adiff already runs with stdin redirected under CI and agent harnesses, and
  inference would silently flip those from "show my branch" to exit 1 with no flag to
  override.
- 2026-08-21: Header-less stdin reuses Branch.Unstaged instead of a synthetic commit
  SHA. The empty short SHA is already the designated marker for the commit-less section
  throughout annotate, and per-commit cache keys already blank the SHA before hashing,
  so a repeated `git diff | adiff -` replays from cache. Branch gains Title and
  UnstagedLabel overrides, both empty by default, so every existing golden stays
  byte-identical.
- 2026-08-21: Merge commits `git log -p` lists with zero files are kept. A heading with
  nothing under it is the truthful statement that the merge contributed nothing to this
  view, and Collect already keeps empty commits.
- 2026-08-21: DiffOptions carries `UnifiedSet bool` rather than a `*int`, so the zero
  value means unset while `-U0` stays expressible without clunky test literals. Commits
  a filter empties are dropped only when a filter is active.
- 2026-08-21: validate.go's `who = "unstaged"` stderr fallback keeps its wording under
  the patch label. Threading the section label through Options to fix one diagnostic
  string is not worth the plumbing.
- 2026-08-22: Hunk and file annotations render behind a dim `│` rail and wrap at 80
  columns rather than the terminal width. The rail marks editorial text as quoted so a
  wide annotation never reads as diff content, and the cap keeps the measure readable on
  a wide terminal while diff lines still use the full width. Both the rail and the "(no
  annotation)" marker indent to the change-marker column, derived from the file's gutter
  width, so the quoted text lines up with the `+` and `-` instead of running under the
  line numbers. Added and deleted files print no marker, so they take the column three
  left of their content, which is where hunkIndent lands relative to a hunk line.
  Overview, intent, and discrepancy keep plain full-width paragraphs; they already sit
  under a heading with no diff lines around them to be confused with.
- 2026-08-26: Backend selection starts with a registry containing only `claude`.
  Rejected accepting arbitrary backend names from the CLI before implementations exist:
  explicit rejection catches typos, while tests can still inject a custom `Backend` with
  a custom `BackendName` to prove cache and cost isolation.

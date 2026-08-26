# Progress

Tracker for the orchestrated implementation of [PLAN.md](PLAN.md). Tasks correspond to
the plan's commit list. A task is checked only after the orchestrator has re-run its
gates (build, test, lint) and pasted the evidence below.

## Tasks

- [x] 1. chore: scaffold module and build tooling (2f1d62a)
- [x] 2. feat(gitdiff): collect branch data and parse unified diffs (5d6beb0)
- [x] 3. test(gitdiff): fixture-repo and parser tests (70dfd9b)
- [x] 4. feat(proto): define the adiff.v1 annotation API (e1f6632)
- [x] 5. feat(render): ANSI walkthrough renderer (1494a1c)
- [x] 6. test(render): golden-file rendering tests (708ef44)
- [x] 7. feat(annotate): Claude backend with protojson contract (4dbaefb)
- [x] 8. test(annotate): stub-binary backend tests (9bd0ca0)
- [x] 9. feat(annotate): annotation cache with incremental reuse (c06c3e5)
- [x] 10. test(annotate): cache behavior tests (3f364a2)
- [x] 11. feat: wire the pipeline in main (93830cb)
- [x] 12. docs: README with usage and the API contract (5d8da7d)

Pre-release additions (2026-08-18):

- [x] 13. feat(annotate): progress display and cost reporting (b8a2887)
- [x] 14. test(annotate): progress and cost tests (3009a41)
- [x] 15. feat(gitdiff): collect explicit ranges (cb87bb1)
- [x] 16. test(gitdiff): range collection tests (ca6d01e)
- [x] 17. feat(pr): resolve pull requests via gh (fc3d6f0)
- [x] 18. test(pr): stub-gh resolution tests (d80f76c)
- [x] 19. feat: wire pr mode, model env, and annotation reporting in main (627e8ec)
- [x] 20. docs: README for pr mode, progress, cost, and model selection (874841c)
- [x] 21. feat(annotate): repair-based retry (1146908)
- [x] 22. test(annotate): repair retry tests (397e34a)

v0.2.0 (2026-08-18, spend limit excluded at user request):

- [x] 23. feat(render): word-level intra-line highlighting (529464a)
- [x] 24. test(render): word-level goldens (f44ad00)
- [x] 25. feat(annotate): parallel per-commit annotation (2bca087)
- [x] 26. test(annotate): parallel annotation tests (83db027)
- [x] 27. feat: commit-range arguments and --jobs flag (d6a60ac)
- [x] 28. docs: README for ranges, parallel annotation, and word-level highlighting (4fa4a4e)

v0.3.0 (2026-08-21):

- [x] 29. docs: spec v0.3.0 scope (a1ec1ff)
- [x] 30. refactor(cmd): thread io through run (7e00c80)
- [x] 31. feat(cmd): parse flags with pflag (17ed704)
- [x] 32. test(cmd): flag, positional, and exit-code parsing (b6c9a5a)
- [x] 33. feat(gitdiff): git-native diff options and pathspec pass-through (7a55505)
- [x] 34. test(gitdiff): assert emitted git argv for diff options (a196969)
- [x] 35. feat(cmd): git diff pass-through flags and pathspecs (68a0169)
- [x] 36. test(cmd): pass-through flags and pathspec splitting (4034508)
- [x] 37. feat(cmd): --ai shorthand and $ADIFF_ANNOTATE (e56e28d)
- [x] 38. test(cmd): annotation mode resolution (d28b6b2)
- [x] 39. feat(gitdiff): parse diffs and git log -p from a stream (a948d51)
- [x] 40. test(gitdiff): stream parsing and log-vs-collect parity (0cdfc4e)
- [x] 41. feat(render): branch title override and unstaged section label (a1f185e)
- [x] 42. test(render): golden for the stdin patch section (b7e4c8e)
- [x] 43. feat(annotate): generalize the empty-SHA section contract (001df0d)
- [x] 44. feat(cmd): read a diff from standard input with - (acb5dac)
- [x] 45. test(cmd): stdin mode dispatch (cb165a9)
- [x] 46. docs: README for v0.3.0 (41e7400)

Issue #1 (2026-08-26):

- [x] 47. feat(annotate): pluggable backend selection

Wave 1 (parallel, disjoint): agent R owns internal/render (23+24); agent P owns
internal/annotate (25+26). Wave 2 (serial, main.go): agent W owns cmd/adiff and
README.md (27+28).

Wave A (parallel): agent F owns internal/annotate (13+14); agent G owns
internal/gitdiff (15+16). Wave B (serial, main.go is shared): agent H owns
internal/pr, cmd/adiff, README.md (17-20).

## Delegation plan

Parallelism comes from disjoint file ownership. Serialized resources: go.mod/go.sum,
Makefile, cmd/adiff/main.go.

- Wave 1 (orchestrator): repo init, tracking files, task 1 scaffold.
- Wave 2 (parallel): agent A owns internal/gitdiff (tasks 2+3, stdlib only, no go.mod
  writes); agent B owns proto/, gen/, buf configs (task 4, adds protobuf runtime to
  go.mod).
- Wave 3 (parallel, after wave 2 lands): agent C owns internal/render + testdata/golden
  (tasks 5+6, adds chroma and x/term to go.mod before D starts); agent D owns
  internal/annotate (tasks 7-10, no go.mod writes).
- Wave 4 (orchestrator or agent E): task 11 wiring in cmd/adiff, task 12 README, then
  end-to-end acceptance.

## Published

v0.3.0 tagged at cfafbd6 and released 2026-08-21:
https://github.com/willfindlay/adiff/releases/tag/v0.3.0. Standard input mode
(`adiff -`), git-native diff flags and pathspecs, and `--ai` with
`$ADIFF_ANNOTATE`, plus the five commits that had been sitting unreleased on
main since v0.2.0 (`--version`, the CI workflow and its toolchain fix, the PR
template, README badges). Breaking change called out in the notes: single-dash
long flags stopped parsing when pflag replaced stdlib flag.

v0.2.0 tagged and released 2026-08-18 with word-level intra-line highlighting,
commit-range arguments, parallel per-commit annotation (--jobs), and a README
example gallery generated from live annotated runs on this repo's own history
(hero: the wiring arc with 4 commits replayed from cache; word-level: the
feature's own commit; PR mode: chroma#1353). Total example generation cost
$1.16 notional across three claude calls.

v0.1.0 tagged at 11ac2a3 and released 2026-08-18:
https://github.com/willfindlay/adiff/releases/tag/v0.1.0. Verified post-release:
`go install github.com/willfindlay/adiff/cmd/adiff@v0.1.0` into a fresh GOBIN
downloads, builds, and renders; proxy.golang.org serves v0.1.0 as @latest.

## Acceptance evidence

(appended verbatim per task as it is verified)

### Task 4: proto API (verified by orchestrator 2026-08-18)

```
$ go run github.com/bufbuild/buf/cmd/buf@v1.72.0 lint
lint=0
$ make generate   # run twice
323cd58f70fb48b3...  gen/adiff/v1/annotations.pb.go   (identical before/after: idempotent)
$ go build ./gen/...
BUILD_OK
$ gofmt -l gen
(empty)
```

Negative test: appending a lint-violating message to annotations.proto made
`buf lint` exit 100 with two findings (PascalCase message, snake_case field);
restored file lints clean. Subagent round-trip check: protojson marshal +
strict unmarshal with DiscardUnknown=false round-trips (proto.Equal true) and
rejects unknown fields with a useful error string.

Field numbers audited against the PLAN.md sketch by the orchestrator: exact
match on every message. Deviations (buf-standard enum names, CommitInput for
the unstaged field, 0-based hunk indexes) logged in DECISIONS.md.

### Tasks 2+3: gitdiff (verified by orchestrator 2026-08-18)

```
$ go test -race -count=1 ./internal/gitdiff/...
ok  	github.com/willfindlay/adiff/internal/gitdiff	1.121s
test=0
$ gofmt -l internal cmd
fmt=0 (empty)
$ go build ./...
BUILD_OK
$ golangci-lint run ./...
0 issues.  lint=0
```

### Tasks 5+6: render (verified by orchestrator 2026-08-18)

```
$ go test -race -count=1 ./internal/render/...
ok  	github.com/willfindlay/adiff/internal/render	1.187s
$ gofmt -l internal/render        (empty)
$ golangci-lint run ./internal/render/...   0 issues.
$ go build ./...                  BUILD_OK
```

Spec escape codes counted in the color golden with fixed-string grep:
1;32m x12, 1;31m x4, 2;3m x6, 2;36m x4, 0;48;5;22 x11, 0;48;5;52 x3; the
plain golden contains zero escape bytes. Negative test: one byte appended
to full_color.golden made the suite fail (exit 1); restored, green.

### Tasks 7-10: annotate + cache (verified by orchestrator 2026-08-18)

```
$ go test -race -count=1 ./internal/annotate/...
ok  	github.com/willfindlay/adiff/internal/annotate	1.139s
$ gofmt -l internal/annotate proto   (empty)
$ golangci-lint run ./internal/annotate/... ./proto/...   0 issues.
$ env PATH=/usr/bin:/bin:/usr/sbin go test -race -count=1 ./internal/annotate/...
ok  (claude absent from PATH: no test can reach the real binary)
$ go test -race -count=1 ./...    all packages ok
```

Intermediate history states verified: the unit-8 commit (cache-free
annotate.go, no cache files) builds and tests green in a detached worktree.
claude -p envelope shape verified empirically by the agent (two trivial
calls): {"type":"result","subtype":"success","is_error":false,"result":...}.

### Tasks 11+12: wiring + README (verified by orchestrator 2026-08-18)

Orchestrator-run acceptance script (throwaway repos, stub claude recording its
invocations, ADIFF_CACHE_DIR in scratch):

```
=== 1: annotate=never ===            title + commit heading render, exit=0
=== 2: auto non-TTY skip note ===    1 stderr line naming --annotate=always
=== 3: nothing to show ===           "nothing to show" message, exit=1
=== 4: stubbed always + cache ===    exit=0; overview, both intents, segment
                                     annotation, file note, discrepancy all
                                     present (6 matches); stub calls: 1
=== 5: cache replay ===              exit=0, "replaying cached annotations",
                                     stub calls unchanged, outputs identical
=== 6: garbage reply + --refresh === exit=0, WARNING banner first line,
                                     retry note on stderr
=== 7: usage error ===               exit=2
```

Post-review fix: Collect outside any git repo now fails with git's own
"not a git repository" message (red test 136e1f5, fix 6cc895e).

### Final live acceptance (orchestrator, 2026-08-18)

Dogfood run on this repo with the real claude CLI: `adiff --annotate=always
--no-pager --color=never 7ee637b`.

- First attempt hit a genuine Anthropic 529 Overloaded on both tries and
  exercised the failure path for real: retry note on stderr, then the complete
  318-line walkthrough under "WARNING: annotation failed; the diff below is
  complete but unannotated.", exit 0.
- Retry succeeded: exit 0, 508 lines, no banner, branch overview correctly
  describing the wiring/README/red-green-fix arc with SHAs cross-referenced,
  zero "(no annotation)" markers.
- Immediate re-run: "adiff: replaying cached annotations; pass --refresh to
  re-annotate" on stderr, byte-identical output, no model call.

### Tasks 13-16: progress/cost + range collection (verified 2026-08-18)

```
$ go test -race -count=1 ./internal/annotate/...   ok  test=0
$ go test -race -count=1 ./internal/gitdiff/...    ok  test=0
$ gofmt -l internal/annotate internal/gitdiff      (empty)
$ golangci-lint run (both packages)                0 issues.
$ go build ./...                                   exit 0
```

Orchestrator review confirmed: spinner writes are mutex-guarded with
erase-before-note; every backend call records cost including paid failures
(envelope parsed but is_error); Collect's git invocations are byte-identical
after the collectCommits head parameter refactor; CollectRange never touches
HEAD or the worktree.

### Tasks 17-20: PR mode + wiring (verified 2026-08-18)

```
$ go test -race -count=1 ./...      all packages ok  test=0
$ gofmt -l internal/pr cmd          (empty)
$ golangci-lint run ./...           0 issues.
$ go vet ./...                      GATES_OK
```

Live read-only acceptance against a real public PR (alecthomas/chroma#1353,
partial clone in scratch): resolution via gh, fetch of refs/pull/1353/head,
title "fix/markdown-span-across-blank-line (PR #1353) (1 commit vs master)",
66 lines rendered, exit 0, zero refs/adiff/ refs remaining after the run.
Stub-based smoke covered usage errors (exit 2), gh failure (exit 1), and
ADIFF_MODEL reaching claude argv with the flag winning over the env.

### Tasks 21+22: repair-based retry (verified 2026-08-18)

```
$ go test -race -count=1 ./internal/annotate/...   ok  test=0
$ gofmt -l internal/annotate                        (empty)
$ golangci-lint run ./internal/annotate/...         0 issues.
$ go build ./...                                    exit 0
```

Orchestrator review confirmed the failure-class branch: parse failures (non-empty
reply) send the repair prompt with no request content; backend failures re-send
the original prompt byte-identically; every call is cost-accounted; repaired
replies pass the same strict parse and validation.

### v0.2.0 tasks 23-28 (verified 2026-08-18)

```
$ go test -race -count=2 ./internal/annotate/...   ok (concurrency re-run)
$ go test -race -count=1 ./...                     all packages ok
$ gofmt -l internal cmd                            (empty)
$ golangci-lint run ./...                          0 issues.
$ go vet ./...                                     exit 0
```

Review notes: emphasis gate counts non-whitespace tokens only (whitespace
survives the LCS and would let full rewrites slip under 60%);
full_plain.golden byte-identical to v0.1.0; parallel pool audited for data
races (preallocated slots, ordered feed, mutex'd counter) and green under
-race -count=2; Jobs=1 pins the serial sequence for order-dependent tests;
range/three-dot/one-sided/--jobs usage errors smoke-verified along with
regression checks on base and pr modes.

### v0.3.0 tasks 29-46 (verified 2026-08-21)

```
$ go test -race -count=1 ./...                     all packages ok
$ gofmt -l cmd internal proto                      (empty)
$ golangci-lint run ./...                          0 issues.
$ go vet ./...                                     exit 0
$ make generate && git diff --exit-code gen/ proto/   clean (task 43)
```

End to end against this repository, no model calls:

```
$ adiff --annotate=never --no-pager                18 commits, unchanged shape
$ adiff --annotate=never -- internal/render/       narrowed to 3 commits
$ adiff --annotate=never -w -U10 origin/main       18 commits, ten-line context
$ git diff | adiff -                               exit 1, clean worktree
$ git log -p --reverse origin/main..HEAD | adiff - "standard input (18 commits)"
$ git show HEAD | adiff -                          "standard input (1 commit)"
$ ADIFF_ANNOTATE=never adiff --color=never --no-pager | grep -c $'\e'   0
$ adiff -annotate=never                            exit 2, names --annotate
$ adiff --annotate=never -- no/such                exit 1, names the filter
```

Annotated runs, with $ADIFF_CACHE_DIR pointed at a scratch directory since
task 43 bumps promptSchemaVersion:

```
$ git show a1f185e | adiff - --ai         $0.2865 (1 claude call)
$ git show a1f185e | adiff - --ai         $0.0000 (replayed from cache)
$ git show a1f185e | adiff -              rendered, no claude call
$ adiff main --no-pager   (under a pty)   $0.2477 (1 claude call)
```

The piped no-annotation claim was checked with a stub `claude` on PATH that
touches a marker file: the marker never appeared. The annotated stdin run
reads as a patch, not as "these uncommitted changes", which is what task 43's
reword bought. Review notes: --unified registers with default 3 for --help but
zeroes when unset, so a configured diff.context survives; the combined-diff
filter was confirmed to have teeth by parsing the same input through parseDiff
directly, where gen.go's paths get rewritten to f.txt; the stdin golden was
generated with -update scoped to its own test and no existing golden moved.

### Issue #1 backend selection (verified 2026-08-26)

```
$ make test                                   all packages ok (Git 2.30.2 on PATH)
$ make lint                                   0 issues (golangci-lint v2.12.0)
$ make build                                  exit 0
$ go vet ./...                                exit 0
$ test -z "$(gofmt -l cmd internal proto)"    true
$ go run github.com/bufbuild/buf/cmd/buf@v1.72.0 lint   exit 0
$ make generate && git diff --exit-code gen/ proto/     clean
```

Real backend transcript for `./adiff - --ai --backend=claude --no-pager
--color=never` over a one-file stdin patch:

```
adiff: annotating branch...
adiff: annotation cost: $0.1592 (1 claude call)
Annotated diff: standard input (patch)
This patch adds a small greeting function in hello.go, providing a default
greeting for an empty name and a personalized greeting otherwise.
```

### Tasks 2+3 review note

Orchestrator review found one bug in the agent's delivery: untracked files
were read relative to the invocation directory, but git status paths are
repo-root-relative, so Collect from a repo subdirectory failed. Regression
test written first (failed with "open .../sub/notes.txt: no such file"),
then fixed by resolving rev-parse --show-toplevel. Test gate demonstrably
bites (red before fix, green after).

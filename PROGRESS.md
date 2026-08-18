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

### Tasks 2+3 review note

Orchestrator review found one bug in the agent's delivery: untracked files
were read relative to the invocation directory, but git status paths are
repo-root-relative, so Collect from a repo subdirectory failed. Regression
test written first (failed with "open .../sub/notes.txt: no such file"),
then fixed by resolving rev-parse --show-toplevel. Test gate demonstrably
bites (red before fix, green after).

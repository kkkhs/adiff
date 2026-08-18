# Progress

Tracker for the orchestrated implementation of [PLAN.md](PLAN.md). Tasks correspond to
the plan's commit list. A task is checked only after the orchestrator has re-run its
gates (build, test, lint) and pasted the evidence below.

## Tasks

- [ ] 1. chore: scaffold module and build tooling
- [ ] 2. feat(gitdiff): collect branch data and parse unified diffs
- [ ] 3. test(gitdiff): fixture-repo and parser tests
- [ ] 4. feat(proto): define the adiff.v1 annotation API
- [ ] 5. feat(render): ANSI walkthrough renderer
- [ ] 6. test(render): golden-file rendering tests
- [ ] 7. feat(annotate): Claude backend with protojson contract
- [ ] 8. test(annotate): stub-binary backend tests
- [ ] 9. feat(annotate): annotation cache with incremental reuse
- [ ] 10. test(annotate): cache behavior tests
- [ ] 11. feat: wire the pipeline in main
- [ ] 12. docs: README with usage and the API contract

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

## Acceptance evidence

(appended verbatim per task as it is verified)

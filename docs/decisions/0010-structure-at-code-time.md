---
status: accepted
date: 2026-12-17
decision-makers: owner
category: architecture
accepted-risk: false
---

# Structure rules at code time; review-time rules leave the edit load only on evidence

## Context and Problem Statement

Agents in project H (Go) wrote code that was clean line by line but badly structured: one flat package of about fifty files, functions with a cyclomatic complexity of 36 to 46, a view package owning another feature's queries, and over a thousand lines only tests reached. Meanwhile every non-test Go edit loaded about 34 KB of generated rules (core files included), an Elixir LiveView edit about 65 KB and a context edit about 50 KB, mostly on areas agents already got right, and every one of them was over the 24,000-character cap of the Codex `path_rules` hook. Nothing in that text held module structure while code was written. Which rules load at code time, which leave, and how is the load measured?

## Decision Drivers

* The structure rules must reach the agent while it writes code, in every stack, without a consumer config change.
* A smaller load must not be bought by dropping rules agents actually break, and a moved rule must still reach someone.
* Official Go and Elixir guidance states no layering beyond no import cycles and consumer-side interfaces; layering is policy and is marked so.
* Structure rules must not read as a line or file-count cap.
* One measurement for every stack, so a later stack (Rust) is held to the same number.

## Considered Options

* Shift: structure rules at code time, and rules a tool enforces or agents keep move to a review file
* Tools only: keep the rule texts, add structure checks (complexity, dead code, dependency direction)
* Measure first: survey which rules agents break, then decide

## Decision Outcome

Chosen option: "Shift", plus one complexity signal from "Tools only" as a planned check, because it is the only option that addresses both the missing structure and the edit load, and the existing reviews already give most of the evidence "Measure first" would collect.

* **One neutral structure file:** `core-structure.md` (prefix `STRUCT`, `code: true`) loads on each stack's code globs; its own globs include a flat Go module and every app of an Elixir umbrella, so no consumer needs an override. Each stack adds its form as lines in its existing code-layer file (Go GO-60 and GO-61, Elixir ELX-07 and ELX-08), with the complexity signal named as a pointer to a boundary to move, not a cap.
* **One review file per stack** (Go `go-review.md`, Elixir `review.md`), loaded on the spec and plan globs. It reaches its readers three ways, because glob loading misses reviewers: the brief templates of `core/process/working-with-agents.md` name it among the rule files to Read, the stack's digest has a line naming it, and its spec-time load is measured.
* **Evidence bar for a move off the edit load:** a tool in the stack's gate or hooks fails on the violation, or at least two reviews show agents facing the situation and getting it right. A rule without such evidence stays; ids and text are unchanged by a move. Go moved 19 ids; GOCONC-14 stays on the code load, because its only tool, `go test -race`, sees a data race only on a path a test runs. Elixir moved none: its Credo checks are chosen per project, so a check does not stand in for the rule text for every consumer; only the id-less LiveView self-review checklist moved to `review.md`.
* **Load measurement:** the bytes of the generated files whose globs match the edited path, headers and core files included, with every rule file of the stack's example config and no opt-in module (`scripts/ruleload`).
* **Load target dropped for 0.7.0 (owner, 2026-12-17):** the planned target of 30 % less per code edit was not reached with every evidenced move made, and the owner dropped it rather than lower the bar. Measured, before and after 0.7.0: Go non-test edit under `internal/` 34135 → 36220 bytes; Elixir LiveView edit 64579 → 66381; context edit 49518 → 54678; Elixir spec or plan 22533 → 27048. A real reduction is 0.8 work ([roadmap](../roadmap.md)).
* **Codex order:** `path_rules` sends `core-structure.md` before every other matched file, so a cut under the 24,000-character cap never drops it; the digest reaches Codex at session start. An Elixir spec or plan edit is not cut (about 21,000 code points through `path_rules`).

### Consequences

* Good, because code edits in every stack load the structure rules, and an Elixir or Go consumer gets `core-structure.md` from `buenzli fetch-rules` with no config change.
* Good, because each moved rule keeps its id and text and still reaches reviewers through the briefs, the digest line and the spec globs.
* Bad, because the edit loads grew instead of shrinking: the new structure and file-system rules outweigh the moves.
* Bad, because an Elixir consumer must add the `review.md` entry to `buenzli.toml` (migration: the `[[elixir.files]]` entry of `checks/buenzli.toml.example`; the setup item `elixir.review_file` offers it and the `rules-migrate` skill adds it); a 0.6 config keeps working and only lacks the review file.
* Bad, because the Codex side (the `path_rules` order, the finding hooks under the Codex budget) is proven by Go tests and golden cases only, not in a real Codex session.

### Confirmation

`scripts/check-rule-lines` on the new rule files; the `core/go/pathrules` unit tests for the send order; `core/go/fetchrules` and the `fetch-rules` CLI tests for where `core-structure.md` is written and loads; the `setup_check` golden cases `elixir-review-file-missing` and `elixir-review-file-silent-below-0-7` for the Elixir migration item (silent while the dependency is pinned below 0.7.0); `scripts/ruleload` and its tests for the measurement. The brief templates naming the review file are review-only (prose).

## Pros and Cons of the Options

### Shift

* Good, because it adds structure rules where code is written and can lower the load.
* Bad, because every move needs evidence, and the move set depends on what each stack's tools enforce for every consumer.

### Tools only

* Good, because a check gives a hard signal.
* Bad, because the signal arrives after the structure is built, and the load does not change.

### Measure first

* Good, because it gives the best evidence.
* Bad, because it is the slowest and would most likely lead to "Shift".

## More Information

Note, 2026-12-24 (0.8.0): the load was reduced by shorter text; the decision and the pattern above stand. Bytes, measured as above, before and after: Elixir LiveView edit 67573 → 57423; context edit 55527 → 53830; Elixir test edit 24446 → 24000; Elixir spec or plan 28585 → 29351 (more, by the rule SPEC-11); Go non-test edit under `internal/` 36523 → 34446; Go spec or plan 21743 → 22432 (SPEC-11); Android data layer file 34168 → 32878. The Elixir text without ids (`writing-better-phoenix-code.md`) became rules with ids or was dropped where a rule already said it, and core, Elixir and Go lines were shortened. Credo `UnsafeApi` and `ForbiddenCall` now read `priv/repo/`, and UNSAFE-03, UNSAFE-04, UNSAFE-15, UNSAFE-16, UNSAFE-17 and ECTO-11 were then tested against the evidence bar: none meets it, because a consumer chooses its checks and each check also leaves part of its rule unreported. No rule moved. On Codex an Elixir spec or plan edit is still not cut (about 23,400 code points through `path_rules`).

Note, 2026-12-25 (owner): Credo checks are not on by default for every consumer, although LV-08, FP-03, OTP-15, OTP-19 and OTP-20 could then leave the edit load once their checks cover them in full. The gain is at most 895 bytes of rule text (0 to 107 now, since the checks do not cover the rules in full), and a consumer's gate would turn red at an update. Reopen only with a new reason.

Note, 2026-12-25 (0.8.0): the Rust stack is held to the same measurement, and FS-02 and FS-03 (core file-system rules, 1045 bytes) raised the loads of the note of 2026-12-24. Every command is in the maintainers' run file of that day. Rust, code points, with no module and with every module: `src/lib.rs` 23841 and 33163 (the budget is 24000 with no module), `src/main.rs` 23841 and 36431, a test file 13567, `Cargo.toml` 12749 and 17305. The other stacks in bytes: Elixir LiveView edit 58475 (475 over the target of 58000, accepted by the owner for 0.8.0), context edit 54875; Go non-test edit under `internal/` 35491; Android data layer file 33923. Elixir test, spec and plan edits and the Go and Android spec edits are unchanged. A unit test file (`src/tests.rs`) loads 29189 and 38511. On Codex an edit of a Rust source file below `src/` other than its tests is sent whole with no module (on `src/parser/tests.rs` `rust-testing.md` is only named); with `async` or `library` `rust-security.md` is only named, and so it is on a client file with `http-client`; with every module `rust-library.md` is only named too, and on `src/main.rs` also `rust-errors.md`, on `src/http/client.rs` `rust-http-client.md` (`TestCodexRustEditBudget` in `scripts/ruleload`).

Revisit if: a stack's checks run for every consumer by default (then Elixir rules can meet the bar), or a release reaches a real load reduction.
Answers: the owner's two complaints after project H: the per-edit cost is too high, and nothing holds module structure while code is written.
Sources: owner rulings 2026-12-17 (approach "Shift" plus one complexity check; the 30 % target dropped for 0.7.0); CHANGELOG `v0.7.0`; `stacks/go/README.md` and `stacks/elixir/README.md` (the measured loads).

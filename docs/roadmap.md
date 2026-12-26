> **Status (2026-12-25):** current — the forward plan, one status line per item.

# Roadmap

- **0.4.0:** done, tagged `v0.4.0`: the restructure and the Elixir currency plan (see [ADR-0005](decisions/0005-0-4-0-ships-after-p4.md)).
- **Spec phase (was 0.4.0-P7):** moved out of 0.4.0; it ships in 0.5.0 (the P5 line below).
- **0.5.0:** released 2026-12-13 (tag `v0.5.0`, immutable). The candidates rc.2 to rc.9 were published from 2026-12-10, their release pages are removed and their tags stay; rc.1 was tagged but never published. Zero setup (the plugin detects what is missing and the agent sets it up after a yes) and the hooks and `fetch-rules` in Go (see [ADR-0004](decisions/0004-hooks-in-go-from-0-5-0.md), [ADR-0008](decisions/0008-gates-run-the-project-pinned-binary.md), [ADR-0009](decisions/0009-supported-version-range.md)). Open: the migrations of projects A and B to `v0.5.0`, and the Codex and Windows checks on a real session and machine.
- **0.8, root README without a visible status line (owner, 2026-12-13): done.** The root `README.md` needs no status line; the marker `<!-- checked: v<X.Y.Z> -->` on its first line is compared with `VERSION` by `scripts/check-plugin-version`, which also refuses candidate wording for a final version.
- **0.8, check work: done.** The low-precision checks are fixed or advisory, measured on three public apps. Of the candidates from projects A and B (owner, 2026-12-10) the async-handler exit check, the `Process.alive?` assert check, the log refute in async tests (advisory) and the ECTO-24 and ECTO-27 ratchets are built; the raw-HTML refute check, the spec return-shape check and the LV-20 ratchet are closed with their measured rates ([Elixir checks](../stacks/elixir/checks/README.md#precision)). Of the other planned checks six are built in 0.9 and seven are dropped (the 0.9 line below). Open: the refresh against the official guidelines.
- **0.8, Rust stack (owner, 2026-12-17): done (status early).** `stacks/rust/` has a digest, rule files, four modules, a lint profile, two advisory hooks and two setup items, written in the 0.7 pattern from its first file, with the rule load measured as in [ADR-0010](decisions/0010-structure-at-code-time.md) ([ADR-0012](decisions/0012-rust-lints-and-hooks.md)). In the precision trial the two hooks replayed 100 commits of Rust projects. The owner ruled on what it found (2026-12-25): `large_stack_arrays` and `range_plus_one` are off, the lint line of a module that parses outside data leaves tests out, `unwrap_used` stays on, and a second Clippy try with `--workspace` is looked at after 0.8.0. Open: the first project that adopts the stack.
- **0.8, rule load reduction (owner, 2026-12-17): done.** A LiveView edit loads 58475 bytes of rules (67573 before; the target was 58000 at most, reached by the shorter text and then passed by 475 bytes with the core rules FS-02 and FS-03, accepted for 0.8.0), a context edit 54875 (55527), a Go edit under `internal/` 35491 (36523): the text of `writing-better-phoenix-code.md` is in rules with ids, and core, Elixir and Go lines are shorter ([stacks/elixir/README.md](../stacks/elixir/README.md)). Credo `UnsafeApi` and `ForbiddenCall` now read `priv/repo/`, but no rule met the evidence bar, so none moved ([ADR-0010](decisions/0010-structure-at-code-time.md)). A spec or plan edit loads more than before (Elixir 29351, 28585 before), because the rule on a model tier per task was added. Decided (owner, 2026-12-25): the Credo checks are not on by default for every consumer, although LV-08, FP-03, OTP-15, OTP-19 and OTP-20 could then leave the edit load once their checks cover them in full. The gain is at most 895 bytes of rule text (0 to 107 now, since the checks do not cover the rules in full), and a gate would turn red at an update; reopen only with a new reason.
- **0.8, automatic rule refresh (owner, 2026-12-17): done.** `buenzli refresh` moves the pin (`ref` in `buenzli.toml`, the `:buenzli_elixir` tag in `mix.exs` and `mix.lock`) to the plugin's version and writes the rules on a branch of its own, with a report of what changed; no hook runs it, and it never merges or pushes. The setup check offers it for a pin outside the supported range and, as an optional item, once a newer minor version is there; `[refresh] auto = true` lets the agent run it without asking ([ADR-0011](decisions/0011-rule-refresh-on-a-branch.md)). Our own playbook is an exception to the minimum age of SUPPLY-02 (we publish it).
- **0.8, no outdated toolchain in CI and the gate (owner, 2026-12-17): done.** The pins are raised and `scripts/check-freshness` judges them in the gate and at the release (not in the public CI). The CI runs on `ubuntu-26.04` and `macos-26` ([D14](product/decisions.md)); no pin has an exemption.
- **0.8, vet_changed deadline before the first check (found at the 0.7.0 release, 2026-12-17): done.** `TestQueueLeftForTheNextRunAtTheDeadline` failed once on the public `windows-latest` runner because its 500 ms budget was used up before the first check. Its cases now end the run from the tool stub (the caller's context) instead of waiting on a real budget; a `synctest` bubble does not fit a test that takes file locks and starts Git (GOTEST-17). The gap in `checkModule` is closed: a run that ends while `goroot` runs queues the edited files again and drains nothing, with its own test.
- **Closed, Credo hook reads the file from stdin (spike 2026-12-16; measured again and closed, owner, 2026-12-17):** not built. The spike measured 2.40 s against 1.39 s per edit in project A with `--read-from-stdin` in the one-shot Credo hook. A second measurement in two projects, one of them with 35 checks that carry a `files:` param, found 0.02 to 0.11 s (1.1 to 1.4 s per run either way, same findings): what is left is the BEAM start and the Mix load, which stdin does not remove. Against that gain stand Credo's coarse filename match in stdin mode (a prefix or a naive glob) and a less used path of Credo. The long-running Credo server of the 0.6.0 design stays deferred; its 0.05 s comes from the same spike and would be measured again first.
- **0.8, plugin update fix names the install scope (inbox, 2026-12-17): done.** `claude plugin update` changes one install, and a project- or local-scope install exists per project, so the other projects of a machine stayed on the old version. The Claude Code update fix of the setup items and the README's update line now say so. Open: a setup item or an `explain` line that compares the installed plugin version with the newest known one.
- **0.8, an upgrading section in every release (inbox, 2026-12-17): done.** Every release section from 0.6.0 has "Upgrading from <previous>", and `scripts/check-plugin-version --release` refuses a newest section without it.
- **0.8, specs of a project without UI (owner, 2026-12-17): done.** With `[spec] ui = false`, `core-spec.md` has no screen rules and asks for "Structure and boundaries" (SPEC-10), which `buenzli spec-check` checks.
- **0.8, the release run tags the source commit (owner, 2026-12-17): done.** `scripts/public-release` tags the exported commit `v<VERSION>` in the source checkout when it makes the release tag.
- **0.8, review and polish of the existing stacks and the core: done.** Six review passes (core binary, core docs, Elixir checks, Elixir rules, Go, Android); what they verified is fixed for 0.8.0 (see the CHANGELOG), smaller findings from the build are left for a later release. No Windows machine was at hand: the new Windows-only tests run first in the `go-windows` CI job.
- **After 0.8.0, Rust (not started):** `service` module: rules for long-running services.
- **After 0.8.0, Rust (not started):** `unsafe` module: `unsafe` code with FFI (one line in `security.md` until then).
- **After 0.8.0, Rust (not started):** `gui-iced` module: programs with an iced interface.
- **After 0.8.0, Rust (not started):** `performance` module.
- **After 0.8.0, Rust (not started):** `proc-macro` module.
- **After 0.8.0, Rust (not started):** axum sub-module of the services rules.
- **After 0.8.0, Rust (not started):** `desktop` module: self-update, credential store, autostart, user files.
- **After 0.8.0, Rust (not started):** checks of the stack's own, beside the stock tools.
- **After 0.8.0, Rust (not started):** Clippy after an edit, as an opt-in with its own build folder.
- **After 0.8.0, Rust (not started):** setup item for the rust-analyzer plugin.
- **After 0.8.0, Rust (not started):** hook that runs cargo-deny when a manifest changed.
- **After 0.8.0, Rust (not started):** helpers shared by the Go and Rust hooks move to `core/`.
- **After 0.8.0, Rust (not started):** security check of the `Cargo.lock` of the crates the ban paths are checked against.
- **After 0.8.0, Rust (not started):** the Rust hooks on a real Windows and macOS machine.
- **0.9, order of the ideas below (owner, 2026-12-26):** the review skill was tried first and is out as planned (next line); the design guidance was tried a second time and is dropped (below); the architecture review is a sentence and the architecture tests are built (below). The Elixir checks run beside. **It starts with a review of the ideas (owner, 2026-12-24):** the review skill, the architecture tests and the design guidance below are outlines. Before anything is built they are checked at their sources, reviewed together, refined or dropped, and put into one design for the owner's approval.
- **Not in 0.9 as planned: a review skill for the quality of a whole project (owner, 2026-12-24; taken out 2026-12-26 after three blind trials):** it was to measure a project, let independent readers look for quality deficits and hand the owner one checked list. The trials found 17 of 30, 7 of 19 and, with a changed flow, 10 of 20 known deficits in full, and readers called several of the missed ones fine; a report that says a project was reviewed would promise too much. A deficit class that comes back gets a check or a rule instead. **What the trials left behind:** their 17 new user-visible faults were tested by the project and all are real, but one simple review with a brief of one page found about twice as many that matter (19 against 9 in the same two areas; the project tested them, all real) in a fraction of the time. So no flow of several readers and critics is built. That brief ships as the skill `find-faults` (owner, 2026-12-26): on request, for one area; it brings the faults together by their structural cause, changes nothing and never says that the rest is fine. Criteria and proof: [below](#review-skill-for-the-quality-of-a-whole-project).
- **Architecture review on request: a sentence, no skill (owner, 2026-12-26; tried the same day):** on old states of two projects, scored against what was rebuilt there later, the plain sentence named 4.3 later rebuilds per run, a skill with two readers and a report form 2.5, a page of instructions 2.2, all without a problem that reading found wrong. The sentence and how to go on from its answer are in [working with agents](../core/process/working-with-agents.md#10-review-of-the-architecture-on-request). Known limit: at 250,000 lines it names two to three of fifteen, and cutting the application into parts did not change that enough.
- **0.9: architecture tests (owner, 2026-12-24; built 2026-12-26):** a structure that was decided once stays decided. 43 real rebuilds of two projects were sorted by what would hold them: 19 by making the wrong way impossible, 10 by "only the owner may", 9 by a test over all cases, 4 by layers. So a layer check alone was not enough and no engine of our own was needed. Built: [checks, section 4](../core/process/checks.md#4-keep-a-decided-structure) (what holds a structure, in which order), a question in the spec review, `baseline: false` for a ForbiddenCall row and what such a row does not see, `boundary` as an optional step of the `adopt` skill, a Rust test that names the owners of a ban. Dropped after their check: a rule on specs (authors do most of it unasked), a check for queries on another context's table by its name (finds deliberate workarounds), a count of the exceptions of `boundary`. Next: one owner entry and one adoption of `boundary` in a real project; then decide on a setup item for `boundary`.
- **Dropped: design guidance for the brainstorm and the spec (owner, 2026-12-24; dropped 2026-12-26 after its second trial, as fixed before it):** design questions that were to reach a project before a spec exists. Readers of old specs found no more with them (1.5 against 2.5 of 6 known deficits), and authors who designed the same changes anew avoided fewer with them (3.5 against 5 of 6). A fresh author with a clear task avoids most of these deficits already; the one nobody avoided was a shape the existing code had, and all went on with it.
- **0.9: five new Elixir checks and a schema test (owner, 2026-12-24; built 2026-12-26):** hard: ObanDiscardReturn (OBAN-03), UploadWithoutLimits (WEB-14) and IndexFromParams (WEB-20); advisory, with fewer than five sites on the public apps: HashedDomId (LV-40) and AsyncResultWithoutFailed (LV-04). The missing index on a foreign key (MIG-08) is a test on the migrated database, `Buenzli.SchemaAssert`, with a list of exceptions that each carry a reason. All 32 hits on three public apps were judged right. The other seven planned checks are dropped.
- **After 0.8.0, freshness and workflow follow-ups (owner, 2026-12-23; not started):** a weekly scheduled freshness run that costs no private CI minutes, `go.mod` as a pin kind, a note (never red) for a `mix.lock` entry more than 14 days behind, and orders that could not be applied also in the workflow run's returned result, with the docs saying that an order for the plan now running is read only after that plan.
- **Open, Android stack detector:** nothing detects an Android project, so the setup check does not offer `android` for `stacks` in `buenzli.toml`; it is added by hand. A detector is a new feature for a later release.
- **Open, adopting from a vendored pre-0.5 copy (inbox, 2026-12-17):** a project that vendors the pre-0.5 checks as a path dependency under their old package name and hand-syncs its rules cannot re-sync to a current release (the package was renamed). First a session in that layout to see what the setup check offers; then, if needed, a step in the `adopt` skill for replacing the vendored copy.
- **After 0.5.0, initial stacks (owner, 2026-12-08):** Go, Rust, Android and PHP, each as its own release; none is in 0.5.0. Go is the first of them (owner, 2026-12-09); its rules and modules exist (status early, 2026-12-11) and ship from 0.6.0 with two hooks (gofmt and `go vet` on the changed lines after an edit, staticcheck before the agent's `git commit`), setup items for `staticcheck.conf`, the staticcheck tool and `gopls-lsp`, and nested-module detection through `buenzli.toml`. Rust is the second (0.8, below, status early); the order of Android and PHP is open. Then a GitHub Copilot research step (hooks in Copilot, marketplace format) and a check of the Claude Code VS Code extension (hooks, context display, `/plugin install`, Windows).
- **After 0.5.0, GitHub Copilot CLI support (owner, 2026-12-11):** Copilot CLI as a third harness next to Claude Code and Codex: the install from the Claude-format catalogue, the hooks in Copilot's own format (its event names and payloads), the skills, and the setup check's items for it. It builds on the Copilot research step of the line above; its place in the order against the stacks is open. 0.5.0 is not tested under Copilot.
- **Open, project conventions (owner, 2026-12-17):** a project adopting the playbook can declare deliberate conventions that differ from a rule (from the Go precision trial: snake_case locals, `self` receivers, an assertion library, a service locator), so agents follow the project instead of the rule; design open (a `buenzli.toml` table or an overlay rule file).
- **Later, WordPress stack:** planned, as its own release; its place in the order against PHP is open.
- **After 0.5.0, Windows on a real machine:** 0.5.0 is checked on GitHub runners only; the interactive install, the Codex trust click-through, SmartScreen and a real user profile come after (the P0b Windows checklist).
- **Open, install source size:** Codex clones the whole install-source history; the owner decides after the first release shows the real size (see [ADR-0007](decisions/0007-release-pipeline-and-install-source.md)).
- **Later, one generator:** merging the two rule generators; deferred (see [ADR-0001](decisions/0001-one-rule-config.md)).
- **Later, a coordinator-validation step in the workflow template:** planned.
- **Done in 0.5.0 (P2):** the plugin trees are built into a folder at release time and never committed (see [ADR-0006](decisions/0006-one-go-binary.md), [ADR-0007](decisions/0007-release-pipeline-and-install-source.md)).
- **Done in 0.5.0 (P3):** the binary outside the plugin: the Mix package downloads and verifies it, and the setup action, `install.sh` and `install.ps1` deliver it for every other stack (the setup-check item that offers the CI step is P4).
- **Done in 0.5.0 (P5, spec phase):** built: the SPEC rules, `buenzli spec-check`, the post-edit hook, the Elixir flow reminder, `mix buenzli.spec_check` and the optional gate setup item. The spec review trial: steps 1 and 2 passed (step 2 after one rubric fix and a rerun), step 3 is pending in this run, step 4 (the Codex arm) is an owner item.
- **Dogfooding (owner, 2026-12-08):** once the Go checks exist, the repo runs them on its own Go code (the hooks and `fetch-rules` of 0.5.0), in `scripts/check` and CI.
- **Done after 0.6.0 (owner, 2026-12-16):** this repo's `buenzli.toml` is on `v0.6.0` and `.claude/rules/` carries the 0.6.0 Go rules; the code was then reviewed against the rule wording 0.6.0 changed, which became 0.6.1.
- **Done in 0.7.0:** the 0.6.1 leftovers (one put-back bound per run for the Credo and Go hooks, the guard wait as an option of `projlock`, finding hooks that record only what the harness budget lets them show, so a cut finding is told again); the core rule files `core-fs.md`, `core-supply.md` and `core-structure.md`; the structure lines of Go and Elixir; the review files `go-review.md` and `review.md` with the evidence bar for moves and the setup item `elixir.review_file`; the Codex `path_rules` order (structure file first) ([ADR-0010](decisions/0010-structure-at-code-time.md)). The Codex side is proven by tests and golden cases only.

## Review skill for the quality of a whole project

Outline from 2026-12-24. The design (spec) follows after the second blind trial; names and numbers here can still change.

### Why

Every review of the process looks at one change. In two projects, and in this repo, changes that had each passed their review added up to deficits nobody had seen: several ways to do one job, a fault repaired in one place and left in others, failures that look like results, and written rules that had been broken for months. Each copy looks right alone; only a look at the whole shows them.

### Goals and limits

- **Goal:** a short list of deficits that hold, each with its places, its cost and a target form, so that the owner can decide and a normal plan can carry it out.
- **It finds, it does not repair.** No edit, no commit, no issue without a yes. An accepted finding goes through the usual spec, plan and review.
- **"Nothing found" is a valid result**, for a criterion and for the whole review.
- **Not its job:** a review of one change (the task review and the final review do that), security (its own review), speed without a measured problem, new features.

### Flow

| Step | Who | What | Result |
|---|---|---|---|
| 1. Frame | the session, with the owner | the commit, the parts, what is left out; the project's rules, decision records, designs and recorded exceptions, each exception with its exact scope | one page, frozen before anyone reads code |
| 2. Measure | scripts per stack | what can be counted: size per file and function, repeated blocks, public items without a user, ways per job, exceptions, rules without a check | numbers with the command that gives them |
| 3. Read | two or three fresh readers, read only | one reader per part and one across all parts; one of them takes the tests, and in a project with a UI one takes pictures of the pages | at most 15 findings per reader, sorted by benefit |
| 4. Refute | a fresh critic | gets findings and code, not the readers' reasoning; opens every place; tries the target form on the two hardest places | holds, smaller than told, or falls, each with the reason |
| 5. Decide | the owner | one merged list; per finding: do, later, or leave (a "leave" is recorded with its reason, so that the next review does not report it again) | the input of a plan |

A **finding** has: all its places, counted, with the command; the harm it did, with the changed line of the commit that shows it, or "none shown"; the target form as a short sketch; the effort and what the estimate rests on; the risk; the test that guards it; how a machine could count it; and the stage that should have seen it. It says for each statement how it is known: counted, code read or commit read.

### Quality criteria

The question above all: **does the next change get easier or harder with this?** A criterion is only a place to look. A deficit is what makes a change dearer or a fault likelier, at a place that somebody has read.

| # | Criterion | Good | Signs of a deficit |
|---|---|---|---|
| 1 | **State** | an impossible state cannot be written down; "not asked yet", "loading", "failed" and "empty" are different things; a value lives where it is used | several yes/no fields that exclude each other; one flag shared by many places; lists of fields to reset; a copy that must be kept equal by hand |
| 2 | **Interfaces** | a unit takes what it needs and hides its inside; an error has a type where somebody decides on it | the whole state passed to a function that reads two fields; yes/no arguments a reader must look up; decisions on an error's text; public items nobody outside uses |
| 3 | **One way per job** | loading, saving, checking input, reporting an error, deleting, asking back, dates, amounts and background work have one way each; a second way has a written reason | the same job done in several forms; a shared part that newer code walks past; a fact about a kind of thing typed into many files |
| 4 | **Layers** | calculation, storage, network, logic and presentation are apart, and dependencies point one way | a view that calculates or asks the database; words of the screen in the core; two parts that need each other |
| 5 | **Size against function** | the amount of code fits what the user gets for it | layers that only pass on; options nobody sets; checks for cases that cannot happen; support for a past nobody can still have; code no user path reaches |
| 6 | **Shape and words** | one job per unit, flat nesting, one word per concept in code, files and on the screen; comments say why | long functions with several jobs; two words for one thing or one word for two; comments that retell the code or no longer fit it |
| 7 | **Failure** | a failed, cut or empty run never looks like a good result; every refusal and failure says something true; what the user typed survives a refused save | an error turned into an empty list or a zero; exit code 0 after a wrong argument; a message that stays after the next success; work that fails for good without a record |
| 8 | **Repairs reach their siblings** | a fault repaired once is repaired, or listed, at every place of its kind | an old form still in use beside its repaired twin; the same repair in several commits, one place at a time |
| 9 | **Rules and decisions that hold** | a rule has a check that was seen failing, or is counted as unchecked; a decision names what carried it out | a rule broken in old code; a check that can never fire; a named tool that is not installed; an exception used beyond its scope |
| 10 | **Tests** | they ask for behaviour through a small surface and survive a rebuild | tests that set private fields or pin spacing; the same set-up copied; many tests that change with every harmless change; an important path without any |
| 11 | **Presentation** (UI only) | sizes, gaps, colours and texts of one kind come from one place; pages are built from shared parts; the default look is the right one | numbers and colours typed into pages; the same control in several looks; text that leaves its box with long names or in a narrow window |
| 12 | **The language and its framework** | the code follows the official guidelines and the stack's review file (`go-review.md`, `review.md` and their siblings) | what those files name; slow work in an event handler; a helper the standard library already has |

**Does not count:** taste; renaming for its own sake; a pattern whose benefit does not fit in one sentence; layers "for later"; similar code whose difference is wanted (a decision record, a signed-off design or a comment says so); a number over a limit without a place where it hurts.

**Order of the findings:** first what harms users or data today, then what makes frequent changes dearer, then the rest. Many places and a file that changes often raise a finding; an effort larger than the harm lowers it.

### Rules for readers and critic

- A search hit is no finding: read the place.
- Praise needs proof too: "one way to save" comes with the list of functions that save.
- For a recorded exception, look at what lies outside its scope.
- Name a commit as a cost only after opening it, and quote the line that shows the cause.
- Few and solid beats many: a wrong finding costs more than a missed one.
- Counts of size are a hint, never a work list; no file is split for a number.

### Proof before it ships

A first blind trial ran on a project whose deficits were known and checked before. Three readers found 17 of 30 in full and 6 in part and missed 7; they repeated none of 7 findings that had been refuted earlier, and named 4 new faults, all confirmed by failing tests. They missed what only a picture shows, tests as a cost, and what a recorded exception seemed to cover; the flow and the rules above already answer that, but this is not proven yet.

The second and third trial (2026-12-26, two parts of a web application, one key each by an agent nobody else talked to) were not passed. The bar was more than the 57 % of the first trial, no refuted finding, no wrong claim of a present fault.

| Trial | Known deficits in full | Refuted findings repeated | Wrong claims |
|---|---|---|---|
| 2, three readers | 7 of 19 | 0 | 1 |
| 3, a reader for the interface added, a second pass over writes and reads, critics who first say what would refute a finding | 10 of 20 | 2, both open to argument | 1 |

- In the third trial readers found 8 of 11 deficits that the criteria nearly name and 2 of 9 others. Half of the misses had been looked at and called fine.
- The critics refuted none of 63 findings; they were useful for cures: five would have broken something.
- So there is no fourth trial with the same idea. As a search for faults the flow lost against a simple review of the same areas: 9 faults that matter against 19 and 19 in two runs, 28 in both together.

### Open for the owner, if the smaller one is built

- When it runs: on request only, or also offered before each `x.y.0` release (proposed: both, never by itself).
- From which size of project it is worth its cost.
- Whether a project may add criteria of its own (it belongs to the open item on project conventions).

## Design guidance for the brainstorm and the spec

Dropped on 2026-12-26 after two trials (see the line above). The goals it named stay what the rules, the spec review and the checks already ask for; the outline is in the history of this file.


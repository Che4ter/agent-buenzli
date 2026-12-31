> **Status (2026-12-25):** current — binding product decisions, grouped by area. Append with the next number; never renumber.

# Product decisions

Visible product behaviour: names, setup, defaults, what ships when.
Mechanisms go to `docs/decisions/` (ADRs). A mixed decision lives here when
its visible behaviour is primary; the ADR that implements it names the entry.

**Weight**: *considered* = decided one by one, binding. *weak* = accepted in
bulk ("all as recommended"), revisitable without ceremony.

Entry format:

```text
### D<n> — <title> (<YYYY-MM-DD>, <source: spec path, owner ruling>)  [considered|weak]
<1–3 lines: what the product does, and why if not obvious.>
<optional: superseded by D<m>>
```

## Names and versions

### D1 — One name, buenzli (2026-12-04, owner ruling)  [considered]
The plugins, the Mix package, the modules, the Mix tasks and the environment variables all use the one name buenzli.

### D2 — One release version for the whole repo (2026-12-04, owner ruling)  [considered]
Every plugin, the Mix package and the changelog share one version, so a user never has to match versions across parts.

### D3 — Elixir floor `~> 1.20` (2026-12-04, owner ruling)  [considered]
The Mix package supports Elixir 1.20 and later.

## Setup

### D4 — Zero setup (2026-12-08, owner ruling)  [considered]
The user installs the plugin and nothing else by hand. The plugin detects what is missing and the agent does it after a yes. A manual step needs a stated reason.

### D12 — rtk is recommended, never required (2026-12-08, owner ruling O-5)  [considered]
When rtk is missing, the setup check recommends it once; it is installed only after a yes, and a no is remembered. No buenzli feature depends on it.

### D15 — `fetch-rules --init` writes every Elixir rule file (2026-12-22, owner ruling)  [considered]
Every Elixir rule file a consumer receives gets an entry with its default globs; modules stay opt-in and are named in a comment. Existing `buenzli.toml` files are not changed. An umbrella is refused: copy `buenzli.toml.example`. *Since ADR-0015 (2026-12-31) the files arrive without an entry, an umbrella included; modules stay opt-in.*

### D16 — Adopt offers to fix conflicting `AGENTS.md` lines (2026-12-22, owner ruling)  [considered]
Step 9 of the adopt skill names the lines of Phoenix's generated `AGENTS.md` that contradict LV-16, LV-20 or JS-03 (read in the text of Phoenix 1.8.19) and offers to correct or remove them; nothing changes without a yes.

## Rules

### D5 — The authorization-model rule is mandatory for a low-trust second audience (2026-12-04, owner ruling)  [considered]
SPEC-03 is mandatory when the second audience of a project is low-trust. It ships with the spec phase.

## Releases

### D6 — 0.4.0 holds the restructure and the spec phase (2026-12-07, owner ruling)  [considered]
The Go, Rust and WordPress stacks come as their own releases later.

### D7 — The repo uses its own docs template (2026-12-08, owner ruling)  [considered]
This repository documents itself the way it asks consumers to: a docs index, a product decision log, a decision log of records and a roadmap.

### D13 — 0.8.0 is released with the Rust stack (2026-12-22, owner ruling)  [considered]
Rust stays the content of 0.8; 0.8.0 waits for it and is not released without it.

### D14 — The CI runner images are raised before 0.8.0 (2026-12-22, owner ruling)  [considered]
`ubuntu-26.04` replaces `ubuntu-24.04` and `macos-26` replaces `macos-15`, proven by one CI run; the dated freshness exemptions stay until then.

### D19 — No 0.7.1 (2026-12-22, owner ruling)  [considered]
The fix for running git in a foreign repository ships with the normal 0.8.0 release.

### D29 — What the Rust stack ships with (2026-12-22, owner rulings)  [considered]
A strict lint profile (every default Clippy group and `pedantic`, a named list on top, a lint off only by name with its reason), rustfmt after an edit and Clippy before a commit, both advisory, and the modules `library`, `cli`, `async` and `http-client`. See [ADR-0012](../decisions/0012-rust-lints-and-hooks.md).

## Delivery

### D8 — One plugin that detects the project's stacks (2026-12-08, owner ruling O-12)  [considered]
One plugin `agent-buenzli` per harness, installed once per machine, replaces the two 0.4 plugins. It switches on the hooks of the stacks it finds in the project. A 0.4 install migrates with one manual step (`claude plugin marketplace update agent-buenzli`, then install `agent-buenzli`), since a plugin cannot replace itself. See [ADR-0006](../decisions/0006-one-go-binary.md).

### D9 — The install source is a separate public repo (2026-12-08, owner ruling)  [considered]
Claude Code and Codex install from the repo `agent-buenzli-marketplace`, written only by the release script from the published assets. The public `agent-buenzli` repo holds no binaries. See [ADR-0007](../decisions/0007-release-pipeline-and-install-source.md).

### D10 — 0.5.0 release notes state what was and was not checked (2026-12-08, owner ruling OD-6)  [considered]
Windows is checked on GitHub runners, not yet on a real Windows machine. Codex hooks are checked automatically with a stand-in model, not yet in a real Codex session. Feedback is welcome.

### D11 — One binary, delivered through each ecosystem's own tooling (2026-12-08, owner ruling O-13)  [considered]
The plugin carries the `buenzli` binary on a developer machine. In CI and for people without the plugin, the stack's own tooling delivers it: the Elixir Mix package downloads and verifies it, every other stack uses the setup action or an install script (a Go project will build it from source). The agent adds the CI step after a yes. See [ADR-0008](../decisions/0008-gates-run-the-project-pinned-binary.md).

### D17 — Six changes to the overnight workflow (2026-12-22, owner ruling)  [considered]
The implementer mutates its own guards before it reports; a run the script does itself is never a task; plan statements about a dependency name file and locked version; a minor-only final fix wave gets a delta re-review; status lines are written as true after the merge; an answers file can hold an owner order for a named plan.

### D18 — The maintainers' gate runs independent suites in parallel (2026-12-22, owner ruling)  [considered]
The number of parallel suites is bounded and can be set; every suite, its command, the failure output, the exit code and the two final lines stay as they are.

### D20 — More workflow template and process fixes in 0.8.0 (2026-12-23, owner ruling)  [considered]
A failed review of later fix commits gets one fix round; unmerged dependencies, decision numbers across plan branches, skipped flaky tests, linked dependency folders, reversible open questions, commits of a blocked step and built output after a mutation pass are handled by the template or the process text.

### D21 — Six consumer feedback items ship in 0.8.0 (2026-12-23, owner ruling)  [considered]
The baseline task runs Credo once; the Elixir README covers runs on changed files; check time is measured before any change; the workflow says how a gate tells load from a fault and hands the implementer's report to the reviewer; the Gettext reference-line option is checked before it is advised.

### D22 — Check levels after the 0.8.0 measurement (2026-12-23, owner ruling)  [considered]
SwallowedChangesetError and NoReadInBroadcastHandler are advisory; ForBlockWithoutKey is hard again if its repeated count holds 80 %; BangInEvent is measured as the project configures its source folders and is hard only above the bar. The checks README names the closed list of exceptions to the precision bar.

### D23 — Silent results are told (2026-12-23, owner ruling)  [considered]
A Go hook that drops output over the cap says once per module and session what was not checked; the setup advice for `buenzli.toml` ends in a valid config; `mix buenzli.rules_sync` says when a worker token finds nothing; the freshness check accepts a PyPI answer of up to 16 MiB.

### D24 — Freshness and order follow-ups come after 0.8.0 (2026-12-23, owner ruling)  [considered]
A weekly freshness run without private CI minutes and `go.mod` pins, a note for old `mix.lock` entries, and orders that could not be applied in the run's result are later work.

### D25 — Six Elixir checks in 0.9, seven dropped (2026-12-24, owner ruling)  [considered]
Five checks are built (two of them advisory) and AsyncResultWithoutFailed as advisory, each measured on the public apps before it gets a status; the other seven planned checks are dropped and their rules stay review-only.

### D26 — A check that did not run says so (2026-12-24, owner ruling)  [considered]
The Go commit and vet hooks and the Credo hook tell what was not checked and why, without blocking; UnreadSourceFile stays hard and the shipped `parse_timeout` is 60 s.

### D27 — Additional 0.8.0 work on refusals, the baseline and agent work (2026-12-24, owner ruling)  [considered]
The count commands refuse to count nothing; `--write` of a baseline or ratchet refuses a rise without a flag; the test descriptions move out of CLAUDE.md; the task review looks for sibling faults; each task of a plan names its model tier.

### D28 — 0.9 starts with a review of its ideas; the goals are fixed (2026-12-24, owner ruling)  [considered]
Before anything of 0.9 is built, its ideas are checked at their sources and put into one design for the owner's approval; the quality goals are the same for every project and the agent recommends structure and tests from the problem.

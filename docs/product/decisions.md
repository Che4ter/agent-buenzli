> **Status (2026-12-10):** current — binding product decisions, grouped by area. Append with the next number; never renumber.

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

## Rules

### D5 — The authorization-model rule is mandatory for a low-trust second audience (2026-12-04, owner ruling)  [considered]
SPEC-03 is mandatory when the second audience of a project is low-trust. It ships with the spec phase.

## Releases

### D6 — 0.4.0 holds the restructure and the spec phase (2026-12-07, owner ruling)  [considered]
The Go, Rust and WordPress stacks come as their own releases later.

### D7 — The repo uses its own docs template (2026-12-08, owner ruling)  [considered]
This repository documents itself the way it asks consumers to: a docs index, a product decision log, a decision log of records and a roadmap.

## Delivery

### D8 — One plugin that detects the project's stacks (2026-12-08, owner ruling O-12)  [considered]
One plugin `agent-buenzli` per harness, installed once per machine, replaces the two 0.4 plugins. It switches on the hooks of the stacks it finds in the project. A 0.4 install migrates with one manual step (`claude plugin marketplace update agent-buenzli`, then install `agent-buenzli`), since a plugin cannot replace itself. See [ADR-0006](../decisions/0006-one-go-binary.md).

### D9 — The install source is a separate public repo (2026-12-08, owner ruling)  [considered]
Claude Code and Codex install from the repo `agent-buenzli-marketplace`, written only by the release script from the published assets. The public `agent-buenzli` repo holds no binaries. See [ADR-0007](../decisions/0007-release-pipeline-and-install-source.md).

### D10 — 0.5.0 release notes state what was and was not checked (2026-12-08, owner ruling OD-6)  [considered]
Windows is checked on GitHub runners, not yet on a real Windows machine. Codex hooks are checked automatically with a stand-in model, not yet in a real Codex session. Feedback is welcome.

### D11 — One binary, delivered through each ecosystem's own tooling (2026-12-08, owner ruling O-13)  [considered]
The plugin carries the `buenzli` binary on a developer machine. In CI and for people without the plugin, the stack's own tooling delivers it: the Elixir Mix package downloads and verifies it, every other stack uses the setup action or an install script (a Go project will build it from source). The agent adds the CI step after a yes. See [ADR-0008](../decisions/0008-gates-run-the-project-pinned-binary.md).


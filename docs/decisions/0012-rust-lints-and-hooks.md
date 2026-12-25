---
status: accepted
date: 2026-12-25
decision-makers: owner
category: architecture
accepted-risk: false
---

# Rust: a strict lint profile, rustfmt after an edit and Clippy before a commit

## Context and Problem Statement

The Rust stack has no checks of its own: what enforces its rules is rustc, Clippy, rustfmt and cargo. Which lints does a project switch on, and when does a hook run which tool on the agent's changes?

## Decision Drivers

* A lint that is mostly wrong teaches the agent to silence lints.
* An edit hook runs after every change, so it must be fast and must not make the agent's own `cargo` run wait.
* Cargo lets a member that inherits `[workspace.lints]` override none of it (cargo 1.100.1 refuses the manifest: "cannot override `workspace.lints` in `lints`").

## Considered Options

Lint profile:

* Groups on with exceptions by name and reason
* The default lints plus a short list
* Every group on

Hooks:

* `rustfmt` after an edit, Clippy before a commit
* Clippy after an edit
* Clippy after an edit with its own build folder

## Decision Outcome

Lint profile, chosen option: "groups on with exceptions by name and reason": every default group, `pedantic` as a group and a named list of `restriction` and `nursery` lints; a lint is off only by name, with the reason beside it, and the gate fails on warnings. There are two complete tables, for libraries and for workspaces with a binary, because no member can override one. Which lint is on was decided on a count of its hits on real code; where most hits already state their reason, the lint is on or off for a named reason.

Hooks, chosen option: "`rustfmt` after an edit, Clippy before a commit", because `rustfmt` on one file needs no build, while Clippy has no per-file mode, takes long on a cold tree and holds the build lock. Both hooks are advice on the changed lines and never block.

### Consequences

* Good, because existing code gets the same table with a dated block of lints set to `allow`, which only shrinks.
* Good, because an edit costs one format run and no build.
* Bad, because a Clippy finding arrives at the commit, not at the edit.
* Bad, because the first commit in a new worktree builds from nothing and is often not checked within the hook's budget; the hook says so.
* Bad, because a change of the profile needs the left-over `#[expect]` attributes removed by hand, which the compiler does not report.

### Confirmation

The hooks: `stacks/rust/hooks/` with their tests and the golden cases `rust_fmt` and `rust_clippy`. The profile: the ban paths against the real crates (`TestBanPaths`); which lint is on is review-only.

## Pros and Cons of the Options

### The default lints plus a short list

* Good, because a project meets fewer findings.
* Bad, because it leaves out the lints on panics and dropped results.

### Every group on

* Bad, because `restriction` lints contradict each other; Clippy's documentation says not to enable the group as a whole (https://doc.rust-lang.org/clippy/, read 2026-12-25).

### Clippy after an edit

* Good, because a finding arrives at once.
* Bad, because a cold tree takes minutes and the agent's own `cargo` run waits for the build lock.

### Clippy after an edit with its own build folder

* Good, because nothing waits for a lock and a warm run is short.
* Bad, because every new worktree pays a cold build and more disk; it stays a later opt-in ([roadmap](../roadmap.md)).

## More Information

Revisit if: a precision trial puts a lint of the table under the bar of `core/process/checks.md`, or Clippy after an edit becomes cheap enough in a new worktree.
Sources: owner rulings 2026-12-17 and 2026-12-22.

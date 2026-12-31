---
status: accepted
date: 2026-12-30
decision-makers: owner
category: architecture
accepted-risk: false
---

# The core runs every check hook; a stack brings only its tool

## Context and Problem Statement

Six hooks run a tool on what the agent changed: gofmt and go vet, staticcheck, rustfmt, Clippy, cargo-deny and Credo. Each one has its own copy of the same flow: which files changed, which lines, which project, how long, what the tool said, what was not checked, what the agent was told before, what still fits. That is over 7,000 lines, and each explains itself in a second copy of the same decisions. A fault found in one copy stays in the others. Where does this flow belong?

## Decision Drivers

* A fault in the flow is repaired once and is then repaired for every stack.
* Silence never reads as "no findings": what was not checked is told, also when the author of a hook forgot it.
* A new stack brings its tool, not a seventh copy of the flow.
* `buenzli explain` cannot say something else than the hook does.

## Considered Options

* One check run in the core, to which a stack hands its tool
* Shared helper functions that each hook calls in its own flow
* Leave the six flows and repair each fault six times

## Decision Outcome

Chosen option: "one check run in the core", because the faults were in the order and the completeness of the steps, and helper functions leave both to each hook.

| The core (`core/go/checkrun/`) | The stack |
|---|---|
| finds the changed files, of a commit or of an edit | says which files it wants and sorts them into project folders (units) |
| leaves out projects that switch the stack off, links and files without a unit | says why it leaves out a file |
| holds the deadline, the lock and the queue | runs its tool on the units and reads the output |
| looks up the changed lines after the tool, for the files with a finding, and keeps a finding only on such a line | returns findings with their places and what it did not check |
| words, orders and cuts the message, and records what was sent | gives the reasons and the fix in its own words |
| explains the same run without starting a tool | says which command it would run |

* A unit answers with "checked", with what was not checked, or with why it is silent. A unit without an answer is told as not checked; it never counts as clean.
* The order of the room is the same everywhere: what ran out of time (no later run tells it), then the findings, then what was not checked for another reason, then the count of what is still open.
* The old flow of a hook is deleted in the commit that moves it. No hook has two.
* The order: staticcheck and Clippy first, because they differ most. If the second one does not become clearly smaller, or loses a case of its tests, the cut is wrong and is made anew before the other four move. It was made anew once: a fresh reader compared both flows and found ten losses that no test had held. The stack now sorts all files at once instead of answering for each, and the lines are looked up after the tool.

What the hooks know of a project (its root, its units, `buenzli.toml`) is read in one place too: the reader of `buenzli.toml` leaves the rule generator for a package of its own (`core/go/projconfig`), and no stack reads the raw table.

### Consequences

* Good, because the flow has one implementation and one set of tests.
* Good, because the messages of all hooks have one form.
* Bad, because a change to the flow reaches every stack at once; the golden cases of all of them are what holds it.
* Bad, because the wording and the order of some messages change with this version.

### Confirmation

`core/go/checkrun/` with tests on a check without a real tool, the tests of each hook, and the golden cases `go_staticcheck`, `rust_clippy`, `go_vet`, `rust_fmt`, `rust_deny`, `credo` and `explain`.

## More Information

Revisit if: a tool needs a flow that does not fit in units, findings and what was not checked.
Losses found by the comparison have a test each in `core/go/checkrun/`.
Sources: review of the project's own code with `find-faults`, 2026-12-30; owner ruling 2026-12-30 (one flow for all hooks, the copies go).

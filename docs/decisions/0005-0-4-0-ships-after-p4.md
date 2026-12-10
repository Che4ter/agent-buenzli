---
status: accepted
date: 2026-12-08
decision-makers: owner
category: process
accepted-risk: false
---

# 0.4.0 ships after the Elixir currency plan; the spec phase moves out

## Context and Problem Statement

0.4.0 was to hold P2b-slim, P3, P4 (Elixir currency) and P7 (spec phase). The Python restructure is done, merged and validated on two real projects; 0.5.0 replaces the hooks and `fetch-rules` with Go (ADR-0004). Should 0.4.0 still ship, and with what?

## Decision Drivers

* The public repo is on 0.3.x; the rename, the one config and the migration should reach users in a step of their own.
* 0.5.0 builds on a released, pinned 0.4.0, and the 0.4.0 Python behaviour is the conformance spec of the Go port.
* The spec phase is the plan most likely to grow, and it may end on purpose.

## Considered Options

* Ship 0.4.0 after P4, move P7 out
* Ship 0.4.0 with P4 and P7
* Skip 0.4.0 and release the Go version as the next release

## Decision Outcome

Chosen option: "Ship 0.4.0 after P4, move P7 out", because the finished Python work reaches users as its own migration step, and the open-ended spec phase no longer holds the release back. P7 gets its place when the 0.5.0 spec is written.

### Consequences

* Good, because users migrate 0.3 -> 0.4 -> 0.5 in two smaller steps, and a failure points at one change.
* Bad, because the Python hooks ship once more although Go replaces them in the next release.

### Confirmation

The 0.4.0 release contains P2b-slim, P3 and P4 and no P7 work; the roadmap lists P7 outside 0.4.0.

## Pros and Cons of the Options

### Ship 0.4.0 with P4 and P7

* Good, because the planned scope is kept.
* Bad, because the release waits for the plan most likely to grow.

### Skip 0.4.0

* Good, because no release of code that is replaced next.
* Bad, because `migrate-0.4.0` must stay in 0.5.0 and one release carries the rename, the config change and the Go port at once.

## More Information

Revisit if: P4 grows past its plan or blocks.
Answers: what 0.4.0 contains and when it ships.
Sources: owner ruling, 2026-12-08; supersedes the P7 part of the 0.4.0 design spec section 15.

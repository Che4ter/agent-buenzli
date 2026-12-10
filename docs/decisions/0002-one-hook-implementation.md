---
status: superseded by ADR-0006
date: 2026-12-08
decision-makers: owner
category: architecture
accepted-risk: false
---

# One hook implementation (`buenzli_hooks`) shared by both harnesses, the trees generated

## Context and Problem Statement

The playbook ships hooks for two agent harnesses. Two hand-written copies of the hook logic would drift. How is the logic kept in one place?

## Decision Drivers

* The same event must give the same result in either harness.
* Each harness needs its own entry point and manifest shape.
* A difference must be caught by a test, not by a user.

## Considered Options

* One implementation, `buenzli_hooks`, with thin entries per harness; the plugin trees are generated from it
* A full copy of the hooks per harness
* Hooks for one harness only

## Decision Outcome

Chosen option: "one implementation with thin entries and generated trees", because the logic exists once and the generated files cannot be edited into a difference.

### Consequences

* Good, because both harnesses behave the same by construction.
* Bad, because the builder is one more component to maintain.

### Confirmation

The conformance test runs the same payload fixtures through both entries and both packages and compares the results; `harnesses/claude/build --check` fails on any difference between the generated trees and the sources.

## Pros and Cons of the Options

### One implementation, generated trees

* Good, because no drift.
* Bad, because a builder is needed.

### A copy per harness

* Good, because each is simple alone.
* Bad, because the copies drift.

### One harness only

* Good, because least work.
* Bad, because it drops a supported harness.

## More Information

Revisit if: a harness needs behaviour the shared model cannot express.
Answers: how hook logic stays identical across harnesses.
Sources: owner ruling, 2026-12-08.

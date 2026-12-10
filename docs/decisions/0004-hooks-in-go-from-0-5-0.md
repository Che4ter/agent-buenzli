---
status: accepted
date: 2026-12-08
decision-makers: owner
category: architecture
accepted-risk: false
---

# Hooks and `fetch-rules` stay Python in 0.4.0 and move to Go in 0.5.0

## Context and Problem Statement

The hooks and `fetch-rules` are Python. A user must then have a suitable Python, which conflicts with the zero-setup rule (D4). What do they become?

## Decision Drivers

* The user installs the plugin and nothing else.
* Binaries must exist for Linux, macOS and Windows.
* The hooks are plain input and output glue with little logic.
* The existing pytest fixtures already describe the expected behaviour.

## Considered Options

* Python in 0.4.0, Go from 0.5.0
* Rust from 0.5.0
* Python for good

## Decision Outcome

Chosen option: "Python in 0.4.0, Go from 0.5.0", because Go cross-compiles for all three systems with one command and fits plain I/O glue.

The move comes with reproducible binaries for Linux, macOS and Windows and a `verify-binaries` script. A Windows spike comes first. The pytest fixtures serve as the conformance spec for the Go version.

### Consequences

* Good, because the user needs no interpreter.
* Bad, because binaries must be built and verified at each release.

### Confirmation

The conformance fixtures run against the Go binaries; `verify-binaries` checks that a rebuild gives the same bytes.

## Pros and Cons of the Options

### Go from 0.5.0

* Good, because one-command cross-compile.
* Bad, because a second language in the repo.

### Rust

* Good, because strong typing.
* Bad, because cross-compiling is more work and the glue does not need it.

### Python for good

* Good, because no migration.
* Bad, because it breaks zero setup.

## More Information

Revisit if: the Windows spike fails.
Answers: how hooks reach a user without a runtime.
Sources: owner ruling, 2026-12-08.

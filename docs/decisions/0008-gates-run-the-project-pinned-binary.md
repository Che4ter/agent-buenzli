---
status: accepted
date: 2026-12-10
decision-makers: owner
category: architecture
accepted-risk: false
---

# Hooks run the plugin's binary; every gate runs the binary the project pins

## Context and Problem Statement

From 0.5.0 one plugin serves every project on a machine, and each project pins its own playbook version. The `buenzli` binary runs in two places: in the agent's hooks and in the gates (CI, pre-commit, `mix buenzli.rules_sync --check`, `buenzli spec-check` in CI). Which binary runs where, so that a gate gives the same answer on every machine?

## Decision Drivers

* A gate must not depend on which plugin version a developer has installed.
* People and CI systems without the plugin must still run the gates.
* Each ecosystem already has its own way to fetch a tool; a project should not need a second one.

## Considered Options

* Hooks run the plugin's binary; gates run the project-pinned binary, delivered by the stack's own tooling
* Everything runs the plugin's binary
* Everything runs the project-pinned binary, hooks included

## Decision Outcome

Chosen option: "hooks run the plugin's binary, gates the project-pinned one", because only the pin is the same on every machine and in CI, and the hooks need a binary before any project is set up.

| Stack | The gate binary comes from | Release |
|---|---|---|
| Elixir | the Mix package downloads and verifies it against the `SHA256SUMS` of the pinned tag | 0.5.0 |
| Every other stack (Android rules today) | `setup/action.yml`, `setup/install.sh` or `setup/install.ps1` at the pinned version | 0.5.0 |
| Go | the project's `go.mod` `tool` line builds it from source | 0.6 or later |

The setup check offers the CI step (`core.ci`, `elixir.ci`) after a yes. The two binaries may differ in version; [ADR-0009](0009-supported-version-range.md) bounds the difference.

### Consequences

* Good, because a CI result never depends on a developer's plugin version.
* Good, because a project without the plugin (a contributor, a CI runner) runs the same gates.
* Bad, because a hook may give advice the gate does not enforce yet (a newer plugin than the pin); hook output is advisory, the gate decides.
* Bad, because the first gate run on a machine needs the network for the download (or `BUENZLI_BIN` for an air-gapped machine).

### Confirmation

The Mix download and its checks are tested in the Elixir suite (`Buenzli.Binary`); the installers in `scripts/test/install-sh-test.sh` and `scripts/test/install-ps1-test.ps1`; the setup action in `scripts/test/test_setup_action.py`; the CI items in the setup check golden cases.

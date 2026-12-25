---
status: accepted; partly superseded by ADR-0011 (inside the range: silent)
date: 2026-12-25
decision-makers: owner
category: architecture
accepted-risk: false
---

# The binary supports the last two minor releases and names the fix outside them

## Context and Problem Statement

One plugin version serves every project on a machine, each project pins its own package version and generated rule header, and plugin auto-update is off by default. The plugin's binary will meet projects pinned older or newer than itself. What does it read, and what does it say when it cannot?

## Decision Drivers

* One machine holds many pins; "install the matching plugin" cannot be followed for all of them at once.
* A silent mismatch must not hide a stale project.
* Gates use the project-pinned binary ([ADR-0008](0008-gates-run-the-project-pinned-binary.md)), so the range only concerns the hooks and the setup check.

## Considered Options

* The last two minor releases, silent inside, one setup item outside
* Exactly the plugin's own version
* Any version, never a message

## Decision Outcome

Chosen option: "the last two minor releases", because it covers a team that upgrades one release at a time and still tells a project that falls behind.

* The range is a constant of the binary (`core/go/versions/`: oldest and newest minor; 0.5 reads 0.4 and 0.5) and stated in the CHANGELOG; a test keeps both in step. Major and minor count; patch and pre-release do not.
* Read from the package pin (Elixir: the `tag:` of the `mix.lock` entry, else the `@version` of the checkout) and the `ref` of `buenzli.toml`; generated rule headers of version `v1` only.
* Inside the range: silent. A project older than the range gets one item that says to bump the pin (and regenerate the rules); a project newer than the plugin gets one item that says to update the plugin. Never "install the matching plugin".

### Consequences

* Good, because a one-release-behind project works without noise.
* Good, because the fix is always one the project or the user can make.
* Bad, because a project two releases behind loses its hooks' rule checks until it bumps.

### Confirmation

`core/go/versions/versions_test.go` (`TestCheck`, `TestChangelogStatesRange`, `TestRangeFollowsVersionFile`, `TestHeadersIsV1`) and the setup check golden cases for the version items.

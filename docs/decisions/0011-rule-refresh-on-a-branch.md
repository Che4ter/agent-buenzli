---
status: accepted
date: 2026-12-25
decision-makers: owner
category: architecture
accepted-risk: false
---

# A rule refresh goes on a branch of its own that the project merges

## Context and Problem Statement

The hooks update with the plugin, but a project's generated rules stay at the version it pins until someone moves the pin and writes them again. How do the rules follow without a diff that nobody asked for?

## Decision Drivers

* Nothing the user has (working tree, index, stash, current branch, existing branches) may change after a success, a failure or a kill.
* A hook runs at moments the user did not choose, on a deadline, and must only read.
* In an Elixir project the pin is in `mix.exs` and `mix.lock`, so moving it runs the project's own code.
* A `buenzli` binary before 0.8.0 refuses a `buenzli.toml` with a table it does not know, and every gate runs the binary the project pins ([ADR-0008](0008-gates-run-the-project-pinned-binary.md)).

## Considered Options

* A command, `buenzli refresh`, that works in a temporary worktree and makes a branch as its last step
* Writing the new rules into the working tree
* A refresh run by the session-start hook

## Decision Outcome

Chosen option: "a command that makes a branch", because only it leaves the user's state alone on every way out and keeps the decision to take the rules with the project.

* It never merges or pushes, and no hook runs it: the setup check names the command and the agent runs it.
* `[refresh] auto = true` in `buenzli.toml` is the project's standing yes for the branch only; the merge still needs a yes.
* The table is written or offered only when the pin is at least v0.8.0.
* Inside the supported range the setup check offers a refresh once the pin's minor version is older than the plugin's: one optional item of its own, one question per minor version of the plugin. A no holds for that minor version, so a pin that stays is not asked about again inside the range, and a pin moved by hand is asked about at the next one. The item stays silent when only the patch is older, while a refresh branch of that minor version exists and in a linked Git worktree. A branch whose commit is merged already counts as none that waits: the item names it and says what to do with it. With `auto` set the item covers every older final pin and says that the branch waits; a linked worktree stays silent there too.

This builds on ADR-0008. It changes one point of [ADR-0009](0009-supported-version-range.md), "Inside the range: silent": a project on the minor version before the plugin's would hear of the refresh only once its pin is out of the range and its hooks no longer read its rules. The range itself and the items outside it stay as ADR-0009 has them.

### Consequences

* Good, because a failed or killed refresh leaves no branch and nothing changed.
* Good, because the rules change is read as a diff and merged like any other.
* Good, because a project hears of new rules one minor version before its pin is out of the range.
* Bad, because a project that works gets a question at a session start until someone answers it on each machine, once per minor version.
* Bad, because someone still has to merge the branch, and CI's own version line is edited by hand.
* Bad, because after a kill, a second Ctrl-C or a closed terminal a temporary worktree can stay until it is removed.

### Confirmation

`core/go/refresh/` (`TestUserStateUnchanged`, `TestErrorAfterEachStep`, `TestKillLeavesUserState`) and, with real Mix, `stacks/elixir/test/refresh_test.sh`; for the offers `core/go/setup/refresh_test.go` and the setup check golden cases `refresh-*`.

## More Information

Revisit if: a harness can show a project's owner a diff and take the answer itself, so that a branch is no longer the way to ask.
Sources: owner ruling 2026-12-17 (automatic rule refresh, [roadmap](../roadmap.md)); owner ruling 2026-12-25 (the offer inside the range).

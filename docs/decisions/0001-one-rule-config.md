---
status: accepted; partly superseded by ADR-0015 (two generators)
date: 2026-12-08
decision-makers: owner
category: architecture
accepted-risk: false
---

# `buenzli.toml` at the consumer root is the one rule config; the merge of the two generators is deferred

## Context and Problem Statement

Rules reach a consumer project through two generators: `mix buenzli.rules_sync` for Elixir and `core/scripts/fetch-rules` for the other stacks. Both need to know which rules a project wants. Where does that choice live?

## Decision Drivers

* A consumer edits one file, not one per generator.
* Both generators already ship and have consumers.
* Merging them is a larger change than 0.4.0 should carry.

## Considered Options

* `buenzli.toml` at the consumer root as the one config, both generators stay
* Merge the generators into one tool now
* A separate config file per generator

## Decision Outcome

Chosen option: "`buenzli.toml` as the one config, both generators stay", because it gives the consumer one file and leaves working generators alone. The merge into one generator is deferred.

### Consequences

* Good, because a consumer configures rules in one place.
* Bad, because two generators keep some duplicated logic.

### Confirmation

A comparison test runs both generators on the same config and pins the list of known differences in their output.

## Pros and Cons of the Options

### One config, both generators stay

* Good, because small change, no consumer migration.
* Bad, because duplication stays.

### Merge now

* Good, because one code path.
* Bad, because it enlarges the release and risks every consumer.

### One config per generator

* Good, because no coupling.
* Bad, because the consumer keeps two files in step by hand.

## More Information

Revisit if: the comparison test's pinned difference list grows.
Answers: where the rule choice of a consumer lives.
Sources: owner ruling, 2026-12-08.

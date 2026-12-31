---
status: accepted
date: 2026-12-31
decision-makers: owner
category: architecture
accepted-risk: false
---

# A replaced rule says so in the generated files, and its check stays on

## Context and Problem Statement

A project can hold a convention that differs from a rule of the playbook. Since 0.12 its own rule says `*(replaces <id>)*`, and `buenzli refresh` names it when the replaced rule changes. Nothing else read it. The generated file kept our rule word for word, so an agent got two orders, and only ours where the own file loads for fewer files. The digest repeated ours in every session. How does the agent learn which one counts, and does the check of a replaced rule fall silent?

## Decision Drivers

* The agent reads one clear order at the place where it reads the rule.
* A project says a thing once.
* No check goes off without somebody having decided that.

## Considered Options

* A note at the replaced rule, the check stays on
* The generated file leaves the replaced rule out
* A note, and the check of the replaced rule goes off by itself
* As it was, both rules side by side

## Decision Outcome

Chosen option: "a note at the replaced rule, the check stays on", because it ends the contradiction where the agent meets it, and because an own rule often only changes ours. Two own rules that we looked at replace a rule: one keeps its check with a stricter limit, the other narrows what is removed. A check that went off by itself would have taken the first one its footing.

* `buenzli fetch-rules` writes the note behind the id of the rule, and at the end of each digest line that cites the id, alone or in a range.
* A project that wants a check off says so where the tool reads it, with the reason.
* The setup item `go.staticcheck_conf` leaves out a check when all rules that cite it are replaced, since it would ask for what the project decided against.
* A retired own rule replaces nothing. An id that no generated file has is a warning.
* Readers of rule lines take the note for no part of the rule, so a refresh reports it neither as a change of the rule nor as an edit by hand.

### Consequences

* Good, because agent and project read the same order, also in the digest.
* Good, because a project without such a line gets the same bytes as before.
* Bad, because a change of an own rule can need a new run of the generator; `--check` fails until then.
* Bad, because a CI with an older `buenzli` reports the note as drift.
* Bad, because a project that replaces a rule outright switches its check off by hand.

### Confirmation

Tests in `core/go/fetchrules/` (a write, a check, the digest, an overlay, an unknown id), `core/go/ruleids/` (a line with the note reads as the one without) and `stacks/go/hooks/golayout/` (the item, and that its list of checks and rules is that of the rule texts).

## Pros and Cons of the Options

### The generated file leaves the replaced rule out

* Good, because only one order is left.
* Bad, because the own file may load for fewer files, and then the agent reads neither, and nobody sees in the file what was replaced.

### A note, and the check goes off by itself

* Good, because a project that replaces a rule outright has nothing more to do.
* Bad, because it switches off checks that an own rule rests on, and each tool has its own switch that people already know.

### As it was

* Good, because it costs nothing.
* Bad, because the agent has to guess which of two rules counts.

## More Information

Revisit if: projects often replace a rule outright and forget its check.
Answers: the open question of the roadmap line on project conventions (2026-12-17).
Sources: owner ruling, 2026-12-31.

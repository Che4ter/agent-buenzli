> **Status (2026-12-09):** current — docs format 1, MADR 4.0.0 template (https://adr.github.io/madr/) plus project fields. Delete this line in the copy; the front matter carries the status.

---
status: proposed          # proposed | accepted | rejected | deprecated | superseded by ADR-NNNN | accepted; partly superseded by ADR-NNNN (<what>)
date: YYYY-MM-DD          # when the decision was last updated (an amendment included)
decision-makers: owner
consulted:                # optional (MADR)
informed:                 # optional (MADR)
category: architecture    # project field, open list: architecture | security | testing | process | data | ops | quality | <listed in the index legend>
accepted-risk: false      # project field: true for an accepted risk (arc42 chapter 11)
# carried-over: YYYY-MM-DD  # project field, migration only; add bulk-unchecked: true where it applies
---

# <short title of the solved problem and the chosen solution>

## Context and Problem Statement

<Two or three sentences: the situation and the question. Link the issue, spec or finding.>

## Decision Drivers

* <driver, e.g. a force or concern>
* <…>

## Considered Options

* <option 1>
* <option 2>
* <option 3>

## Decision Outcome

Chosen option: "<option 1>", because <justification: meets driver X, resolves force Y, …>.

### Consequences

* Good, because <positive consequence>
* Bad, because <negative consequence: cost, risk>

### Confirmation

<How compliance is checked: a named check, a test, or "review-only" with why.>

## Pros and Cons of the Options

### <option 1>

* Good, because <argument>
* Bad, because <argument>

### <option 2>

* Good, because <argument>
* Bad, because <argument>

## More Information

Revisit if: <condition that would reopen this>.
Answers: <the finding or question this settles>.
Sources: <spec path, commit sha, owner ruling with date>.

<!-- Optional, only after acceptance: a clarification that keeps the decision.
A change of the decision is a new record, never an amendment. Update `date`.

## Amendment (YYYY-MM-DD, <who>)

<what was clarified and why; the decision above is unchanged.>
-->

---
status: accepted
date: 2026-12-08
decision-makers: owner
category: process
accepted-risk: false
---

# The export log is a tracked file of the maintainers' repo

## Context and Problem Statement

Each export to the public repo records the source commit and the tree hash it produced. A run refuses a public clone holding commits that no logged export produced. The log used to be a per-machine file, so a second machine could not see earlier exports. Where does the log live?

## Decision Drivers

* Every maintainer machine must see the same history of exports.
* The log must stay private: it never enters the public copy.
* Merging old per-machine logs must not duplicate or lose rows.

## Considered Options

* A tracked file `export/exports.log` in the maintainers' repo, committed after each export
* The per-machine file only
* A log kept in the public repo

## Decision Outcome

Chosen option: "a tracked file in the maintainers' repo", because the repo already travels between machines and is private.

The file is `export/exports.log`. `scripts/public-release` commits it alone after the stage step and refuses a run while it has uncommitted changes. Rows of the old per-machine log are merged in idempotently, each well-formed row once by whole-row equality, and the old file is never written. `export-stage` does the merge, also through `export-stage --merge-old-log`, which `public-release` calls in a real run. A dry run does not write the repo log. The allow-list cannot select the log.

### Consequences

* Good, because the log is one history on every machine.
* Good, because a repeated merge changes nothing.
* Bad, because a failed later step leaves the log commit in place; it records an export that happened.

### Confirmation

The export builder tests (`scripts/test/export-stage-test.sh`) and the release run tests (`scripts/test/public-release-test.sh`) cover the merge, the dry run and the refusal of a dirty log.

## Pros and Cons of the Options

### Tracked file in the private repo

* Good, because shared and private.
* Bad, because a commit per export.

### Per-machine file

* Good, because no commit.
* Bad, because machines disagree about what was exported.

### Log in the public repo

* Good, because visible to all.
* Bad, because it exposes private source commits.

## More Information

Revisit if: exports move to a pipeline that has no maintainer machine.
Answers: where the export history is kept.
Sources: `core/process/public-release.md` section 4; owner ruling, 2026-12-08.

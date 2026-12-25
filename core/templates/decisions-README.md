> **Status (2026-12-09):** current — docs format 1, template for `docs/decisions/README.md`. In the copy, delete this line; the next line becomes the status line.

> **Status (YYYY-MM-DD):** current — the decision log index (MADR, https://adr.github.io/madr/).

# Decisions

One record per decision, `NNNN-<slug>.md`, from [adr-template.md](adr-template.md) (in the project: the copy of the template, listed in `docs/README.md`). Numbers are unique, monotonic and never reused; gaps are allowed, and a withdrawn record stays with `status: rejected`. A number is final when it lands on the main branch. A changed decision gets a new record and the old one stays with `status: superseded by ADR-NNNN`, or `accepted; partly superseded by ADR-NNNN (<what>)` when only part of it changed; a clarification that keeps the decision is an `## Amendment (<date>, <who>)` section in the record. Reviewers read this index before reporting a finding: a finding that contradicts a record is not a finding unless it gives a "revisit if" reason.

| ADR | Title | Category | Status | Date | Revisit if (optional) | Answers (optional) |
|---|---|---|---|---|---|---|
| ADR-NNNN | <short title> | <category from the legend> | <proposed \| accepted \| …> | <YYYY-MM-DD> | <condition that reopens it> | <the finding or question it settles> |

The two optional columns may be dropped; the rows may be grouped under one heading per category.

**Category legend** (every category a record uses is listed here; extend as needed): `architecture`, `security`, `testing`, `process`, `data`, `ops`, `quality`.

Accepted risks (`accepted-risk: true`) are also listed in the architecture map, chapter 11.

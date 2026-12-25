> **Status (2026-12-09):** current — docs format 1, template. In the copy, delete this line (the next line becomes the status line) and every row and line marked "(add when created)" whose document does not exist yet; add the row back with the document. The links resolve only in the copy (they point at the project's documents).

> **Status (YYYY-MM-DD):** current — the docs index, docs format 1. Playbook commit: <sha of agent-buenzli adopted>.

# Documentation

Every current document is listed here with its Diátaxis type
(https://diataxis.fr/). Read the current ones; history is for archaeology.

## Current

| Document | Type | Audience | Covers |
|---|---|---|---|
| [roadmap.md](roadmap.md) (add when created) | record | everyone | the forward plan, one status line per item |
| [product/decisions.md](product/decisions.md) | record | everyone, UI reviewers first | binding product decisions |
| [product/ideas.md](product/ideas.md) | record | owner, brainstorms | long-term ideas not yet placed |
| [decisions/README.md](decisions/README.md) | record | everyone, reviewers first | decision log (MADR) |
| [decisions/adr-template.md](decisions/adr-template.md) | reference | everyone writing a record | the decision record template (MADR plus project fields) |
| [architecture/README.md](architecture/README.md) | explanation | developers, agents | lean arc42 map |
| [conventions.md](conventions.md) (add when created) | reference | developers, agents | binding code rules, each linking its ADR |
| [testing.md](testing.md) (add when created) | reference | developers, agents | test strategy and commands |
| [test-suite-health.md](test-suite-health.md) (add when created) | record | gates | flake register |
| specs/, plans/ (or superpowers/specs/, superpowers/plans/) | record | | one per feature, a spec is one file; see each status line |

Type is one value per row: a Diátaxis type (tutorial, how-to, reference, explanation) or `record` for logs, roadmap, ideas, specs, plans and registers. Mixed types are not allowed; pick the main one.

## History

[history/README.md](history/README.md) (add when created): moved files (old path → new path),
finished roadmap status, old checkpoints.

## Upkeep

- Every document starts with `> **Status (YYYY-MM-DD):** current — <one line>` or `> **Status (YYYY-MM-DD):** history — <one line>`; the date is the day the text was last checked true (optional anchor: `(YYYY-MM-DD, <release or sha>)`). Decision records `decisions/NNNN-*.md` are exempt: their front matter carries the status.
- Adding, moving or retiring a current document updates this index in the same change.
- The last task of every plan updates the docs it touched.
- A guard test checks status lines, this index and every cited path and id.

> **Status (2026-12-09):** current — the docs index, docs format 1. Playbook commit: this repository.

# Documentation

Every current document is listed here with its Diátaxis type
(https://diataxis.fr/). Read the current ones; history is for archaeology.

## Current

| Document | Type | Audience | Covers |
|---|---|---|---|
| [roadmap.md](roadmap.md) | record | everyone | the forward plan, one status line per item |
| [product/decisions.md](product/decisions.md) | record | everyone | binding product decisions |
| [decisions/README.md](decisions/README.md) | record | everyone, reviewers first | decision log (MADR) |
| [decisions/adr-template.md](decisions/adr-template.md) | reference | everyone writing a record | the decision record template (MADR plus project fields) |

Type is one value per row: a Diátaxis type (tutorial, how-to, reference, explanation) or `record` for logs, the roadmap and registers.

## Upkeep

- Every document starts with `> **Status (YYYY-MM-DD):** current | history — <one line>`. Decision records and their template carry the status in their front matter instead.
- Adding, moving or retiring a current document updates this index in the same change.
- The last task of every plan updates the docs it touched.
- The guard is `buenzli docs check --root .` (a suite of `scripts/check` and a step of CI): status lines, this index, the decision index and its legend, the decision numbers and every cited `ADR-NNNN` and `D<n>`.

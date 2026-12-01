> **Status (2026-11-29):** current — draft v0.1, template. In the copy, delete this line (the next line becomes the status line) and every row marked "(add when created)" whose document does not exist yet; add the row back with the document. The links resolve only in the copy (they point at the project's documents).

> **Status (YYYY-MM-DD):** current — the docs index. Playbook commit: <sha of agent-buenzli adopted>.

# Documentation

Every current document is listed here with its Diátaxis type
(https://diataxis.fr/). Read the current ones; history is for archaeology.

## Current

| Document | Type | Audience | Covers |
|---|---|---|---|
| [roadmap.md](roadmap.md) (add when created) | reference | everyone | the forward plan, one status line per item |
| [product/decisions.md](product/decisions.md) | reference | everyone, UI reviewers first | binding product decisions |
| [product/ideas.md](product/ideas.md) | reference | owner, brainstorms | long-term ideas not yet placed |
| [decisions/README.md](decisions/README.md) | reference | everyone, reviewers first | decision log (MADR) |
| [architecture/README.md](architecture/README.md) | explanation | developers, agents | lean arc42 map |
| [conventions.md](conventions.md) (add when created) | reference | developers, agents | binding code rules, each linking its ADR |
| [testing.md](testing.md) (add when created) | how-to + reference | developers, agents | test strategy and commands |
| [test-suite-health.md](test-suite-health.md) (add when created) | reference | gates | flake register |
| specs/, plans/ | mixed | | one per feature; see each status line |

## History

[history/README.md](history/README.md) (add when created): moved files (old path → new path),
finished roadmap status, old checkpoints.

## Upkeep

- Every document starts with `> **Status (YYYY-MM-DD):** current | history — <one line>`.
- Adding, moving or retiring a current document updates this index in the same change.
- The last task of every plan updates the docs it touched.
- A guard test checks status lines, this index and every cited path and id.

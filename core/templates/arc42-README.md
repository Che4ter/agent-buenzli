> **Status (2026-12-09):** current — docs format 1, template (arc42 template 9.1.3 EN). In the copy, delete this line; the next line becomes the status line. The links resolve only in the copy (they point at the project's documents).

> **Status (YYYY-MM-DD):** current — lean arc42 map (https://arc42.org/overview). Handwritten only where the code cannot say it.

# Architecture

| arc42 chapter | Home | Form |
|---|---|---|
| 1 Introduction and goals | [overview.md](overview.md) | handwritten, short |
| 2 Architecture constraints | [overview.md](overview.md) | handwritten, short |
| 3 Context and scope | [overview.md](overview.md) | handwritten: external systems and users |
| 4 Solution strategy | [strategy.md](strategy.md) | one page; each choice links its ADR |
| 5 Building block view | [building-blocks.md](building-blocks.md) | generated where a generator exists, else a short handwritten page |
| 6 Runtime view | [runtime.md](runtime.md) | generated where a generator exists, else a short handwritten page |
| 7 Deployment view | link to the operations doc | no copy |
| 8 Crosscutting concepts | link to `../conventions.md`, `../testing.md`, the ADRs | no copy |
| 9 Architecture decisions | [../decisions/README.md](../decisions/README.md) | the decision log |
| 10 Quality requirements | [quality-goals.md](quality-goals.md) | each goal names the check or test that enforces it |
| 11 Risks and technical debt | [risks.md](risks.md) | index of ADRs with `accepted-risk: true` plus known debt |
| 12 Glossary | [glossary.md](glossary.md) | the only glossary |

Every handwritten page is short and carries a dated status line. The docs
task of each plan names the chapters it touched. A generated page (chapters 5 and 6 are generated where a generator exists, else a short handwritten page) says which
command regenerates it, and a test fails when it is stale.

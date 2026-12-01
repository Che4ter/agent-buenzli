> **Status (2026-11-29):** current — draft v0.1, the documentation approach; migrated once on a large web app.

# Documentation and decisions

Decisions spread over a roadmap, specs, plans and chat memory are not found:
reviewers re-report settled points and agents re-litigate them. Goal: **one
place per kind of decision, an index that says what is current, and a process
that keeps both current.**

## 1. Basis: published practice

| Source | What we take |
|---|---|
| **MADR 4.0.0** (https://adr.github.io/madr/) and the ADR practice (https://adr.github.io/) | record format, `docs/decisions/NNNN-title-with-dashes.md`; an ADR "captures a single AD and its rationale"; the collection is the decision log |
| **Michael Nygard, "Documenting Architecture Decisions"** (https://www.cognitect.com/blog/2011/11/15/documenting-architecture-decisions) | one record per significant decision; numbered sequentially and monotonically, never reused; a reversed decision is kept and marked superseded; one or two pages |
| **arc42** (https://arc42.org/overview) | the 12-chapter map; chapter 9 is the decision log, chapter 11 holds accepted risks |
| **Diátaxis** (https://diataxis.fr/) | every current document is a tutorial, how-to, reference or explanation; the index names the type |

## 2. Layout

| Path | Contents | Status |
|---|---|---|
| `docs/README.md` | index: every current document, its Diátaxis type, audience, scope; where history lives; the playbook commit | current |
| `docs/roadmap.md` | the forward plan: phases, numbered items, one status line each, links | current, short (≤~400 lines) |
| `docs/product/ideas.md` | the owner's long-term ideas, not yet placed | current, grows |
| `docs/product/decisions.md` | product decision log: screens, wording, defaults, permissions | current |
| `docs/decisions/README.md` + `NNNN-*.md` | decision log (MADR): architecture, security, testing, process, data | current |
| `docs/architecture/` | lean arc42 (§6) | current |
| `docs/conventions.md`, `docs/testing.md`, … | binding rules; each rule with a reason links its ADR | current |
| `docs/test-suite-health.md` | the flake register | current |
| `docs/specs/`, `docs/plans/` | one per feature; status line each | mixed |
| `docs/history/README.md` | what moved where (old path → new path) | history |
| `docs/history/roadmap-log.md` | finished status lines, dated checkpoints | history |

**Status line** at the top of every document:
`> **Status (YYYY-MM-DD):** current | history — <one line>`. A spec or plan in
history says `shipped in <sha>` or `superseded by <path>`.

## 3. Decision log (MADR 4.0.0)

Template: [templates/adr-template.md](../templates/adr-template.md).

| Field | Values |
|---|---|
| `status` | `proposed` \| `accepted` \| `rejected` \| `deprecated` \| `superseded by ADR-NNNN` |
| `date` | last update |
| `decision-makers` | the owner (and others) |
| `consulted`, `informed` | optional (MADR) |
| `category` (project field) | `architecture` \| `security` \| `testing` \| `process` \| `data` |
| `accepted-risk` (project field) | `true` for an accepted risk (arc42 chapter 11) |
| `carried-over` (project field, migration only) | date; plus `bulk-unchecked: true` where accepted in bulk |

- Sections: Context and Problem Statement, Considered Options, Decision
  Outcome (with Consequences and Confirmation: the check, test, or
  "review-only"), More Information (revisit if, sources).
- **Numbering**: monotonic, never reused, cited as `ADR-NNNN`.
- **Superseding** (Nygard): a changed decision gets a new record; the old one
  stays with `status: superseded by ADR-NNNN`.
- `docs/decisions/README.md` is the index ([template](../templates/decisions-README.md)):
  one table of number, title, category, status, date.

## 4. Product decision log

`docs/product/decisions.md` ([template](../templates/product-decisions.md)):
entries `D<n> — <title> (<date>, source)` plus 1–3 lines, grouped by area,
appended with the next number; superseded entries stay with "superseded by
D<m>". Mark how the owner decided: **considered** (one by one, binding) or
**weak** (bulk "all as recommended", revisitable).

**What goes where**

| Kind | Home |
|---|---|
| structure, mechanism, security posture, test or agent process, with a reason and a cost | ADR |
| visible product behaviour | product log |
| a rule a code change must follow | conventions/testing, linking its ADR |
| a mixed decision | one primary record (visible behaviour → product log; mechanism → ADR naming the product entry); the other place gets a one-line pointer |
| an idea not yet placed | `ideas.md` |

## 5. Roadmap, ideas, history

- `roadmap.md`: forward plan only, short enough to read whole. Each item one
  status line: what shipped (commit), what is open.
- `ideas.md`: everything not shipped, not closed, not rejected. When in doubt,
  an item is an idea, never history.
- `history/`: shipped and closed status text, old checkpoints, moved files.

## 6. Lean arc42

Handwritten only where code cannot say it; anything that describes code is
generated and test-checked. Map: [templates/arc42-README.md](../templates/arc42-README.md).

| Chapter | Form |
|---|---|
| 1 Introduction and goals, 2 Constraints, 3 Context and scope | handwritten, short (`overview.md`) |
| 4 Solution strategy | one page, each choice links its ADR |
| 5 Building blocks, 6 Runtime view | **generated** from the code (supervision tree, modules/packages, DI graph), test-checked |
| 7 Deployment | link to the operations doc |
| 8 Crosscutting concepts | link to conventions, testing, ADRs |
| 9 Architectural decisions | `docs/decisions/` |
| 10 Quality requirements | each goal names the check or test that enforces it |
| 11 Risks and technical debt | index of ADRs with `accepted-risk: true` plus known debt |
| 12 Glossary | the only glossary |

## 7. Process rules

1. **Reviewers read the decision index (and the product log for UI findings)
   before reporting.** A finding that contradicts a record is not a finding
   unless it gives a "revisit if" reason. Review briefs name the files.
2. **The last task of every plan updates the docs**: new records, roadmap
   status line, ideas, status lines of plan and spec. The final review checks it.
3. **New owner rulings go straight into a record** (proposed or accepted), never
   only into a plan file or chat memory.
4. `docs/README.md` changes whenever a current document is added, moved or retired.
5. Rule text lives once (conventions/testing); the reason lives once (the ADR);
   a check's documentation names both. One link direction, no copies.

## 8. Guard tests

A docs claim needs a mechanical check. Assert:

- [ ] every file under `docs/` (except history) starts with a status line;
- [ ] every current document is listed in `docs/README.md`, and every listed path exists;
- [ ] ADR files are named `NNNN-*.md`, numbers unique and gapless, front matter has `status` and `date`;
- [ ] `superseded by ADR-NNNN` points to an existing record;
- [ ] the ADR index lists every record with its current status;
- [ ] every `ADR-NNNN` and `D<n>` cited anywhere in code, tests or docs exists;
- [ ] every doc path cited in code, scripts and docs exists (moved paths are caught);
- [ ] product log numbers are unique and increasing.

ExUnit sketch:

```elixir
defmodule MyApp.DocsGuardTest do
  use ExUnit.Case, async: true

  test "every doc starts with a status line" do
    for path <- Path.wildcard("docs/**/*.md"), not String.starts_with?(path, "docs/history/") do
      assert File.read!(path) =~ ~r/\A> \*\*Status \(\d{4}-\d{2}-\d{2}\):\*\* (current|history)/,
             "#{path} has no status line"
    end
  end

  test "ADR numbers are unique and gapless" do
    nums =
      Path.wildcard("docs/decisions/[0-9][0-9][0-9][0-9]-*.md")
      |> Enum.map(&(&1 |> Path.basename() |> String.slice(0, 4) |> String.to_integer()))
      |> Enum.sort()

    assert nums == Enum.to_list(1..length(nums))
  end

  test "every cited ADR exists" do
    existing = for p <- Path.wildcard("docs/decisions/[0-9]*.md"), into: MapSet.new(), do: String.slice(Path.basename(p), 0, 4)

    for path <- Path.wildcard("{lib,test,docs}/**/*.{ex,exs,md}"),
        [_, n] <- Regex.scan(~r/ADR-(\d{4})/, File.read!(path)) do
      assert n in existing, "#{path} cites missing ADR-#{n}"
    end
  end
end
```

JUnit 5 / Gradle sketch (Kotlin, in a JVM test module; `test { workingDir = rootDir }` in Gradle):

```kotlin
import java.io.File
import kotlin.test.assertEquals
import kotlin.test.assertTrue
import org.junit.jupiter.api.Test

class DocsGuardTest {
    private val docs = File("docs")
    private val status = Regex("""\A> \*\*Status \(\d{4}-\d{2}-\d{2}\):\*\* (current|history)""")

    @Test fun everyDocHasAStatusLine() {
        docs.walk().filter { it.extension == "md" && !it.path.contains("/history/") }.forEach {
            assertTrue(status.containsMatchIn(it.readText()), "${it.path} has no status line")
        }
    }

    @Test fun adrNumbersAreGapless() {
        val nums = File(docs, "decisions").listFiles { f -> f.name.matches(Regex("""\d{4}-.*\.md""")) }!!
            .map { it.name.take(4).toInt() }.sorted()
        assertEquals((1..nums.size).toList(), nums)
    }
}
```

## 9. Migrating an existing project

1. **Inventory** the sources: roadmap, specs (decision tables, mockup-change
   tables), plan files, rule files with reasons, the owner's recorded rulings.
2. **Mapping table** (tracked beside the plan): every section and bullet of the
   old roadmap gets an id and exactly one destination (roadmap, ideas, ADR,
   product entry, history).
3. **Coverage test**: a script checks the table, not the text: every old id has
   one destination, and that destination exists.
4. **Conflict kinds**:

   | Kind | Resolution |
   |---|---|
   | text vs code | the code is the truth when it matches the decision; a contradiction that looks like a bug goes to the owner list |
   | text vs text | the latest dated ruling wins; the older one is superseded |
   | decision vs decision or rule | owner list, one sitting, each with a recommendation; records stay `proposed` meanwhile |

5. **Carry-over without re-sign-off**: records cite their source and carry
   `carried-over: <date>`; bulk-accepted ones also `bulk-unchecked: true`.
   Sources outside git are written into the record itself.
6. **Ideas over history**: anything not shipped, closed or rejected goes to
   `ideas.md`; unclassifiable bullets too, tagged for the owner. The owner reads
   `ideas.md` before the merge.
7. **Moved paths**: `docs/history/README.md` lists old → new; every reference is
   updated in the same change; a grep proves none is left.
8. **Owner sample check**: before the merge the owner reads a random sample of
   ~20 records against their sources and confirms or corrects them. The
   coverage test proves placement, not correctness.

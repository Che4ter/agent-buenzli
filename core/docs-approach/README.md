> **Status (2026-12-22):** current — docs format 1 and spec format 1 (section 10), the documentation approach; migrated once on a large web app.

# Documentation and decisions

Decisions spread over a roadmap, specs, plans and chat memory are not found:
reviewers re-report settled points and agents re-litigate them. Goal: **one
place per kind of decision, an index that says what is current, and a process
that keeps both current.**

## 1. Basis: published practice

Sources read 2026-12-09; a later change in a source is a reason to check this
table, not to follow it silently.

| Source (version, read 2026-12-09) | What we take |
|---|---|
| **MADR 4.0.0** of 2024-09-17, the latest release (https://adr.github.io/madr/), and the ADR practice (https://adr.github.io/) | record format, `docs/decisions/NNNN-title-with-dashes.md`; an ADR "captures a single AD and its rationale"; the collection is the decision log |
| **Michael Nygard, "Documenting Architecture Decisions"** (https://www.cognitect.com/blog/2011/11/15/documenting-architecture-decisions) | one record per significant decision; numbered sequentially and monotonically, never reused; a reversed decision is kept and marked superseded; one or two pages |
| **arc42**, template 9.1.3 EN of 2026-11-28 (https://arc42.org/overview) | the 12-chapter map; chapter 9 is the decision log, chapter 11 holds accepted risks |
| **Diátaxis**, unversioned (https://diataxis.fr/) | every current document is a tutorial, how-to, reference or explanation (or `record` for logs, specs and registers); the index names the type |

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
| `docs/specs/`, `docs/plans/` (or `docs/superpowers/specs/`, `docs/superpowers/plans/`) | one per feature; status line each; a spec is one file | record |
| `docs/history/README.md` | what moved where (old path → new path) | history |
| `docs/history/roadmap-log.md` | finished status lines, dated checkpoints | history |

An index lists a document by a Markdown link; a backticked path does not count (`buenzli docs check` reports it as `index_missing`). The decision index's legend names every record category.

**Status line** on the first line of every document (the exemptions are below):

```text
> **Status (YYYY-MM-DD):** current — <one line>
> **Status (YYYY-MM-DD):** history — <one line>
```

- The date means "last checked true": the day someone confirmed the text still
  holds, not the day of the last edit. An optional anchor names what the text
  was checked against: `> **Status (YYYY-MM-DD, <release or sha>):** current — <one line>`.
- **Decision records are exempt**: `docs/decisions/NNNN-*.md` start with MADR
  front matter (`---`), which carries `status` and `date`; they have no status
  line.
- **The root `README.md` is exempt**, like decision records: it greets a
  visitor, and `buenzli docs check` reads only `docs/`.
- **Specs and plans** say where they are in their life inside the same line
  (spec format 1, `core/rules/core-spec.md`):

  ```text
  > **Status (YYYY-MM-DD):** current — draft | in review | approved (<who>, <date>) | building in <plan path>
  > **Status (YYYY-MM-DD):** history — shipped in <sha> | superseded by <path>
  ```

  The spec review verdict stays a separate second line under it,
  `Spec review: <verdict> (<date>, <findings file>)` (`core/process/spec-review.md`).
- **Spec and plan folders**: `docs/specs/`, `docs/plans/`,
  `docs/superpowers/specs/` and `docs/superpowers/plans/` are equivalent
  (the last two are the superpowers default; moving them only breaks links).
  A spec is one file: a spec split into a folder (`specs/<topic>/*.md`) is not
  seen by the spec rules and their checker. The files of such a folder do not
  match the `[spec]` globs, so they are docs like any other and need a status
  line (`buenzli docs check` reports a missing one as `status_line`); the folder
  itself stays on the owner list for the spec format.
  `buenzli docs inventory` puts such a folder on the owner list when a spec the
  `[spec]` globs match sits in the folder above it, or a `spec.md` there would
  match; a folder whose only specs are split, under a glob `spec.md` does not
  match (such as `docs/design/*-spec.md`), is not seen.

## 3. Decision log (MADR 4.0.0)

Template: [templates/adr-template.md](../templates/adr-template.md).

| Field | Values |
|---|---|
| `status` | `proposed` \| `accepted` \| `rejected` \| `deprecated` \| `superseded by ADR-NNNN` \| `accepted; partly superseded by ADR-NNNN (<what>)` |
| `date` | when the decision was last updated (MADR), an amendment included |
| `decision-makers` | the owner (and others) |
| `consulted`, `informed` | optional (MADR) |
| `category` (project field) | open list; default set `architecture`, `security`, `testing`, `process`, `data`, `ops`, `quality`; every category used is listed in the index legend |
| `accepted-risk` (project field) | `true` for an accepted risk (arc42 chapter 11) |
| `carried-over` (project field, migration only) | date; plus `bulk-unchecked: true` where accepted in bulk |

- Sections: Context and Problem Statement, Considered Options, Decision
  Outcome (with Consequences and Confirmation: the check, test, or
  "review-only"), More Information (revisit if, sources).
- **Numbering**: unique, monotonic, never reused, cited as `ADR-NNNN`. Gaps
  are allowed (Nygard: "numbered sequentially and monotonically", "Numbers
  will not be reused"; not gapless). A withdrawn or rejected record stays with
  `status: rejected`, never deleted. A number is final when it lands on the
  main branch: a branch renumbers only its own unmerged records, never a
  merged one, and never to close a gap.
- **Superseding** (Nygard): a changed decision gets a new record; the old one
  stays with `status: superseded by ADR-NNNN`.
- **Partial supersession**: when a new record replaces part of an old one, the
  old record says `status: accepted; partly superseded by ADR-NNNN (<what>)`
  and keeps the rest of its decision.
- **Amendments**: a clarification that keeps the decision (a wording fix, a
  link, a detail the decision already implied) goes into a section
  `## Amendment (<YYYY-MM-DD>, <who>)` at the end of the record, and `date`
  is updated. A change of the decision is a new record, never an amendment.
- `docs/decisions/README.md` is the index ([template](../templates/decisions-README.md)):
  one table of number, title, category, status, date; optional columns
  `Revisit if` and `Answers` (§7); the rows may be grouped by category.

**Status map.** A project with its own status words maps them to the MADR set;
the record keeps its meaning, and a word that does not map goes to the owner:

| Own status | MADR status |
|---|---|
| `decided` | `accepted` |
| `by-design` | `accepted`, plus a `category` |
| `accepted-risk` | `accepted`, plus `accepted-risk: true` |
| `deferred` | `proposed`, plus a "Revisit if" trigger under More Information |
| `withdrawn` | `rejected` |
| anything else | owner list; the record stays `proposed` until the owner decides |

## 4. Product decision log

`docs/product/decisions.md` ([template](../templates/product-decisions.md)):
entries `### D<n> — <title> (<date>, source)` plus 1–3 lines, grouped by
area, appended with the next number; the list form `- **D<n>.** <text>` is
equivalent. Superseded entries stay with "superseded by D<m>". The weight is
optional per entry: an entry is **considered** (one by one, binding) unless
it, or the batch it belongs to, is marked **weak** (bulk "all as
recommended", revisitable).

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
| 5 Building blocks (`building-blocks.md`), 6 Runtime view (`runtime.md`) | generated where a generator exists (supervision tree, modules/packages, DI graph; test-checked), else a short handwritten page |
| 7 Deployment | link to the operations doc |
| 8 Crosscutting concepts | link to conventions, testing, ADRs |
| 9 Architecture decisions | `docs/decisions/` |
| 10 Quality requirements | each goal names the check or test that enforces it |
| 11 Risks and technical debt | index of ADRs with `accepted-risk: true` plus known debt |
| 12 Glossary | the only glossary |

Chapter 9 uses the template's spelling, "Architecture decisions"; the arc42 site also writes "Architectural decisions" (the same chapter).

## 7. Process rules

1. **Reviewers read the decision index (and the product log for UI findings)
   before reporting.** A finding that contradicts a record is not a finding
   unless it gives a "revisit if" reason. Review briefs name the files. The
   index may carry the optional columns `Revisit if` and `Answers` (and group
   its rows by category) so a reviewer decides without opening each record.
2. **The last task of every plan updates the docs**: new records, roadmap
   status line, ideas, status lines of plan and spec. The final review checks it.
3. **New owner rulings go straight into a record** (proposed or accepted), never
   only into a plan file or chat memory.
4. The index Type column holds one value per row: `tutorial`, `how-to`, `reference`, `explanation`, or `record` (logs, roadmap, ideas, specs, plans, registers). Mixed types are not allowed.
5. `docs/README.md` changes whenever a current document is added, moved or retired.
6. Rule text lives once (conventions/testing); the reason lives once (the ADR);
   a check's documentation names both. One link direction, no copies.

## 8. Guard tests

A docs claim needs a mechanical check. **The guard is `buenzli docs check
[--root DIR]`** (read-only, any language): wire it into the project's tests
or CI the way `buenzli spec-check` is wired. It prints one line per finding,
`<path>:<line>: <rule>: <message>` (line 0: the whole file), and exits 0
clean, 1 with findings, 2 on a usage error, an unreadable root or any error
reading the root `buenzli.toml`. Specs and plans (the files the `[spec]`
globs of `buenzli.toml` match, as `buenzli spec-check` matches them; by
default the files directly in a `specs` or `plans` folder under `docs/`) are
held to the status line only when the root `buenzli.toml` records
`[spec] choice = "playbook"`: the spec format is its own choice; an invalid
answer there is exit 2 naming the key. It checks
the docs tree (`docs/`): the first seven items below, citations only inside
`docs/` and outside code spans and fenced blocks (`D<n>` only when
`docs/product/decisions.md` exists, and only in a citation context: after the
line start, a space or tab, `(`, `[` or `,`, before the line end, a space or
tab or `.,;:)]` with no letter or digit after it), every
category against the paragraph of `docs/decisions/README.md` that names the
legend, and each index row's Status cell (the column headed `Status`; a
table without one: the row) against the first word of the record's status (a
record's row is the first table row whose first cell links the record or holds its
`ADR-NNNN`, bold or code markup allowed; without one, the first index item (a
table row or a list item: `- `, `* ` or `<n>. `; never prose) that
links or names it anywhere, so a superseded row citing its successor in its
status cell is never taken for the successor's row). A
file it cannot read (over 1 MiB, not valid UTF-8) is a finding; a symlink is
never followed and gets a note on stderr, not a finding. A copy of the record template in `docs/decisions/` (a name with
`template`) is not checked. Doc paths cited in code and the product log's
order stay with the in-suite sketches below, which remain optional forms of
the same checklist. `buenzli docs template --list` and `buenzli docs template
<name>` print the templates of `core/templates/` from the binary.

Assert:

- [ ] every file under `docs/` (except history, and except the decision records
      `docs/decisions/NNNN-*.md`, whose front matter carries the status) starts
      with a status line;
- [ ] every current document is listed in `docs/README.md`, and every listed path exists;
- [ ] ADR files are named `NNNN-*.md`, numbers unique (gaps allowed), front matter has `status` and `date`;
- [ ] `superseded by ADR-NNNN` and `partly superseded by ADR-NNNN` point to an existing record;
- [ ] every `category` is listed in the index legend;
- [ ] the ADR index lists every record with its current status;
- [ ] every `ADR-NNNN` and `D<n>` cited anywhere in code, tests or docs exists;
- [ ] every doc path cited in code, scripts and docs exists (moved paths are caught);
- [ ] product log numbers are unique and increasing.

ExUnit sketch (optional, in-suite):

```elixir
defmodule MyApp.DocsGuardTest do
  use ExUnit.Case, async: true

  @adrs Path.wildcard("docs/decisions/[0-9][0-9][0-9][0-9]-*.md")

  test "every doc starts with a status line" do
    for path <- Path.wildcard("docs/**/*.md"),
        not String.starts_with?(path, "docs/history/"),
        path not in @adrs do
      assert File.read!(path) =~ ~r/\A> \*\*Status \(\d{4}-\d{2}-\d{2}(, [^)]+)?\):\*\* (current|history) — /,
             "#{path} has no status line"
    end
  end

  test "ADR numbers are unique" do
    nums = Enum.map(@adrs, &(&1 |> Path.basename() |> String.slice(0, 4)))
    assert nums -- Enum.uniq(nums) == [], "ADR numbers used twice: #{inspect(nums -- Enum.uniq(nums))}"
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

JUnit 5 / Gradle sketch (optional, in-suite; Kotlin, in a JVM test module; `test { workingDir = rootDir }` in Gradle):

```kotlin
import java.io.File
import kotlin.test.assertEquals
import kotlin.test.assertTrue
import org.junit.jupiter.api.Test

class DocsGuardTest {
    private val docs = File("docs")
    private val status = Regex("""\A> \*\*Status \(\d{4}-\d{2}-\d{2}(, [^)]+)?\):\*\* (current|history) — """)
    private val adr = Regex("""\d{4}-.*\.md""")
    private val adrPath = Regex("""docs/decisions/\d{4}-.*\.md""")
    private fun isAdr(f: File) = f.invariantSeparatorsPath.matches(adrPath)

    @Test fun everyDocHasAStatusLine() {
        docs.walk().filter { it.extension == "md" && !it.path.contains("/history/") && !isAdr(it) }.forEach {
            assertTrue(status.containsMatchIn(it.readText()), "${it.path} has no status line")
        }
    }

    @Test fun adrNumbersAreUnique() {
        val nums = File(docs, "decisions").listFiles { f -> f.name.matches(adr) }!!.map { it.name.take(4) }
        assertEquals(nums.distinct().size, nums.size, "ADR numbers used twice: ${nums.groupingBy { it }.eachCount().filterValues { it > 1 }.keys}")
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

## 10. Format version

The format has a version, so a project that keeps its own style, or migrated
earlier, can tell whether a later format brings something new. A later change
that a migrated project would gain from raises the number; wording fixes do
not. The templates name the version in their status lines.

**Docs format 1** (2026-12-09), the first numbered version. Changes against
the unnumbered draft:

1. The decision records `docs/decisions/NNNN-*.md` are exempt from the status
   line (§2, §8, both sketches).
2. ADR numbers are unique and never reused; gaps are allowed; a withdrawn
   record stays `rejected`; a number is final on the main branch (§3).
3. Specs and plans carry their life in the status line (draft, in review,
   approved, building, shipped, superseded); `Spec review:` is the second line
   (§2; spec format 1 in `core/rules/core-spec.md`).
4. Partial supersession (`accepted; partly superseded by ADR-NNNN (<what>)`)
   and `## Amendment (<date>, <who>)` sections (§3).
5. `category` is an open list with the default set plus `ops` and `quality` (§3).
6. A written status map for own status words (§3).
7. Optional index columns `Revisit if` and `Answers`, grouping by category (§3, §7).
8. The product log accepts the list form `- **D<n>.**`; the weight is optional
   per entry (§4).
9. The status-line date means "last checked true", with an optional anchor (§2).
10. `docs/superpowers/specs/` and `docs/superpowers/plans/` are accepted; a spec is one file (§2).
11. Source versions and the date they were read (§1).

**Spec format 1** (2026-12-09): the SPEC rules of `core/rules/core-spec.md`
(the flow section or the not-applicable line, the plan's `Flow:` lines; without
a UI the "Structure and boundaries" section or its line, SPEC-10) plus
the spec status line of §2 on the first line and the `Spec review:` line
under it.

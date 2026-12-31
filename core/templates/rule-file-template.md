---
paths:
  - "<glob for every code path of the layer>"
  - "<glob for the layer's tests, when its rules apply there too>"
---
<!-- stacks/<stack>/rules/<file>.md (or core/rules/core-<file>.md) · loads on <layer in words> · Paths use `my_app` as a placeholder; rewrite it to the app name when copying. -->

<!-- Status (2026-11-30): current — draft v0.1, template for a stack rule file. Delete this comment in the copy. The first comment above is the header comment: the file's repo path, when it loads, and placeholder notes. It is not rule text. -->

# <Layer name>

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## <Topic>

- **<PREFIX>-01** One checkable sentence that says what to do (or never do), with the API names. *prevents* the defect it stops, in a few words. *(check: <CheckName>)*
- **<PREFIX>-02** `(policy)` A rule that rests on a project decision. *(planned check: <CheckName>)*
- **<PREFIX>-03** A rule a test enforces. *(test: <what the test asserts>)*
- **<PREFIX>-04** A rule only a reviewer can judge. *(review: <the question the reviewer asks>)*

<!--
Rule-line grammar (one line per rule):

- `**<PREFIX>-<NN>**`: the id. Prefix registered for the stack in `core/id-prefixes.txt`;
  two or three digits, gap-free per prefix for new stacks. Ids are permanent: never
  renumbered, re-prefixed or reused; a retired rule stays as one line,
  `- **<ID>** Retired: <reason>; see <ID>.`, where its text was. To split a
  rule, keep the id on one part and give the other part the next free id.
  Next free id: scripts/next-rule-id <PREFIX>
- `(policy)` right after the id when the rule is a project decision, not an official doc.
- `*prevents*` (optional): the defect the rule stops.
- One enforcement annotation at the end (optional for a review-only rule, whose
  `*(review: question)*` may be left out):
  - `*(check: X)*`: a check that exists in the stack's checks (or the linter's built-in);
  - `*(planned check: X)*`: a check that does not exist yet; the rule is review-only until it lands;
  - `*(test: ...)*`: a test pattern the project keeps;
  - `*(review: question)*`: no mechanical check; the reviewer asks the question.
- `*(replaces <ID>)*` (`*(replaces <ID>, <ID>)*` for several; only in a project's own rule file or
  house overlay, never in the playbook): the playbook rules that this own rule replaces. The line
  has an id with a prefix of the project's own and says why it differs. The generated files
  then say at the replaced rule which one counts, and `buenzli refresh` names the line when one of
  those rules changes, is retired or is gone. The replaced rule's check stays on.
- One checkable sentence per id; a second clause that can fail on its own gets its own id.
- Order within a file is by topic, not by number; ids need not ascend, so a script
  must not assume ascending order.
- Rules a compiler or linter already enforces get one short clause, or none.

Frontmatter: `paths:` globs cover every path of the layer, code and tests; only a digest
file has no `paths:` (always loaded). Output names: see the root CLAUDE.md contracts.

An opt-in module (`stacks/<stack>/modules/<name>.md`) has the same shape plus a
**Use when:** paragraph right below the title, saying when a project takes it.
-->

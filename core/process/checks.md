> **Status (2026-12-25):** current — draft v0.1, from tightening ~30 custom checks measured on two codebases.

# Checks

**Prefer a failing check to a sentence.** A rule in prose costs context in
every prompt and is followed sometimes; a check costs nothing until it fires
and is followed always. Each important finding class from a review gets a
check, or a written `review-only: <why>`.

## 1. Precision before enforcement

- Before a check is enforced (fails the build), run it on the **whole codebase** and classify every hit, or a sample of at least 20:
  - **TRUE:** the rule wants the code changed.
  - **MARKER:** a justified exception whose reason is not at the site. What the check guards against is there and accepted on purpose, so a reason is owed.
  - **STATED:** a justified exception whose code already states the reason in a form the rule accepts (a message the rule asks for, such as Rust's `expect("why it holds")`; a comment at the site that names the invariant). The reader checks that the reason is true; a false one is TRUE.
  - **FP:** the code is right and owes no reason: the risk is visibly absent (a guard in the same function), or the finding is taste.
  - **UNCLEAR:** the reader cannot tell.
- **Precision = (TRUE + MARKER) / (TRUE + MARKER + FP), at least 80 % per check,** or fix the trigger first. A justified exception counts as correct for every check and every third-party lint alike. STATED and UNCLEAR are left out and reported as counts next to the number. Never hand the noise to a baseline.
- **Fewer than 3 judged hits without STATED and UNCLEAR is "thin":** the count proves nothing either way. With few hits the check keeps the level of its group and is watched. When most hits are STATED, it is on or off only for a named reason (a real defect it reports, a contract it enforces), and that reason stands next to it in the configuration.
- A setting that changes what the check reports (a threshold, a list of allowed types) is part of the trigger: the number holds only with it, and it ships with the check.
- **Measured on every consuming codebase.** A check shared by several projects
  is measured on each; one measured 36% TRUE overall on its first version, and
  three checks that were precise on one codebase were under 15% TRUE on the next.
- Each removed FP class gets a regression fixture named after the real case it
  came from, next to a true case that must still fire.

Common causes of noise and their fix:

| Cause | Fix |
|---|---|
| matching by name instead of meaning | trigger on shape (argument, binding, body), not on a name |
| ignoring the project's own guard shapes | recognise the guarded and recovery paths |
| one issue per callee | one issue per site, naming every callee |
| two checks for one rule | one rule, one reporter; split the territory |
| rules the compiler or framework already settles | drop them |
| counting text in comments and docstrings | parse, do not grep |
| convention-dependent rules hard-coded | make the pattern configurable |

## 2. Baselines and ratchets

- A new check on an old codebase starts with a **baseline** (the current
  violations, committed) or a **ratchet** (a committed count).
- **Ratchets only fall.** The gate fails when a count rises; when it falls,
  the merge step lowers the committed number. A count rises only through a
  flag of the tool that writes it, for a new or changed check, with the reason
  in the commit, never to get a change merged.
- A baseline entry is a debt item with an owner, not an exemption.
- **A new or sharper check holds for new and touched code.** Old hits go into the
  baseline and stay there until the code is changed for another reason. Only a hit
  that a user can meet is a reason of its own.

## 3. Markers need a reason

- One marker grammar for the whole project, e.g. `<rule>-ok: <reason>` on the
  line, the line above, or the comment block above. The check rejects a marker
  without a reason.
- Grep for existing exemption comments before naming a marker; accept old
  spellings as aliases instead of mass-editing code.
- **Marker review.** A marker's reason names the checkable fact it relies on
  (a markup, a type or a call the reviewer can look up), so a reviewer can
  confirm it. Agents overuse the escape hatch: in fix passes, 30-50% of the
  sites were marked, and about half of those marks were avoidable or
  gave a reason the code contradicts. When more than about 20% of a check's
  sites in a fix pass are marked, an adversarial marker review runs before the
  batch lands: a fresh reviewer tries to fix each marked site and reports the
  ones that were avoidable or whose reason is false.

## 4. Keep a decided structure

When a rebuild gives a fact, a rule or a job one owner, something has to fail when somebody goes around it later. Take the first that is possible:

1. **The wrong way cannot be written or stored:** a type, a private function, a database constraint. It holds only once the old field, setter or function is deleted.
2. **A lint or boundary entry** that fails outside the owner. It sees the calls it names, not a second implementation of the same job.
3. **A test over all cases,** when the rule is "every X does Y". The test reads the X from the code or the database. A list kept by hand misses exactly the new case it is there for.

Where the X come from:

| Source | Example |
|---|---|
| the database catalogue | every foreign key to `users` has a decided `on_delete`; a new table fails until somebody decides |
| the registry the program itself uses | every type in `Registry.all()` renders, saves and has a home for each of its fields |
| the source files | every file that lifts a ban is one of the owners |
| the compiler | a `match` over an enum without a catch-all arm: a new variant does not compile |

The test also fails when it finds no X at all, else a renamed table turns it off without a word. An X that is right as it is goes into a list of exceptions with its reason, and an exception that names no X any more fails.

## 5. Pair every visual acceptance with a code-quality acceptance

"Matches the mockup" measures the look, not the code behind it. Every
acceptance signal that rewards appearance (parity, screenshots, demos) has a
counterpart checked as mechanically: the stack's checks green on the changed
files, the layer's self-review checklist, and no new ratchet count.

## 6. Per plan

- **Drift audit** after the final review: duplicated code over the touched
  files, new public functions with no caller, ratchet counts against the last
  audit, a pattern spreading across files.
- Patterns spread unnoticed between tasks (one invented timer was copied into
  five screens); once found, ban it mechanically.

## 7. Examples per stack

| Stack | Built-in | Custom checks |
|---|---|---|
| Elixir / Phoenix | `mix compile --warnings-as-errors`, Credo (`--strict`), Sobelow, `mix deps.audit`, `mix format --check-formatted`, unused-code check | custom Credo checks, compile-time boundaries (`boundary`), ratchet tests (see the Elixir stack playbook) |
| Android / Kotlin | Android Lint (`lint { warningsAsErrors = true; baseline = file("lint-baseline.xml") }`, https://developer.android.com/studio/write/lint), detekt with a baseline file, ktlint | custom Lint detectors or detekt rules, architecture tests (layer boundaries per https://developer.android.com/topic/architecture), Compose screenshot tests |
| Any | formatters, dependency audits, secret scanners | doc guard tests ([docs-approach](../docs-approach/README.md#8-guard-tests)) |

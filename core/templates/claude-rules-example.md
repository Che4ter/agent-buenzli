---
paths:
  - "src/ui/**"
  - "test/ui/**"
---

<!-- Status (2026-11-29): current — draft v0.1, example path-scoped rule (https://code.claude.com/docs/en/memory). Copy to .claude/rules/ui.md and replace the globs and rules. -->

# UI layer rules

Loaded when an agent reads or edits a file matching `paths:`. The globs cover
**every** path of the layer, code and tests. Keep one topic per file and the
text short; anything a check enforces is not repeated here.

- Screens are built to their target: the frozen live mockup if one exists,
  else the board. Deviations need a product decision id.
- Use the design-system component for each element; no one-off markup copying
  a component's styles.
- UI tests check wiring only: the screen renders, the event reaches the domain,
  the key element (by id) appears. Business rules are tested in the domain.
- No real-time waits in tests; synchronise on events or barriers.
- Before reporting: run `<ui lint/check command>` on the changed files.

<!-- Longer references: import them with an at-sign import line (the file path prefixed with the at sign) so they load with this rule. -->

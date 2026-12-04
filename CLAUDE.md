# agent-buenzli: instructions for agents

The playbook for coding agents, all stacks in one repo. Read [README.md](README.md) for the layout; this file holds the contracts and the working rules. People read [CONTRIBUTING.md](CONTRIBUTING.md) instead; the contracts below bind both.

## Layout

- `core/`: names no language except in per-stack example tables and sketches (process, docs approach, templates, neutral rules, plugin `buenzli-core`, `id-prefixes.txt`, consumer scripts in `core/scripts/`).
- `stacks/<stack>/`: one folder per stack (`elixir`, `android`; `go`, `rust` later), each with `rules/`, optional `modules/` and `checks/`, `plugin/`, `README.md`, `CHANGELOG.md`.
- `scripts/`: repo tooling (`next-rule-id`, `check-rule-lines`, `check-plugin-version`, and the maintainers' export tools `denylist-scan`, `export-stage` and `public-release`; tests in `scripts/test/`). `core/scripts/`: consumer tooling (`fetch-rules`; tests in `scripts/test/fetch-rules-test.sh`).

## Contracts (changing one is a breaking change)

- **Rule ids are permanent.** Never renumber, re-prefix or reuse an id (`ECTO-11`, `OTP-17`, …); a retired id stays, marked retired. Elixir keeps its existing prefixes, gaps included. New stacks use `<PREFIX>-<two or three digits>`, gap-free per prefix, with the prefix registered for its stack in `core/id-prefixes.txt` (Android: `KT`, `KTCORO`, `KTTEST`, `AND`, `ANDUI`, `ANDA11Y`, `ANDDATA`, `ANDARCH`, `ANDSEC`, `GRADLE`). Rule files move; their text and id lines are not edited by a move.
- **Marker grammar, per stack.** Elixir: `# <kind>-ok: <reason>`, `# unsafe-ok: <category>: <reason>` and `# rescue-ok: <boundary>: <reason>` (FP-05; the boundary is part of the `<reason>` slot), in HEEx `<%!-- <kind>-ok: <reason> --%>`, read only through `Common.marked?/3`. Android/Kotlin: exempt a site only with the native suppression of the check's own id and a reason: in Kotlin `@Suppress("<CheckId>") // reason: <why>` on its own line above the narrowest element (planned checks too: use the id the rule names); in XML `tools:ignore="<CheckId>"`, in Gradle/TOML/ProGuard the Lint directive, each with `reason:` on the line above, never on the directive line. No `-ok:` markers, no `ktlint-disable`, no `all` (KT-11; project scans read `@Suppress` through one shared reader). Other stacks: native suppression with a required reason. A change needs a CHANGELOG entry and a migration script that rewrites existing markers.
- **Generated rules.** `mix guardrails.rules_sync` (Elixir) and `core/scripts/fetch-rules` (other stacks, and the core rules of an Elixir project) write `.claude/rules/*.md` under a versioned header (`<!-- GENERATED v1 by <generator>; ...`, placed as `core/process/rule-delivery.md` section 5 defines) and a `glob-table.json`; project tools parse both. The header grammar, the table schema and the reader rule (refuse an unknown version) are contracts, defined in that section; a change raises the header version and needs a CHANGELOG entry.
- **Rule output names.** Elixir's copied or generated rule files keep unprefixed names (`liveview.md`, `testing.md`; existing consumers depend on them). Every other stack prefixes its output names with the stack (`android-testing.md`, `go-*.md`, `rust-*.md`), and `core/rules/` with `core-`, so a multi-stack project gets no collisions.
- **Names.** Marketplace `agent-buenzli`; plugins `buenzli-core`, `buenzli-elixir` (later `buenzli-go`, `buenzli-rust`, `buenzli-android`). Mix package `:phoenix_guardrails`, modules `PhoenixGuardrails.*`. Env vars: `GUARDRAILS_*` (the Elixir package and the core hooks: `GUARDRAILS_BASELINE`, `GUARDRAILS_BASELINE_FILE`, `GUARDRAILS_DIGEST`, `GUARDRAILS_INSTRUCTIONS_LOG`, and `GUARDRAILS_PROJECT_ROOT` of the Elixir Codex package), `BUENZLI_*` (`BUENZLI_CHECKOUT` for `fetch-rules`, `BUENZLI_INBOX`, and the maintainers' export tools), `CREDO_HOOK_*` (the Elixir plugin's Credo hook). `:phoenix_guardrails` and `mix guardrails.*` are the Elixir package inside this repo (`stacks/elixir/checks`). Hook commands quote `"${CLAUDE_PLUGIN_ROOT}/…"`.

## Never in a contribution

Project, customer and person names; local paths; hosts; file:line or code from any project; numbers per named project (use "project A / B"). Test fixtures are written for the test, never copied from a project. `scripts/denylist-scan` prints only file:line, never the matched term; do not print or quote the terms yourself either.

## How to test

- Elixir: `cd stacks/elixir/checks && mix deps.get && mix test && mix format --check-formatted && mix compile --warnings-as-errors`.
- Elixir plugin: `sh stacks/elixir/test/plugin/credo_changed_unit_test.sh` (the hook's pure parts), `sh stacks/elixir/test/plugin/credo_changed_test.sh` (builds a temp fixture project on `stacks/elixir/checks`), `sh stacks/elixir/test/plugin/setup_check_test.sh` (the SessionStart setup check), `sh stacks/elixir/test/plugin/codex_hooks_test.sh` (the Codex package in `stacks/elixir/codex/`: build, digest delivery, patch and shell checks) and `sh stacks/elixir/test/plugin/skill_names_test.sh`; core hooks: `sh core/test/plugin/hooks_test.sh`.
- Rule delivery for other stacks: `sh scripts/test/fetch-rules-test.sh`.
- Rule lines: `scripts/check-rule-lines` (the whole tree must pass); tests `sh scripts/test/check-rule-lines-test.sh` and `sh scripts/test/next-rule-id-test.sh`. The next free id of a prefix: `scripts/next-rule-id <PREFIX>`.
- Plugins: `claude plugin validate .` and `scripts/check-plugin-version <public clone>` (run in the public clone after `export-stage`; a plugin changed since its last `<plugin>--v<semver>` tag needs a `plugin.json` version bump, and a companion package of the same plugin, such as `stacks/elixir/codex/plugin.json`, carries the same version; tests: `scripts/test/check-plugin-version-test.sh`).
- `scripts/test/denylist-scan-test.sh` (the scan's own tests; they need no lists), `scripts/test/export-stage-test.sh` (the export builder) and `scripts/test/public-release-test.sh` (the release run).
- `scripts/check` (planned) will bundle these.

## For X read Y

| When you … | Read first |
|---|---|
| edit or add a rule | `stacks/<stack>/rules/README.md` (stack rules) or `core/rules/README.md` (neutral rules), `core/templates/rule-file-template.md`, `core/id-prefixes.txt`, then the stack's `CHANGELOG.md` |
| add or change a check | `stacks/elixir/checks/README.md` (precision bar, baseline, markers), `core/process/checks.md`, the stack's `CHANGELOG.md` |
| change rule delivery | `core/process/rule-delivery.md` section 5 (the contracts) |
| change the process | `core/process/` (the file for the stage), `core/process/public-release.md` |
| change a hook or skill | `core/plugin/README.md` or `stacks/<stack>/plugin/README.md`, and its test |
| add a stack | `stacks/android/README.md` (the stack pattern), `core/id-prefixes.txt`, the output-name contract above |

## Working rules

- Work on a branch in its own worktree; never `git stash`.
- One change, one stack folder where possible. Shared files (`.claude-plugin/marketplace.json`, root `README.md`, `core/id-prefixes.txt`) change in small, separate commits.
- Read your diff for anything from a private project (names, paths, hosts, code) before it lands; the maintainers' denylist scan runs on every export. The public repo accepts issues, not pull requests: an agent outside the private workspace proposes a change by drafting an issue (see CONTRIBUTING.md), never by opening a pull request.

## Contributing a learning

A learning from a project becomes a neutral rule, a process paragraph or a check:

1. **Capture** it in your project, with the evidence (what happened, what fixed it, an official source).
2. **Distil** (in a playbook worktree): a neutral rule line with a new id (grammar: `core/templates/rule-file-template.md`; next free id: `scripts/next-rule-id <PREFIX>`; validate with `scripts/check-rule-lines`), a process paragraph in `core/process/`, or a check change with tests (hit, non-hit, marker cases) and a precision row. No project data in the distilled text.
3. **Record:** a CHANGELOG entry in the stack (`core/CHANGELOG.md` for `core/rules` and core contracts): the baseline effect for checks, a migration script for marker changes; projects by letter.
4. **Verify and land:** the tests above. In the private workspace, commit it there; from outside, state the proposal in an issue (problem, evidence, official source, the rule line, the file, the CHANGELOG line) and do not open a pull request.


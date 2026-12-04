> **Status (2026-12-04):** current: Elixir stack 0.3.3, core 0.2.3; plugins buenzli-elixir 0.3.4 (Claude Code and Codex), buenzli-core 0.1.2.

# agent-buenzli

*The stickler for your coding agents.* ("Bünzli" is Swiss German for a rule-loving stickler.)

Coding agents write a lot of code quickly, and most of it looks right. agent-buenzli is a playbook that keeps it right: the rules an agent must follow, delivered to the agent at the moment it edits a matching file; checks that fail the build when a rule is broken; and a process for running agents from brainstorm to merged plan, including unattended runs, reviews and gates.

The Elixir rules and the process came from real runs: unattended plan chains, about 1,300 audited agent transcripts and full codebase reviews. The Android rules come from official guidance and a young project. It is written for Claude Code; most rules hold for any agent harness.

What a rule, its check and an exemption look like:

```text
- **WEB-22** No inline `style` attributes in templates or components; use classes (the CSP has `style-src` without `'unsafe-inline'`, so a browser drops the attribute). *(check: NoInlineStyle)*
  Credo: CSP: inline style= on <div> is blocked without style-src 'unsafe-inline'; use a class
DateTime.utc_now()  # clock-ok: token expiry is real time (the marker form of NoSystemClock, rule TIME-01)
```

The first line is a rule as the agent receives it, with its id and the check that enforces it; the second is the message that check prints on the offending line; the third is the marker that exempts one site of another check: `# <kind>-ok: <reason>`, and no reason means no exemption.

## Who it is for

- Teams and solo developers who let Claude Code (or another agent) write most of a codebase and want the result to stay idiomatic, safe and reviewable.
- Projects on a supported stack get rules, checks and a plugin; every project can use the stack-neutral process and templates in `core/`.

## Stacks and maturity

| Stack | Status | What exists |
|---|---|---|
| [Elixir / Phoenix / LiveView](stacks/elixir/README.md) | **stable**: used daily by agents in two actively developed Phoenix apps | rules, opt-in modules, the Credo check package `:phoenix_guardrails` (checks, baseline ratchet, generators, test helpers, `mix guardrails.rules_sync`), plugin `buenzli-elixir` |
| [Android / Kotlin](stacks/android/README.md) | **early**: research-based, from a young project, not yet battle-tested | rules and opt-in modules; checks are stock tools (Android Lint, detekt, ktlint); no plugin yet |
| Go, Rust | **planned** | no rules yet; they arrive with the first project on the stack |

## Install

The plugins carry hooks and skills (Claude Code plugins cannot ship rules; those come through the rule delivery below). Once per machine, inside Claude Code:

```text
/plugin marketplace add Che4ter/agent-buenzli
```

or, from a shell, `claude plugin marketplace add Che4ter/agent-buenzli`.

Then, in the project, install the plugins it uses:

```sh
claude plugin install buenzli-core@agent-buenzli --scope project
claude plugin install buenzli-elixir@agent-buenzli --scope project   # Elixir projects
```

Commit `enabledPlugins` and `extraKnownMarketplaces` in the project's `.claude/settings.json` so every checkout knows them:

```json
{
  "extraKnownMarketplaces": {
    "agent-buenzli": {
      "source": { "source": "github", "repo": "Che4ter/agent-buenzli" }
    }
  },
  "enabledPlugins": {
    "buenzli-core@agent-buenzli": true,
    "buenzli-elixir@agent-buenzli": true
  }
}
```

To pin the marketplace, add `"ref": "<tag, branch or full sha>"` inside `source` (a branch or tag moves on `marketplace update`; a full sha freezes it; the CLI form is `owner/repo#<ref>`). A plugin's own version is in its `plugin.json`; plugin tags are `<plugin>--v<semver>` (see [core/process/public-release.md](core/process/public-release.md)). A project runs either the plugin hooks or its own copies of them, never both.

| Plugin | Holds |
|---|---|
| `buenzli-core` ([core/plugin](core/plugin/README.md)) | language-free hooks: a rule-delivery log and a rule digest injected into subagents |
| `buenzli-elixir` ([stacks/elixir/plugin](stacks/elixir/plugin/README.md)) | Credo on the changed lines after each edit; a session-start check that points to the `adopt` skill when `:phoenix_guardrails` is missing; the `adopt` and LiveView data-flow skills |
| `buenzli-elixir` for Codex ([stacks/elixir/codex](stacks/elixir/codex/README.md)) | the same plugin packaged for Codex, same version: rule digest for the session and subagents, setup check, Credo on lines changed by `apply_patch` and shell commands, the skills |

**Codex** (Elixir projects): from a checkout of this repo run `stacks/elixir/codex/build <plugin-directory>`, point a local Codex marketplace entry at that directory and install the plugin from it; after installing or upgrading, approve the Bünzli hooks when Codex asks, otherwise none of them runs. Details: [stacks/elixir/codex/README.md](stacks/elixir/codex/README.md).


## Quickstart

**Elixir / Phoenix.** Follow the [Adopt section](stacks/elixir/README.md#adopt) (`:phoenix_guardrails` and its `mix guardrails.*` tasks are the Elixir package inside this repo, not a separate project): add the dependency pinned by a commit sha (the latest of `main`), copy the Credo config, write the baseline, pick the modules, run `mix guardrails.rules_sync`, install the plugins, verify in a fresh session.

**Android / Kotlin.** Follow the [Adopt section](stacks/android/README.md#adopt): write `.claude/buenzli.toml`, run `<clone>/core/scripts/fetch-rules --root .` from a clone of this repo, wire the stock linters.

**Any other stack.** Use the process and templates in `core/`; the prompt below sets up a new project.

## Rule delivery

A rule an agent never sees does not exist. Rules live as path-scoped files in the project's `.claude/rules/`, each with `paths:` globs, so Claude Code loads a rule file when an agent reads or edits a matching file, also in subagents. The files are generated from a pinned commit of this repo and never edited by hand:

- Elixir: `mix guardrails.rules_sync` (sources and globs from the `rules:` config in `mix.exs`; `--check` for CI).
- Other stacks: `core/scripts/fetch-rules` (Python 3.11.4 or later, no dependencies; reads `.claude/buenzli.toml`; `--check` for CI).

Both write the same generated header and a `glob-table.json`; the why, the how and both formats: [core/process/rule-delivery.md](core/process/rule-delivery.md). The core rules (`core/rules/`) reach an Elixir project through `fetch-rules` in core-only mode (`stacks = []`, `core_stack = "elixir"`; [core/rules/README.md](core/rules/README.md)); for the other stacks `fetch-rules` delivers them with the stack rules.

## Start a new project

Paste into a fresh Claude Code session in the new project's directory:

```text
Set up this project from the agent playbook.

1. Clone the playbook read-only into a scratch directory outside this project,
   sparse (only core/, the stack folders and root files):
   git clone --depth 1 --filter=blob:none --sparse https://github.com/Che4ter/agent-buenzli.git <scratch>/agent-buenzli
   git -C <scratch>/agent-buenzli sparse-checkout set core stacks/<stack>
   (one stacks/<stack> per stack this project uses). Never edit or push the clone.
2. Read <scratch>/agent-buenzli/README.md, every file in core/process/ and
   core/docs-approach/README.md. Read core/templates/ only when you use a template.
3. For each stack this project uses, read stacks/<stack>/README.md and follow
   its Adopt section. Where no stack folder exists, use the official guide for
   that stack.
4. Brainstorm with me, following core/process/working-with-agents.md: user
   stories first, why before how, one question at a time. Write the approved
   spec to docs/specs/.
5. Set up the skeleton from core/templates/: CLAUDE.md (from
   CLAUDE.md.template), docs/README.md (from docs-README.md; keep only the rows
   of documents that exist), docs/decisions/README.md (from
   decisions-README.md) with the ADR template, docs/product/decisions.md,
   docs/product/ideas.md, docs/architecture/README.md (from arc42-README.md). Rules: per each stack's
   Adopt section; use claude-rules-example.md only for a stack without a
   folder. Fill only what we decided; leave the rest as marked placeholders.
6. Record the playbook commit you used in docs/README.md.
```

## Layout

| Path | Holds |
|---|---|
| `core/` | what names no language: [process](core/process/), [docs approach](core/docs-approach/README.md), [templates](core/templates/), [neutral rules](core/rules/README.md), consumer scripts (`core/scripts/fetch-rules`), the plugin `buenzli-core`, the rule-id prefixes ([core/id-prefixes.txt](core/id-prefixes.txt)) |
| `stacks/<stack>/` | per stack: `rules/`, `modules/`, optional `checks/` and `plugin/`, `README.md`, `CHANGELOG.md` |
| `scripts/` | this repo's tooling, with tests in `scripts/test/`: `next-rule-id` (next free id of a prefix), `check-rule-lines` (rule-line grammar), `check-plugin-version` (plugin changed without a version bump); and the maintainer tooling `denylist-scan`, `export-stage` and `public-release` |
| `.github/` | issue forms, the pull-request notice and the CI workflow |
| `.claude-plugin/marketplace.json` | the marketplace `agent-buenzli` |
| `SECURITY.md`, `THIRD-PARTY-NOTICES.md` | how to report a vulnerability; the MIT notices for adapted third-party wording |


| Document in `core/` | Diátaxis type | Covers |
|---|---|---|
| [core/process/working-with-agents.md](core/process/working-with-agents.md) | how-to + reference | brainstorm → spec → plan → execution, session scheduling, gates, flakes, model routing, metrics |
| [core/process/rule-delivery.md](core/process/rule-delivery.md) | explanation + how-to | why rules do not reach agents, the fix, the generators, how to verify, token budget |
| [core/process/checks.md](core/process/checks.md) | how-to | failing checks over sentences, precision bar, baselines, markers |
| [core/process/mockups-and-parity.md](core/process/mockups-and-parity.md) | how-to | live mockups, freeze, parity, verdicts, golden baselines, build target |
| [core/process/overnight-workflow.md](core/process/overnight-workflow.md) | how-to | unattended plan runs |
| [core/process/public-release.md](core/process/public-release.md) | reference | scrub contract for publishing a private repo |
| [core/docs-approach/README.md](core/docs-approach/README.md) | how-to + reference | docs layout, MADR decision log, product log, lean arc42, guard tests, migration |
| [core/templates/](core/templates/) | reference | ADR, decision-log index, docs index, product log, ideas, arc42 map, CLAUDE.md, path-scoped rule, stack rule file |

Diátaxis types: https://diataxis.fr/.

## Versioning

Consumers pin a commit sha (the latest of `main`; the mix dependency's `ref:`, `ref` in `.claude/buenzli.toml`, the marketplace `ref`) and see nothing until they bump, so stacks change separately. A stack tag scheme is not decided yet. Each stack records new and tightened checks (with their expected baseline effect) and marker-grammar changes (with a migration script) in its `CHANGELOG.md`, whose headings are versions. The Elixir package's `@version` in `stacks/elixir/checks/mix.exs` equals the version of the newest heading of `stacks/elixir/CHANGELOG.md`. Plugins carry their own versions in `plugin.json` and tags `<plugin>--v<semver>`.

Rule ids (`LV-11`, `ECTO-11`, `KT-03`, ...) are permanent: never renumbered or reused. Each document carries a dated status line; "draft v0.x" there means the wording may still change, not that the rule is untested.

## Contributing

Contributions arrive as issues, not pull requests: this public repository is an export of a private workspace, and its `main` is overwritten by every export. [CONTRIBUTING.md](CONTRIBUTING.md) says what a good rule, check or bug issue contains; security problems go through [SECURITY.md](SECURITY.md).

Agents working in the private workspace read [CLAUDE.md](CLAUDE.md): the contracts (permanent rule ids, the marker grammar, the generated-rules formats, names), how to test, and the path for turning a learning into a rule or a check. A new check needs tests with hit, non-hit and marker cases, and becomes hard only at 80 % measured precision ([core/process/checks.md](core/process/checks.md)). Nothing from a private project goes into a proposal: no names, paths or code.

The export tooling (`scripts/public-release`, `scripts/export-stage`, `scripts/denylist-scan`) is maintainer tooling published for transparency; it needs private lists and does not run in a clone.

## License

MIT, see [LICENSE](LICENSE).

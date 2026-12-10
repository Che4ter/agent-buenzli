> **Status (2026-12-10):** current: release v0.5.0-rc.2 (2026-12-10). One version for the whole repo: `VERSION`, tag `v<X.Y.Z>`, root `CHANGELOG.md`.

# agent-buenzli

*The stickler for your coding agents.* ("Bünzli" is Swiss German for a rule-loving stickler.)

> **Work in progress.** agent-buenzli is not yet stable: rules, checks, commands and formats may still change between releases, and 0.5.0 is a release candidate. Testing and feedback are welcome: open an issue ([CONTRIBUTING.md](CONTRIBUTING.md)).

Coding agents write a lot of code quickly, and most of it looks right. agent-buenzli is a playbook that keeps it right: the rules an agent must follow, delivered to the agent at the moment it edits a matching file; checks that fail the build when a rule is broken; and a process for running agents from brainstorm to merged plan, including unattended runs, reviews and gates.

The Elixir rules and the process came from real runs: unattended plan chains, about 1,300 audited agent transcripts and full codebase reviews. The Android rules come from official guidance and a young project. It is written for Claude Code and Codex; most rules hold for any agent harness.

What a rule, its check and an exemption look like:

```text
- **WEB-22** No inline `style` attributes in templates or components; use classes (the CSP has `style-src` without `'unsafe-inline'`, so a browser drops the attribute). *(check: NoInlineStyle)*
  Credo: CSP: inline style= on <div> is blocked without style-src 'unsafe-inline'; use a class
DateTime.utc_now()  # clock-ok: token expiry is real time (the marker form of NoSystemClock, rule TIME-01)
```

The first line is a rule as the agent receives it, with its id and the check that enforces it; the second is the message that check prints on the offending line; the third is the marker that exempts one site of another check: `# <kind>-ok: <reason>`, and no reason means no exemption.

## Who it is for

- Teams and solo developers who let Claude Code or Codex write most of a codebase and want the result to stay idiomatic, safe and reviewable.
- Projects on a supported stack get rules, checks and the plugin's stack hooks; every project gets the stack-neutral rules, process and templates in `core/`.

## Stacks and maturity

| Stack | Status | What exists |
|---|---|---|
| [Elixir / Phoenix / LiveView](stacks/elixir/README.md) | **most mature**: used daily by agents in two actively developed Phoenix apps | rules, opt-in modules, the Credo check package `:buenzli_elixir` (checks, baseline ratchet, generators, test helpers, `mix buenzli.rules_sync`), the Elixir hooks and skills of the plugin |
| [Android / Kotlin](stacks/android/README.md) | **early**: research-based, from a young project, not yet battle-tested | rules and opt-in modules; checks are stock tools (Android Lint, detekt, ktlint); no stack hooks yet |
| Go, Rust, PHP | **planned** | each arrives as its own release after 0.5.0 ([roadmap](docs/roadmap.md)) |

## Install

> **agent-buenzli is not installable yet.** The catalogue of this repository still lists the two 0.4 plugins; the commands below work once the 0.5.0 release is published and the catalogue is updated. This notice goes away with that update.

One plugin, `agent-buenzli`, installed once per machine. It carries one binary, `buenzli`, the hooks and the skills, and switches on the parts for the stacks it finds in each project. It is built at release time and installed from the release's install source, not from a checkout of this repository:

```text
# Claude Code
claude plugin marketplace add https://github.com/Che4ter/agent-buenzli.git
claude plugin install agent-buenzli@agent-buenzli

# Codex
codex plugin marketplace add https://github.com/Che4ter/agent-buenzli-marketplace.git
codex plugin add agent-buenzli@agent-buenzli
```

Update: Claude Code `claude plugin marketplace update agent-buenzli`, then `claude plugin update agent-buenzli@agent-buenzli` (auto-update is off by default); Codex `codex plugin marketplace upgrade`. The `Che4ter/agent-buenzli` shorthand for `marketplace add` is not verified; use the full URL.

- **Codex hooks stay off until you approve them** in `/hooks`, and again after every update that changes a hook. Codex shows nothing while they are off, so a skipped approval looks like a plugin that does nothing.
- **Windows:** the Claude Code hooks run through a POSIX launcher, so Windows needs Git for Windows (Git Bash); Codex calls the `.exe` directly. 0.5.0 is checked on GitHub Windows runners only, not yet on a real Windows machine, and Codex hooks with a stand-in model, not yet in a real Codex session. Feedback is welcome. Windows has no POSIX file modes, so the private state files (modes 0600 and 0700 elsewhere) rely on the permissions of the user's own folders there.

**Upgrading from 0.4** (the two plugins of 0.4): update the marketplace and install `agent-buenzli`; the steps for the plugin, an Elixir pin and other stacks are in [Migration from 0.4](CHANGELOG.md#migration-from-04).

## The first session: zero setup

After the install you do nothing else by hand. On `startup` and `clear` the setup check lists what is missing for this machine and for the project's stacks, each item with its exact fix and a decline command:

- machine: superpowers (the process skills the playbook builds on; recommended, never required) and rtk (compresses command output; optional, offered once);
- project: `buenzli.toml`, the generated rules, the Elixir package and its Credo config, the CI step, the version range, the team settings, rules copied into `.claude/rules` by hand, and once each the docs format and the spec format.

The agent asks before each fix that changes something (one yes per item, or one yes for all) and then runs it. The check itself only reads: it writes no file and runs no installer, `mix` or network call. A no is recorded with `buenzli setup decline <item> [--root <dir>]`; `buenzli setup reset [<item> [--root <dir>]]` forgets it. Opt-outs: `BUENZLI_SETUP_CHECK=off`, or an empty file `.claude/buenzli-setup-check-off` at the Git root or the stack's root. Details: [core/hooks/README.md](core/hooks/README.md#setup-check).

- The decline command writes the plugin's data folder, outside the workspace: a sandboxed shell (Codex workspace-write, Claude Code's sandbox) may refuse it or ask first. Two decline calls at the same moment may lose one record; run the command again.
- The plugin reads projects pinned within the last two minor releases (0.4 to 0.5) silently; outside that range the item names the fix (bump the pin, or update the plugin), never "install the matching plugin" ([ADR 0009](docs/decisions/0009-supported-version-range.md)).
- Three skills do the larger changes on a branch of their own, after a yes, and never merge or push: `rules-migrate` (hand-copied rules to generated ones), `docs-migrate` ([docs format](#docs-format)) and `spec-upgrade` ([spec phase](#spec-phase)). A no is recorded in `buenzli.toml` (`choice = "own"`).

The Adopt section of each stack README ([Elixir](stacks/elixir/README.md#adopt), [Android](stacks/android/README.md#adopt)) lists the same steps for doing them by hand.

Steps that stay manual, each with its reason:

- **Install the plugin**: a plugin cannot install itself.
- **Update the plugin**: auto-update is off by default for third-party marketplaces. For an out-of-range item the setup check prints the update command and the agent runs it after a yes; it is manual only where the harness refuses it.
- **Team settings**: a plugin enabled in the project's `.claude/settings.json` loads only after it is installed on that machine, project marketplaces load only after the user trusts the folder, and cloud sessions skip `extraKnownMarketplaces`. The setup check offers to add `extraKnownMarketplaces` and `enabledPlugins` so teammates get the install prompt; each teammate still installs once.
- **Codex hook trust**: approve the hooks in `/hooks` after every install and update. Untrusted hooks are skipped without a message, so the setup check cannot say it; this README and the release notes do.
- **OS prompts**: none expected on macOS (an unsigned binary started by a shell ran in the check on a runner; not tested interactively). Windows SmartScreen is checked on a real machine after 0.5.0.

## What the plugin does

| Part | Holds |
|---|---|
| core ([core/hooks](core/hooks/README.md)) | always on: the setup check; a rule digest injected into subagents (Codex: also at session start, and the rules a patched file matches); a rule-delivery log; the spec hook (below); the skills `rules-migrate`, `docs-migrate` and `spec-upgrade` |
| Elixir ([stacks/elixir/hooks](stacks/elixir/hooks/README.md)) | on only in a project with a `mix.exs`: Credo on the changed lines after each edit (Codex: after `apply_patch` and shell commands); the Elixir setup items; a flow-table reminder; the skills `adopt` and LiveView data flow (Codex: also `agent-buenzli-elixir`) |

A project runs either the plugin hooks or its own copies of them, never both.

## Rule delivery

A rule an agent never sees does not exist. Rules live as path-scoped files in the project's `.claude/rules/`, each with `paths:` globs, so Claude Code loads a rule file when an agent reads or edits a matching file, also in subagents. The files are generated from a pinned release of this repo and never edited by hand:

- Elixir: `mix buenzli.rules_sync` (sources and globs from `buenzli.toml` at the project root; it also writes the core rules; `--check` for CI).
- Other stacks: `buenzli fetch-rules` (reads `buenzli.toml`; `--init` writes a first one; `--check` for CI).

Both write the same generated header and a `glob-table.json`, and both refuse to overwrite a hand-written file at a generated name. The why, the how and both formats: [core/process/rule-delivery.md](core/process/rule-delivery.md).

### CI and machines without the plugin

Hooks run the plugin's binary; every gate runs the binary your project pins, so a CI result never depends on the plugin version a developer has installed ([ADR 0008](docs/decisions/0008-gates-run-the-project-pinned-binary.md)). The setup check offers the CI step. The pinned binary is checked against the `SHA256SUMS` of the tagged commit; nothing runs without that check unless you set `BUENZLI_BIN_UNVERIFIED=1`.

- **Elixir:** no setup action needed; the CI step is `mix buenzli.rules_sync --check`, which downloads the binary of the pinned version into `_build/<env>/buenzli/<version>/` and checks it. It needs network on first use and honours `HTTPS_PROXY` and `NO_PROXY`. With no network, set `BUENZLI_BIN` to a binary that matches `SHA256SUMS`.
- **Other stacks, GitHub Actions:** `uses: Che4ter/agent-buenzli/setup@<40-hex commit sha of the release tag> # v<version>`. Inputs `version`, `verify-attestation` (default `"true"`), `repository`, `token`; output `path`. The pinned commit is the trust anchor.
- **Other stacks, any machine:** `sh install.sh --version <version> --dir <dir>` (POSIX sh) or `install.ps1 -Version <version> -Dir <dir>` (PowerShell 5.1 or 7, also under Constrained Language Mode). Exit 0 installed, 1 verification failed, 2 usage or download problem. The scripts never edit `PATH`.
- **By hand:** download the asset and `SHA256SUMS` of the tag, then `sha256sum -c --ignore-missing SHA256SUMS` (macOS: `shasum -a 256 -c --ignore-missing SHA256SUMS`).

**Verify the binary.** Every plugin tree carries the Go source it is built from as `src/`. `scripts/verify-binaries [--sums FILE] [<folder>]` rebuilds the six release targets from a checkout of the release tag `v<X.Y.Z>` (or from a plugin's `src/`, with `--sums` and the release's `SHA256SUMS`) and compares each digest, and a folder of downloaded binaries when one is given; `gh attestation verify <file> --repo Che4ter/agent-buenzli` checks the build provenance. The build is reproducible, and every hook log line carries the binary's `version`. Details: [core/process/rule-delivery.md](core/process/rule-delivery.md) and [core/process/public-release.md](core/process/public-release.md).

## Spec phase

A spec is checked before a plan is written, because a missing flow is cheapest to find there. The rules are in [core/rules/core-spec.md](core/rules/core-spec.md) (SPEC-01 to SPEC-09): every spec carries a flow table (screens, actors, data flow) or says it is not applicable, the names in it resolve in the code, each mechanism names a reference module ([mechanism register](core/templates/mechanism-register.md)), each flow has one plan task with a trace test and a query-count test, and a spec commit carries no code. [core/templates/reference-spec.md](core/templates/reference-spec.md) is a worked example.

- **Checker:** `buenzli spec-check [--root DIR] <spec.md>...` (SPEC-01, SPEC-02), `--plan <plan.md>` (SPEC-08) and `--staged` (SPEC-09 and every staged spec and plan). Exit 0 no findings, 1 findings, 2 usage error. It only reads; where its stack has no resolver, a name check is a note, not a finding. `[spec]` in `buenzli.toml` sets the globs ([core/process/rule-delivery.md](core/process/rule-delivery.md), section 5). Elixir: `mix buenzli.spec_check`.
- **Hook:** after an edit of a spec or plan the plugin answers the findings as context (advisory, never blocks).
- **Gate offer:** the setup check offers an optional pre-commit line that refuses a spec committed together with code.
- **Review stage:** an agent reviews the spec against [core/process/spec-review.md](core/process/spec-review.md) before the plan ([core/process/working-with-agents.md](core/process/working-with-agents.md)).

## Docs format

[core/docs-approach/README.md](core/docs-approach/README.md) is docs format 1. `buenzli docs inventory [--root DIR] [--json]` detects a project's docs against it, `buenzli docs check [--root DIR]` is its guard for tests or CI (exit 0 clean, 1 findings, 2 usage error; one line `<path>:<line>: <rule>: <message>` per finding), `buenzli docs template --list | <name>` prints a template of [core/templates/](core/templates/) from the binary. All three only read.

## Start a new project

Install the plugin, then paste into a fresh session in the new project's directory:

```text
Set up this project from the agent playbook.

1. Clone the playbook read-only into a scratch directory outside this project,
   sparse (only core/, the stack folders and root files):
   git clone --depth 1 --filter=blob:none --sparse https://github.com/Che4ter/agent-buenzli.git <scratch>/agent-buenzli
   git -C <scratch>/agent-buenzli sparse-checkout set core stacks/<stack>
   (one stacks/<stack> per stack this project uses). Never edit or push the clone.
2. Read <scratch>/agent-buenzli/README.md, every file in core/process/ and
   core/docs-approach/README.md. Read core/templates/ only when you use a template.
3. Brainstorm with me, following core/process/working-with-agents.md: user
   stories first, why before how, one question at a time. Write the approved
   spec to docs/specs/.
4. Set up the skeleton from core/templates/ (or `buenzli docs template`):
   CLAUDE.md, docs/README.md, docs/decisions/README.md with the ADR template,
   docs/product/decisions.md, docs/product/ideas.md, docs/architecture/README.md.
   Fill only what we decided; leave the rest as marked placeholders.
5. Then follow the setup check's items for this project, one yes at a time.
```

## Layout

| Path | Holds |
|---|---|
| `core/` | what names no language: [process](core/process/), [docs approach](core/docs-approach/README.md), [templates](core/templates/), [neutral rules](core/rules/README.md), the core skills (`core/skills/`), the hooks' docs (`core/hooks/`), the Go binary `buenzli` (`core/go/`), the rule-id prefixes ([core/id-prefixes.txt](core/id-prefixes.txt)) |
| `stacks/<stack>/` | per stack: `rules/`, `modules/`, optional `checks/`, `hooks/` and `skills/`, `README.md` |
| `harnesses/` | the plugin's manifests and builders: [claude](harnesses/claude/README.md), [codex](harnesses/codex/README.md), the launcher |
| `setup/` | the CI setup action and the install scripts |
| `scripts/` | this repo's tooling, tests in `scripts/test/`: the builds (`build-binary`, `build-binaries`, `build-local`, `verify-binaries`, `build-release-zip`), `next-rule-id`, `check-rule-lines`, `check-plugin-version`, and the maintainer tooling `denylist-scan`, `export-stage`, `public-release` and `publish-install-source` |
| `docs/` | this repo's own [docs index](docs/README.md): roadmap, product decisions, decision records |
| `.github/` | issue forms, the pull-request notice, the CI and release workflows |
| `.claude-plugin/marketplace.json` | the public Claude Code catalogue `agent-buenzli` |
| `SECURITY.md`, `THIRD-PARTY-NOTICES.md` | how to report a vulnerability; the MIT notices for adapted third-party wording |


| Document in `core/` | Diátaxis type | Covers |
|---|---|---|
| [core/process/working-with-agents.md](core/process/working-with-agents.md) | how-to + reference | brainstorm → spec → plan → execution, session scheduling, gates, flakes, model routing, metrics |
| [core/process/rule-delivery.md](core/process/rule-delivery.md) | explanation + how-to | why rules do not reach agents, the fix, the generators, how to verify, token budget |
| [core/process/checks.md](core/process/checks.md) | how-to | failing checks over sentences, precision bar, baselines, markers |
| [core/process/mockups-and-parity.md](core/process/mockups-and-parity.md) | how-to | live mockups, freeze, parity, verdicts, golden baselines, build target |
| [core/process/overnight-workflow.md](core/process/overnight-workflow.md) | how-to | unattended plan runs |
| [core/process/public-release.md](core/process/public-release.md) | reference | scrub contract for publishing a private repo; release assets and `SHA256SUMS` |
| [core/docs-approach/README.md](core/docs-approach/README.md) | how-to + reference | docs layout, MADR decision log, product log, lean arc42, guard tests, migration |
| [core/templates/](core/templates/) | reference | ADR, decision-log index, docs index, product log, ideas, arc42 map, CLAUDE.md, path-scoped rule, stack rule file, mechanism register, a reference spec |

Diátaxis types: https://diataxis.fr/.

## Versioning

The repo has one release version: the line in `VERSION` (tag `v<X.Y.Z>`), equal in every `plugin.json`, in `@version` of `stacks/elixir/checks/mix.exs`, in the newest heading of the root `CHANGELOG.md` and in the status line above (`scripts/check-plugin-version`). A project pins a release tag (the Elixir dependency's `tag:`, `ref` in `buenzli.toml`) and sees nothing new until it bumps; the plugin reads pins of the last two minor releases. The root `CHANGELOG.md` has one section per release with one subsection per area (core, elixir, android, harnesses), a table of the contract changes and the migration steps; each entry for a check records its expected baseline effect, and a marker-grammar change comes with a migration script. The per-area changelogs are frozen at 0.4.0.

Rule ids (`LV-11`, `ECTO-11`, `KT-03`, ...) are permanent: never renumbered or reused. Each document carries a dated status line; "draft v0.x" there means the wording may still change, not that the rule is untested.

## Contributing

Contributions arrive as issues, not pull requests: this public repository is an export of a private workspace, and its `main` is overwritten by every export. [CONTRIBUTING.md](CONTRIBUTING.md) says what a good rule, check or bug issue contains; security problems go through [SECURITY.md](SECURITY.md).

Agents working in the private workspace read [CLAUDE.md](CLAUDE.md): the contracts (permanent rule ids, the marker grammar, the generated-rules formats, names), how to test, and the path for turning a learning into a rule or a check. A new check needs tests with hit, non-hit and marker cases, and becomes hard only at 80 % measured precision ([core/process/checks.md](core/process/checks.md)). Nothing from a private project goes into a proposal: no names, paths or code.

The toolchains (Erlang/OTP, Elixir, Go) are pinned in `.tool-versions`; install them with mise or asdf. CI uses the same versions.

The export tooling (`scripts/public-release`, `scripts/export-stage`, `scripts/denylist-scan`) is maintainer tooling published for transparency; it needs private lists and does not run in a clone.

## License

MIT, see [LICENSE](LICENSE).

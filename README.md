<!-- checked: v0.16.0 -->

<p align="center"><img src="docs/assets/buenzli/buenzli.svg" alt="Agent Bünzli" width="128"></p>

# agent-buenzli

*The stickler for your coding agents.* ("Bünzli" is Swiss German for a rule-loving stickler.)

> **Work in progress.** agent-buenzli is not yet stable: rules, checks, commands and formats may still change between releases. Testing and feedback are welcome: open an issue ([CONTRIBUTING.md](CONTRIBUTING.md)).

Coding agents write a lot of code quickly, and most of it looks right. agent-buenzli keeps it right, for teams and solo developers who let Claude Code or Codex write most of a codebase:

- **Rules** the agent must follow, delivered at the moment it reads or edits a matching file, also in subagents.
- **Checks** that fail the build when a rule is broken, with a baseline so an existing codebase can adopt them.
- **A process** from brainstorm to merged plan: specs checked before the plan, reviews, gates and unattended runs.
- **One plugin** for Claude Code and Codex that sets all of this up in a project after a yes, and runs the hooks.

The Elixir rules and the process came from real runs: unattended plan chains, about 1,300 audited agent transcripts and full codebase reviews. The Android rules come from official guidance and a young project, the Go rules from official sources, the Rust rules from public sources and research. Most rules hold for any agent harness.

What a rule, its check and an exemption look like:

```text
- **WEB-22** No inline `style` attributes in templates or components: a strict CSP (`style-src` without `'unsafe-inline'`) drops them. Two fixes work under it: a finite set of classes, or a JS hook that sets the style through the CSSOM (`el.style.width = ...` or `el.style.cssText = ...`; `setAttribute("style", ...)` is blocked like the attribute). A deliberate site takes `<%!-- inline-style-ok: <reason> --%>`. *(check: NoInlineStyle)*
  Credo: CSP: inline style= on <div> will break when the CSP drops 'unsafe-inline'; use a class, a JS hook that sets el.style, or mark it: <%!-- inline-style-ok: <reason> --%>
DateTime.utc_now()  # clock-ok: token expiry is real time (the marker form of NoSystemClock, rule TIME-01)
```

The first line is a rule as the agent receives it, with its id and the check that enforces it; the second is the message that check prints on the offending line; the third is the marker that exempts one site of another check: `# <kind>-ok: <reason>`, and no reason means no exemption.

## Stacks and maturity

| Stack | Status | What exists |
|---|---|---|
| [Elixir / Phoenix / LiveView](stacks/elixir/README.md) | **most mature**: used daily by agents in two actively developed Phoenix apps | rules, opt-in modules, the Credo check package `:buenzli_elixir` (checks, baseline ratchet, generators, test helpers, `mix buenzli.rules_sync`), the Elixir hooks and skills of the plugin |
| [Android / Kotlin](stacks/android/README.md) | **early**: research-based, from a young project, not yet battle-tested | rules and opt-in modules; checks are stock tools (Android Lint, detekt, ktlint) and a structure test to copy; no stack hooks yet |
| [Go](stacks/go/README.md) | **early**: research-based, from official sources, not yet battle-tested | rules (code, API, errors, concurrency, security, tests, modules, commands, spec-time design) and opt-in modules (cli, http-service, library); checks are stock tools (`gofmt`, `go vet`, staticcheck, `go test -race`, govulncheck); two hooks of the plugin (`gofmt` and `go vet` on the changed lines after an edit, staticcheck before the agent's `git commit`) |
| [Rust](stacks/rust/README.md) | **early**: research-based, from public sources, not yet battle-tested | rules (code, API, errors, security, tests, dependencies, spec-time design, review), opt-in modules (library, cli, async, http-client) and a lint profile; checks are stock tools (rustc, Clippy, rustfmt, cargo, cargo-deny); three hooks of the plugin (`rustfmt` on the changed lines after an edit, Clippy and cargo-deny before the agent's `git commit`) |
| PHP | **planned** | arrives as its own release ([roadmap](docs/roadmap.md)) |

## Install

One plugin, `agent-buenzli`, installed once per machine. It carries one binary, `buenzli`, the hooks and the skills, and switches on the parts for the stacks it finds in each project. It is built at release time and installed from the release's install source, not from a checkout of this repository:

```text
# Claude Code
claude plugin marketplace add https://github.com/Che4ter/agent-buenzli.git
claude plugin install agent-buenzli@agent-buenzli

# Codex
codex plugin marketplace add https://github.com/Che4ter/agent-buenzli-marketplace.git
codex plugin add agent-buenzli@agent-buenzli
```

Update: Claude Code `claude plugin marketplace update agent-buenzli`, then `claude plugin update agent-buenzli@agent-buenzli` (auto-update is off by default; the update changes one install, so with a project- or local-scope install repeat it in each project that has one); Codex `codex plugin marketplace upgrade`. Both harnesses also take an `owner/repo` shorthand for `marketplace add`; the full URL is the recommended form, because Claude Code clones a shorthand over SSH when your SSH key authenticates to `github.com` and over HTTPS otherwise, while the URL is the same on every machine.

**Move a project's rules.** The hooks update with the plugin; the rules stay at the version the project pins until you move it. `buenzli refresh` does that on a branch of its own, `buenzli/refresh-v<X.Y.Z>`:

1. Update the plugin, then ask the agent to run `buenzli refresh` and say yes. Claude Code puts the plugin's `buenzli` on the agent's `PATH` while the plugin is enabled ([plugins reference](https://code.claude.com/docs/en/plugins-reference#standard-layout), `bin/`, read 2026-12-24); elsewhere (Codex) a setup item that offers a refresh prints the full command. That item appears for a pin of an older minor version, or with `auto = true` for any older release pin, and inside the supported range not in a linked Git worktree; otherwise install the new release's `buenzli` ([`setup/install.sh` or `install.ps1`](#ci-and-machines-without-the-plugin)) or give the agent the path of the plugin's binary.
2. Read the diff with `git diff HEAD...<branch>`.
3. Merge the branch (Elixir: then run `mix deps.get` in each checkout).

It never touches your working tree or current branch and never merges or pushes. CI keeps its own version line, so change it before you merge. The report names the lines of the GitHub workflows that install another version, written out in the line or in a variable of the same workflow, and those whose version it cannot read; check other CI files by hand. With `auto = true` under `[refresh]` in `buenzli.toml` the agent runs it without asking ([contract](core/process/rule-delivery.md#using-the-generators)).

- **Codex hooks stay off until you approve them** in `/hooks`, and again after every update that changes a hook. Until then Codex skips them: at startup the interactive CLI prints a warning that points to `/hooks` (per the Codex docs), `codex exec` skips them without a message, so there a skipped approval looks like a plugin that does nothing.
- **Windows:** the Claude Code hooks run through a POSIX launcher, so Windows needs Git for Windows (Git Bash); Codex calls the `.exe` directly. 0.5.0 is checked on GitHub Windows runners only, not yet on a real Windows machine, and Codex hooks with a stand-in model, not yet in a real Codex session. Feedback is welcome. Windows has no POSIX file modes, so the private state files (modes 0600 and 0700 elsewhere) rely on the permissions of the user's own folders there.
- **Upgrading from 0.4** (the two plugins of 0.4): update the marketplace and install `agent-buenzli`; the steps for the plugin, an Elixir pin and other stacks are in [Migration from 0.4](CHANGELOG.md#migration-from-04).

**Try a release candidate.** A candidate (`v<X.Y.Z>-rc.<n>`) is a published GitHub release with its binaries, but the catalogue above keeps pointing at the last final release until the final is out. To try one, build the plugin from its tag (needs Go, see `.tool-versions`) and add the local catalogue:

```text
git clone --depth 1 --branch v<X.Y.Z>-rc.<n> https://github.com/Che4ter/agent-buenzli.git
cd agent-buenzli && scripts/build-local <out>
claude plugin marketplace add <out>/claude     # or: codex plugin marketplace add <out>/codex
claude plugin install agent-buenzli@agent-buenzli
```

The local catalogue is also named `agent-buenzli`: if the public one is already added, remove it first (`claude plugin marketplace remove agent-buenzli`) and add it back after the test. Removing a Claude Code marketplace uninstalls its plugins and deletes the plugin's data folder, with the setup declines you recorded there: the setup check asks again.

A project pins the candidate like any release: `ref = "v<X.Y.Z>-rc.<n>"` in `buenzli.toml`, and for Elixir `tag: "v<X.Y.Z>-rc.<n>"` on the `:buenzli_elixir` dependency. Feedback on a candidate goes into an issue.

## Getting started

After the install you do nothing else by hand. Open a session in the project, new or existing. On `startup` and `clear` the setup check lists what is missing for this machine and this project, each item with its exact fix and a decline command, and the agent asks before each fix that changes something (one yes per item, or one yes for all).

- **A new, empty project:** the check first offers `buenzli.toml` (the project's one agent-buenzli config), then the generated rules, the team settings and the docs skeleton (the `docs-migrate` skill), and as an option a short `CLAUDE.md` (Codex: `AGENTS.md`), only where the project has neither. Then brainstorm the first spec with the agent ([core/process/working-with-agents.md](core/process/working-with-agents.md); the superpowers skills the check recommends run this stage). The stack items (for Elixir the package, its Credo config and the CI step) appear once the stack's files exist, for example `mix.exs`; the spec format offer appears with the first spec. A stack other than Elixir whose files appear at the Git root later (Go: a `go.mod`; Android: a Gradle build with the Android plugin) is offered for `stacks` in `buenzli.toml`.
- **An existing project:** the same check, plus what it finds: the stack's package and checks with a baseline, the CI step, rules copied into `.claude/rules` by hand, an older docs or spec format, a pin outside the supported range or of an older minor version.
- **Machine items:** superpowers (the process skills the playbook builds on; recommended, never required; the line "The size of the change decides the process" of the [agent file template](core/templates/agent-file.md), copied into your own `CLAUDE.md` or `AGENTS.md`, keeps small changes out of its full flow) and rtk (compresses command output; optional, offered once).

The check itself only reads: it writes no file and runs no installer, `mix` or network call. A no is recorded with `buenzli setup decline <item> [--root <dir>] [--for v<X.Y>]` (`--for`: only while the plugin has that minor version); `buenzli setup reset [<item> [--root <dir>]]` forgets it (typed in a terminal, add `--data-dir <plugin data folder>`; without it the command says that the plugin's record stays). Without a plugin data folder the no is kept in `.claude/buenzli-setup-declines` in the project: git-ignore that file (it holds local paths, and a committed machine record would silence that item for every clone). Opt-outs: `BUENZLI_SETUP_CHECK=off`, or an empty file `.claude/buenzli-setup-check-off` at the Git root or the stack's root. Details: [core/hooks/README.md](core/hooks/README.md#setup-check).

- Three skills do the larger changes on a branch of their own, after a yes, and never merge or push: `rules-migrate` (hand-copied rules to generated ones), `docs-migrate` ([docs format](#docs-format)) and `spec-upgrade` ([spec phase](#spec-phase)). A no is recorded in `buenzli.toml` (`choice = "own"`).
- For a review of the architecture no skill is needed: one sentence worked better than a skill, see [Review of the architecture](core/process/working-with-agents.md#10-review-of-the-architecture-on-request).
- One skill runs only on request: `find-faults` searches one area for what a user can meet that is wrong, brings the faults together by the structural cause that let them happen, and changes nothing.
- The decline command writes the plugin's data folder, outside the workspace: a sandboxed shell (Codex workspace-write, Claude Code's sandbox) may refuse it or ask first. Two decline calls at the same moment may lose one record; run the command again.
- The plugin reads projects pinned within the last two minor releases (0.15 to 0.16); outside that range the item names the fix (`buenzli refresh` for a pin it can move, else bump the pin by hand; or update the plugin) ([ADR 0009](docs/decisions/0009-supported-version-range.md)). Inside it an optional item asks whether to refresh a pin of an older minor version; a no holds for the plugin's current minor version ([ADR 0011](docs/decisions/0011-rule-refresh-on-a-branch.md)). With `[refresh] auto = true` every older final pin is refreshed without a question ([Move a project's rules](#install)).
- The Adopt section of each stack README ([Elixir](stacks/elixir/README.md#adopt), [Android](stacks/android/README.md#adopt), [Go](stacks/go/README.md#adopt), [Rust](stacks/rust/README.md#adopt)) lists the same steps for doing them by hand.

Steps that stay manual, each with its reason:

- **Install the plugin**: a plugin cannot install itself.
- **Update the plugin**: auto-update is off by default for third-party marketplaces. For an out-of-range item the setup check prints the update command and the agent runs it after a yes; it is manual only where the harness refuses it.
- **Team settings**: a plugin enabled in the project's `.claude/settings.json` loads only after it is installed on that machine, project marketplaces load only after the user trusts the folder, and cloud sessions skip `extraKnownMarketplaces`. The setup check offers to add `extraKnownMarketplaces` and `enabledPlugins` so teammates get the install prompt; each teammate still installs once.
- **Codex hook trust**: approve the hooks in `/hooks` after every install and update. Untrusted hooks are skipped (`codex exec` says nothing), and the setup check is one of them, so it cannot say it; this README and the release notes do.
- **OS prompts**: none expected on macOS (an unsigned binary started by a shell ran in the check on a runner; not tested interactively). Windows SmartScreen is checked on a real machine after 0.5.0.

## What the plugin does

| Part | Holds |
|---|---|
| core ([core/hooks](core/hooks/README.md)) | always on: the setup check; a rule digest injected into subagents (Codex: also at session start, and the rules a patched file matches); a rule-delivery log; the spec hook ([spec phase](#spec-phase)); the skills `rules-migrate`, `docs-migrate` and `spec-upgrade` |
| Elixir ([stacks/elixir/hooks](stacks/elixir/hooks/README.md)) | on only in a project with a `mix.exs`: Credo on the changed lines after each edit (Codex: after `apply_patch` and shell commands); the Elixir setup items; a flow-table reminder; the skills `adopt` and LiveView data flow (Codex: also `agent-buenzli-elixir`) |
| Go ([stacks/go/hooks](stacks/go/hooks/README.md)) | on only in a Go project (`go.mod` or `go.work`): `gofmt` and `go vet` on the changed lines after an edit or a shell command; staticcheck before the agent's `git commit`; the Go setup items. Advisory only, never blocks |
| Rust ([stacks/rust/hooks](stacks/rust/hooks/README.md)) | on only in a Rust project (`Cargo.toml`): `rustfmt` on the changed lines after an edit or a shell command; Clippy, and cargo-deny where the project has a `deny.toml`, before the agent's `git commit`; the Rust setup items. Advisory only, never blocks |

A project runs either the plugin hooks or its own copies of them, never both. `buenzli explain <harness> <event> < payload.json` reports what the hooks would do for a hook payload (root, stacks, hooks and their decisions) without doing it.

## Rule delivery

A rule an agent never sees does not exist. Rules live as path-scoped files in the project's `.claude/rules/`, each with `paths:` globs, so Claude Code loads a rule file when an agent reads or edits a matching file, also in subagents. The files are generated from a pinned release of this repo and never edited by hand:

- Elixir: `mix buenzli.rules_sync` (sources and globs from `buenzli.toml` at the project root; it also writes the core rules; `--check` for CI).
- Other stacks: `buenzli fetch-rules` (reads `buenzli.toml`; `--init --stack <name>` writes a first one; `--check` for CI).

Both write the same generated header and a `glob-table.json`, and both refuse to overwrite a hand-written file at a generated name. The why, the how and both formats: [core/process/rule-delivery.md](core/process/rule-delivery.md).

### CI and machines without the plugin

Hooks run the plugin's binary; every gate runs the binary your project pins, so a CI result never depends on the plugin version a developer has installed ([ADR 0008](docs/decisions/0008-gates-run-the-project-pinned-binary.md)). The setup check offers the CI step. The pinned binary is checked against the `SHA256SUMS` of the tagged commit; nothing runs without that check unless you set `BUENZLI_BIN_UNVERIFIED=1`.

- **Elixir:** no setup action needed; the CI step is `mix buenzli.rules_sync --check`, which downloads the binary of the pinned version into `_build/<env>/buenzli/<version>/` and checks it. It needs network on first use and honours `HTTPS_PROXY` and `NO_PROXY`. With no network, set `BUENZLI_BIN` to a binary that matches `SHA256SUMS`.
- **Other stacks, GitHub Actions:** `uses: Che4ter/agent-buenzli/setup@<40-hex commit sha of the release tag> # v<version>`. Inputs `version`, `verify-attestation` (default `"true"`), `repository`, `token`; output `path`. The pinned commit is the trust anchor.
- **Other stacks, any machine:** `sh install.sh --version <version> --dir <dir>` (POSIX sh) or `install.ps1 -Version <version> -Dir <dir>` (PowerShell 5.1 or 7, also under Constrained Language Mode). Exit 0 installed, 1 verification failed, 2 usage or download problem. The scripts never edit `PATH`.
- **By hand:** download the asset and `SHA256SUMS` of the tag, then `sha256sum -c --ignore-missing SHA256SUMS` (macOS: `shasum -a 256 -c --ignore-missing SHA256SUMS`).
- **Project-local binary (the spec gate):** the pre-commit line the setup check offers runs `buenzli` from `PATH`, else `.tools/buenzli/buenzli`, and without either stops the commit with one line naming the install command. Install it from the project's own setup script with `sh setup/install.sh --version <version> --dir .tools/buenzli` and keep `.tools/` out of Git (`.gitignore`). A fresh linked worktree has no `.tools/`: install there too, or put `buenzli` on `PATH`. On Windows the installer writes `buenzli.exe`.
- **Azure DevOps (example, not tested in this repo):** install the pinned release into a cached folder, then check the rules. `setup/install.sh` comes from a checkout of the release tag, and the cache key holds the version, so a new version fetches again.

```yaml
resources:
  repositories:
    - repository: agent-buenzli
      type: github
      name: Che4ter/agent-buenzli
      ref: refs/tags/v<version>
      endpoint: <your GitHub service connection>
variables:
  buenzliVersion: "<version>"
steps:
  - checkout: self
  - checkout: agent-buenzli   # the repository resource above, at the tag v<version>
  - task: Cache@2
    inputs:
      key: 'buenzli | "$(buenzliVersion)" | "$(Agent.OS)"'
      path: $(Pipeline.Workspace)/buenzli
      cacheHitVar: BUENZLI_CACHED
  - script: sh $(Pipeline.Workspace)/s/agent-buenzli/setup/install.sh --version $(buenzliVersion) --dir $(Pipeline.Workspace)/buenzli
    condition: ne(variables.BUENZLI_CACHED, 'true')
    displayName: Install buenzli
  - script: $(Pipeline.Workspace)/buenzli/buenzli fetch-rules --check --root .
    workingDirectory: $(Build.SourcesDirectory)/<your-repo>
    displayName: Check the rules
```

**Verify the binary.** Every plugin tree carries the Go source it is built from as `src/`. `scripts/verify-binaries [--sums FILE] [<folder>]` rebuilds the six release targets from a checkout of the release tag `v<X.Y.Z>` (or from a plugin's `src/`, with `--sums` and the release's `SHA256SUMS`) and compares each digest, and a folder of downloaded binaries when one is given; `gh attestation verify <file> --repo Che4ter/agent-buenzli` checks the build provenance. The build is reproducible, and every hook log line carries the binary's `version`. Details: [core/process/rule-delivery.md](core/process/rule-delivery.md) and [core/process/public-release.md](core/process/public-release.md).

## Spec phase

A spec is checked before a plan is written, because a missing flow is cheapest to find there. The rules are in [core/rules/core-spec.md](core/rules/core-spec.md) (SPEC-01 to SPEC-10): every spec carries a flow table (screens, actors, data flow) or says it is not applicable (a project without a UI, `[spec] ui = false`, carries the "Structure and boundaries" table or its not-applicable line in place of the flow table), the names in it resolve in the code, each mechanism names a reference module ([mechanism register](core/templates/mechanism-register.md)), each flow has one plan task with a trace test and a query-count test, and a spec commit carries no code. [core/templates/reference-spec.md](core/templates/reference-spec.md) is a worked example.

- **Checker:** `buenzli spec-check [--root DIR] <spec.md>...` (SPEC-01 or SPEC-10, SPEC-02), `--plan <plan.md>` (SPEC-08) and `--staged` (SPEC-09 and every staged spec and plan). Exit 0 no findings, 1 findings, 2 usage error, 3 a file could not be checked. It only reads; where its stack has no resolver, a name check is a note, not a finding. `[spec]` in `buenzli.toml` sets the globs ([core/process/rule-delivery.md](core/process/rule-delivery.md), section 5). Elixir: `mix buenzli.spec_check`.
- **Hook:** after an edit of a spec or plan the plugin answers the findings as context (advisory, never blocks).
- **Gate offer:** the setup check offers an optional pre-commit line that refuses a spec committed together with code.
- **Review stage:** an agent reviews the spec against [core/process/spec-review.md](core/process/spec-review.md) before the plan ([core/process/working-with-agents.md](core/process/working-with-agents.md)).

## Docs format

[core/docs-approach/README.md](core/docs-approach/README.md) is docs format 1. `buenzli docs inventory [--root DIR] [--json]` detects a project's docs against it, `buenzli docs check [--root DIR]` is its guard for tests or CI (exit 0 clean, 1 findings, 2 usage error; one line `<path>:<line>: <rule>: <message>` per finding), `buenzli docs template --list | <name>` prints a template of [core/templates/](core/templates/) from the binary. All three only read.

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

The repo has one release version: the line in `VERSION` (tag `v<X.Y.Z>`), equal in every `plugin.json`, in `@version` of `stacks/elixir/checks/mix.exs`, in the newest heading of the root `CHANGELOG.md` and in the marker on line 1 of this file (`<!-- checked: v<X.Y.Z> -->`, checked by `scripts/check-plugin-version`). A project pins a release tag (the Elixir dependency's `tag:`, `ref` in `buenzli.toml`) and sees nothing new until it bumps; the plugin reads pins of the last two minor releases. The root `CHANGELOG.md` has one section per release; each final release since 0.5.0 has an `Upgrading from <previous>` subsection (the steps a consumer takes) and one subsection per area (core, elixir, go, android, rust, harnesses); each entry for a check records its expected baseline effect, and a marker-grammar change comes with a migration script. The per-area changelogs are frozen at 0.4.0.

Rule ids (`LV-11`, `ECTO-11`, `KT-03`, ...) are permanent: never renumbered or reused. Each document apart from this README carries a dated status line; "draft v0.x" there means the wording may still change, not that the rule is untested.

## Contributing

Contributions arrive as issues, not pull requests: this public repository is an export of a private workspace, and its `main` is overwritten by every export. [CONTRIBUTING.md](CONTRIBUTING.md) says what a good rule, check or bug issue contains; security problems go through [SECURITY.md](SECURITY.md).

Agents working in the private workspace read [CLAUDE.md](CLAUDE.md): the contracts (permanent rule ids, the marker grammar, the generated-rules formats, names), how to test, and the path for turning a learning into a rule or a check. A new check needs tests with hit, non-hit and marker cases, and becomes hard only at 80 % measured precision with at least 5 classified hits (the rule, with its exception for project-specific checks: [stacks/elixir/checks/README.md](stacks/elixir/checks/README.md#precision); process: [core/process/checks.md](core/process/checks.md)). Nothing from a private project goes into a proposal: no names, paths or code.

The toolchains (Erlang/OTP, Elixir, Go) are pinned in `.tool-versions`; install them with mise or asdf. CI uses the same versions. The Rust version stands in `harnesses/toolchains.txt`, because a row in `.tool-versions` would make mise install Rust for everybody; only the Rust suites need it.

The export tooling (`scripts/public-release`, `scripts/export-stage`, `scripts/denylist-scan`) is maintainer tooling published for transparency; it needs private lists and does not run in a clone.

## License

MIT, see [LICENSE](LICENSE).

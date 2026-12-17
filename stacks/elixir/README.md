# stacks/elixir (Elixir, Phoenix, LiveView, Ecto, OTP)

Shared guardrails for agent-built Elixir/Phoenix/LiveView projects: rule texts, Credo checks, generators, test support, Claude Code hooks and skills. Neutral process (how to run agents, plans, reviews, rule delivery) lives in `core/` of this repo; this folder holds what is Elixir-specific.


| Folder | What |
|---|---|
| `rules/` | path-scoped rule files (`paths:` frontmatter with `my_app` placeholders, `digest.md` included) that `mix buenzli.rules_sync` writes into a project's `.claude/rules/` |
| `checks/` | mix package `:buenzli_elixir`: Credo checks with tests, baseline ratchet, generators, test support; a git dep (dev/test only, pinned by a commit sha, see Adopt) |
| `modules/` | opt-in rule files with a "Use when" section (oban, pubsub-payload vs pubsub-ping-reread, gen-auth exceptions, i18n, accessibility, ...) |
| `hooks/` | the Credo hook and the setup check of plugin `agent-buenzli` ([hooks/README.md](hooks/README.md)); `stack.toml` declares them; the Claude tree and the Codex package are built from them (and from core) in `harnesses/` |
| `skills/` | the skills of plugin `agent-buenzli` (`adopt`, `phoenix-liveview-dataflow`; [skills/README.md](skills/README.md)); no rules: plugins cannot ship them |
| `CHANGELOG.md` | every new or tightened check with its baseline effect; marker-grammar changes with their migration script |


## Adopt

In this order, in the project:

1. **Dependency.** Add `:buenzli_elixir` pinned by the newest release tag that is not a `-rc` candidate (the adopt skill's command: `git ls-remote --tags --refs https://github.com/Che4ter/agent-buenzli.git 'v*' | grep -v -- '-' | sort -t/ -k3 -V | tail -n 1`), `git: "https://github.com/Che4ter/agent-buenzli.git", tag: "v<version>", depth: 1, subdir: "stacks/elixir/checks"`, as in [checks/README.md](checks/README.md#install) (the only copy of the pin).
2. **Credo config.** Copy `checks/config.credo.exs.example` to `config/.credo.exs`, replace `MyApp`/`my_app`, and enable the checks that fit the project (a check that is not enabled reports nothing, also in the hook).
3. **Baseline.** `mix buenzli.credo_baseline --write` holds existing sites in `config/buenzli_baseline.exs`; counts there only fall ([checks/README.md](checks/README.md#baseline)).
4. **Modules.** Pick the opt-in modules from [modules/README.md](modules/README.md) (exactly one pubsub module).
5. **Rules.** The mix task runs `buenzli fetch-rules` for the config and the core rules. It downloads the binary of the pinned version on first use, checks it against `SHA256SUMS` and caches it in `_build/<env>/buenzli/<version>/` (network needed once; `HTTPS_PROXY` and `NO_PROXY` are honoured). `BUENZLI_BIN` names a binary of your own instead; it is checked too unless `BUENZLI_BIN_UNVERIFIED=1`. No Python is needed. Create `buenzli.toml` at the project root, minimal form (no `repo` or `ref`: `mix.lock` pins the dependency, whose checkout is the playbook):

   ```toml
   stacks  = ["elixir"]
   otp_app = "my_app"

   [elixir]

   [[elixir.files]]
   name    = "digest.md"
   sources = ["stacks/elixir/rules/digest.md"]

   [[elixir.files]]
   name    = "elixir.md"
   sources = ["stacks/elixir/rules/elixir.md"]
   paths   = ["lib/**", "test/**", "config/**"]

   [[elixir.files]]
   name    = "review.md"
   sources = ["stacks/elixir/rules/review.md"]
   paths   = ["docs/**/specs/*.md", "docs/**/plans/*.md"]
   ```

   The full list of rule files and modules with their globs is [checks/buenzli.toml.example](checks/buenzli.toml.example) (contract: [core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 5). Run `mix buenzli.rules_sync`. It writes `.claude/rules/*.md` and `glob-table.json` from the dependency, the upstream usage rules and your `rules/house/` overlays, and the core rules (`core-*.md`) from the same checkout; add `mix buenzli.rules_sync --check` to CI (both run from the project root). A write also deletes generated files the config no longer produces. The paths come from your config, so no `my_app` rewrite is needed. A `rules:` key left in `mix.exs` makes the task exit 2 (follow the "Migration (old -> new)" table in the 0.4.0 entry of [CHANGELOG.md](../../CHANGELOG.md)). Fallback without the task: the hand copy in [rules/README.md](rules/README.md); a project with hand-copied playbook rule files in `.claude/rules/` (names as in `rules/` and `modules/`, e.g. `digest.md`, each holding a playbook rule id; with or without the dependency) and no `glob-table.json` gets no setup-check message, other `.md` files there do not count.
6. **Core rules.** Written by step 5; nothing to do (`core = false` in `buenzli.toml` leaves them out).
7. **Plugins.** Install `agent-buenzli` ([root README](../../README.md#install)).
8. **Verify.** Start a fresh session, edit one file per layer, and check with the `instructions-log` hook that each layer's rule files loaded ([core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 3); `mix credo --strict` and `mix test --warnings-as-errors` pass. Until `MyApp`/`my_app` is replaced in `config/.credo.exs`, expect "still the placeholder" issues from the checks that name a param; they are not errors in the project, they say which param to set (see [checks/README.md](checks/README.md#placeholder-params)).

New rule files follow [core/templates/rule-file-template.md](../../core/templates/rule-file-template.md).

**Entry rule for checks:** a check in `checks/` fails a run only at ≥80% measured precision in every consuming project (recorded privately per project) and cites an official source.

**Rule load per edit** (2026-12-17, 0.7.0): the bytes of the generated files whose globs match the edited path, core files and headers included, with every rule file of `checks/buenzli.toml.example` and no opt-in module (measured with the repo's `scripts/ruleload`; a real `mix buenzli.rules_sync` writes the same bytes). A LiveView edit (`lib/my_app_web/live/*.ex`) loads 64579 bytes before 0.7.0 and 66381 after; a context edit (`lib/my_app/*.ex`) 49518 and 54678; a spec or plan 22533 and 27048. 0.7.0 adds `core-structure.md`, `core-fs.md`, ELX-07 and ELX-08 and the review entry file `review.md`, and moves the id-less LiveView self-review checklist from `liveview.md` to `review.md` (off the LiveView edit, onto specs and plans); no Elixir rule moved, because a Credo check is chosen per project (Adopt step 2) and does not stand in for the rule text. The aim of 30 % less was dropped for 0.7.0 by the owner; a real reduction is planned for 0.8. On Codex a spec or plan edit is not cut: `path_rules` sends `choosing-the-tool.md`, `core-spec.md` and `review.md` (about 21,000 code points, under its cap of 24,000), and the digest (about 6,000 code points) arrives at session start; the 27048 bytes (27014 code points) count both.

**Rule ids and markers:** ids (`LV-`, `ECTO-`, `FP-`, `OTP-`, ...; `core/id-prefixes.txt`) are permanent and never renumbered. Markers have three forms: `# <kind>-ok: <reason>`, `# unsafe-ok: <category>: <reason>` and `# rescue-ok: <boundary>: <reason>` (HEEx: `<%!-- <kind>-ok: <reason> --%>`), read only through `Common.marked?/3`; a check's legacy spellings are its `marker_aliases:` param.


**Contributing:** issues only, see [CONTRIBUTING.md](../../CONTRIBUTING.md); agents see the root [CLAUDE.md](../../CLAUDE.md) ("Contributing a learning").

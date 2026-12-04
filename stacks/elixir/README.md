# stacks/elixir (Elixir, Phoenix, LiveView, Ecto, OTP)

Shared guardrails for agent-built Elixir/Phoenix/LiveView projects: rule texts, Credo checks, generators, test support, Claude Code hooks and skills. Neutral process (how to run agents, plans, reviews, rule delivery) lives in `core/` of this repo; this folder holds what is Elixir-specific.


| Folder | What |
|---|---|
| `rules/` | path-scoped rule files (`paths:` frontmatter with `my_app` placeholders, `digest.md` included) that `mix guardrails.rules_sync` writes into a project's `.claude/rules/` |
| `checks/` | mix package `:phoenix_guardrails`: Credo checks with tests, baseline ratchet, generators, test support; a git dep (dev/test only, pinned by a commit sha, see Adopt) |
| `modules/` | opt-in rule files with a "Use when" section (oban, pubsub-payload vs pubsub-ping-reread, gen-auth exceptions, i18n, accessibility, ...) |
| `plugin/` | Claude Code plugin `buenzli-elixir`: Credo hook and LiveView skill (no rules: plugins cannot ship them) |
| `codex/` | the Codex package of plugin `buenzli-elixir` (same version and tag): sources, `package-sources.txt` and `build`, which assembles the package into a directory a local Codex marketplace entry points at ([codex/README.md](codex/README.md)) |
| `CHANGELOG.md` | every new or tightened check with its baseline effect; marker-grammar changes with their migration script |


## Adopt

In this order, in the project:

1. **Dependency.** Add `:phoenix_guardrails` pinned by a commit sha (the latest of `main`; a stack tag scheme is not decided yet), as in [checks/README.md](checks/README.md#install) (the only copy of the pin).
2. **Credo config.** Copy `checks/config.credo.exs.example` to `config/.credo.exs`, replace `MyApp`/`my_app`, and enable the checks that fit the project (a check that is not enabled reports nothing, also in the hook).
3. **Baseline.** `mix guardrails.credo_baseline --write` holds existing sites in `config/guardrails_baseline.exs`; counts there only fall ([checks/README.md](checks/README.md#baseline)).
4. **Modules.** Pick the opt-in modules from [modules/README.md](modules/README.md) (exactly one pubsub module).
5. **Rules.** Add a `rules:` key to the keyword list `project/0` returns in `mix.exs`, minimal form (no `playbook:` key: the default is the dependency's checkout):

   ```elixir
   def project do
     [
       app: :my_app,
       deps: deps(),
       rules: [
         files: [
           {"digest.md", sources: ["stacks/elixir/rules/digest.md"], paths: []},
           {"elixir.md",
            sources: ["stacks/elixir/rules/elixir.md"],
            paths: ["lib/**", "test/**", "config/**"]}
         ]
       ]
     ]
   end
   ```

   The full list of rule files and modules with their globs is [checks/rules.config.exs.example](checks/rules.config.exs.example) (contract: [core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 5). Run `mix guardrails.rules_sync`. It writes `.claude/rules/*.md` and `glob-table.json` from the dependency, the upstream usage rules and your `rules/house/` overlays; add `mix guardrails.rules_sync --check` to CI (both run from the project root). A write also deletes generated files the config no longer produces. The paths come from your config, so no `my_app` rewrite is needed. Fallback without the task: the hand copy in [rules/README.md](rules/README.md); a project with hand-copied playbook rule files in `.claude/rules/` (names as in `rules/` and `modules/`, e.g. `digest.md`, each holding a playbook rule id; with or without the dependency) and no `glob-table.json` gets no setup-check message, other `.md` files there do not count.
6. **Core rules.** `rules_sync` does not deliver `core/rules/core-*.md`; `core/scripts/fetch-rules` does, in core-only mode. Write `.claude/buenzli.toml` with `repo`, `ref` (the pin of the dependency), `stacks = []`, `core_stack = "elixir"` and `otp_app = "<otp_app>"`, then run `fetch-rules` from a playbook clone at the pinned sha (the recipe, with the commands, the files to commit and the CI `--check`, is in [core/rules/README.md](../../core/rules/README.md), "Elixir: the playbook clone and the command"; an umbrella sets `paths` overrides there too); rerun it on a pin bump (the table entries of `rules_sync` are kept; [core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 5, and [core/rules/README.md](../../core/rules/README.md)).
7. **Plugins.** Install `buenzli-core` and `buenzli-elixir` ([root README](../../README.md#install)).
8. **Verify.** Start a fresh session, edit one file per layer, and check with the `instructions-log` hook that each layer's rule files loaded ([core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 3); `mix credo --strict` and `mix test` pass. Until `MyApp`/`my_app` is replaced in `config/.credo.exs`, expect "still the placeholder" issues from the checks that name a param; they are not errors in the project, they say which param to set (see [checks/README.md](checks/README.md#placeholder-params)).

New rule files follow [core/templates/rule-file-template.md](../../core/templates/rule-file-template.md).

**Entry rule for checks:** a check in `checks/` fails a run only at ≥80% measured precision in every consuming project (recorded privately per project) and cites an official source.

**Rule ids and markers:** ids (`LV-`, `ECTO-`, `FP-`, `OTP-`, ...; `core/id-prefixes.txt`) are permanent and never renumbered. Markers have three forms: `# <kind>-ok: <reason>`, `# unsafe-ok: <category>: <reason>` and `# rescue-ok: <boundary>: <reason>` (HEEx: `<%!-- <kind>-ok: <reason> --%>`), read only through `Common.marked?/3`; a check's legacy spellings are its `marker_aliases:` param.


**Contributing:** issues only, see [CONTRIBUTING.md](../../CONTRIBUTING.md); agents see the root [CLAUDE.md](../../CLAUDE.md) ("Contributing a learning").

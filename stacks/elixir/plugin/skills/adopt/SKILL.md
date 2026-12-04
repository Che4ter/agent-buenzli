---
name: adopt
description: Use when a project has the buenzli-elixir plugin but not the Mix dependency :phoenix_guardrails (the SessionStart check says so), or when the user asks to set up the guardrails, Credo checks or generated .claude/rules in an Elixir project. A checklist with the exact commands; confirms with the user before it touches mix.exs.
---

# Adopt :phoenix_guardrails

The steps are the "Adopt" section of `stacks/elixir/README.md` in the agent-buenzli repository (https://github.com/Che4ter/agent-buenzli); this is the checklist for an agent. Details live there, not here: [Adopt](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/README.md#adopt), [package README](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md#install).

## 0. Confirm first

Tell the user everything the later steps change and wait for a yes: `mix.exs` and `mix.lock`, the config files (`config/.credo.exs`, `config/guardrails_baseline.exs`), the generated `.claude/rules/` (and the hand-copied core rules), CI, a scratch clone of the playbook outside the project (step 6), the setup for the current host (step 7, including plugin scope and any settings edits) and any commits. Each commit and the plugin install are done only after the user says yes to that one. Work on a branch. Do not touch anything on a no; offer to silence the session check instead (`BUENZLI_SETUP_CHECK=off`, or an empty file `.claude/buenzli-setup-check-off`). Resume at the first step whose output is missing when the project is half-way: the dependency is in `mix.exs` (step 1), `config/.credo.exs` exists (step 2), `config/guardrails_baseline.exs` exists (step 3), the `rules:` key is in `mix.exs` (step 4), the configured Elixir rule files have a `GENERATED v1 by mix guardrails.rules_sync` header and `.claude/rules/glob-table.json` exists (step 5). Core rule generation can also create this table. Check the Elixir files themselves before skipping step 5.

## 1. Dependency

Find the latest commit of `main` (the pin; there is no tag scheme):

```sh
git ls-remote https://github.com/Che4ter/agent-buenzli.git refs/heads/main
```

Add the dependency to `deps/0` in `mix.exs` with that sha as `ref`: take the spec, with its `sparse:` and `subdir:` options and the `:credo` line, from [checks/README.md#install](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md#install), the only copy of the pin; do not retype it from memory. Then fetch:

```sh
mix deps.get
```

(Keep an existing `:credo` entry; the package needs `~> 1.7` and Elixir `~> 1.18`.) For an umbrella, put it in the root `mix.exs`.

## 2. Credo config

Copy `deps/phoenix_guardrails/stacks/elixir/checks/config.credo.exs.example` (a sparse git dependency keeps the repo layout under `deps/phoenix_guardrails/`) to `config/.credo.exs`, replace `MyApp`/`my_app` with the project's names, and keep only the checks that fit (a check that is not enabled reports nothing, also in the hook); ask the user which fit. Every placeholder name in the file (for example `MyApp.TimeSource.utc_now`, `MyApp.Accounts.display_name`) must become a real module or function of the project, or the line is removed: never a mechanical `MyApp` rename. In an umbrella the globs refer to each app's paths (`apps/<app>/lib/...`).

## 3. Baseline

```sh
mix guardrails.credo_baseline --write
```

Existing sites go into `config/guardrails_baseline.exs`; its counts only fall from then on.

## 4. Modules and rules config

Read `modules/README.md` of the stack (https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/modules/README.md) and pick the opt-in modules with the user (exactly one pubsub module). Add the `rules:` key to the keyword list `project/0` returns in `mix.exs`: the minimal form and the full list of rule files with their globs are in the README's Adopt step 5 and in `deps/phoenix_guardrails/stacks/elixir/checks/rules.config.exs.example` (replace `my_app`; no `playbook:` key). The same rule as step 2 applies to every name and glob copied from the examples: real names only, and in an umbrella paths as `apps/<app>/lib/**`.

## 5. Generate the rules

```sh
mix guardrails.rules_sync
```

It writes `.claude/rules/*.md` and `glob-table.json`; propose the commit to the user and make it only after a yes. When the project has CI, add `mix guardrails.rules_sync --check` to it (run from the project root; exit 1 is drift, exit 2 a config error).

## 6. Core rules (fetch-rules, core-only)

`rules_sync` does not deliver `core/rules/core-*.md`; `core/scripts/fetch-rules` does, in core-only mode. Write `.claude/buenzli.toml` with the same `repo` and `ref` as the dependency, `stacks = []`, `core_stack = "elixir"` and `otp_app = "<otp_app>"` (section "Core rules for Elixir" of https://github.com/Che4ter/agent-buenzli/blob/main/core/process/rule-delivery.md). Then follow "Elixir: the playbook clone and the command" in https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/README.md (Python >= 3.11.4); in short, from the project root: `sha=$(grep '"phoenix_guardrails"' mix.lock | grep -oE '[0-9a-f]{40}' | head -1)`, clone the playbook, check out `$sha`, and run `BUENZLI_CHECKOUT=<clone> <clone>/core/scripts/fetch-rules --root .`. An umbrella sets `[overrides."core-<x>.md"] paths` per file. It writes `.claude/rules/core-*.md` and keeps the `glob-table.json` entries of step 5; commit the output, add `fetch-rules --check` to CI, and rerun it on every pin bump.

## 7. Plugins

For Codex adoption, use the [Codex packaging and hook setup](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/codex/README.md). Start Codex in the target worktree and review its hook trust prompts.

In Claude Code, follow the steps below. Install `buenzli-core` and `buenzli-elixir` when they are missing, after asking the user (scope and the `.claude/settings.json` edit included). The commands, from the [root README install section](https://github.com/Che4ter/agent-buenzli#install):

```sh
claude plugin marketplace add Che4ter/agent-buenzli
claude plugin install buenzli-core@agent-buenzli --scope project
claude plugin install buenzli-elixir@agent-buenzli --scope project
```

and, to commit for every checkout, `extraKnownMarketplaces` (`agent-buenzli`, source github `Che4ter/agent-buenzli`) and `enabledPlugins` (`buenzli-core@agent-buenzli`, `buenzli-elixir@agent-buenzli`) in `.claude/settings.json`; propose that commit. `buenzli-core` carries the `instructions-log` hook that step 8 uses.

## 8. Verify

```sh
mix credo --strict
mix test
```

Credo stays silent on a configured module or function name that matches nothing, so check each name copied into `config/.credo.exs` and the `rules:` globs yourself: grep the project for the module (for example `grep -rn 'defmodule MyModule' lib`) and for each glob that it matches files.

Until `MyApp`/`my_app` is replaced in `config/.credo.exs`, "still the placeholder" issues are expected; they name the param to set. In Claude Code, start a fresh session and use the `instructions-log` hook (step 7) to confirm delivery of the rule files for each layer. In Codex, confirm subagent digest delivery in the instruction log and have the agent read the matching path-scoped rule files explicitly. For generated Elixir rules, the setup check expects the dependency, generated files and `.claude/rules/glob-table.json`.

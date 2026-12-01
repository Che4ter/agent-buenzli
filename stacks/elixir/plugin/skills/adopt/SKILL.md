---
name: adopt
description: Use when a project has the buenzli-elixir plugin but not the Mix dependency :phoenix_guardrails (the SessionStart check says so), or when the user asks to set up the guardrails, Credo checks or generated .claude/rules in an Elixir project. A checklist with the exact commands; confirms with the user before it touches mix.exs.
---

# Adopt :phoenix_guardrails

The steps are the "Adopt" section of `stacks/elixir/README.md` in the agent-buenzli repository (https://github.com/Che4ter/agent-buenzli); this is the checklist for an agent. Details live there, not here: [Adopt](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/README.md#adopt), [package README](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md#install).

## 0. Confirm first

Tell the user what will change (`mix.exs`, `mix.lock`, `config/.credo.exs`, `config/guardrails_baseline.exs`, `.claude/rules/`, CI) and wait for a yes. Work on a branch. Do not touch anything on a no; offer to silence the session check instead (`BUENZLI_SETUP_CHECK=off`, or an empty file `.claude/buenzli-setup-check-off`). Resume at the first step whose output is missing when the project is half-way: the dependency is in `mix.exs` (step 1), `config/.credo.exs` exists (step 2), `config/guardrails_baseline.exs` exists (step 3), the `rules:` key is in `mix.exs` (step 4), `.claude/rules/glob-table.json` exists (step 5). The session check only knows about the dependency and the glob table.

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

Copy `deps/phoenix_guardrails/stacks/elixir/checks/config.credo.exs.example` (a sparse git dependency keeps the repo layout under `deps/phoenix_guardrails/`) to `config/.credo.exs`, replace `MyApp`/`my_app` with the project's names, and keep only the checks that fit (a check that is not enabled reports nothing, also in the hook).

## 3. Baseline

```sh
mix guardrails.credo_baseline --write
```

Existing sites go into `config/guardrails_baseline.exs`; its counts only fall from then on.

## 4. Modules and rules config

Read `modules/README.md` of the stack (https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/modules/README.md) and pick the opt-in modules with the user (exactly one pubsub module). Add the `rules:` key to the keyword list `project/0` returns in `mix.exs`: the minimal form and the full list of rule files with their globs are in the README's Adopt step 5 and in `deps/phoenix_guardrails/stacks/elixir/checks/rules.config.exs.example` (replace `my_app`; no `playbook:` key).

## 5. Generate the rules

```sh
mix guardrails.rules_sync
```

It writes `.claude/rules/*.md` and `glob-table.json`; commit the output. When the project has CI, add `mix guardrails.rules_sync --check` to it (run from the project root; exit 1 is drift, exit 2 a config error).

## 6. Core rules by hand

`rules_sync` does not deliver `core/rules/core-*.md`. Copy them from the same pinned commit as described in `core/rules/README.md`, "Getting them into a project" (https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/README.md), and re-copy on every pin bump.

## 7. Plugins

Install `buenzli-core` and `buenzli-elixir` when they are missing (https://github.com/Che4ter/agent-buenzli#install). `buenzli-core` carries the `instructions-log` hook that step 8 uses.

## 8. Verify

```sh
mix credo --strict
mix test
```

Until `MyApp`/`my_app` is replaced in `config/.credo.exs`, "still the placeholder" issues are expected; they name the param to set. Then ask the user to start a fresh session, edit one file per layer, and check with the `instructions-log` hook of `buenzli-core` (step 7) that each layer's rule files loaded. The session check stays silent once the dependency and `.claude/rules/glob-table.json` exist.

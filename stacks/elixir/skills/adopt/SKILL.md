---
name: adopt
description: Use when a project has the agent-buenzli plugin but not the Mix dependency :buenzli_elixir (the session-start setup check says so), or when the user asks to set up the guardrails, Credo checks or generated .claude/rules in an Elixir project. A checklist with the exact commands; confirms with the user before it touches mix.exs.
---

# Adopt :buenzli_elixir

The steps are the "Adopt" section of [stacks/elixir/README.md](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/README.md) in the agent-buenzli repository; this is the checklist for an agent. Details live there, not here: [Adopt](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/README.md#adopt), [package README](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md#install).

## 0. Confirm first

Tell the user everything the later steps change and wait for a yes: `mix.exs` and `mix.lock`, the config files (`config/.credo.exs`, `config/buenzli_baseline.exs`), `buenzli.toml` at the project root, the generated `.claude/rules/` (the core rules too: `mix buenzli.rules_sync` writes them, nothing is copied by hand and no clone of the playbook is made), CI, the setup for the current host (step 7, including plugin scope and any settings edits), lines of `AGENTS.md` (step 9, asked there) and any commits. Each commit and the plugin install are done only after the user says yes to that one. Work on a branch. Do not touch anything on a no; offer to silence the session check instead: record the no with the decline command the setup check printed for the item (`buenzli setup decline <item> --root <root>`; it writes the plugin's data folder, so the shell may ask for permission), or set `BUENZLI_SETUP_CHECK=off`, or create an empty file `.claude/buenzli-setup-check-off`. The setup check drives the order: it lists `elixir.package` first (steps 0 to 3), then `elixir.config` (step 4), `elixir.rules` (step 5), `elixir.ci` (step 5, CI) and `elixir.version`; do the step of the item it lists. Resume at the first step whose output is missing when the project is half-way: the dependency is in `mix.exs` (step 1), `config/.credo.exs` exists (step 2), `config/buenzli_baseline.exs` exists (step 3), `buenzli.toml` exists at the root (step 4), the configured Elixir rule files have a `GENERATED v1 by mix buenzli.rules_sync` header and `.claude/rules/glob-table.json` exists (step 5). The table can exist without the Elixir files (the core rules also write it), so check the Elixir files themselves before skipping step 5. Step 5 needs the `buenzli` binary: the package downloads and checks it on first use, so tell the user it needs network once (`HTTPS_PROXY` and `NO_PROXY` are honoured). If `BUENZLI_BIN` is set, it must be an absolute path to an executable file that matches `SHA256SUMS`; say so before anything changes.

## 1. Dependency

A project that already has the dependency with a `tag:` pin and only needs a newer release: run `buenzli refresh` with the binary of that release (Claude Code has the plugin's `buenzli` on the `PATH`; elsewhere a setup item that offers a refresh prints the full command, and it appears for a pin of an older minor version, or with `auto = true` for any older release pin, and inside the supported range not in a linked Git worktree: otherwise install that release's `buenzli` with `setup/install.sh` or `setup/install.ps1` of the playbook, or use the path of the plugin's binary), after a yes unless `buenzli.toml` sets `[refresh] auto = true`. It moves the pin and writes the rules on a branch of its own; merging it needs a yes. Where it refuses, pass its steps on to the user. Go on below for a project without the dependency, and where the setup item says to bump the tag with this step (a sha or branch pin, a folder without Git).

Find the newest release tag (the pin), skipping every pre-release (a tag with a `-` such as `v0.5.0-rc.2`), by sorting the stable tags as versions:

```sh
git ls-remote --tags --refs https://github.com/Che4ter/agent-buenzli.git 'v*' | grep -v -e '-' | sort -t/ -k3 -V | tail -n 1
```

(the third `/`-separated field is the tag name; the `grep -v -e '-'` runs on the whole line and works because a commit sha and `refs/tags/` hold no `-`.)

Add the dependency to `deps/0` in `mix.exs` with that tag as `tag: "v<version>"` and `depth: 1`: take the spec, with its `subdir:` option and the `:credo` line, from [checks/README.md#install](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md#install), the only copy of the pin; do not retype it from memory. Then fetch:

```sh
mix deps.get
```

(Moving an older tag: `buenzli refresh` does it on a branch. By hand, update the dependency instead of only fetching it, then run `mix buenzli.rules_sync --convert`, which brings a `buenzli.toml` written before 0.15 to the new form.)

(Keep an existing `:credo` entry; the package needs `~> 1.7`, at least 1.7.16 (update an older one in `mix.lock`), and Elixir `~> 1.20`.) For an umbrella, put it in the root `mix.exs`.

## 2. Credo config

Copy `deps/buenzli_elixir/stacks/elixir/checks/config.credo.exs.example` (the git dependency is a full checkout, so the whole repo layout including `core/` sits under `deps/buenzli_elixir/`) to `config/.credo.exs`, replace `MyApp`/`my_app` with the project's names, and keep only the checks that fit (a check that is not enabled reports nothing, also in the hook); ask the user which fit. Every placeholder name in the file (for example `MyApp.TimeSource.utc_now`, `MyApp.Accounts.display_name`) must become a real module or function of the project, or the line is removed: never a mechanical `MyApp` rename. In an umbrella the globs refer to each app's paths (`apps/<app>/lib/...`). Tell the user that the `pure:` / `pure_names:` lists and the `render-ok` and `spread-ok` markers are precision workarounds for what the checks cannot see, never quality signals: a long list or many markers is a reason to fix the code or report a false positive, not a sign the code is sound.

Then run `mix format`: the length of the project's names decides where the lines of the config break, and `mix format --check-formatted` reads it too.

Five adoption items for the config:

- ForbiddenCall (ECTO-11) and UnsafeApi cover `priv/repo/`, which Credo's default run does not read: add `"priv/repo/"` to `files: %{included: [...]}` of the project's `.credo.exs` (where there is none, create it first: [the checks README](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md#install) gives the command), not of `config/.credo.exs`, whose `files:` would replace the project's list. Credo's built-in checks then read these files too: tell the user before.
- Keep `UnreadSourceFile`: without it Credo exits 0 when it left out a file (a syntax error, or longer than `parse_timeout:`, default 5000 ms). The example config sets `parse_timeout: 60_000`; keep it, and add it to a config copied before (beside `checks:` in `config/.credo.exs`, where its value overrides `.credo.exs`). List a file that is not meant to parse in `files: excluded:` of `.credo.exs`; never drop the check.
- Remove Credo's built-in `UnsafeToAtom` check (in its Warning category) when `UnsafeApi` is on: the built-in ignores `unsafe-ok` markers, and `UnsafeApi`'s `atom` category covers the same calls.
- `NoReadInBroadcastHandler` is advisory and not in the example; where the user wants it, add it with `messages:` listing only messages that carry data, never `{event, ids}` pings (PING-01: their handlers must re-read). A pure-ping project leaves it out; where a copied config has it, switch it off with `{Buenzli.Credo.NoReadInBroadcastHandler, false}` instead of an empty `messages:` list.
- A fix-all-findings pass over one check follows the "Marker review" paragraph of [core/process/checks.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/process/checks.md): when more than about 20% of its sites are marked, an adversarial review of the markers runs before the batch lands, and every marker reason names the checkable fact it relies on.

## 3. Baseline

```sh
mix buenzli.credo_baseline --write
```

Existing sites go into `config/buenzli_baseline.exs`; its counts only fall from then on: `--write` refuses a rise (exit 1). `--allow-rise` is only for a new or changed check, with the reason in the commit, never to get a change merged; ask the user before you use it. Exit 2 means that Credo failed or left out the files it names: fix the syntax or raise `parse_timeout:`, then run it again.

## 4. Modules and rules config

Read `modules/README.md` of the stack (https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/modules/README.md) and pick the opt-in modules with the user (exactly one pubsub module). Create `buenzli.toml` with `buenzli fetch-rules --init --root <project root>` (the binary is the one of the plugin, the exact command is in the setup item `elixir.config`; it writes a first file from the detected stacks and never overwrites an existing one, exit 2). Every rule file arrives by itself with its globs for the app, in an umbrella for each app; add the chosen modules to `[modules] elixir`, not a `rules:` key to `mix.exs`. What the project wants different goes into `[overrides."<file>"]`; `deps/buenzli_elixir/stacks/elixir/checks/buenzli.toml.example` shows every key (no `repo` or `ref`: `mix.lock` pins the dependency). When the setup item or `--init` says that the pinned version does not read the file, move the pin first, as it says.

## 5. Generate the rules

Prerequisite: the `buenzli` binary. The task downloads the one of the pinned version, checks it against `SHA256SUMS` and caches it in `_build/<env>/buenzli/<version>/`. `BUENZLI_BIN` (an absolute path) overrides it and is checked too; a failure is one line naming the cause and `BUENZLI_BIN`, and nothing is written.

```sh
mix buenzli.rules_sync
```

It writes `.claude/rules/*.md` (the Elixir files and the `core-*.md` files) and `glob-table.json`; propose the commit to the user and make it only after a yes. When the project has CI, add `mix buenzli.rules_sync --check` to it (run from the project root; exit 1 is drift, exit 2 a config error). With the rules in place, do step 9.

## 6. Core rules

Written by step 5 from the same dependency checkout; nothing to copy and no clone to make. `core = false` in `buenzli.toml` leaves them out.

## 7. Plugins

For Codex adoption, use the [Codex packaging and hook setup](https://github.com/Che4ter/agent-buenzli/blob/main/harnesses/codex/README.md). Start Codex in the target worktree and review its hook trust prompts. The Codex package `agent-buenzli` sends the digest at session start and for subagents, and after an `apply_patch` the rule files that `.claude/rules/glob-table.json` matches for the patched file (no runtime besides the shipped `buenzli` binary; the delivery per harness is in [core/process/rule-delivery.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/process/rule-delivery.md)). When you work on the playbook itself, build the plugin into a folder with `scripts/build-local <out>` (nothing is committed).

In Claude Code, follow the steps below. Install `agent-buenzli` when it is missing, after asking the user (scope and the `.claude/settings.json` edit included). The commands, from the [root README install section](https://github.com/Che4ter/agent-buenzli#install):

```sh
claude plugin marketplace add Che4ter/agent-buenzli
claude plugin install agent-buenzli@agent-buenzli --scope project
```

and, to commit for every checkout, `extraKnownMarketplaces` (`agent-buenzli`, source github `Che4ter/agent-buenzli`) and `enabledPlugins` (`agent-buenzli@agent-buenzli`) in `.claude/settings.json`; propose that commit. The plugin carries the `instructions-log` hook that step 8 uses.

## 8. Verify

```sh
mix compile --warnings-as-errors
mix credo --strict
mix test --warnings-as-errors
```

A warning fails both compile and test (ELX-01).

`mix credo --strict` also runs Credo's built-in checks, and the baseline does not hold their findings: `mix buenzli.credo_baseline` counts the `Buenzli.*` checks only. So a project that was not clean under `mix credo --strict` before (a new Phoenix app too) still reports them. Fix them, or, for a built-in check the project does not want, ask the user and then switch it off with `{<its module>, false}` in the `extra:` list of `config/.credo.exs` (`mix credo --strict --format=json` names the module in each finding's `check` field). Do not add them to `config/buenzli_baseline.exs`.

Credo stays silent on a configured module or function name that matches nothing, so check each name copied into `config/.credo.exs` and the `paths` globs of `buenzli.toml` yourself: grep the project for the module (for example `grep -rn 'defmodule MyModule' lib`) and for each glob that it matches files.

Until `MyApp`/`my_app` is replaced in `config/.credo.exs`, "still the placeholder" issues are expected; they name the param to set. In Claude Code, start a fresh session and use the `instructions-log` hook (step 7) to confirm delivery of the rule files for each layer. In Codex, confirm the digest delivery in the instruction log, and after an `apply_patch` on a matching file check that the matched rule file arrived; until that is confirmed on your install, also have the agent read the matching path-scoped rule files explicitly. For generated Elixir rules, the setup check expects the dependency, generated files and `.claude/rules/glob-table.json`.

## 9. The `AGENTS.md` Phoenix generates

Project rules win over the playbook's, so a line of it can override a rule unnoticed. Search the project's `AGENTS.md` for these statements, by meaning (the wording changes between Phoenix releases):

- prepend to a stream with `at: -1`. Against LV-16: `-1` appends, `at: 0` prepends.
- a form built from event params, `to_form(params)` or `to_form(user_params, as: :user)`. Against LV-20: a form is built from a changeset.
- `this.pushEvent` with a reply callback. Against JS-03: use `await` in `try`/`catch`.

Show the user each line found with the rule it contradicts and offer to correct or remove it. Change nothing without a yes. No `AGENTS.md`, or no such line: say nothing.

## 10. Layers (optional)

SEC-01 and STRUCT-04 name a border: the web code never uses `Repo`, and no context uses the web code. The library [`boundary`](https://hexdocs.pm/boundary) checks it at compile time. Offer it when `mix.exs` has no `:boundary`; it adds a dependency and a line to four modules, to every Mix task and to every module outside `MyApp` and `MyAppWeb`. Do the step only after a yes. In a new project it costs nothing yet, later every existing violation has to be sorted.

1. Get `mix compile --force --warnings-as-errors` to pass first. When the first full compile with `boundary` fails on another warning, it stores no state, and the next compile says "is not included in any boundary" for modules that are; `mix compile --force` clears that.
2. In `mix.exs`: the dependency `{:boundary, "~> 0.12.1", runtime: false}` (look up the newest version on hex.pm) for every environment, since `use Boundary` is compiled everywhere; `:boundary` as the first entry of `compilers:`, for example `[:boundary, :phoenix_live_view] ++ Mix.compilers()`; and `boundary: [default: [check: [aliases: true]]]` in `project/0`. Then `mix deps.get`. Without `aliases: true` a module that is only passed on, as in `repo.get(MyApp.Repo, …)` or `apply(MyApp.Repo, …)`, is not seen.
3. The four boundaries. The line stands directly after the `@moduledoc`, in a module without one directly after `defmodule`:

   | Module | Line |
   |---|---|
   | `MyApp` | `use Boundary, deps: [MyApp.Repo], exports: :all` |
   | `MyAppWeb` | `use Boundary, deps: [MyApp], exports: :all` |
   | `MyApp.Repo` | `use Boundary, top_level?: true` |
   | `MyApp.Application` | `use Boundary, top_level?: true, deps: [MyApp, MyApp.Repo, MyAppWeb]` |

   Every Mix task, and every module whose name starts with neither `MyApp` nor `MyAppWeb`, gets `use Boundary, top_level?: true, deps: [...]` with those of the four it calls (`deps: []` for none). In an umbrella the dependency, `compilers:` and `boundary:` go into the `mix.exs` of each app; `MyApp`, `MyApp.Repo` and `MyApp.Application` (its `deps` without `MyAppWeb`) stand in the core app, `MyAppWeb` and `MyAppWeb.Application` (`deps: [MyAppWeb]`) in the web app.
4. Run `mix compile --force --warnings-as-errors`, and once with `MIX_ENV=test` for `test/support`. "is not included in any boundary" names a module that still needs its line (3). Show the user how many "forbidden reference" warnings there are and in which files, and ask which are fixed now. The others go into `dirty_xrefs: [Module]` of the boundary that makes the call, each with a comment that says why. Tell the user that such an entry lets the whole boundary use that module, so new calls to it pass too. `boundary` reports an entry that is no longer needed.
5. Prove it once: add a call of `MyApp.Repo` to a LiveView, see the compile fail, take it out again.

Whatever the project runs before a merge (a CI workflow, the `precommit` alias) needs `--warnings-as-errors` on the compile (step 8). Without it a violation is a warning and the build passes. Tell the user at the end what stays unchecked: the step does not check the borders between contexts, and a query the web code builds on a schema still passes (ELX-07 stays a review question). The code of a `defimpl` is not checked unless it says `use Boundary, classify_to: MyAppWeb`. A project that wants more gives single contexts their own boundary later.

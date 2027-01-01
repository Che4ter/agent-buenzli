# Elixir hooks and skills

The Elixir part of the plugin `agent-buenzli` (marketplace `agent-buenzli`): the hooks in this folder and the skills in [`../skills/`](../skills/README.md). The hooks are declared in `stacks/elixir/stack.toml`; the built plugin registers them in `hooks/hooks.json` and runs them through the `buenzli` binary behind the launcher `bin/buenzli`; fail open.

Go packages in this folder:

| Package | What it is |
|---|---|
| `credochanged/`, `flowreminder/`, `setupcheck/` | the hooks |
| `mixrun/` | finds the command that runs Mix, plain or through Mise, for the Credo hook and `buenzli refresh` |
| `mixrefresh/` | no hook but the Elixir part of the command `buenzli refresh`: it moves the `tag:` of `:buenzli_elixir` and runs Mix in the temporary worktree |
| `mixscan/` | the one `mix.exs` reader, shared by the setup items, and `mixrefresh/` |

Hooks (details below):

| Hook | Event | What it does |
|---|---|---|
| `core.digest_bundled` | SessionStart and SubagentStart | the bundled rule digest for a project without its own; the code is in the core |
| `elixir.credo_changed` | PostToolUse on edits and shell calls | Credo on the changed lines |
| `elixir.flow_reminder` | PostToolUse on edits | a reminder to write a flow spec when two LiveView modules change without one |

The setup items are `elixir.package`, `elixir.config`, `elixir.rules`, `elixir.ci`, `elixir.version` and `elixir.rules_refresh` (SessionStart, listed by the core hook `core.setup_check`; `[[setup]]` in `stack.toml`; text checks only; details below).

Skills: `adopt` (the Adopt steps as a checklist) and `phoenix-liveview-dataflow`.

Rule texts: plugins cannot ship rules or CLAUDE.md, so rule texts reach a project through `mix buenzli.rules_sync` of the checks package, which writes `.claude/rules/` from `stacks/elixir/rules/` and the chosen `stacks/elixir/modules/` ([core/process/rule-delivery.md](../../../core/process/rule-delivery.md)).

The language-free hooks live in `core/go/`. They are the core hooks of the same plugin: `core.digest` on SubagentStart and `core.instlog` on InstructionsLoaded for Claude Code, the digest and the path rules for Codex, see [core/hooks/README.md](../../../core/hooks/README.md).

Install: see the root [README.md](../../../README.md#install). Hand registration still works: merge `hooks/settings.snippet.json` of a `scripts/build-local <out>` build (`<out>/claude/agent-buenzli/`, generated from the `stack.toml` files) into the project's `.claude/settings.local.json` and replace `<plugin folder>` with the path of that `<out>/claude/agent-buenzli/` folder. With hand registration the Credo check after a Bash call is skipped (logged; it needs `CLAUDE_PLUGIN_DATA`, which Claude Code sets only for plugin installs); edits are still checked.

Tests:

- Go unit tests next to the code (`go test ./stacks/elixir/hooks/...`);
- the golden cases `setup_check/`, `credo/` and `flow_reminder/` (`harnesses/test/fixtures/golden/`);
- in `stacks/elixir/test/` (not shipped with the plugin):
  - `sh stacks/elixir/test/hooks/credo_changed_test.sh` builds the plugin folders, then runs `bin/buenzli hook claude post_edit` of the built tree and `bin/buenzli hook codex post_edit` of the built Codex package in a temp fixture project;
  - `sh stacks/elixir/test/skills/skill_names_test.sh` (skills stay generic).

The [Codex adapter](../../../harnesses/codex/README.md) (`harnesses/codex/`) packages these Elixir hooks in the one Codex package `agent-buenzli`, after the core hooks (the digest) in the same `dispatch.json`.

## Hooks

### Run-time detection

`stack.toml` declares `detect = "elixir.mix_root"` and `markers = ["mix.exs"]`. The hooks below run only where the detector finds a Mix root.

- **The detector** is `setupcheck.MixRoot`, the setup check's root walk: nearest `mix.exs`, then the outermost umbrella root, stopping at the Git toplevel or below `$HOME`. Both are recognised by folder identity whatever the spelling of the path, and without Git it never checks the file-system root.
- **Start:** the session folder and, for edits, the folder of every edited file. A session at a monorepo root that edits `backend/lib/x.ex` still runs the hooks, and the message says `backend/lib/x.ex`. The hooks keep their own per-file root walks.
- **Shell events** detect from the payload cwd only: a session at a monorepo root without `mix.exs` whose shell call changes a file under `backend/` runs no Credo `post_shell`.
- **Differences at the edges:** the gate is this detector (bounded by the Git toplevel or `$HOME`), the Credo hook runs where the project runs Credo (`findRoot`: the nearest Mix project, or the umbrella root around it when that lists `:buenzli_elixir` and the app does not). So they can differ: a Mix project at `$HOME` itself without Git no longer runs Credo.
- The bundled digest and the core no-bundle guidance follow the same detector.
- A stat error other than "not there" counts as absent and is logged once (`reason: stack detection`).

### What the Credo hook did not check

**Not checked.** A `.ex`, `.exs` or `.heex` file that the Credo hook does not check, for a reason nothing else reports, is named: one line `Not checked by Credo (<reason>): <files>`, after the findings ([the shared check run](../../../core/hooks/README.md#the-shared-check-run) orders and cuts the message). A reason is told once per agent of a session per Mix project, except where the table says otherwise.

| Reason | Told |
|---|---|
| `time` (Credo past its budget, no time left to start it, Git or Mise too slow) | at every edit |
| `parse timeout`, `it does not parse`, `Credo did not read it` (Credo left the file out; never said of a `.heex` file, which the package's checks read themselves) | at every edit |
| `it failed` (a non-zero exit, or a run that cannot start) | once |
| `dependencies missing, run mix deps.get` (a fresh worktree: Mix stops before Credo) | once |
| `output over the cap` (none of it is read), `it gave no report` (exit 0 without Credo's JSON) | once |
| `mise cannot resolve mix`, `BUENZLI_CREDO_BUDGET is no number of seconds` | once |
| `git failed` (Git cannot compare the file with `HEAD`), `the file cannot be read` | once per file |
| `lock unusable` (`_build` or the lock file cannot be made or opened), `queue not writable` | once |
| `Mix finds no Credo in this project` (a `mix.exs` or `mix.lock` up to the top of the repository names Credo, as in an umbrella whose apps do not) | once |
| a project that names Credo nowhere | log only: nothing to check |
| `another check of this project was running; …` (a busy lock: the run that holds it checks the file and tells its own agent) | once |
| any other file that waits in the queue | log only: a later run checks it |
| a file that does not exist, generated or vendored code, outside the project root, no Mix root | log only: nothing to check |

- **Generated or vendored** is what lies below a `node_modules` folder, or below `deps`, `_build`, `.elixir_ls` or `priv/static` of a Mix project. Only the folders below the project root count, so a project that itself lies in a folder `deps` is checked, and so is `lib/shop/deps/`.
- **The queue:** when Credo cannot run in the project at all (missing dependencies, no `mix`), the files from the queue wait there for a run that can. A file from the queue whose own run fails or takes too long leaves the queue and is named.

### Claude Code hooks

All fail open. Core hooks (`core.digest` on SubagentStart, `core.instlog` on InstructionsLoaded): see [`core/hooks/README.md`](../../../core/hooks/README.md).

#### `core.digest_bundled`

- **Entry** `bundled_digest` of `stack.toml`; `HandleBundled` in `core/go/digest/`, shared by every stack that bundles a digest. Timeout 10, `context_limit` 16000.
- **Events:** both harnesses, SessionStart with source `startup`, `clear` or `compact`, and SubagentStart.
- **What it sends:** `rules/digest.md` of this stack, shipped as `hooks/elixir-digest.md`, as `additionalContext` when the project has no rule digest of its own; the core digest hook stays silent then.
- **Silent** when the project has a digest or `BUENZLI_DIGEST` is set.
- A bundled file that cannot be read gives a short text on how to choose the worktree instead.

#### `elixir.credo_changed`

`stacks/elixir/hooks/credochanged/`. It runs `mix credo --strict --format json <file>` for each changed `.ex`, `.exs` or (0.9.0) `.heex` file, one run per file, on the [shared check run](../../../core/hooks/README.md#the-shared-check-run), which finds the changed lines, keeps the issues on them, tells each once per agent of a session and holds the lock and the queue.

- **Events.** `post_edit`: PostToolUse `Edit|Write|MultiEdit`; `post_shell`: PostToolUse `Bash|PowerShell`, the files the call changed since its `PreToolUse` snapshot, advisory only.
- **What blocks.** Advisory via `additionalContext`; exit 2 only for the near-certain checks (NoSystemClock, NoRawErrorInLogger, CatchAllElse), whose issues stand first.
  - UnboundedIdParse and NoCatchAllWithElse are advisory: of the `with` catch-alls NoCatchAllWithElse reports, CatchAllElse still reports those of a writing `with`; one in a read-only `with` is left to review.
  - Only checks the project enabled in its Credo config report anything (NoSystemClock follows the project's "now" house rule, ELX-03).
- **Which Mix.** When the project's Mise config requests `elixir` or `erlang` (`mise ls --current --json elixir erlang` is not empty) it runs Credo through `mise exec`.
  - It does not check when `mise which mix` fails or takes over 2 s (tool not installed, cold start), so a system Elixir never compiles into the project's `_build`.
  - Without Mise, or with a Mise that requests neither for the project (Elixir from asdf, nix or the distro), it uses `mix` from the inherited path.
  - A failed or slow `mise ls` (an untrusted config in paranoid mode, a broken config, over 2 s) counts as `mise cannot resolve mix`.
- **Time.** One deadline of 60 s for all files of a call (option `budget_ms`), and `BUENZLI_CREDO_BUDGET` seconds for one file (60).
  - With the end of a killed run and the last lookups the hook ends before its 90 s registration timeout.
  - On a timeout the Credo run is killed (Unix: the process, which is the BEAM because Mise and the Elixir launcher exec into it; Windows: the tree).
  - To tell a child that a Ctrl-C ended from one that failed on its own, a Mise lookup or Credo run that exits non-zero waits up to 0.5 s for the cancel.
- **One run at a time per Mix project:** the lock `_build/.credo-hook.lock`, waited for up to 10 s, and the queue `_build/.credo-hook.pending`; two runs would wait for each other in `_build`.
- **Files that Credo leaves out** (a syntax error, or longer than `parse_timeout`; Credo exits 0 with an empty report) are never taken as clean: the hook reads Credo's warning on stderr and the issue of UnreadSourceFile, so it works without that check in the config.
- **Only files of the project's own run.** A file named on the command line takes the place of the config's `included`, so Credo also checks one that `mix credo` never reads, such as `config/runtime.exs` or `priv/repo/seeds.exs`.
  - When a file has an issue, the hook asks `mix credo info --verbose --format json` once per project for the files of the project's run, and drops the issues of one that is not among them (the log counts them as `not_in_included`).
  - To have such a file checked, add it to `included`; hook and gate then both read it.
  - When Credo gives no whole list (it fails, lists nothing, or had no time to parse a file), the issue is told.
- **Templates.** Issues of Credo's own checks (`Credo.Check.` with one of its categories Consistency, Design, Readability, Refactor or Warning) on a `.heex` file are dropped, and the log counts them as `of_credo`: Credo reads a template only when its text happens to be Elixir too, such as `{@inner_content}`.
  - In a project that pins the package before 0.9.0, whose checks read no template, a `.heex` file without an issue is logged as `unread` and not told (the setup item `elixir.version` tells the old package).
- **Log.** `BUENZLI_CREDO_LOG` gets JSON lines with an outcome (`checked`, `unread`, `skipped`, `queued`, `timeout` or `error`), the runner (`mise` or `mix`) and the seconds of a run.
  - `checked` counts the issues it kept and those it dropped as not on a changed line.
  - A failed run logs its exit code and the size of its stderr; compiler output stays out unless `BUENZLI_CREDO_LOG_STDERR=1` adds the last 500 characters of it.
- **CPU.** It sets `ERL_FLAGS=+sbwt none ...`: without it a short-lived BEAM burns about 60 s CPU across 20 cores per run (scheduler busy-wait). Measured on a 1,075-file project: 2.2-2.6 s per edit warm, 5.7 s cold.

#### `elixir.flow_reminder`

`stacks/elixir/hooks/flowreminder/`; `post_edit` only; advisory, never blocks. Timeout 10, `context_limit` 4000.

- **When:** an edit touches a LiveView module and two or more such modules changed in the branch with no file matching the spec globs of `buenzli.toml` `[spec]` (default `docs/**/specs/*.md`).
- **A LiveView module** is `lib/*_web/live/**/*.ex`, or `apps/*/lib/*_web/live/**/*.ex` in an umbrella, under the Mix root.
- **Answer:** one reminder, a five-column mini table `Flow | Screen | Actor | Reads from | Updated by` with an empty example row and a pointer to SPEC-01 for a full spec.
- **"Changed in the branch":** `git diff --numstat` against the merge base with `origin/HEAD`, else `main`, else `master`, plus untracked files; none found: the working tree against `HEAD`.
- **Git** is read from the Git toplevel (a spec at the Git root counts for an app in a subfolder; deleted files never count). The whole git phase is bounded by 8 s, and a reminder already sent this session costs no git call; only reads.
- **No Git or a failing Git** is silent with one `spec_phase` / `skipped` log line (INPUT-01).
- **How often:** once per session (the state file of `core/go/sentstate`, `<data dir>/flow-reminder/`; no data folder or session id: every time) and again after `clear` or `compact` (`core.reported_reset`), recorded only when it fits the harness budget.
- **Suffixes:** `stack.toml` sets no `suffixes`: they filter the shell entries only, the handler filters `.ex` itself.

### Go details

Of the Credo hook and the Elixir setup detectors (the setup check is the core hook `core.setup_check` with new texts, see [The Elixir setup items](#the-elixir-setup-items) below).

- **Reading:** `mix.exs` is read by `mixscan`, whose lines end at `\n`, `\r\n` and a lone `\r` only, and the apps folder is read like `glob.glob` (dot folders skipped).
- **Output:** every child (Credo, Mise) has its stdout captured, so the hook's stdout carries only the response.
- **Paths:** path containment (`fileio.Within`) compares the volume case-insensitively and treats `/` and `\\` alike.

Unix:

- The Credo run stays in the hook's process group, so a harness that kills that group ends it.
- A timeout kills the started process with SIGKILL (Mise and the Elixir launcher exec into the BEAM, so that is the BEAM). A process the BEAM started ends by itself, and `WaitDelay` of 5 s (0.5 s for a Mise probe) closes pipes it still holds.
- The per-project lock (`core/go/projlock/`) is `flock(LOCK_EX|LOCK_NB)` on `_build/.credo-hook.lock`, its queue `_build/.credo-hook.pending`.

Windows:

- **Tested how far:** 0.4.0 never ran there (it imported `fcntl`), so this variant has no reference. It is tested on GitHub Windows runners (the `go-windows` job of `ci.yml`: `go vet` and the unit tests, not the golden cases), with no real-user Windows run yet.
- **Lock:** a file created with `O_EXCL` and removed after the run (the standard library has no `LockFileEx`). The queue file is next to the lock file.
- **Takeover:** a lock file older than 75 s, longer than a run can take, is taken over. The takeover decision is `decide.go` of `core/go/projlock/`, unit-tested on every OS. A takeover that loses the race (the `Remove` or the second create fails with not-exist or exist) is a busy lock (the file is `queued`), never an error.
- **Known gap of the Windows lock:** the release deletes whatever lock file is there, also one another hook created after a takeover.
- **Timeout:** it ends the whole process tree through a job object (`core/go/proctree/`; when the job object cannot be made, the started process alone, with one log line `job_object_unavailable`). The job object kill is covered by `GOOS=windows go vet` and the runner job only.

Differences from 0.4.0 (the Python hooks): `NaN` and `Infinity` in Credo or Mise JSON are not accepted (Python's `json` accepted them); the golden cases `credo/*` lift the former CLI cases of `test_credo_changed.py`.

### The Elixir setup items

- **Code:** `stacks/elixir/stack.toml` `[[setup]]`; detectors in `stacks/elixir/hooks/setupcheck/detectors.go`.
- **The check itself,** its opt-outs (`BUENZLI_SETUP_CHECK=off`, `.claude/buenzli-setup-check-off` at the Git root or the Mix root), declines and text are the core hook `core.setup_check`, see `core/go/setup/`; SessionStart `startup|clear`, not after `resume` or `compact`.
- **Order:** all are project items at the Mix root (below). The order is `package`, then `config`, `rules`, `ci` (each lists only once the one before it is done), `version` and `rules_refresh`.
- **Declines** are per (item, Mix root), for `rules_refresh` also per minor version of the plugin, see the [Setup check](../../../core/hooks/README.md#setup-check) section of the core hooks.
- **Text:** the setup text is `guidance`, so it comes before the bundled digest and survives when a long digest is cut to the output budget. The handler `elixir.setup_check` of 0.4.0 is gone.

| Item | Requires | Missing when | Fix |
|---|---|---|---|
| `elixir.package` | | no tuple `{:buenzli_elixir` as code in a `mix.exs` | the adopt skill, steps 0 to 3 |
| `elixir.config` | package | no `buenzli.toml` at the root | `buenzli fetch-rules --init --root <root>` (every rule file), then the modules (adopt step 4) |
| `elixir.rules` | config | no generated Elixir rule file or no `.claude/rules/glob-table.json` | `mix buenzli.rules_sync` |
| `elixir.ci` | rules | no workflow at the Git root and no `mix.exs` line (an alias) holds `buenzli.rules_sync --check` | add it after `mix deps.get`, no setup action needed |
| `elixir.version` | package | the pin is outside the supported range | see below |
| `elixir.rules_refresh` (optional) | package | the `tag:` in `mix.lock` is inside the range and `buenzli refresh` is offered for it | see below |

- **`elixir.package`** reads the root `mix.exs` or `<apps_path>/*/mix.exs`.
  - As code means not in a comment, string, heredoc or sigil. `{` and the atom on separate lines count too; a prose mention or a bare atom does not count.
  - A dependency added through a variable is not seen.
- **`elixir.rules`:** a generated file has a header `<!-- GENERATED v1 by mix buenzli.rules_sync;`. The shared table can exist without the Elixir files: `mix buenzli.rules_sync` also writes the core rules and the table.
- **`elixir.ci`** uses the shared CI-command logic of `core/go/setup`.
- **`elixir.version`:**
  - With a `tag:` in `mix.lock` the fix is what the project's plan says, as for `core.rules_ref` ([Setup check](../../../core/hooks/README.md#setup-check)).
  - Where the `tag:` in `mix.exs` is already at the offered one or newer, that is to finish it with `mix deps.update buenzli_elixir` and `mix buenzli.rules_sync`.
  - A sha or branch pin keeps the fix by hand (adopt skill, step 1), since the command refuses it.
- **`elixir.rules_refresh`** is offered by the rules of `core.rules_refresh` ([Setup check](../../../core/hooks/README.md#setup-check)); a sha or branch pin is silent.

**The pin** is the `tag:` of the `buenzli_elixir` entry of `mix.lock`, else (a sha or branch pin, how 0.4 consumers pin) the `@version` of the checkout `deps/buenzli_elixir/stacks/elixir/checks/mix.exs` (`MIX_DEPS_PATH` honoured). A tag that is no version, or neither readable, is silent.

**Root:** from the cwd up to the nearest `mix.exs` (so a session in `backend/lib` reads `backend/`), then to the outermost enclosing umbrella root (`mix.exs` with `apps_path` whose apps directory contains it); git is not needed.

- The walk stops at the git toplevel inside git; without git it stops below `$HOME`.
- Both stops compare folder identity, whatever the spelling of the path (a link, an 8.3 short name, other case).
- A walk without Git never checks the file-system root, so a `mix.exs` in `C:\` is not found on Windows either.
- `$HOME` itself is never a Mix root, so a stray `~/mix.exs` is ignored and a session in `$HOME` lists no Elixir item.
- An umbrella app directory that is a symlink to a place outside the umbrella resolves away from its root (known limit).

**Hand-copy silence (0.4.0):** every Elixir item reports nothing when there is no generated Elixir file but at least one file in `.claude/rules/` named like a playbook Elixir rule or module (e.g. `digest.md`) holds a playbook rule id. Other `.md` files, or a project's own `testing.md` without rule ids, do not count. The core items (superpowers, rtk, team settings) still appear.

### Settings snippet

`settings.snippet.json` (generated into `hooks/` of the built plugin, the one to merge): the entries for `.claude/settings.local.json` when the hooks are registered by hand instead of through the plugin (`<plugin folder>` = path of the built `<out>/claude/agent-buenzli/` folder).

### Tests

See above; the 0.4.0 Python test files (`test_setup_check.py`, `test_credo_changed.py`) are retired, their cases are Go unit tests and golden cases.

# Core hooks

The core hooks of the plugin `agent-buenzli` (Claude Code and Codex): the hooks that name no language. All fail open.

- **Plugin:** one plugin per harness, built into a folder by `harnesses/claude/build` and `harnesses/codex/build`, never committed.
- **Registration:** `core/stack.toml` declares the hooks and their events. The stack hooks follow in the same `dispatch.json`.
- **Binary:** both harnesses run the one Go binary `buenzli` (`core/go/`; since 0.5.0, the Python package `buenzli_hooks` of 0.4.0 is gone).
- **Launcher:** they run it through `bin/buenzli`, a POSIX sh script that execs `bin/buenzli-<goos>-<goarch>[.exe]` next to it. The arguments are the harness and the neutral event: `buenzli hook <claude|codex> <event>`.
- **Payload:** `core/go/adapter/` maps it.

## Handlers

`core/stack.toml` registers the handlers below (names as in `dispatch.json`) and `core.setup_check`, which has its own section, [Setup check](#setup-check).

### `core.digest`

- **Code and events:** `core/go/digest/`; SubagentStart on both harnesses, SessionStart on Codex only, because Claude Code loads `.claude/rules` itself at session start.
- **Output:** `additionalContext` with the rule digests, from the first of these that applies:
  1. `$BUENZLI_DIGEST` (that one file);
  2. the nearest rules folder from the agent's cwd through its Git worktree root;
  3. only when that search found no digest, the folder of the newest `<cwd>/.worktrees/*/.claude/rules` (or `<cwd>/.claude/worktrees/*/…`, older layout).
- **The last fallback** can hand a subagent another branch's digest, so a project that works in worktrees sets `BUENZLI_DIGEST` or runs agents inside their worktree.
- **Files:** from the chosen folder it injects `digest.md` and every `*-digest.md` (stack digests such as `android-digest.md`; hidden files are not digests).
- **Order:** sorted by name bytewise (`LC_ALL=C` order, the same in every locale). A dangling `rules` link is skipped.
- **Working directory:** the cwd falls back to `$PWD`. `BUENZLI_PROJECT_ROOT` applies only when the working directory is outside any Git repository.
- **Bundled digest:** a stack that bundles a digest (`core.digest_bundled`) sends it only when the project has none, so two installed packages send one digest and one preamble.

### `core.instlog`

- **Code and events:** `core/go/instlog/`; InstructionsLoaded, Claude Code only.
- **What it does:** it appends the hook input to `$BUENZLI_INSTRUCTIONS_LOG` (default `${XDG_STATE_HOME:-~/.local/state}/agent-buenzli/instructions.log`).
- **Fields:** file, `load_reason` (`session_start`, `include`, `path_glob_match`), `agent_id` for subagents.
- **Modes:** folder and file are created private to the user, mode 700 and 600. A state folder that already exists keeps its mode; only a folder the hook creates is made 700.
- **Rotation:** the log is rotated once to `instructions.log.1` above 5 MB. Two hooks running at once may both rotate (the older `.log.1` is then lost); the log is best-effort.
- **No log:** a relative `XDG_STATE_HOME` is ignored, and with no home folder known there is no log.
- The digest hooks log each delivery through it too.

### `core.path_rules`

`core/go/pathrules/`; Codex PostToolUse on `apply_patch`. Claude Code loads path-scoped rules itself.

It sends the whole rule files whose globs match a patched file, in this order, each part sorted by name:

1. `core-structure.md` first when it matches (so a cut never drops it);
2. the project's own rule files;
3. the generated files the project's `.claude/rules/glob-table.json` matches.

Each file goes out once per session (again after `clear` or `compact`), up to 24,000 characters (the rest named); `additionalContextLimit` 8000.

**The project's own rule files** are the `.md` files under `.claude/rules/`, subfolders included, without a `GENERATED` header.

- They are matched by their `paths:` frontmatter as Claude Code reads it.
- A file without `paths:` (own, or generated with `paths = []`) is matched by every edit, as Claude Code loads it in every session, but no digest, which the session start sends.

| Limit | Value |
|---|---|
| Entries looked at (files, folders and links) | at most 4096 |
| `.md` files looked at (the skipped ones included) | at most 256 |
| Size of a file | at most 1 MiB |
| Read of a file | its first 64 KiB, where its frontmatter must end |
| Globs of a rule | share one brace-expansion budget of 1000 patterns and 4 MiB |
| Read of a generated file | only to its header |

Skipped and logged as `skipped_project_rule`:

- a symlink out of the folder;
- a link that is not walked (a linked folder);
- a dot or backslash name;
- a non-regular file;
- an unusable `paths:` value;
- a frontmatter that does not end in the first 64 KiB.

### `core.spec_phase`

- **Code and events:** `core/go/speccheck/handler.go`; PostToolUse on `Edit|Write|MultiEdit` and `apply_patch`, both harnesses.
- **Specs:** for an edited file that matches the spec globs (default `docs/**/specs/*.md`; the `[spec]` table of `buenzli.toml` widens them) it runs the spec checker: SPEC-01, with `[spec] ui = false` SPEC-10 in its place, and SPEC-02.
- **Plans:** for one that matches the plan globs (`docs/**/plans/*.md`) it runs the plan checker (SPEC-08).
- **Answer:** the findings (`<path>:<line>: SPEC-0N: <text>`), then the notes, as context; `additionalContextLimit` 8000.
- **How often:** a note (for example `SPEC-02 not checked: no resolver ...`) goes out once per session and file; findings go out on every edit.
- **Silent:** a clean spec with no new notes in a project that has the generated copy, and any other file, produce nothing.
- **Fail open:** it only reads and never blocks. An unreadable file or an invalid `[spec]` table is skipped and logged (`{"event": "spec_phase", "outcome": "skipped", ...}`).

**Bundled rules.** A project without `.claude/rules/core-spec.md` also gets the bundled `core-spec.md` (with `[spec] ui = false` its text for a project without a UI).

- It gets them once per session and again after `clear` or `compact`.
- The state is in `<plugin data>/spec-phase/`, keyed by root and session, the same file format as the path rules; no data folder: every time.
- The first matching edit of a session in such a project sends the bundled rules even when the spec is clean. They are skipped, and tried again on the next edit, when they do not fit what is left of the output budget.

### `core.reported_reset`

- **Code and events:** `core/go/sessionreset/`; SessionStart on both harnesses, sources `clear` and `compact` only.
- **Why:** the agent no longer has its earlier messages, so the hook forgets what the session was told. The next edit then gets it again.
- **What it forgets:** the findings of the check hooks (`<plugin data>/reported/`) and the texts sent once per session (`core/go/sentstate/`: `<plugin data>/path-rules/`, `spec-phase/` and `flow-reminder/`, for every project root of the session).
- **Output:** it sends nothing. A state it cannot clear is logged (`"outcome": "reset_failed"`) and does not stop the other.
- **Age:** state files not written for seven days are removed on the next write or reset, so a session that was sent nothing new for that long can get a text a second time.

## Codex patch events

Codex patch events carry a top-level `tool_target_is_remote` (`false` on every real payload seen, Codex 0.175.0); no hook reads it, and a `true` value is a future case.

## Shell calls

A hook entry with `"shell": true` and `suffixes` is called on `post_shell` with the files of those suffixes the shell call changed. The core takes a snapshot on `pre_shell` and compares it on `post_shell`.

- **Snapshot:** the dirty and untracked files with one of the suffixes, from one `git status` call limited to 4 seconds; symlinks and paths outside the project are skipped.
- **Where it lives:** in `<plugin data>/shell-snapshots/`, private to the user. It is consumed on read and pruned after 24 hours.
- **Changed:** a file counts as changed when its fingerprint (inode, size, modification time, change time) differs.
- **When `HEAD` moved** during the call, a file that was not dirty at the snapshot counts only when it was touched after it: after `git reset --soft` Git lists files whose text the call left alone. Windows gives no change time, so there they count.
- **Fingerprint on Windows:** the standard library offers no inode and no change time, so those two are 0 and only a change of size or modification time shows.
- **File modes on Windows:** Windows has no POSIX file modes either, so the snapshot and path-rules state files are not mode 0600 (and their folders not 0700) there. The files sit in the user's own data folder and rely on its permissions.
- **Skipped:** a check that cannot run (no data folder, no Git worktree, git failing or timing out) is skipped and logged.

## Behaviour kept from 0.4.0

The 0.4.0 behaviour is kept in the Go port, in particular:

- the bytewise name order;
- the worktree fallback (newest folder mtime, ties by path bytewise; hidden folders and dangling links skipped);
- the UTF-8 replacement (one U+FFFD per run of invalid bytes, universal newlines).

On Windows the mode arguments (700 and 600) carry no permissions; the user profile folder is the protection there.

## Output budget

Go binary, 0.5.0: the `additionalContext` of one event, and the stderr text of a `post_edit` block, is cut to the harness limit.

- **Claude Code:** 10,000 characters, counted as UTF-16 code units (a character outside the BMP counts 2).
- **Codex:** 4 x the registration's `additionalContextLimit` in UTF-8 bytes (Codex counts approximate tokens as bytes / 4).
- **Codex limits in the build:** the build writes the limits per neutral event into `dispatch.json` as `"context_limits"` (tokens). A limit of 0 means no cap, an event without an entry gets 2,500 tokens.

The shortening order, applied once to the whole joined output (`core/go/adapter/budget.go`, `Shorten`):

1. Hooks run guidance first, then the others, each group in `dispatch.json` order, and the pieces (blocks first, then context, per hook) are joined with a blank line. See "Guidance hooks" below.
2. Over the cap the pieces are kept whole, in order, while they fit.
3. The first piece that does not fit is cut at the last line break that fits (at the last whole character when it has no line break in range), never inside a UTF-8 sequence or a UTF-16 surrogate pair. Every later piece is dropped.
4. The output ends with `[buenzli: output cut to the <Claude Code|Codex> limit of <Max> <characters|bytes>; <N> later hook outputs dropped]` (the `; ...` part only when N > 0), on its own line. The note and that line break are reserved inside the cap.

### Guidance hooks

- A hook is guidance when its `stack.toml` entry says `guidance = true` (`dispatch.json`: `"guidance": true`): its output tells the user or the agent what to do (the setup check), it is not rule text. Core names no hook for this; the stack declares it.
- The order is the same whether or not the output is cut, so a guidance piece is the first piece of the context even when everything fits (an event with no guidance entry keeps the file order).
- Because a guidance hook runs first, `Room` for the later hooks already excludes its output.
- The digest handlers' own guidance texts (no digest found, override file unreadable, worktree notice) are not marked. Such a handler answers either with the digest or with that text, never with both, so the text is never behind a long digest of its own, and it is the first piece of that handler's plugin when nothing else is longer.

### What a handler sees

- A handler sees the budget as `HookEnv.Budget` and what is left of it as `HookEnv.Room` (the cap minus the earlier hooks' output, the separator and the note reserve).
- The path-rules hook sends whole rules only while both its `budget_chars` (Unicode code points, default 24,000) and `Room` allow. It names the rest with "Read .claude/rules/<name> before the next edit." (those lines count against `Room` too) and records only the rules it sent, so the next edit of the session gets the rest.
- The digest and the Elixir hooks are cut by `Shorten` only.

## Stacks

One `dispatch.json` can carry the hooks of several stacks (0.5.0, ADR 0006).

- **Entries:** each has `"stack"` (`core` or the stack's folder name; none counts as `core`).
- **List:** the file lists the stacks in a top-level `"stacks"` (`[{"name", "detect", "markers"}]`, `stack.toml` order, the same list in every tree; a file without it means core only).
- **Markers:** `markers` are documentation (and what `buenzli explain` prints); the detector decides.
- **What runs:** core hooks always run; a hook of a stack runs only where the stack is present. All of them run in file order (guidance first) inside the one output budget above.
- **What a handler sees:** the present stacks as `HookEnv.Stacks` (nil when the file declares none; the digest handlers then fall back to their marker walk).

Detection:

- **Detector:** `core/go/stacks/` runs each stack's detector, a Go function wired by name (`elixir.mix_root`, `cli.Wiring.StackDetectors`, built in `core/go/cmd/buenzli/main.go`).
- **Start:** it runs from the session folder and, for `post_edit`, from the folder of every edited file.
- **Top of the walk:** the Git toplevel (no Git: the 0.4.0 stop below `$HOME`). The top and `$HOME` are recognised by folder identity, whatever the spelling of the path, and without Git a walk never checks the file-system root.
- **Errors:** a detector only stats and reads files. An error counts as absent and is logged once per stack (`reason: stack detection`).
- **Shell events** detect from the payload cwd only: a session at a monorepo root without `mix.exs` whose shell call changes a file under `backend/` runs no stack hook. Edit events still use the edited file's folder.
- **When:** detection runs only on events where an entry of this harness needs it (a stack's hook, or the core digest).

## Env vars and own copies

The env vars are `BUENZLI_*` (renamed in 0.4.0 without a fallback; see the CHANGELOG). Stack hooks live in `stacks/<stack>/hooks/`. A project runs either the plugin hooks or its own copies, never both.

## Launcher and guard

Every registered command is `f="<plugin root>/bin/buenzli"; [ -x "$f" ] || exit 0; exec "$f" hook <harness> <event>`.

- **Guard:** it checks `-x`, so a launcher without its executable bit (a zip install that drops modes) is skipped silently with exit 0 instead of failing with 126.
- **No binary:** without a binary beside the launcher a hook exits 0 silently; any other launcher call prints one line on stderr and exits 127.
- **The one gap:** a binary that is present and executable but cannot run (truncated, corrupt, built for another OS) fails inside `exec`, so a hook gets the shell's exit 126 and a stderr line. `setup/install.sh` and `scripts/verify-binaries` guard the bytes, and a probe before `exec` (one extra process start per hook call) is deferred as an owner decision.

On Windows:

- Git Bash evaluates `-x` by the file's shebang or extension; the launcher starts with `#!/bin/sh`.
- The `-x` guard passes under Git Bash on a Windows runner and the hook runs (a live check; the folder came from an artifact download without Unix modes).
- The launcher runs under Git Bash (confirmed by a Windows CI run).
- Codex calls the `.exe` directly through PowerShell (`commandWindows`). The Codex `commandWindows` (PowerShell `Test-Path`) is unchanged.

## Log fields

- Logged `error` fields hold a stable error kind where 0.4.0 logged Python exception names: `panic`, `timeout`, `not_found`, `permission`, `not_regular`, `too_large`, `decode`, `refused`, `io` or `other`, defined in the package doc of `core/go/errkind`.
- The log keys and the `hook` names (`claude_entry`, `codex_entry`, `buenzli_hooks`, plus `dispatch`, `path_rules` and `shell`) are 0.4.0's, kept as a contract.
- A check hook logs under its own name (`elixir.credo_changed`, `go.vet_changed`).

## Tests

All outside the hook sources:

- the golden cases (`harnesses/test/fixtures/golden/`, run by `go test ./harnesses/golden/`);
- the Go unit tests of each `core/go/` package;
- `harnesses/test/test_delivery_table.py`;
- `harnesses/codex/test/test_codex_build.py` (the built Codex packages);
- `scripts/test/build-local-test.sh` (the built trees through the launcher).

## Install

See the root [README.md](../../README.md#install).

Hand registration without the plugin: merge `hooks/settings.snippet.json` of a `scripts/build-local <out>` build (`<out>/claude/agent-buenzli/`, generated from the `stack.toml` files) into the project's `.claude/settings.local.json` and replace `<plugin folder>` with the path of that `<out>/claude/agent-buenzli/` folder.

## Setup check

`core.setup_check` lists the missing items and tells the agent to ask the user before each fix that changes something.

- **Code and events:** `core/go/setup/`; SessionStart on both harnesses, sources `startup` and `clear`, not `resume` or `compact`.
- **Order:** `guidance = true`, so its text comes before the digest and survives the output budget.
- **It only reads:** no file written, no installer, no `mix`, no network, no writing Git call.
- **Fail open:** a detector that errors, an unreadable state or decline file or a malformed option skips that item (or reads as "no declines") and logs one line (`{"event": "setup_check", "outcome": "skipped", "item": "<id>", "error": "<type>"}` to `BUENZLI_CREDO_LOG`); the hook exits 0.

### Items

Items are `[[setup]]` tables of `core/stack.toml` (core) and `stacks/<stack>/stack.toml` (the stack's own; the schema is the module doc of `harnesses/build_lib.py`). An item id is `<namespace>.<name>` (`core` or the stack's folder name).

Keys:

- `detect`: a Go detector registered by name;
- `scope`: `machine` or `project`;
- `message`;
- `fix` (or `fix_claude` and `fix_codex`);
- `requires` (optional): an item that must be present first; the check lists the earliest missing step;
- `optional`, `harnesses`, `options`.

Placeholders in `message` and `fix`; an unknown one is a build error:

- `{buenzli}`: the exact shell command that runs this binary, quoted for the agent's shell;
- `{root}`: the project root, quoted;
- the detector's own variables.

### Core items

Texts read at the source 2026-12-09. The Elixir items are in [stacks/elixir/hooks/README.md](../../stacks/elixir/hooks/README.md).

#### `core.superpowers`

Machine. Not installed in the plugin state of this harness.

- Silent when that state is not this session's, for example a `--plugin-dir` session or hand registration.
- In a linked worktree or second clone a plugin installed for another folder counts where the project's own settings enable it.

#### `core.rtk`

Machine, optional. Not on `PATH`.

#### `core.team_settings`

Project, Claude Code. A project with a `buenzli.toml`, at the Git root or a stack's root, whose `.claude/settings.json` does not offer the plugin to the team: `enabledPlugins` holds it and `extraKnownMarketplaces` its marketplace.

#### `core.rule_header`

A generated rule file with a header version outside `{1}`.

#### `core.rules_ref`

The `ref` of `buenzli.toml` is a version tag outside the range ("Version range" below).

What the fix says comes from the project's plan (`core/go/refreshplan/`, [ADR 0014](../../docs/decisions/0014-one-plan-for-a-refresh.md)), the same one `buenzli refresh` computes and carries out. It starts from the commit `HEAD`, and is in one state:

- **The command can run:** it is the fix, with `auto` without asking; the merge is always the user's.
- **The refresh branch waits** for the merge, or is merged into another branch (what a remote names as default, `main` or `master` first), which the current one takes in.
- **A default branch is ahead:** there is no refresh branch, but one of these default branches pins the new version, or a newer one, and the commit it shares with `HEAD` does not. That branch is taken in and nothing is refreshed twice (only the setup check asks this; `buenzli refresh` runs).
- **The branch is merged and the pin is old:** the current branch holds all of the refresh branch and the pin is old all the same. One question, with `auto` too, offers to delete that branch (after a `git fetch` and a second look) and to refresh again.
- **Another ref** keeps Git from making the branch.
- **The pin is an uncommitted change** or not in `HEAD` at all, to be committed or undone first.
- **Half moved:** `mix.exs` is moved and `mix.lock` is not, which is finished by hand.
- **The command would refuse** (a commit or branch as pin, two pins, a line it does not edit): the fix gives its reason and the steps by hand as one question.

How the state is looked up:

- The branches count as last fetched; a squashed or rebased merge and a look-up of the merge that fails count as waiting.
- Another look-up that fails leaves the command as the fix, since it looks again.
- A root that needs something else comes before one whose branch only has to be merged or taken in.

#### `core.rules_refresh`

Project, optional. The `ref` is a final version tag inside the range, `buenzli refresh` can move it and its minor version is older than the plugin's.

- **Answer:** one question. A yes runs the command, a no is the item's decline, which holds for the plugin's minor version (`--for`, "Declines" below) and does not silence `core.rules_ref`.
- **Silent** when only the patch is older, while a refresh branch of the root for any patch of that minor version exists, where a look-up fails and in a linked Git worktree (read from `.git`; a submodule is none).
- **With `[refresh] auto = true`** every older final tag counts, the command runs without asking and an existing branch gets the fix of `core.rules_ref`, with its question where the current branch holds the commits. A linked worktree stays silent.

#### `core.stacks`

Project. A stack other than Elixir is detected at the Git root and `stacks` of its `buenzli.toml` does not list it, or any stack where the file says `stacks = []`. A module below the Git root is not offered.

- **`stacks = []`** also switches the stack's hooks off: the item then says that too, a no to it is kept as `core.stacks_off`, and the items of the stack itself are not asked.
- **Fix:** it names every edit that makes the file valid (`repo` and `ref`, or for a list with `elixir` their removal), then `fetch-rules`, or `mix buenzli.rules_sync`.
- **Pin older than the plugin:** the item also says that the item on the pin, or a refresh branch that is there, comes first, since both change the same files.
- **Pinned version older than the stack** (`since` in `cli.Wiring.Since`): the fix is only that the pin moves first, in the words of the item on the pin, and the edit follows in a later session.
- **No refresh can be planned:** the new `ref` (elixir: the tag in mix.exs) is one of the edits.
- **A pin that is no version,** or a plugin that is no final release, gets a condition on the error the run answers.
- **A file without `stacks`** also gets `elixir` when Elixir code is at the root and another stack is too or the file has `repo` or `ref`.
- **A file with `repo` and `ref`,** no `stacks` and no stack found is told to add `stacks = []`.

#### `core.hand_copy`

Project. A `.md` file under `.claude/rules` of a project root or a subfolder of it has no GENERATED header and holds a playbook rule line, `- **ID** ...` with a registered prefix (`core/go/ruleids`).

- **Folders:** Claude Code reads the folder recursively; a linked subfolder is not walked.
- **Variable `files`:** the paths under `.claude/rules` (`playbook/ecto.md`), sorted, at most 5, then `and N more`.
- **Limits:** at most `MaxFiles` files, each read up to `MaxFileBytes`, symlinks not read.
- **Silent at a managed root,** one with a `buenzli.toml` and at least one rule file with a GENERATED header, the state `rules-migrate` leaves.
- **Elixir:** the Elixir items use the same selection for their hand-copy silence.
- **Answer:** a yes runs the `rules-migrate` skill, a no is the per-root decline.

#### `core.config`

Project. The Git root has no `buenzli.toml`: offers `buenzli fetch-rules --init`. Silent without Git and where the Git root is the Elixir root, whose `elixir.config` offers it.

#### `core.docs` and `core.spec_format`

Project, both require `core.config`. Missing while `[docs]` (or `[spec]`) records no `choice`/`format` for the current format (docs format 1, spec format 1, constants of the binary).

- **Which file:** only the Git-root `buenzli.toml`, only when it pins 0.5 or newer.
- **The pin:** its `ref`, else what the stack's `Pinned` of `setup.Options.Pinners` reads, wired from `cli.Wiring.Pinners` in `core/go/cmd/buenzli/main.go` (Elixir: `mix.lock`).
- **The docs text** is one of four (start, own structure, close to the format, changed since the recorded format) chosen by `docs.Quick`.
- **The spec item** needs a spec under the `[spec]` globs, listed by `git ls-files --cached --others --exclude-standard`, whose status line is not `history` (at most `MaxFiles` specs, the first `HeaderBytes` of each).
- **Invalid answer:** it skips the item with one log line.

#### `core.rules`

A `buenzli.toml` project outside the Elixir flow without generated rule files or `glob-table.json`, or with one of these git-ignored.

- **Outside the Elixir flow** is one whose `stacks` is a list of strings without `elixir`, empty included but not with `core = false` beside it.
- **A file without `stacks`** is no rules project, so neither this item nor `core.ci` speaks. `core.rules_ref` then asks for the new `ref`, then the `fetch-rules` run.
- **Where `core.stacks` does not speak of that root** (a root below the Git root, or no `repo` and no stack at the Git root), it also asks for `stacks` (the stacks at that root, else `[]`) and `repo` before that run.
- **Where the file lists `elixir`,** or has no `stacks` beside Elixir code at its root, `core.rules_ref` says to remove `ref` instead.

#### `core.ci`

No workflow runs `buenzli fetch-rules --check`; requires `core.rules`. What counts as "runs": "The shared command matcher" below.

#### `core.agent_file`

Project, optional, after `core.config`. The Git root has none of `CLAUDE.md`, `.claude/CLAUDE.md`, `AGENTS.md`, `.claude/AGENTS.md` and `AGENTS.override.md`.

- A personal `CLAUDE.local.md` does not count.
- Silent in a linked Git worktree.
- A yes fills in [agent-file.md](../templates/agent-file.md), printed by `buenzli docs template agent-file.md`, with the user, as `CLAUDE.md` in Claude Code and `AGENTS.md` in Codex. An existing file is never touched.

#### `core.spec_gate`

Project, optional. The Git root holds a tracked file matching the spec globs, and the pre-commit hook does not run `buenzli spec-check --staged` or `mix buenzli.spec_check --staged`.

- **The globs** are read from the root the gate runs on (the Elixir root when present, else the Git root: `buenzli.toml` `[spec]`).
- **The hook** is found with `git rev-parse --git-path hooks`, so `core.hooksPath` and linked worktrees count. An unreadable hook is skipped, never reported.
- **The fix** gives the line with `|| exit 1`, in `(cd <Mix root> && ...)` for an Elixir root below the Git root, and the resolved hook path.
- **pre-commit and lefthook:** a hook that one of them wrote is left alone; the gate is looked for in their config at the Git root and offered there.
- **Hooks folder outside the repository,** which other repositories use too: nothing is offered.

The Mix form is one guarded line, `if grep -qs '"buenzli_elixir"' <Mix root>/mix.lock; then ... || exit 1; else echo '<skipped>' >&2; fi`:

- **Why guarded:** `.git/hooks` is shared by the main checkout and every linked worktree, and a checkout without the dependency has no Mix task.
- **Why the lock, not `mix.exs`:** an umbrella declares the dependency in an app's `mix.exs` but shares the root's lock, and a comment cannot match. A `path:` dependency has no lock entry, so the gate skips there.
- **Why `grep`, not `mix help`:** that costs a Mix start.
- The path is one quoted word.
- **Counted as installed:** the old unguarded lines, the guarded one and a multi-line `if ... then ... fi`. `else` and `elif` stand before a command word like `then`, so `else echo '... spec_check --staged'` does not count.

### The shared command matcher

"Runs" in the CI items and the gate is one shared matcher (`commandPresent` in `core/go/setup`):

- Comment lines and the values of `name:` keys (a step's title, also as a block scalar) are skipped.
- A line ends at a `#` that follows a blank outside quotes, and it is cut at `&&`, `||`, `;` and `|`.
- The pattern's words must be whole words in order inside one segment (`--checksum` is not `--check`).
- A segment whose command word is `echo`, `grep`, `cat` and the like does not count.

### Version range

- **Supported** are the minor versions 0.16 to 0.17 (`versions.Oldest`, `versions.Newest` in `core/go/versions/`; a pre-release counts as its minor) and generated-header version 1.
- **Unknown:** a pin that is not a version tag (a sha, a branch) is "unknown" and silent.
- **Outside the range** one item names the fix (`buenzli refresh`, a bump of the pin by hand where the command would refuse, or update the plugin).
- **Inside it** only the optional items `core.rules_refresh` and `elixir.rules_refresh` speak: they offer a refresh for a pin of an older minor version, or with `[refresh] auto = true` for every older final pin ([ADR 0011](../../docs/decisions/0011-rule-refresh-on-a-branch.md)).

### Detectors

Detectors share one deadline of 6 s (the hook's timeout is 10 s); one still running at the deadline is abandoned and its item skipped and logged. Read caps:

| Read | Cap |
|---|---|
| decline file | 65,536 bytes |
| each workflow file and `mix.exs` | 1,048,576 bytes |
| workflow files | at most 200 |
| `go.code_globs` (Go detector): `glob-table.json` | `setup.MaxFileBytes` |
| `go.code_globs`: directory entries | up to 20,000 |
| `go.code_globs`: each `.go` file | 4 KiB head |

### Roots of the core project items

- `core.rule_header`, `core.rules_ref` and `core.rules_refresh` look at the Git root and at every detected stack root, and report the first one with a finding: an Elixir monorepo keeps `.claude/rules` and `buenzli.toml` at the Mix root.
- `core.rules` and the workflow lookup of `core.ci` use the Git root.
- Without Git and without a stack root there is no project: these items do not run (a start folder such as `$HOME` is never read as a project).

### Opt-outs

Kept from 0.4.0: `BUENZLI_SETUP_CHECK=off` (exactly `off`), or a file `.claude/buenzli-setup-check-off` at the Git root (no Git: the start folder) or at a detected stack root.

### Declines

Two commands (`core/go/cli/setup.go`; exit 0, 2 on a usage or write error):

- `buenzli setup decline <item> [--root DIR] [--for vX.Y] [--data-dir DIR] [--project-dir DIR]` records the user's no.
- `buenzli setup reset [<item> [--root DIR]] [--data-dir DIR] [--project-dir DIR]` forgets all of them, or only the records of one item (every root), or only its record for one root. `--root` without an item is a usage error; an item without a record is a no-op, exit 0.

**What a no covers:**

- The key is (item, root) for project items and the item for machine items. A no without `--root` covers the whole machine, one to a machine item with `--root` that project.
- The root is kept as the main worktree of the repository has it (`project.InMainWorktree`), so a no holds in every worktree of the repository, whichever it was given in; that of a submodule is its own in each worktree.
- With `--for v0.8` the no counts only while the plugin has that minor version, a pre-release counting as its minor, and is a record of its own; without the field it counts for good. This is a contract from 0.8.0 on: the field `"for": "v0.8"` of the record, in both stores.
- The printed command carries `--for` for the two refresh items. `reset` takes no `--for` and forgets the item's records for every version, for `core.stacks` also those of `core.stacks_off`.

**The plugin's store** is `setup-declines.json` in the plugin data folder (`CLAUDE_PLUGIN_DATA`; Codex: its plugin data folder).

- The command creates the folder, mode 0700, the file 0600 on POSIX.
- It is rewritten whole through a temp file and a rename; a repeat of the same decline is a no-op. Two decline calls at the same moment may lose one record (the last rename wins; accepted).
- An unreadable, over-size or newer-version file reads as no declines, so the items show again, with one hook log line (`error`: the kind). `decline` refuses to write over it and prints the `buenzli setup reset` command that removes it.
- The command writes outside the workspace, so a sandboxed shell may ask for permission; the printed text says so.

**The project file** is `.claude/buenzli-setup-declines` under the project root, that of the main worktree where there are several (without `--project-dir`: the project of `--root`, else of the working directory).

- It is used without a data folder (hand registration): the printed command then carries `--project-dir <project root>` and the no is kept there.
- Its form is JSON lines `{id, root, for, at}`, the same key, mode 0600, rewritten whole through a temp file and a rename, at most 64 KiB, a damaged line skipped.
- Git-ignore that file: it holds absolute local paths, its project records match only on the machine that wrote them, and a committed machine record would silence that item for every colleague; the confirmation line says so.
- A machine item declined there counts for that project only.

**Which store is read and cleared:**

- The hook reads the data folder store first, then that file, in a linked worktree also that of the main one, and honours each; `buenzli setup reset` clears them all.
- Outside a hook no data folder is known: a `reset` without `--data-dir` then leaves the plugin's store as it was and says so on stderr (exit 0).
- A `reset` with `--project-dir` and without `--data-dir` (the command printed for a damaged project file) clears the project file only, also where a data folder is known, and says nothing about the plugin's store.

### Plugin state

What `core.superpowers` reads is the same reader as the migration check (`core/go/plugins/`):

- **Claude Code:** `$CLAUDE_CONFIG_DIR/plugins/installed_plugins.json`.
- **Codex:** `$CODEX_HOME/plugins/cache/<marketplace>/<name>/` (installed copies) plus `$CODEX_HOME/config.toml` (for `enabled = false`).

The state must list `agent-buenzli` itself at this plugin's root, else the item stays silent.

### First `buenzli.toml`

`buenzli fetch-rules --init --root <dir>` writes one from the detected stacks (each stack's part comes from `cli.Wiring.Inits`; never overwrites, exit 2 when the file exists).

### Tests of the setup check

Go unit tests in `core/go/setup/`, `core/go/plugins/`, `core/go/versions/` and the golden cases `setup_check/` and `budget/setup-items-first` (`harnesses/test/fixtures/golden/`).

## Hand-copied rules: `buenzli rules compare`

`buenzli rules compare --root <dir> [--ref <ref>] [--repo <url>] [--json]` (`core/go/rulecompare/`) sorts every rule line of the hand-copied rule files of a project against the playbook at a ref. The `rules-migrate` skill reads its JSON and shows the table to the owner, who decides what is removed.

It only reads the project; the playbook comes from `BUENZLI_CHECKOUT` (its HEAD must be the ref) or the fetch cache of `fetch-rules` (`fetchrules.Source`). Tests: `core/go/rulecompare/`.

### Files

The selection of `core.hand_copy` (`setup.HandCopies`): a `.md` file under `.claude/rules` or a subfolder without a GENERATED header holding a rule line with a registered prefix.

- A file is named by its path under that folder, `playbook/ecto.md`; `generated_name` is true only for a file directly in it.
- At most `MaxFiles` files (more: a warning on stderr), each read up to `MaxFileBytes`.

### Source

- **Where `--repo` and `--ref` come from,** each on its own: the flag (a relative `--repo` is taken from the working folder), else that key of the root's `buenzli.toml` (a relative repo from the root; an Elixir-form file has neither), else the public playbook at `v<binary version>`.
- **Mixing** a flag and the file's other key is allowed, so the ref must belong to that repo.
- **Fetched:** core and the stacks of the registered prefixes found (`stacks/elixir` included). A stack folder the playbook lacks at that ref is left out with a warning on stderr and its lines are `unknown`.
- **In the report** `repo` is always that repository (what `buenzli.toml` may carry). Under `BUENZLI_CHECKOUT` the folder read is the separate field `checkout` (`BUENZLI_CHECKOUT=<dir>`, empty otherwise), and the text header shows both (`read from BUENZLI_CHECKOUT=<dir>`).

### Verdicts per rule item

The unit is the whole list item, the rule line with its body (`ruleids.Line.Item`: lines indented deeper than the bullet, indented fences, and lazy continuation lines right after it; `local` and `playbook` hold it, one line each).

| Verdict | When |
|---|---|
| `covered` | the playbook has the id with the same item, whitespace collapsed per line |
| `edited` | same id, other text or body; both items in the row |
| `foreign` | the same, but the texts share less than half of the shorter one's telling words |
| `retired` | the playbook line is retired; `see` names its successors |
| `unknown` | a registered prefix whose id the playbook at that ref does not have for this project |
| `own` | an unregistered prefix |
| `unreadable` | a file that is not UTF-8, over the cap or unreadable: one row (`no` 0, `local` the reason) |

- **`foreign`** means two rules that only have the id in common, as in a project with a numbering of its own. An item with fewer than five such words is `edited`.
- **`unknown`** is also an id that is only in the text for the other `[spec] ui` value.
- **The playbook index** is every rule line of `core/rules/core-*.md`, `stacks/<s>/rules/*.md` and `stacks/<s>/modules/*.md` (no README), in the text for the `[spec] ui` of the root's `buenzli.toml` (unset: a UI), as `fetch-rules` writes it (`fetchrules.SelectUI`).

### Per file

- **The counts.**
- **`other_lines`:** non-blank lines outside rule items.
- **`rest`:** what stays once every covered and edited item is removed:
  - `none`: front matter, Markdown headings, blank lines;
  - `playbook`: also lines that, whitespace collapsed, are lines of the playbook's rule files in that same text; a block marker or a line of the other text is not;
  - `own`: anything else, kept rows included; an unreadable file.
- **`generated_name`:** the name is one a generator writes for the playbook files of those stacks, `fetchrules.OutputName`. A hand copy there blocks the generator until it is removed, for Elixir the unprefixed one.

### Output

- **Text:** one table per file (`no | id | verdict | detail`; `|` in a cell escaped, a line break shown as ` // `), then the summary.
- **Exit codes:** exit 0; any error (an invalid `[spec]` table included) is exit 2 with nothing on stdout and the error on stderr.
- **`--json`** prints the report: `root`, `repo`, `checkout`, `ref`, `sha`, `stacks`, `generated_ids`, `rows` and `files`.
- **`generated_ids`:** the rule ids of the files under `.claude/rules` with a GENERATED header, sorted. The `rules-migrate` skill checks every removed id against it after generating; such a file over `MaxFileBytes` is an error.
- **`rows`** with `file`, `no`, `end`, `id`, `verdict`, `local`, `playbook`, `playbook_file`, `see`. With `end` the item is exactly lines `no`..`end`, body included; it is 0 for `unreadable`.

## Spec checker: `buenzli spec-check`

`buenzli spec-check [--root <dir>] <spec.md>...` (`core/go/speccheck/`; the post-edit hook is `core.spec_phase`, above) checks specs. It only reads. Tests: `core/go/speccheck/`, `stacks/elixir/hooks/specresolve/`.

### What it checks

- **SPEC-01:** the section `## Screens, actors and data flow` with its eight columns in order, or the line `Screens, actors and data flow: not applicable: <reason>` outside a code fence; both is a finding.
- **SPEC-10,** in a project with `[spec] ui = false` in place of SPEC-01: the section `## Structure and boundaries` with the columns `Unit (new/existing)`, `Responsibility`, `May depend on`, `Entry points`, `Owns data`, or the line `Structure and boundaries: not applicable: <reason>`. The old flow line does not satisfy it.
- **SPEC-02:** the backtick names in the columns `Screen (new/existing)`, `Reads from`, `Writes through, dedupe key` and `Reference module, difference` resolve in the code. A name followed directly by ` (new)` is exempt.

### Output and exit codes

Findings print `<rel path>:<line>: SPEC-0N: <text>`, notes `<rel path>: note: <text>`.

| Exit | Meaning |
|---|---|
| 0 | no findings |
| 1 | findings |
| 2 | usage error, also a spec path that does not exist (the hook path reports a note instead) |
| 3 | no findings and a file that could not be checked |

- **Exit 3:** the file cannot be read, or the plan names no spec that can be read or none with its flow section (not for a plan with the status `history`, a `README.md` or a project with `ui = false`).
- **Still exit 0:** a note about one rule (SPEC-02 without a resolver for the stacks present) or one name, a history spec and a plan whose spec has no flow table.
- **`--root`** defaults to the Git root of the working folder, else the working folder. Spec paths are relative to `--root` when given, else to the working folder.

### Resolvers

Resolvers are per stack (`cli.Wiring.Resolvers`, each a `speccheck.StackResolver`, wired in `core/go/cmd/buenzli/main.go`). The ones that run are those of the stacks `stacks.Detect` finds from the root. With no resolver for the stacks present, SPEC-02 is a note.

A resolver has two steps (INPUT-04): `Names(span)` says what in a span is a name (prose, paths and topic strings are ignored), `Resolve` looks it up with a coarse read and a strict match on the parsed line.

The Elixir resolver is `stacks/elixir/hooks/specresolve/`:

- **Module:** `defmodule` or `defprotocol` <Exact.Name> (also `__MODULE__.Name`).
- **Function:** `def`, `defdelegate`, `defmacro` or `defguard` of that arity inside that module (`defp`, `defmacrop`, `defguardp`, comments and heredocs never count).
- **`use`:** a function not found in a module that has a `use` line is a note (`use` may generate it). A `use` inside a `quote do` block does not count, it belongs to the module that expands the block.
- **Unseen:** functions that other macros generate (`defexception`, `defstruct`, `@derive`, a `def unquote(name)` loop), operator definitions and a second definition on one line are missing for the search.
- A `def` inside `defimpl` or `quote` counts for the module around it.
- **Bare `fun/arity`:** it resolves inside the row's Screen module when that cell names exactly one existing module, else it is a note.
- **Module outside the project's own namespaces:** it is looked up under `deps/*/lib` only when `deps/` exists, else it is a note. These namespaces are the first segments of the modules under `lib/` and `apps/*/lib`, minus the Elixir and OTP roots such as `Mix` or `Enum`, so a typo in the first segment of a name is a note, not a finding.

The stack's root:

- It is the one its detector finds from the spec's folder (a Mix root in a subfolder of a monorepo works for specs below it; a spec outside it gets the note).
- When the spec's folder, the working folder and the root find no stack, the root's child folders are tried once (depth 1; not `deps`, `_build`, `node_modules` or hidden folders), so a spec at the top of a monorepo reaches a Mix root one folder down, and the resolver searches that root.
- The same stack in two or more child folders is ambiguous and stays the note.

### History specs

Spec format 1, `core/rules/core-spec.md`.

- **Status line:** the first non-blank line of the spec (after an optional UTF-8 byte order mark; CRLF tolerated), `> **Status (YYYY-MM-DD):** current — ...` or `history — ...`, an anchor allowed inside the parenthesis (`speccheck.SpecStatus`).
- **A `history` spec** is not checked: no finding, one note `skipped: history spec`, in `spec-check`, `--staged` and the hook alike.
- **Checked as before:** a spec without a status line, a `current` spec and an unknown word after the dash (`current — parked`).
- SPEC-09 of the gate does not read the status line.

### Limits

INPUT-03:

- A spec or source file is read up to 1,048,576 bytes (a larger spec is one finding "too large to check").
- At most 20,000 files are walked. `deps/` and `_build/` at the walk root and `.git/` and `node_modules/` anywhere are skipped.
- Anything not read (a cap, an unreadable folder or file, a cancelled run) is one log line and makes the search incomplete: a name not found then is a note, never a finding.
- An unreadable spec is a note and one log line `{"event": "spec_phase", "outcome": "skipped", "file": "<rel>", "error": "<type>"}`.

### `--plan <plan.md>` (SPEC-08)

**The plan's spec** is named after `**Spec:**`. The first of these forms counts:

- A Markdown link: its target, without a `#fragment` or `<>`, relative to the plan's own folder. The link text may hold `\[` and `\]`, a bare target one level of balanced parentheses. A trailing ` (title)` after the target is a title, not part of it; a target that itself ends in ` (x)` is written `<…>`, e.g. `[spec](<../specs/a (draft)>)`.
- Else the first backtick span, else the first word (both relative to the root).

A path outside the root is a note, never read.

**The flows.** Every `Flow` cell of the spec (compared after trimming) must be owned by exactly one `### Task N:` section through one line `Flow: <flow name> (trace: <test name>; query-count: <test name>)`.

- The line is split at its last ` (trace:`, so a flow name may hold one and a query-count reason containing ` (trace:` is not supported.
- The query-count part is `query-count: none: <reason>` when no work grows per row.
- Findings, with the plan's line numbers: a missing owner, a second owner, a missing trace or query-count part, a flow the spec lacks and a flow line outside a task.

**A spec that several plans build.** A flow of another plan gets one line outside the tasks, `Flow: <flow name> (elsewhere: <plan file>)` (named like the spec: a path from the root or a link relative to the plan).

- That plan must name the same spec and own the flow in a task, else it is a finding, and so is a flow named both ways.
- `(elsewhere: not planned yet: <reason>)` is a note (in a session, once).
- With `--staged` the named plan must be in the index.
- The check runs on the plan that has the line: a change of the named plan alone is seen when the first one is checked next. A named plan with the status history counts, since that also stands for built.

**One note and no finding:** a plan without a `**Spec:**` line, whose spec cannot be read, or whose spec has no flow table (not applicable).

### `--staged` (SPEC-09, the opt-in pre-commit gate)

- **What it reads:** the index (`git rev-parse --show-toplevel`, `git diff --cached --name-status -M -z`, `git show :<path>`, run from the Git toplevel, read-only, 10 s each).
- **Scope:** it always looks at the whole commit, whatever `--root` is. Paths and findings are relative to the toplevel, and a glob matches a path by that path or, inside the root, by its root-relative form.
- **SPEC-09:** a staged spec that is added, modified or renamed into place together with any changed path outside the allow-list (and outside the spec and plan globs) is one SPEC-09 finding per such path. A deleted spec never triggers it.
- **The other rules:** every staged spec and plan is then checked (SPEC-01, SPEC-02, SPEC-08) as the index holds it, not the work tree.
- **Exit 2** outside a repository or with an invalid `buenzli.toml`.
- **`GIT_DIR`:** Git calls run without it when `GIT_WORK_TREE` is unset. A hook of a linked worktree gets an absolute `GIT_DIR` and no work tree, so a `cd` into a monorepo subfolder would take that folder as the top; `GIT_INDEX_FILE` stays.
- **Merge:** while a merge is being concluded (`MERGE_HEAD` exists) SPEC-09 is skipped, because the diff against HEAD holds everything of the other branch. The specs and plans of the commit are still checked.

Limits:

- `git commit --amend` compares against the commit being replaced, so an amend can pass a mix that the original commit held.
- Without a `buenzli` binary (not on `PATH` or at `.tools/buenzli/buenzli`, or the Mix task cannot download and verify it) the hook stops the commit with one line naming the install command (`BUENZLI_BIN` names the binary for the Mix form).

### `[spec]` in `buenzli.toml`

| Key | Default |
|---|---|
| `specs` | `docs/**/specs/*.md` |
| `plans` | `docs/**/plans/*.md` |
| `gate_allow` | `docs/**`, `test/fixtures/**`, `**/testdata/**` |
| `ui` (boolean) | unset means a UI |

- **`ui = false`,** for a project without screens, checks SPEC-10 in place of SPEC-01 (`--plan` then gives no note for a spec without a flow table) and selects the text of `core-spec.md` with "Structure and boundaries", SPEC-10.
- **Reader:** `speccheck.LoadGlobs(root)` reads them through `projconfig.LoadSpec`: the same reader and table validator as `fetch-rules`, with no rule config required (`core/process/rule-delivery.md` section 5).

### Reference spec

`core/templates/reference-spec.md` is a worked spec (lending desk, with a plan excerpt appendix) that passes `spec-check` and `--plan`. `stacks/elixir/hooks/specresolve/testdata/reference/` holds a byte-identical copy and the Elixir code tree it names, and `TestReferenceSpecPasses` (with the Elixir resolver, so in its package: core never imports a stack) pins both.

## Debugging: `buenzli explain`

`buenzli explain <harness> <event>` reports what the hooks would do for a payload, without doing it (the agent can run it from its Bash tool: `bin/buenzli explain claude post_edit < payload.json`). Same payload mapping, stack detection, hook order and decisions as `buenzli hook`; plain text on stdout, exit 0 (exit 2 only for a usage error).

The report lists:

- the payload fields read (a field it cannot read is named, never dropped);
- the project root and how it was found;
- the stacks detected and the marker file that proves each;
- the hooks that would run in order with their decisions (digest chosen, rule files matched per path and glob, Credo files and changed lines, setup items found);
- the output budget with what would be cut.

It writes no log record and no state file and never starts `mix`; it only reads Git (`rev-parse`, `diff`, `ls-files`) and Mise (`ls`, `which`). `buenzli explain --help` prints the usage.

## Old 0.4 plugins (migration)

While either 0.4 plugin is installed next to `agent-buenzli`, every hook of the binary is silent except one session-start line, `agent-buenzli is installed next to <old>; remove <old> with: <command>`, so no session runs both generations. The old plugin keeps running its own 0.4 hooks, which this binary cannot silence.

- **Code:** `core/go/oldplugins/`, checked first in `core/go/dispatch/`; `buenzli explain` reports the decision in its `migration` section.
- **Claude Code state** is read from `$CLAUDE_CONFIG_DIR/plugins/installed_plugins.json` (default `~/.claude`). A user-scope install counts everywhere, a project or local install only for its own project root; a plugin switched off in `enabledPlugins` does not count.
- **Codex state** is read from `[plugins."<name>@<marketplace>"]` in `$CODEX_HOME/config.toml` (default `~/.codex`; `enabled = false` does not count).
- **Unreadable:** an unreadable state file never silences the hooks.
- **Known gap:** with `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1` Claude Code removes `CLAUDE_CONFIG_DIR` from the hook's environment, so with a custom config folder plus the scrub the binary reads the default `~/.claude` and does not see the old plugins (found in a live run); default users are not affected.
- **Not observed:** the precedence of `enabledPlugins` between the local, project and user settings is assumed, not observed (open for a test).

## The shared check run

`core/go/checkrun/` (ADR 0013) is the flow of a hook that runs a tool on what the agent changed: `Commit()` before a commit, `Edits()` after an edit or a shell command. All check hooks run on it.

The hook of a stack hands in a `Check`: which files it wants, into which project folders (units) they go, how its tool runs on the units, and which command it would run. The core does the rest, and does it the same way for every stack:

- **Files:** it finds the changed files, and leaves out files without a unit and projects that switch their stack off. A symbolic link is told as not checked, because Git compares the name in it and not the file behind it.
- **Changed against `HEAD`:** a file that moved, with Git or without, is compared with what it was, as Git's rename detection tells (a copy of the index makes the untracked files known to it).
- **Merge and cherry-pick:** until they are concluded, a line that the other commit has too does not count. Two limits: a fault that neither side has alone, and only the merge makes, is not told; and `git merge --squash` leaves no trace of the other commit, so its lines count.
- **Deadline:** it holds the deadline (`budget_ms`).
- **Changed lines:** it looks them up after the tool, only for files with a finding, so a slow lookup costs one file and not the run. What a tool found when the time was up is still told (5 s for the lookups).
- **Findings kept:** it keeps a finding only when it touches a changed line; one with several places counts at the first that does.
- **No answer:** it tells a unit without an answer as not checked, so a forgotten case never reads as clean.
- **Message:** it writes the message, at most 12 findings and 12 names per line with the rest counted (`… and N more`) and the files that only the rest is in named where there is room (`, also in lib/c.ex`). The names that share one reason told once are all in the line.
- **Told once:** it records what was sent, so a finding or a reason is told once per agent of a session, and what found no room by a later run.
- **After an edit** it looks up the lines first and starts no tool for a file without a changed one. A line counts when the edit wrote it and it differs from `HEAD` of the file's own repository, also one below the project root (for a tool that judges a whole package, as `go vet`, the difference alone counts).
- **Lock and queue:** it lets one run at a time check a unit, for a tool that asks for it.
  - A run that finds the lock busy leaves its files in a queue and says so once for each, and the holder checks them before it ends; what it has no time for stays in the queue.
  - What is found in a file that another agent left there, and this call did not edit, stands last, under a header that says so, and blocks nobody. The queue knows files, not lines, so some of it may be the reader's own.
- **Explain:** it gives `buenzli explain` the same decisions, up to the start of the tool.

A message has this form, each part only when there is something to say:

```text
<tool> on the <language> lines this commit changes:
- <file>:<line>: <finding>
Not checked by <tool> (<reason>): <what>
Not checked by <tool> (time): <what>
<tool>: <n> findings told before are still open on the lines this commit changes.
```

- The last line comes only before a commit.
- A finding that blocks (`Block`) stands first and turns the message into one the agent has to act on.
- What ran out of time is told at every run and has its room first (at most half of it when there are findings), then the findings, the other reasons and the count.
- A tool that judges a project as a whole (cargo-deny) keeps every finding, whatever lines changed.

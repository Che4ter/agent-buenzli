# Bünzli for Codex

Run `harnesses/codex/build <out-directory>` from the playbook checkout to assemble the one Codex package `agent-buenzli`: the core hooks and, in the same `dispatch.json` after them, the hooks of each stack (Elixir: setup check, Credo, flow reminder, bundled digest, skills; Go: `gofmt` and `go vet`, staticcheck, setup items; Rust: `rustfmt`, Clippy, cargo-deny, setup items). At run time the binary runs the core hooks and those of the stacks it detects in the project.

## What the package holds

Core hooks; they name no language:

- the digest for the session and its subagents;
- for a patched file, the project's own rule files (by their `paths:`) and the generated files its glob table matches;
- the spec phase `core.spec_phase`, which checks a patched spec or plan and sends the bundled SPEC rules once per session where the project has no generated copy.

Hooks of each stack:

- Elixir:
  - the Elixir items of the core setup check (`core.setup_check`);
  - Credo on the changed Elixir lines;
  - the flow reminder `elixir.flow_reminder` for two changed LiveView modules without a spec;
  - the bundled digest for a Mix project without its own;
  - the skills.
- Go:
  - `gofmt` and `go vet` on the changed lines after a patch or shell command;
  - staticcheck before the agent's `git commit`;
  - the Go setup items that Codex takes.
- Rust:
  - `rustfmt` on the changed lines after a patch or shell command;
  - Clippy and cargo-deny before the agent's `git commit`;
  - the Rust setup items.

## The build

- **Output:** the package in `<out-directory>/agent-buenzli/`, with its catalogue `<out-directory>/.agents/plugins/marketplace.json` (source `./agent-buenzli`).
- **Builder:** `harnesses/build_lib.py`, the builder the Claude trees use, run on `core/stack.toml` and each `stacks/<stack>/stack.toml` (`elixir`, `android`, `go`, `rust`).
- **The directory** must be new, empty or an earlier build: a rebuild replaces the plugin folder, and any other content is refused (exit 2, nothing removed).
- **Version:** the package carries the one release version in its `plugin.json`, checked by `scripts/check-plugin-version`.
- **Hand-kept inputs:** `manifests/agent-buenzli/plugin.json` and the Codex-only skill `manifests/agent-buenzli/skills/agent-buenzli-elixir/`.
- **Images:** the manifest's `interface` (`brandColor`, `composerIcon`, `logo`) names images under `./assets/`. The builder copies them from the shared artwork in `docs/assets/buenzli/` into the package's `assets/` (`buenzli-64.png`, `buenzli-256.png`).

What it generates:

- **`hooks/hooks.json`:** one registration per event, `statusMessage` where `stack.toml` sets a `status`, `timeout` and, on handlers that produce context, `additionalContextLimit`.
- **`hooks/dispatch.json`:** `dispatch.json` carries `context_limits` (the registrations' `additionalContextLimit` per neutral event, tokens, 0 = no cap) for the binary's output budget.
- **`bin/buenzli`:** the POSIX sh launcher, `harnesses/launcher/buenzli`. A package holds no Python and no binary, `scripts/build-local <out>` adds the host binary.
- **`src/`:** the Go source the binary is built from, the same files as the Claude tree: `go.mod`, `go.sum`, `.tool-versions`, `VERSION`, the three build scripts, the packages the binary links and the files their `//go:embed` lines name.
- **The bundled files.**

Building the binary from `src/`:

- It is not vendored: the build fetches the direct requirements of `go.mod` (`github.com/BurntSushi/toml`, `go.yaml.in/yaml/v4`) through the Go module proxy, checked by `go.sum`.
- Prove a binary with `scripts/verify-binaries --sums SHA256SUMS <folder>`; run inside `src/` the script needs `--sums`, since a package holds no `SHA256SUMS` of its own.

The hook commands:

- `command` is `f="${PLUGIN_ROOT}/bin/buenzli"; [ -x "$f" ] || exit 0; exec "$f" hook codex <event>`.
- `commandWindows` calls `bin\buenzli-windows-<arch>.exe` through PowerShell directly (a `.cmd` stub failed in a Windows CI run). The PowerShell direct call of the `.exe` is confirmed by a Windows CI run; a real-Windows Codex session is still open.
- The hooks need no runtime beside the binary (no Python, no `jq`).

## Install and approve

Add the folder as a local marketplace (`codex plugin marketplace add <out-directory>`, with `scripts/build-local <out>`: `<out>/codex`) and install `agent-buenzli` from it; a release installs from its published install source (see the root README).

After installation and after every upgrade that changes a hook script (fact C14), Codex asks you to approve the package's hooks before they run. Review them and approve (trust) them when it asks, otherwise no Bünzli hook runs (no digest, no path rules, no setup check, no Credo, Go or Rust check).

Until you approve them, the interactive CLI prints a warning at startup that points to `/hooks` (per the Codex docs), and `codex exec` skips them without a message.

## Worktree and project

Start Codex in the target worktree to load its pinned digest for the main session and its subagents. Every hook event resolves the project the same way: the Git worktree of the directory the event runs in (the session or subagent working directory, a shell call's `workdir`, the `apply_patch` working directory) comes first, and `BUENZLI_PROJECT_ROOT` applies only when that directory is outside any Git repository:

```sh
BUENZLI_PROJECT_ROOT=/path/to/worktree codex
```

- To work on another worktree than the one Codex runs in, start Codex there, or set `BUENZLI_DIGEST` to override the digest selection for the session.
- Relative `apply_patch` paths resolve against Codex's tool working directory. A patched file outside the resolved worktree is not checked, and `BUENZLI_CREDO_LOG` records the skip (`outside the project root`).
- Session and subagent starts log the event, effective project root and digest paths or a `no_digest` outcome via `BUENZLI_INSTRUCTIONS_LOG`.

## Digest

Digest selection is the one written spec in [core/hooks/README.md](../../core/hooks/README.md) (`core/go/digest/`), shared with Claude Code: `BUENZLI_DIGEST`; the nearest rules folder with a digest up to the Git root; the newest `.worktrees/*` rules folder with a digest. The golden cases `digest/` (both harnesses, same layout) pin equal results.

- **Elixir** adds one last step: an Elixir worktree without a digest gets the bundled digest, including Mix apps nested below the Git root, and the session gets one digest and one preamble.
- **No digest:** if none can be loaded in a Mix project, or while `BUENZLI_PROJECT_ROOT` or `BUENZLI_DIGEST` is set, the session and subagents receive a short message explaining how to select the intended worktree; elsewhere they stay silent.
- **Size:** the digest context is sent inline up to `additionalContextLimit` in the generated `hooks.json` (16000, Codex counts it in approximate tokens; above it Codex writes the text to disk and sends a preview), which leaves room for project digests well above the bundled one.
- **Pinned:** `test_codex_build.py` keeps the bundled digest with its preamble below half the limit, counted in bytes.
- **Broken install:** each hook command exits 0 when the launcher is missing, and the launcher exits 0 when its binary is missing, so a broken install never blocks a tool call.

## Shell commands and Credo

The shell hooks snapshot Git-visible Elixir changes before a tool call and check newly dirty or modified files afterward with the same changed-line Credo checker as `apply_patch`.

**What can escape.** The check covers one worktree per call.

- If tools overlap in the same worktree, a snapshot can include edits from another tool call.
- Files changed outside it, committed before the command returns, or written after the tool result can escape immediate checks.
- Run full Credo in the project's precommit command.

**Blocking issues.**

- A blocking Credo issue fails an `apply_patch` call (exit 2, the feedback replaces the tool result).
- After a shell command the same issues arrive as additional context and the hook exits 0, because a PostToolUse block would replace the command's own output (test results, compiler errors).

**Scope of a file.** The checker scopes each file to its changed lines since `HEAD` (staged and unstaged edits; an untracked file counts whole), not to the lines of one patch. The diff against `HEAD` is the one scope both paths share:

- an `apply_patch` hunk names context lines, not line numbers;
- the checker's text-match scoping falls back to the whole file when a formatter changed the text;
- a shell command has no diff at all.

A blocking issue left unfixed anywhere in a file's uncommitted changes therefore blocks every later `apply_patch` on that file until it is fixed or marked.

**Log.** Set `BUENZLI_CREDO_LOG` to a local log path to distinguish successful checks from skips, timeouts and failures.

- The adapter's own lines carry `"hook"` `codex_entry` (the 0.4.0 log name, kept) (payload and entry errors), `shell` (snapshot skips) or `dispatch` (refused entries). Credo outcomes carry `buenzli_hooks` (likewise).
- They name unreadable checker output and the reason for a skip:
  - no Git worktree, no `PLUGIN_DATA`, no `tool_use_id`, no snapshot for the call;
  - a failed or timed-out `git status`;
  - an `apply_patch` payload without patch text or without file headers;
  - a patched file outside the worktree.
- A malformed payload or any other hook error exits 0 and is logged.

## Rule files after a patch

After an `apply_patch`, the core hooks also send the rule files that match the patched file (`core/go/pathrules/`). Which files, in what order and up to what budget is the `core.path_rules` entry of [core/hooks/README.md](../../core/hooks/README.md).

The docs say PostToolUse honours `additionalContext` for `apply_patch` (fact C1). Whether the model receives that context was not observed on a real install yet, so the `agent-buenzli-elixir` skill keeps its "read matching rules" sentence as a backup.

## Tests

- The golden cases (`harnesses/test/fixtures/golden/`, the entry against the fact rows below).
- `harnesses/codex/test/test_codex_build.py` (the build and the built packages).
- `scripts/test/build-local-test.sh` (the built packages through the launcher).

The payload mapper is `core/go/adapter/` (Codex payload -> neutral event -> dispatch -> response).

## Debugging: `buenzli explain`

`buenzli explain <harness> <event>` reports what the hooks would do for a payload, without doing it (the agent can run it from its Bash tool: `bin/buenzli explain claude post_edit < payload.json`). Same payload mapping, stack detection, hook order and decisions as `buenzli hook`; plain text on stdout, exit 0 (exit 2 only for a usage error).

The report lists:

- the payload fields read (a field it cannot read is named, never dropped);
- the project root and how it was found;
- the stacks detected and the marker file that proves each;
- the hooks that would run in order with their decisions (digest chosen, rule files matched per path and glob, Credo files and changed lines, setup items found);
- the output budget with what would be cut.

It writes no log record and no state file and never starts `mix`; it only reads Git (`rev-parse`, `diff`, `ls-files`) and Mise (`ls`, `which`). `buenzli explain --help` prints the usage.

## Verified hook facts

Read at the source on the date shown; each row is pinned by the named payload fixture or by the named test. A fact the page does not settle is marked unverified with the conservative fallback; real-install checks are non-blocking owner questions.

| ID | Fact | Source | Read | Fixture | Status |
|---|---|---|---|---|---|
| C1 | SessionStart, SubagentStart, PreToolUse and PostToolUse accept `hookSpecificOutput.additionalContext` (plain stdout also becomes developer context on SessionStart, SubagentStart, UserPromptSubmit). | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/session_start_startup.json`, `../test/fixtures/codex/subagent_start.json`, `../test/fixtures/codex/pre_tool_use_bash.json` | documented |
| C2 | SessionStart `source` is one of startup, resume, clear, compact, fork; after a compaction the hooks matching `compact` run before the next model request. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/session_start_startup.json`, `../test/fixtures/codex/session_start_compact.json` | documented |
| C3 | Common input fields: `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `model`; `permission_mode` on SessionStart, SubagentStart and tool events; `turn_id` on turn-scoped hooks. SubagentStart has no documented extra field. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/subagent_start.json` | documented |
| C4 | `apply_patch` reports `tool_name: "apply_patch"` and the patch text in `tool_input.command`. The page lists no other `tool_input` key. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/post_tool_use_apply_patch.json` | `command` documented; other keys unverified, fallback: read only `command`, ignore every other key |
| C5 | Shell calls and unified exec (`exec_command`) both match and report as `Bash`, with `tool_input.command`; a later `write_stdin` poll can deliver the original command's PostToolUse and does not re-run PreToolUse. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/post_tool_use_bash.json`, `../test/fixtures/codex/post_tool_use_exec_command.json` | documented |
| C6 | PreToolUse and PostToolUse input carry `tool_use_id`. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/pre_tool_use_bash.json` | documented |
| C7 | `tool_input.workdir` of a shell call: the page does not mention it. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/post_tool_use_bash_workdir.json` | unverified, fallback: use `workdir` only when it is a string naming a directory, else the payload `cwd` (C16 is what a real install sent) |
| C8 | Whether Codex keeps hook context across `compact`: the page does not say; it only says the `compact` SessionStart hooks run before the next request. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | `../test/fixtures/codex/session_start_compact.json` | unverified, fallback: send the digest again on `compact` (C17 is what a real install did) |
| C9 | `additionalContextLimit` is set per command handler, default about 2,500 tokens, a positive integer replaces it, `0` passes the full text; it is ignored with a configuration warning on events that cannot produce context. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | - | documented; pinned by `test/test_codex_build.py::test_context_limit_values` |
| C10 | PostToolUse exit 2 with the reason on stderr acts like `decision: "block"`: the command is not undone, the tool result is replaced by the feedback. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | - | documented; pinned by `adapter/post-edit-block-exit-2-stderr` (golden case: exit 2 with the feedback on stderr) and `shell/same-changed-files-both-harnesses` (a shell block folds into the context, exit 0) |
| C11 | `PLUGIN_ROOT` and `PLUGIN_DATA` (plus `CLAUDE_PLUGIN_ROOT` and `CLAUDE_PLUGIN_DATA` for compatibility) are set for hook commands. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | - | documented; pinned by `entry/codex-plugin-data` (golden case) |
| C12 | The shape of `tool_response` in Codex PostToolUse input is not documented. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | - | unverified, fallback: no Codex hook reads `tool_response`; pinned by `entry/tool-response-not-read` (golden case) |
| C13 | Hook events the page lists: SessionStart, SessionEnd, SubagentStart, UserPromptSubmit, PreToolUse, PermissionRequest, PostToolUse and others. This package uses only SessionStart, SubagentStart, PreToolUse and PostToolUse. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | - | documented; pinned by `test/test_codex_build.py::test_the_registrations_of_the_merged_plugin` (the registered events) |
| C14 | A changed bundled hook script needs a new review (trust) before Codex runs it, so every upgrade that changes a script asks for approval again. | https://learn.chatgpt.com/docs/hooks | 2026-12-05 | - | documented; Codex behaviour, not testable here (the install note at the top tells the user) |
| C15 | Real install (Codex CLI 0.175.0): `apply_patch` PreToolUse and PostToolUse, create and update, carry `tool_input` with only `command` (the patch text) and a top-level `tool_target_is_remote: false` (patch events only); no hook reads that field, a `true` value is a future case. | https://learn.chatgpt.com/docs/hooks | 2026-12-10 | `../test/fixtures/codex/post_tool_use_apply_patch_real.json`, `../test/fixtures/codex/pre_tool_use_apply_patch_real.json` | verified on a real install; pinned by `entry/codex-real-payload-apply-patch` (golden case) |
| C16 | Real install: a shell call's `tool_input` holds only `command` (no `workdir`), and the top-level `cwd` is the effective tool directory (a subfolder); SessionStart `cwd` is the session root. | https://learn.chatgpt.com/docs/hooks | 2026-12-10 | `../test/fixtures/codex/post_tool_use_bash_subfolder_cwd.json` | verified on a real install; pinned by `entry/codex-real-payload-bash-subfolder-cwd` (golden case) |
| C17 | Real install: SessionStart runs again with `source: "compact"` after `/compact`; a silent run did not recover the startup context, a replay run showed the fresh one (one manual-compaction sample). | https://learn.chatgpt.com/docs/hooks | 2026-12-10 | `../test/fixtures/codex/session_start_compact_real.json` | verified on a real install; pinned by `digest/codex-real-payload-compact-digest` (golden case) |

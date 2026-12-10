# Golden cases

One JSON file per case, in a folder per area (`entry/`, `adapter/`, `dispatch/`; later areas add their own folder). A case builds a plugin tree, runs the hook once per call exactly as a harness does (payload on stdin, an empty environment holding only what is listed below) and checks what came out. The runner is `harnesses/golden/` (`go test ./harnesses/golden/`); it builds the Go binary and runs every case against it.

- **Go mode** (default): builds the binary once with `-tags goldentest` (which adds the `test.*` handlers of `core/go/testhooks/`) and the global build flags, and runs `plugin/bin/buenzli-<goos>-<goarch> hook <harness> <event>`.
The cases were proven against 0.4.0 (commit `a2ef470`) before any Go code answered them, and once more at the end of 0.5.0-P1; the reference mode and the Python stand-ins went with the Python hooks.

A new key needs its line here (`TestREADMEDocumentsEveryKey` fails on a key without a line; an unknown key in a case file fails the load).

## Comparison rules

Hook stdout, log lines, the `test.record` output and JSON files are compared **parsed**, never as bytes (Python's `json.dumps` and Go differ in spacing, escaping and key order). Placeholders in every string of a case (also inside `payload`, `payload_set`, `expect`, `options`, steps and dispatch files) are replaced by the runner: `@PROJECT@` (the project folder, a resolved path), `@DATA@` (plugin data folder), `@HOME@`, `@STATE@` (`XDG_STATE_HOME`), `@BIN@` (fake executables, leads `PATH`), `@LOG@` (`BUENZLI_CREDO_LOG`, always set), `@RECORD@` (the file `test.record` appends to), `@HOOKS@` (the tree's `hooks/` folder, `HookEnv.PluginRoot`), `@PLUGIN@` (the plugin root, the parent of `@HOOKS@`; `@PLUGIN@/bin/buenzli` is a copy of the built binary, so the `{buenzli}` command the setup check prints runs), and the POSIX-quoted forms `@PROJECT_Q@`, `@DATA_Q@` and `@LAUNCHER_Q@` (`@PLUGIN@/bin/buenzli`): single quotes around the path, a `'` inside written `'\''`.

The hook starts from an empty environment holding only `PATH` (`@BIN@:/usr/bin:/bin`, or `@BIN@:<folder of links>` after a `path_only` step), `LC_ALL=C.UTF-8`, `HOME`, `XDG_STATE_HOME`, `BUENZLI_CREDO_LOG`, `CLAUDE_PLUGIN_DATA` (Claude) or `PLUGIN_DATA` (Codex) set to `@DATA@`, the isolated git environment (`GIT_CEILING_DIRECTORIES` = the case folder, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`) and the case's `env`. The working directory is `@PROJECT@`.

## Case keys

- `name`: the file name without `.json`.
- `from`: the 0.4.0 tests the case lifts, as `<test file>::<test name>` (the back-reference of the maintainers' test map). Omitted for a case that has no 0.4.0 test (behaviour new in 0.5.0).
- `project`: a folder of `harnesses/test/fixtures/projects/`, copied to `@PROJECT@`; a path part `dot-x` becomes `.x`. Omitted: an empty `@PROJECT@`, no git.
- `project_dir`: the last path segment of `@PROJECT@` (default `project`), for the path cases (spaces, non-ASCII).
- `project_git`: default true; `false` leaves a copied project without a repository. Otherwise `git init`, `git add -A` and one commit run with the isolated environment.
- `plugin_dir`: the folder name of the plugin tree (default `plugin`), for the path cases.
- `dispatch`: a file of `dispatch-files/` (Go handler names), written to `hooks/dispatch.json` with the placeholders expanded. Omitted: the tree has no `dispatch.json`.
- `options`: map from an entry `name` (or its `call`) of the dispatch file to option overrides merged into that entry's `options` (for values like `-1`, `true`, `"100"`, `1.5`, `25000`). A key that names no entry fails the case.
- `bundle`: map from a file name in the tree's `hooks/` to a file of `dispatch-files/` (a bundled digest and the like).
- `steps`: setup actions run once before the first call, in order; see below.
- `env`: map of environment variables added to every call; a value `null` removes the variable (also one the runner sets by default).
- `calls`: the hook runs, in order; see below.

## Steps

One object per step with exactly one verb key. A relative path is relative to `@PROJECT@`; a path may start with a placeholder.

- `write`: file path; `text` is its content (placeholders expanded) and `pad_to` (bytes) pads it with spaces up to that size.
- `mkdir`: folder path (with parents).
- `symlink`: link path; `to` is the target (placeholders expanded, a relative target stays relative).
- `chmod`: path; `mode` is an octal string, for example `"0000"`.
- `touch`: path (created empty when missing); `mtime` sets its modification time (Unix seconds).
- `remove`: path (file or folder tree).
- `git`: an argv list run in `@PROJECT@` with the isolated environment (author and committer set); for example `["-C", "@HOME@/other", "init", "-q"]`.
- `bin`: a fake executable name in `@BIN@`; `script` is its content (mode 0755).
- `sh`: a command line run through `/bin/sh -c` in `@PROJECT@` with the environment of a Claude call (a non-zero exit fails the case); placeholders expanded. The cases run a command the hook printed, to prove it works as printed.
- `path_only`: a list of tool names; `PATH` is rebuilt to `@BIN@` plus a folder holding only links to those tools. `[]` leaves no tool (no `git`, no `sh`).

## Calls

- `subcommand`: the `buenzli` subcommand, `hook` (default), `setup` (`buenzli setup <args...>`, see `args`; no stdin, no `harness`/`event`; check `stdout_text`, `exit`, `files`) or `explain` (`buenzli explain <harness> <event>`: the same payload on stdin, plain-text report on stdout; the Codex stdout shape check applies to `hook` only).
- `args`: for `subcommand: "setup"`, the arguments after `setup` (a list of strings, placeholders expanded).
- `harness`, `event`: `claude` or `codex`; the neutral event name (`session_start`, `subagent_start`, `instructions_loaded`, `pre_shell`, `post_edit`, `post_shell`) or any other string to test a bad argument.
- stdin, one of: `payload_file` (a file under `harnesses/test/fixtures/`, for example `claude/post_tool_use_edit.json`; its `/tmp/demo_app` becomes `@PROJECT@`), `payload` (an inline object), `payload_raw` (the exact text), `payload_hex` (the exact bytes as hex, for invalid UTF-8).
- `payload_set`: map of dotted keys (`tool_input.file_path`) to the value to put there; `payload_unset`: dotted keys to delete; `payload_size`: pads the object with a top-level string `pad` so the whole payload is exactly that many bytes. These three apply to `payload_file` and `payload`.
- `env`: like the case `env`, for this call only (merged over it).
- `steps`: run before this call.
- `expect`: see below.

## Expectations

- `exit`: the exit code (default 0).
- `stdout`: `""` for empty, otherwise one JSON object compared parsed (the output must be that object followed by one `"\n"`). Without `stdout`, `context` and `stdout_is_response`, stdout must be empty.
- `stdout_is_response`: true when stdout is empty or exactly one JSON object line, nothing else (the stray-stdout cases).
- `context`: the parsed `hookSpecificOutput`, which must hold exactly `hookEventName` and `additionalContext`: `event` is the harness event name; `equals`, `contains` (list), `not_contains` (list); `length_max_utf16` and `length_max_bytes` are upper bounds, `length_utf16` and `length_bytes` exact lengths (UTF-16 code units, UTF-8 bytes); `length_min_bytes` a lower bound in UTF-8 bytes; `every_line_matches` a regular expression (Go syntax, `regexp.MatchString` on each line, so anchor it) that every line of the text must match (the cut cases: no line may be a half command).
- `stdout_text`: for an `explain` call, the plain text on stdout: `contains` and `not_contains` (lists of strings) and `in_order` (strings that must appear in that order, each after the one before). Replaces the JSON checks of stdout.
- `elapsed_max_ms`: an upper bound on the wall time of the call in milliseconds (a hanging tool must be cut off by the hook's own bound; `digest/hanging-git-at-session-start`: a `git` that sleeps 30 s, the digest still arrives after the 3 s root lookup bound). Set it far above the hook's own bound so load cannot flip it.
- `project_unchanged`: true = no file of `@PROJECT@` outside `.git` was created, removed or changed by the call (name, mode, size and content hash compared before and after).
- `stderr`: `empty` (true), `equals` (the whole text), `contains` (list).
- `log`: records that must appear in the log lines this call wrote, in order; each compares only the keys it lists (subset match, nested objects likewise). The `error` key is compared for presence only, never its value (it holds the implementation's error type name). Every record carries the binary's `version`; a case pins the key with any value (`"version": "<any>"`), and the runner only checks that it is a non-empty string. The same holds for `instructions_log` lines.
- `log_absent`: records that must not appear in this call's log lines (a record `{}` matches any line, so `[{}]` means no log line).
- `record`: what `test.record` appended during this call: an object (exactly one line) or a list (that many lines, in order), each a subset match of the neutral event JSON (the keys below); an empty object inside matches only an empty object (`"record": {}` means no instruction record).
- `instructions_log`: a list of records; the lines this call appended to the instruction log (`@STATE@/agent-buenzli/instructions.log`, the default with the call environment), exactly that many, in order, each a subset match (nested objects likewise); `[]` means none. A case that sets `BUENZLI_INSTRUCTIONS_LOG` checks that file through `files`.
- `files`: map from a path to `"exists"`, `"absent"`, an exact text (non-JSON files) or `{"json": ...}` (a JSON file compared parsed, whole; a top-level `"version": "<any>"` matches any non-empty string).

## Test handlers

Only `test.*` handlers are used by `entry/`, `adapter/` and `dispatch/`; `changes/` and `shell/` run `test.lines` (dispatch files `lines.json`, `shell-lines.json`, `shell-lines-md.json`, `shell-hooks.json`, `shell-block.json`; the shell cases take their snapshot from the real `core/go/shell`, the state file name is a hash of the temp project path, so a case sees the state only through its effects and through `files` of names it wrote itself); `digest/` runs the real `core.digest` and `core.digest_bundled` (dispatch files `digest.json`, `digest-bundled.json`, `digest-both.json`; the bundled digest is the `bundle` file `elixir-digest.md`; the digest cases look at the instruction log through `instructions_log`) and `instlog/` the real `core.instlog` (`instlog.json`); `path_rules/` runs the real `core.path_rules` handler (dispatch file `path-rules.json`; its `options` overrides name the entry `pr`; the state file name is a hash of the temp project path, so a case sees the state only through repeated calls). `setup_check/` runs the real core setup check with the real core and Elixir items (dispatch file `setup-check.json`, the build output, pinned by `test_golden_setup_check_dispatch_matches_build`; every case writes a fake `rtk` so the machine item stays quiet) and, in the cases that name the dispatch file `setup-core.json`, the real `core.setup_check` with the test setup detectors of `testhooks.SetupDetectors` (`test.missing`: missing, `options.root` sets the root and `options.v` the var `v`; `test.present`; `test.error`: fails; `test.slow`: blocks for a minute; the goldentest build reads the shared deadline from `BUENZLI_SETUP_DEADLINE_MS`); the cases set `HOME` to the case folder so the walk without git stops there; the cases that name `setup-core-items.json` (Claude) or `setup-core-items-codex.json` (Codex) run the real core items of `core/stack.toml` with the real detectors (the files are the build output, pinned by `test_golden_setup_dispatch_matches_build`; a Codex case that needs the plugin state to be this session's sets `plugin_dir` to `home/.codex/plugins/cache/m/agent-buenzli/1.0`). `credo/` runs the real `elixir.credo_changed` (dispatch file `credo-changed.json`; the cases write `mix.exs`, a fake `mix` (and `mise`) into `@BIN@`, restrict `PATH` with `path_only` so a host Mise is not found, and let the fake `mix` touch `@HOME@/mix-ran`; `BUENZLI_CREDO_BUDGET` stays small where a case waits for a timeout). `budget/`  runs `test.context` with the real digest, setup check and path rules under the output budget (dispatch files `budget-ctx-digest.json`, `budget-real.json`; `budget-codex-limits.json` carries the top-level `context_limits` of a Codex package, tokens per neutral event). `stacks/` runs `test.context` in three dispatch files that declare stacks (`stacks-two.json`: the `elixir` stack with the real detector `elixir.mix_root` and a second stack `other` with the test detector `test.marker_root`, which finds a file `STACK_B` from the start folder up to the Git toplevel; `stacks-digest.json`: the real digest handlers; `stacks-credo.json`: the real `elixir.credo_changed` tagged `elixir`, for the monorepo case with a fake `mix`); the cases set `HOME` to the case folder so the walk without Git stops there. `explain/` runs `buenzli explain` with the real handlers (dispatch file `explain-all.json`: the real core and Elixir hooks with the `elixir` stack). `oldplugins/` runs `test.record` and `test.context` (dispatch file `oldplugins.json`) with a 0.4 plugin written into the state file under `@HOME@/.claude/plugins/` (Codex: `@HOME@/.codex/config.toml`); the cases that must name the old plugins live only there (the names guard excludes this folder). `spec_phase/` runs the real `core.spec_phase` (dispatch file `spec-phase.json`, the bundled rules written by a step to `@HOOKS@/core-spec.md`; its state is `@DATA@/spec-phase/`). `flow_reminder/` runs the real `elixir.flow_reminder` (dispatch file `flow-reminder.json`; the cases build a Git repository by steps, on branch `feature` off `main`; its state is `@DATA@/flow-reminder/`). Other areas add their own folders. They live in `core/go/testhooks/` (build tag `goldentest`; the detector `test.marker_root` is registered by `testhooks.Detectors`).

- `test.record`: appends the neutral event as one JSON line to `options.record`: `kind`, `harness`, `cwd`, `start`, `root`, `session_id`, `agent_id`, `agent_type`, `tool_use_id`, `source`, `record`, `edits` (`[{path, new_texts}]`), `plugin_root`, `data_dir`; `null` for an empty string or for "scope by the diff" (`new_texts`), `[]` for an empty list. Option `print` (a string) also prints it to stdout; option `print_child` (a string) lets a child process print it, inheriting stdout (the stray-stdout cases).
- `test.context` and `test.block`: answer `options.text` (repeated `options.repeat` times, default once) as context or block; without a string `text` they answer nothing.
- `test.raise`: fails (a Go panic), to show a broken hook is logged and skipped.
- `test.lines`: one context line per edited file with its changed lines (0.4.0 `LINES` of `test_conformance.py`); used by the `changes/` and `shell/` areas. It fails loudly (the dispatch logs the error) when it has no project root, an edit outside it or a lookup error, so a git timeout shows as a logged error of the entry.

## Dispatch files and fixtures

`dispatch-files/` holds the dispatch documents in Go names (a `call` is a handler name, `^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$`; an entry may carry `"stack"` and the file a top-level `"stacks"` list, see `stacks/`; without them an entry is core and the file declares no stacks, so the 0.4.0-era files keep working). Synthetic only: payloads use `/tmp/demo_app`, projects are `demo_app`.

## Notes on cases that differ from 0.4.0

- The two cases that pinned that 0.4.0 never truncates a context (`entry/claude-context-over-10000-whole`, `digest/large-digest-not-truncated`) are gone: the output budget (10,000 UTF-16 code units for Claude Code) narrows that on purpose, and `budget/claude-largest-case` covers the cut.
- `adapter/invalid-utf8` pins only what holds either way (no `error` log line). `adapter/invalid-utf8-replaced` pins the Go behaviour: invalid UTF-8 bytes in the payload become U+FFFD (one per bad byte) and the hook runs normally (record shows the replaced `session_id`, no `error` log line). 0.4.0 depended on the Python version here (3.15 kept surrogate escapes, older versions logged a `UnicodeDecodeError` and ran nothing).

# Golden cases

One JSON file per case, in a folder per area (`entry/`, `adapter/`, `dispatch/`; later areas add their own folder). A case builds a plugin tree, runs the hook once per call exactly as a harness does (payload on stdin, an empty environment holding only what is listed below) and checks what came out. The runner is `harnesses/golden/` (`go test ./harnesses/golden/`); it builds the Go binary and runs every case against it.

- **Go mode** (default): builds the binary once with `-tags goldentest` (which adds the `test.*` handlers of `core/go/testhooks/`) and the global build flags, its version `VERSION` without a pre-release part (a `-rc` binary would offer no `buenzli refresh`), and runs `plugin/bin/buenzli-<goos>-<goarch> hook <harness> <event>`.
The cases were proven against 0.4.0 (commit `a2ef470`) before any Go code answered them; the reference mode and the Python stand-ins went with the Python hooks.

A new key needs its line here (`TestREADMEDocumentsEveryKey` fails on a key without a line; an unknown key in a case file fails the load).

## Comparison rules

Hook stdout, log lines, the `test.record` output and JSON files are compared **parsed**, never as bytes (Python's `json.dumps` and Go differ in spacing, escaping and key order).

### Placeholders

Placeholders in every string of a case (also inside `payload`, `payload_set`, `expect`, `options`, steps and dispatch files) are replaced by the runner:

| Placeholder | Value |
|---|---|
| `@PROJECT@` | the project folder, a resolved path |
| `@DATA@` | plugin data folder |
| `@HOME@` | the home folder |
| `@STATE@` | `XDG_STATE_HOME` |
| `@BIN@` | fake executables, leads `PATH` |
| `@LOG@` | `BUENZLI_CREDO_LOG`, always set |
| `@RECORD@` | the file `test.record` appends to |
| `@HOOKS@` | the tree's `hooks/` folder, `HookEnv.PluginRoot` |
| `@PLUGIN@` | the plugin root, the parent of `@HOOKS@` |
| `@GOROOT@` and `@GOCACHE@` | the `GOROOT` and `GOCACHE` of the `go` that runs the tests, read once with `go env` |
| `@VERSION@` | the content of the repo's `VERSION`, the version of the built binary |
| `@PROJECT_Q@`, `@DATA_Q@` and `@LAUNCHER_Q@` (`@PLUGIN@/bin/buenzli`) | the POSIX-quoted forms: single quotes around the path, a `'` inside written `'\''` |

- `@PLUGIN@/bin/buenzli` is a copy of the built binary, so the `{buenzli}` command the setup check prints runs.
- A Go hook case links `@GOROOT@/bin/go` into `@BIN@` and shares the build cache.
- `@VERSION@` is there so that a case does not change with a release.

### Environment

The hook starts from an empty environment holding only:

- `PATH` (`@BIN@:/usr/bin:/bin`, or `@BIN@:<folder of links>` after a `path_only` step);
- `LC_ALL=C.UTF-8`, `HOME`, `XDG_STATE_HOME` and `BUENZLI_CREDO_LOG`;
- `CLAUDE_PLUGIN_DATA` (Claude) or `PLUGIN_DATA` (Codex) set to `@DATA@`;
- the isolated git environment (`GIT_CEILING_DIRECTORIES` = the case folder, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`);
- the case's `env`.

The working directory is `@PROJECT@`.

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

- `subcommand`: the `buenzli` subcommand:
  - `hook` (default);
  - `setup` (`buenzli setup <args...>`, see `args`; no stdin, no `harness`/`event`; check `stdout_text`, `exit`, `files`);
  - `explain` (`buenzli explain <harness> <event>`: the same payload on stdin, plain-text report on stdout; the Codex stdout shape check applies to `hook` only).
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
- `context`: the parsed `hookSpecificOutput`, which must hold exactly `hookEventName` and `additionalContext`:
  - `event` is the harness event name;
  - `equals`, `contains` (list), `not_contains` (list);
  - `length_max_utf16` and `length_max_bytes` are upper bounds, `length_utf16` and `length_bytes` exact lengths (UTF-16 code units, UTF-8 bytes);
  - `length_min_bytes` a lower bound in UTF-8 bytes;
  - `every_line_matches` a regular expression (Go syntax, `regexp.MatchString` on each line, so anchor it) that every line of the text must match (the cut cases: no line may be a half command).
- `stdout_text`: for an `explain` call, the plain text on stdout: `contains` and `not_contains` (lists of strings) and `in_order` (strings that must appear in that order, each after the one before). Replaces the JSON checks of stdout.
- `elapsed_max_ms`: an upper bound on the wall time of the call in milliseconds (a hanging tool must be cut off by the hook's own bound; `digest/hanging-git-at-session-start`: a `git` that sleeps 30 s, the digest still arrives after the 3 s root lookup bound). Set it far above the hook's own bound so load cannot flip it.
- `project_unchanged`: true = no file of `@PROJECT@` outside `.git` was created, removed or changed by the call (name, mode, size and content hash compared before and after).
- `stderr`: `empty` (true), `equals` (the whole text), `contains` (list).
- `log`: records that must appear in the log lines this call wrote, in order; each compares only the keys it lists (subset match, nested objects likewise).
  - The `error` key is compared for presence only, never its value (it holds the implementation's error type name).
  - Every record carries the binary's `version`; a case pins the key with any value (`"version": "<any>"`), and the runner only checks that it is a non-empty string. The same holds for `instructions_log` lines.
- `log_absent`: records that must not appear in this call's log lines (a record `{}` matches any line, so `[{}]` means no log line).
- `record`: what `test.record` appended during this call: an object (exactly one line) or a list (that many lines, in order), each a subset match of the neutral event JSON (the keys below); an empty object inside matches only an empty object (`"record": {}` means no instruction record).
- `instructions_log`: a list of records; the lines this call appended to the instruction log (`@STATE@/agent-buenzli/instructions.log`, the default with the call environment), exactly that many, in order, each a subset match (nested objects likewise); `[]` means none. A case that sets `BUENZLI_INSTRUCTIONS_LOG` checks that file through `files`.
- `files`: map from a path to `"exists"`, `"absent"`, an exact text (non-JSON files) or `{"json": ...}` (a JSON file compared parsed, whole; a top-level `"version": "<any>"` matches any non-empty string).

## Test handlers

They live in `core/go/testhooks/` (build tag `goldentest`; the detector `test.marker_root` is registered by `testhooks.Detectors`). The cases of `entry/`, `adapter/` and `dispatch/` use no other handlers.

- `test.record`: appends the neutral event as one JSON line to `options.record`: `kind`, `harness`, `cwd`, `start`, `root`, `session_id`, `agent_id`, `agent_type`, `tool_use_id`, `source`, `record`, `edits` (`[{path, new_texts}]`), `plugin_root`, `data_dir`; `null` for an empty string or for "scope by the diff" (`new_texts`), `[]` for an empty list. Option `print` (a string) also prints it to stdout; option `print_child` (a string) lets a child process print it, inheriting stdout (the stray-stdout cases).
- `test.context` and `test.block`: answer `options.text` (repeated `options.repeat` times, default once) as context or block; without a string `text` they answer nothing.
- `test.raise`: fails (a Go panic), to show a broken hook is logged and skipped.
- `test.lines`: one context line per edited file with its changed lines (0.4.0 `LINES` of `test_conformance.py`); used by the `changes/` and `shell/` areas. It fails loudly (the dispatch logs the error) when it has no project root, an edit outside it or a lookup error, so a git timeout shows as a logged error of the entry.

## Handlers per area

Other areas than `entry/`, `adapter/` and `dispatch/` run the handlers below. Other areas add their own folders.

| Area | Runs | Dispatch files |
|---|---|---|
| `changes/` and `shell/` | `test.lines` | `lines.json`, `shell-lines.json`, `shell-lines-md.json`, `shell-hooks.json`, `shell-block.json` |
| `reported/` | the real `core.reported_reset` | `reported-reset.json` |
| `digest/` | the real `core.digest` and `core.digest_bundled` | `digest.json`, `digest-bundled.json`, `digest-both.json` |
| `instlog/` | the real `core.instlog` | `instlog.json` |
| `path_rules/` | the real `core.path_rules` handler | `path-rules.json` |
| `setup_check/` | the real core setup check | see below |
| `credo/` | the real `elixir.credo_changed` | `credo-changed.json` |
| `budget/` | `test.context` with the real digest, setup check and path rules under the output budget | `budget-ctx-digest.json`, `budget-real.json`, `budget-codex-limits.json` |
| `stacks/` | `test.context` in three dispatch files that declare stacks | see below |
| `explain/` | `buenzli explain` with the real handlers | `explain-all.json`, `explain-rust.json` |
| `oldplugins/` | `test.record` and `test.context` | `oldplugins.json` |
| `spec_phase/` | the real `core.spec_phase` | `spec-phase.json` |
| `go_vet/` | the real `go.vet_changed` | `go-vet.json` |
| `go_staticcheck/` | the real `go.staticcheck_commit` | `go-staticcheck.json` |
| `flow_reminder/` | the real `elixir.flow_reminder` | `flow-reminder.json` |
| `rust_fmt/` | the real `rust.fmt_changed` | `rust-fmt.json` |
| `rust_clippy/` | the real `rust.clippy_commit` | `rust-clippy.json` |
| `rust_deny/` | the real `rust.deny_commit` | `rust-deny.json` |

### Shell, reported, digest and path rules

- **`shell/`:** the cases take their snapshot from the real `core/go/shell`. The state file name is a hash of the temp project path, so a case sees the state only through its effects and through `files` of names it wrote itself.
- **`reported/`:** `path-rules.json`, `spec-phase.json` and `flow-reminder.json` also carry `core.reported_reset` for the cases that send a text again after `clear` or `compact`.
- **`digest/`:** the bundled digest is the `bundle` file `elixir-digest.md`. The cases look at the instruction log through `instructions_log`.
- **`path_rules/`:** the `options` overrides of the dispatch file name the entry `pr`. The state file name is a hash of the temp project path, so a case sees the state only through repeated calls.

### `setup_check/`

- **`setup-check.json`** holds the real core and Elixir items. It is the build output, pinned by `test_golden_setup_check_dispatch_matches_build`. Every case writes a fake `rtk` so the machine item stays quiet.
- **`setup-core.json`** runs, in the cases that name it, the real `core.setup_check` with the test setup detectors of `testhooks.SetupDetectors`. The cases set `HOME` to the case folder so the walk without git stops there. The detectors:
  - `test.missing`: missing, `options.root` sets the root and `options.v` the var `v`;
  - `test.present`;
  - `test.error`: fails;
  - `test.slow`: blocks for a minute; the goldentest build reads the shared deadline from `BUENZLI_SETUP_DEADLINE_MS`.
- **`setup-core-items.json`** (Claude) and **`setup-core-items-codex.json`** (Codex) run the real core items of `core/stack.toml` with the real detectors. The files are the build output, pinned by `test_golden_setup_dispatch_matches_build`.
  - A Codex case that needs the plugin state to be this session's sets `plugin_dir` to `home/.codex/plugins/cache/m/agent-buenzli/1.0`.
- **The `rust-*` cases** use `setup-check.json`. A fake `cargo` in `@BIN@` answers `--version` and `metadata` and notes each run under `@HOME@`, so a silent case shows through the notes of the fake, or without a fake through the log, whether the detector asked.

### `credo/`

- The cases write `mix.exs`, a fake `mix` (and `mise`) into `@BIN@`, restrict `PATH` with `path_only` so a host Mise is not found, and let the fake `mix` touch `@HOME@/mix-ran`.
- `BUENZLI_CREDO_BUDGET` stays small where a case waits for a timeout.
- `queued-second-edit` runs a second hook through `@PLUGIN@/bin/buenzli` from inside the fake `mix` of the first, which holds the project lock. So the second waits the 10 s lock wait, queues its file, and the first checks it.

### `budget/` and `stacks/`

- `budget-codex-limits.json` carries the top-level `context_limits` of a Codex package, tokens per neutral event.
- The dispatch files of `stacks/`:
  - `stacks-two.json`: the `elixir` stack with the real detector `elixir.mix_root` and a second stack `other` with the test detector `test.marker_root`, which finds a file `STACK_B` from the start folder up to the Git toplevel;
  - `stacks-digest.json`: the real digest handlers;
  - `stacks-credo.json`: the real `elixir.credo_changed` tagged `elixir`, for the monorepo case with a fake `mix`.
- The cases of `stacks/` set `HOME` to the case folder so the walk without Git stops there.

### `explain/`, `oldplugins/`, `spec_phase/` and `flow_reminder/`

- **`explain/`:** `explain-all.json` holds the real core and Elixir hooks with the `elixir` stack. `rust-fmt` and `rust-commit` name `explain-rust.json`, the `rust` stack with its three hooks, and fake a `cargo` and a `rustfmt` that fail the case when they are started.
- **`oldplugins/`:** a 0.4 plugin is written into the state file under `@HOME@/.claude/plugins/` (Codex: `@HOME@/.codex/config.toml`). The cases that must name the old plugins live only there (the names guard excludes this folder).
- **`spec_phase/`:** the bundled rules are written by a step to `@HOOKS@/core-spec.md`; its state is `@DATA@/spec-phase/`.
- **`flow_reminder/`:** the cases build a Git repository by steps, on branch `feature` off `main`; its state is `@DATA@/flow-reminder/`.

### `go_vet/`

- The dispatch file holds the `go` stack with the real detector `go.module_root`.
- The cases build a module and a Git repository by steps, link the runner's `go` into `@BIN@` (`symlink` to `@GOROOT@/bin/go`), set `BUENZLI_GO_LOG` to `@LOG@` and `GOCACHE` to `@GOCACHE@`. `no-go-binary` links none and keeps only `git` with `path_only`.
- The lock and the per-session set live in `@DATA@`.
- Fixture modules import the standard library only, nothing is downloaded. The exceptions:
  - `missing-module-told` imports a module that no `require` names, to pin its `package_not_provided` notice;
  - `modules-missing-told-once` requires a module with a `go.sum` line that no module cache holds (`example.com/dep`), to pin the one `modules_missing` notice;
  - `go-sum-entry-missing` requires it without a `go.sum`.

### `go_staticcheck/`

- The cases build a module and a Git repository by steps and write a fake `staticcheck` into `@BIN@` (`no-tool` writes none). `BUENZLI_GO_LOG` is `@LOG@`.
- The fake does one of these:
  - it prints JSON lines for the module's own `a.go` (in `modules-missing-told-once` a `compile` entry naming the missing module cache, in `go-sum-entry-missing` one naming the missing `go.sum` entry);
  - it prints stderr of an old build;
  - it sleeps past the budget the case sets with `options` `budget_ms`.

### `rust_fmt/` and `rust_clippy/`

`rust_deny/` works the same way: a fake `cargo` answers `deny`, or says that there is no such command.

- `rust-fmt.json` holds the `rust` stack with the real detector `rust.package_root`. `rust-clippy.json` also holds `fmt_changed`, so that a case sees one notice told between both hooks.
- The cases write a fake `cargo` and `rustfmt` into `@BIN@` and set `BUENZLI_RUST_LOG` to `@LOG@`. No case needs a Rust toolchain (`no-rustfmt-told-once` keeps only `git` with `path_only`, so a `rustfmt` of the machine is not found).
- What the fakes print was recorded with cargo 1.100.1, clippy 0.1.100 and rustfmt 1.11.0 and cut to the fields the hooks read. The texts of a toolchain that is not installed are those of the hooks' own tests.
- The `cargo metadata` answers of `rust_clippy/nested-workspace` and `rust_clippy/denied-lint-names-the-rest` were written by hand after the recorded form.

## Dispatch files and fixtures

`dispatch-files/` holds the dispatch documents in Go names (a `call` is a handler name, `^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$`; an entry may carry `"stack"` and the file a top-level `"stacks"` list, see `stacks/`; without them an entry is core and the file declares no stacks, so the 0.4.0-era files keep working). Synthetic only: payloads use `/tmp/demo_app`, projects are `demo_app`.

## Notes on cases that differ from 0.4.0

- The two cases that pinned that 0.4.0 never truncates a context (`entry/claude-context-over-10000-whole`, `digest/large-digest-not-truncated`) are gone: the output budget (10,000 UTF-16 code units for Claude Code) narrows that on purpose, and `budget/claude-largest-case` covers the cut.
- `adapter/invalid-utf8` pins only what holds either way (no `error` log line). `adapter/invalid-utf8-replaced` pins the Go behaviour: invalid UTF-8 bytes in the payload become U+FFFD (one per bad byte) and the hook runs normally (record shows the replaced `session_id`, no `error` log line). 0.4.0 depended on the Python version here (3.15 kept surrogate escapes, older versions logged a `UnicodeDecodeError` and ran nothing).

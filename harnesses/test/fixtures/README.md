# Hook payload fixtures

Synthetic payloads written for the tests (paths under `/tmp/demo_app`), each holding only fields the official docs name (see the `Verified hook facts` tables of `harnesses/codex/README.md` and `harnesses/claude/README.md`). Shape test: `harnesses/test/test_fixture_shapes.py`. One line per file, naming its first fact row:

- `claude/instructions_loaded.json`: row K3
- `claude/post_tool_use_bash.json`: row K4
- `claude/post_tool_use_edit.json`: row K5
- `claude/post_tool_use_multiedit.json`: row K7
- `claude/post_tool_use_write.json`: row K6
- `claude/pre_tool_use_bash.json`: row K4
- `claude/session_start_startup.json`: row K1
- `claude/subagent_start.json`: row K2
- `codex/post_tool_use_apply_patch.json`: row C4
- `codex/post_tool_use_apply_patch_real.json`: row C15
- `codex/post_tool_use_bash.json`: row C5
- `codex/post_tool_use_bash_subfolder_cwd.json`: row C16
- `codex/post_tool_use_bash_workdir.json`: row C7
- `codex/post_tool_use_exec_command.json`: row C5
- `codex/pre_tool_use_apply_patch_real.json`: row C15
- `codex/pre_tool_use_bash.json`: row C1
- `codex/session_start_compact.json`: row C2
- `codex/session_start_compact_real.json`: row C17
- `codex/session_start_startup.json`: row C1
- `codex/subagent_start.json`: row C1

## Fixture projects

Written for the golden cases (no project data; a path part `dot-x` is copied as `.x`, so no nested `.claude` or `.worktrees` sits in the repo):

- `projects/digest/`: a Mix project with a project digest.
- `projects/worktree/`: no top-level digest, one in `.worktrees/feature/` (the worktree fallback).
- `projects/mix_no_digest/`: a Mix project without a digest (the bundled fallback).
- `projects/path_rules/`: a `glob-table.json` with two path-scoped rules.
- `projects/edit/`: one Elixir file, edited by the tests after the commit.

## Golden cases

`golden/` holds the golden cases of the hook implementation (one JSON per case, a folder per area) with their dispatch files and the fixture dispatch documents in Go handler names. The format and every key are documented in `golden/README.md`; the runner is `harnesses/golden/` (`go test ./harnesses/golden/`). The payload fixtures above and the fixture projects are shared with the cases (`payload_file`, `project`).


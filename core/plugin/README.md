# buenzli-core (Claude Code plugin)

Claude Code plugin `buenzli-core` (marketplace `agent-buenzli`, repo root `.claude-plugin/marketplace.json`): the hooks that name no language. Both fail open.

- `hooks/instructions-log.sh` (InstructionsLoaded): appends the hook input to `$GUARDRAILS_INSTRUCTIONS_LOG` (default `${XDG_STATE_HOME:-~/.local/state}/agent-buenzli/instructions.log`; folder and file are created private to the user, mode 700 and 600, and the log is rotated once to `instructions.log.1` above 5 MB): file, `load_reason` (`session_start`, `include`, `path_glob_match`), `agent_id` for subagents. Two hooks running at once may both rotate (the older `.log.1` is then lost); the log is best-effort. A state folder that already exists keeps its mode; only a folder the hook creates is made 700. Needs only `sh`.
- `hooks/digest-inject.sh` (SubagentStart): `additionalContext` with the rule digests: `$GUARDRAILS_DIGEST` (that one file), else the nearest rules folder from the agent's cwd through its Git worktree root, else, only when that search found no digest, the folder of the newest `<cwd>/.worktrees/*/.claude/rules` (or `<cwd>/.claude/worktrees/*/…`, older layout); this last fallback can hand a subagent another branch's digest, so a project that works in worktrees sets `GUARDRAILS_DIGEST` or runs agents inside their worktree. From the chosen folder it injects `digest.md` and every `*-digest.md` (stack digests such as `android-digest.md`; hidden files are not digests), sorted by name bytewise (`LC_ALL=C`, so the order is the same in every locale; a dangling `rules` link is skipped); the cwd falls back to `$PWD`. Needs `jq`.

The `GUARDRAILS_*` env vars keep their names, so hand-registered copies keep working. Stack hooks stay in `stacks/<stack>/plugin/`. A project runs either the plugin hooks or its own copies, never both.

Tests: `sh core/test/plugin/hooks_test.sh` (outside the plugin folder, which is copied into every user's plugin cache).

Install: `claude plugin install buenzli-core@agent-buenzli --scope project` after adding the marketplace (root [README.md](../../README.md#install)). Hand registration without the plugin: merge `hooks/settings.snippet.json` into the project's `.claude/settings.local.json` and replace `<playbook>` with the path of a playbook checkout.

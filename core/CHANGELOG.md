# core changelog

> Frozen at 0.4.0: new entries go to the root [CHANGELOG.md](../CHANGELOG.md); the 0.5.0 section below only points there.

Changes to `core/rules/` (ids, texts, globs) and to other core contracts. Newest first.

## 0.5.0 (unreleased)

The hooks and `fetch-rules` are the Go binary `buenzli`; the Python hooks, `core/scripts/fetch-rules`, the Python floor and `scripts/migrate-0.4.0` are removed (contracts: hook commands, `stack.toml` call values, `fetch-rules`, output budget, logged `error` names). The entry is in the root [CHANGELOG.md](../CHANGELOG.md) ("Next release: 0.5.0").

## 0.2.3 — stack-neutral plan pre-flight, companion build inputs, locale-independent digest order (2026-12-04)

Plugin `buenzli-core` is 0.1.2 (patch: the `digest-inject.sh` fix below).

- `digest-inject.sh` sorts the digests of the chosen folder, and the newest-worktree candidates, with `LC_ALL=C`: the order is bytewise (`B-digest.md` before `a-digest.md`) in every locale, where `sort` followed the locale before. Hidden files are not digests (unchanged, now stated). The Codex adapter of `buenzli-elixir` follows the same spec. Tests: `core/test/plugin/hooks_test.sh`.

- `core/process/working-with-agents.md` section 3 and `core/templates/workflow/plan-chain.js` name the cross-screen plan pre-flight stack-neutrally: the stack skill's pre-flight where the stack has one (Elixir: `phoenix-liveview-dataflow`, LV-42). `scripts/test/workflow-template-test.sh` pins it.
- `scripts/check-plugin-version`: a companion package lists every build input outside its folder in `package-sources.txt` (`<source> <destination>` per line, read by its build too), and each listed source counts as part of the plugin's changed set (a deleted source counts; a source outside the repo exits 2). `core/process/public-release.md` section 5 says so. Tests: `scripts/test/check-plugin-version-test.sh`.

## 0.2.2 — cross-screen plan pre-flight (2026-12-04)

Plugin `buenzli-core` is unchanged and stays 0.1.1. Published as "Unreleased" with the `buenzli-elixir--v0.3.3` release; this heading gives it its version.

- The shared plan workflow checks architecture boundaries before cross-screen or cross-role changes. The stack skill provides the pre-flight.

## 0.2.1 — nearest worktree digest (2026-12-04)

- Plugin `buenzli-core` 0.1.1 finds the nearest digest between the subagent's working directory and its Git worktree root. Nested projects receive their own digest when the root also has rules.

## 0.2.0 — release script, core rules for Elixir, process lessons (2026-12-01)

Plugin `buenzli-core` is unchanged and stays 0.1.0 (nothing under `core/plugin/` changed).

- `core/process/working-with-agents.md` section 4: find running background agents through the session's agent list before restarting handoff work after a context clear; a task review brief carries a mutation pass (revert or loosen each fix hunk, name the test case that goes red). The same section: one brief file per controller (a brief file the controller writes lives in a folder of its own), never rewritten while an agent that read it runs; the task review brief template in `core/templates/workflow/plan-chain.js` carries the mutation pass. From a consuming project's run (project A). No rule ids.
- New: `fetch-rules` core-only mode for an Elixir project: `stacks = []`, `core_stack = "elixir"` and `otp_app = "<otp_app>"` deliver only `core-*.md` (globs of the Elixir row of "Globs per stack", `my_app` replaced by `otp_app`), under header v1 and the unchanged glob-table schema; the table entries of files `mix guardrails.rules_sync` wrote are kept (existing rule), so both generators coexist. Refused (exit 2): `core_stack` with a non-empty `stacks` or `core = false`, a `core_stack` other than `elixir`, a missing `otp_app`, `otp_app` without `core_stack`, a missing Elixir row; `stacks = ["elixir"]` stays refused and now also points to `core_stack`. No header or table version change. Replaces the hand copy for Elixir (`core/rules/README.md`, `core/process/rule-delivery.md` section 5). A core file with no column in "Globs per stack" exits 2 naming the file (in every mode) unless an `[overrides."core-x.md"]` `paths` supplies globs. A target file whose header names another generator is refused (exit 2, also with `--check`). An umbrella (`apps_path` in a non-comment line of `mix.exs`) gets a warning on stderr naming each core file without a `paths` override. The clone-and-run recipe and the umbrella setup are in `core/rules/README.md`. Tests: `scripts/test/fetch-rules-test.sh`.
- New: `scripts/public-release [--dry-run] [--no-fetch] [--first-release] [--commit REV] [--message TEXT] <public clone>` (maintainer tooling) runs the export and release of `core/process/public-release.md` sections 4 and 5 end to end: preconditions (clean checkout and a clone with its own `.git` folder, `git fetch --prune --no-tags` and `ls-remote --tags`, a failed fetch refusing a real run, only export history on every ref, the upstream in `HEAD`'s history), `export-stage`, one commit under the public identity, `denylist-scan --public-repo`, `check-plugin-version`, an annotated tag under the public identity for each plugin version without a tag, the scan again, then the upstream it compared against, the review command and the push commands (the branch when ahead, every current plugin tag the remote lacks); it never pushes, and a failure resets the clone. `--dry-run` runs every step on a copy. Tests: `scripts/test/public-release-test.sh`.
- `core/process/public-release.md` section 4: the script replaces the hand-run shell block, which stays as a numbered list of what the script does; new rules: the public repo starts empty and stale remote-tracking refs are deleted before the history scan, no hand-run shell block (`set -e` in a subshell inside an `&&` list, the index an orphan checkout keeps), tags under the public identity, and a CI workflow runs once with a pinned runner image before a release announces it.

## 0.1.0 — first public release (2026-12-01)

- Plugin `buenzli-core` is version 0.1.0 (`plugin.json`). Tag scheme `<plugin>--v<semver>` (`claude plugin tag`); `scripts/check-plugin-version <public clone>` fails a plugin change without a version bump (the changed set includes untracked files and a fresh export; exit 2 on git errors and on a clone without any release tag, unless `--first-release`). Details: `core/process/public-release.md` section 5.
- New: `core/scripts/fetch-rules` (Python >= 3.11.4, stdlib only) for every stack without its own generator: reads `.claude/buenzli.toml` (`repo`, `ref` as a full sha or a tag, `stacks`, `[modules]`, `core`, `[overrides]`), fetches only `core/` and the stacks of that commit into `${XDG_CACHE_HOME:-~/.cache}/agent-buenzli/<sha>/` (or uses `BUENZLI_CHECKOUT`, which must be clean at that ref), writes `.claude/rules/<stack>-*.md`, `core-*.md` and `glob-table.json`; `--check` exits 1 on drift, 2 on a setup error. Tests: `scripts/test/fetch-rules-test.sh`.
- `fetch-rules` hardening: every written path is checked against the project root and refused when it is a symlink, files are written through a temporary file; `core` must be a boolean and unknown top-level keys are rejected (exit 2); a cache directory is used only with a completion stamp holding the git tree sha, verified against its files, else it is fetched again.
- Plugin `buenzli-core` hooks: `instructions-log.sh` logs to `${XDG_STATE_HOME:-~/.local/state}/agent-buenzli/instructions.log` (private, rotated at 5 MB; `GUARDRAILS_INSTRUCTIONS_LOG` still overrides); `digest-inject.sh` injects `digest.md` plus every `*-digest.md` and prefers the agent's own cwd and git toplevel before the worktree fallback. `digest-inject.sh` passes the digest text to `jq` through stdin (no 128 KiB argument cap). Tests: `core/test/plugin/hooks_test.sh`.
- Contract: `core/process/rule-delivery.md` section 5 defines the generated header (`<!-- GENERATED v1 by <generator>; …`, its placement after the frontmatter, the source-line grammar), the `glob-table.json` schema and order, the exit statuses, pruning, and the reader rule (refuse an unknown version). Shared by `mix guardrails.rules_sync` and `fetch-rules`.
- `core/rules/README.md` and the stack READMEs: for Android `fetch-rules` replaces the hand copy (kept as a fallback); for Elixir the hand copy is the only route for core rules for now (`mix guardrails.rules_sync` does not deliver them yet).
- New: `scripts/next-rule-id <PREFIX>` (next free rule id of a registered prefix) and `scripts/check-rule-lines` (rule-line grammar of `core/templates/rule-file-template.md`: id format, registered prefix per stack, no duplicate ids, enforcement annotation keywords); tests in `scripts/test/`.
- TIME-01 (`core/rules/core-time.md`) carries the NoSystemClock annotation where a stack has the check.
- Docs: external contributions arrive as issues, not pull requests (`CONTRIBUTING.md`, `SECURITY.md`, `.github/` issue forms and CI workflow); `THIRD-PARTY-NOTICES.md` holds the MIT notices of adapted third-party wording; `core/process/public-release.md` section 4 and 5 name the tag step and `scripts/check-plugin-version <public clone>`; `core/process/rule-delivery.md` section 5 puts the how-to before the contracts and states how a local `repo` path of `fetch-rules` behaves.


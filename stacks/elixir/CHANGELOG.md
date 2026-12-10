# Changelog: stacks/elixir

> Frozen at 0.4.0: new entries go to the root [CHANGELOG.md](../../CHANGELOG.md); the 0.5.0 section below only points there.

Every new or tightened check with its expected baseline effect, and every marker-grammar change with its migration script. A number not yet measured on a project is added when it is.

## 0.5.0 (unreleased)

`mix buenzli.rules_sync` needs the `buenzli` binary and no longer `python3`. The package downloads it from the release of its version and checks it against `SHA256SUMS` (cache `_build/<env>/buenzli/<version>/`; `BUENZLI_BIN` overrides, checked unless `BUENZLI_BIN_UNVERIFIED=1`; install pin is the release tag); the Credo hook is Go with the 0.4.0 texts and numbers (Windows untested until P0b); the setup check is the core hook `core.setup_check` with new texts (next entry). The entry is in the root [CHANGELOG.md](../../CHANGELOG.md) ("Next release: 0.5.0").

The setup check hook `elixir.setup_check` is gone: its checks are the setup items `elixir.package`, `elixir.config`, `elixir.rules`, `elixir.ci` and `elixir.version` of `stacks/elixir/stack.toml`, listed by the core hook `core.setup_check` (zero setup; the full entry is in the root [CHANGELOG.md](../../CHANGELOG.md)). Each item has a fix and a decline command; the 0.4.0 texts and the 0.4.0 hand-copy silence (now for the Elixir items only) are kept in spirit, not in wording. New: a project without `buenzli.toml` is offered `fetch-rules --init`, the CI item looks for `mix buenzli.rules_sync --check` in the workflows (and in `mix.exs`), and the version item reads the pin (`mix.lock` tag, else the checkout's `@version`) against the supported range 0.4 to 0.5.

## 0.3.3 — one Codex project resolver, Mise fallback, NoAssignsAsValue on HEEx expressions, LV-42 and LV-43 (2026-12-04)

### Plugin version

- Plugin `buenzli-elixir` is version 0.3.4 (patch: the fixes listed under Plugin below). The Claude Code plugin and the Codex package carry this one version and share the tag `buenzli-elixir--v0.3.4`. The package `@version` follows this heading and is 0.3.3 (patch: a tightened check and new review rules). `buenzli-core` is 0.1.2 (patch: locale-independent digest order in `digest-inject.sh`; `core/CHANGELOG.md` 0.2.3).

### Rules

- New: **LV-42** (`liveview.md`): a plan for a change across screens or roles names, against the closest reference module, which LiveView owns the route and events per role, where the actor check runs, which context owns reads and writes and which named inputs shared components receive (*review*). **LV-43**: the review of such a change traces one interaction from event to visible update, the retry with the same request id (FP-11) and a query-count test for per-row work (TEST-12) (*review*). The LiveView skill's plan pre-flight and the Codex skill cite them. Baseline effect: none.

### Checks

- `NoAssignsAsValue` reads the Elixir expressions of a HEEx text (new helper `Common.Heex.heex_expressions/1`: body `{...}`, EEx tags, `name={...}` values with or without spaces around `=`; strings, charlists, char literals, sigils and `#` comments are skipped when finding an expression's end, also inside EEx tags; an apostrophe in a comment, in HTML text or in an unquoted attribute value opens nothing) instead of a regex over the raw text. It now flags every call anywhere in a template expression that takes the bare `assigns` as an argument: EEx tags (`<%= panel(assigns) %>`), remote and dynamic calls (`{Mod.panel(assigns)}`, `{__MODULE__.Panel.render(assigns)}`, `{f.(assigns)}`), pipes (`{assigns |> panel()}`), and also multi-argument and nested calls (`{path(@x, assigns, :y)}`, `{active?(assigns) and @z}`) and such calls in attribute values. It no longer flags text in quoted static attribute values, in the body of a `phx-no-curly-interpolation` tag or outside EEx tags in `<script>`/`<style>` bodies (HEEx comments were already blanked). One-key reads (`assigns.x`, `assigns[:x]`, `Map.get/fetch(assigns, ...)`) are not flagged. An odd template never crashes the check. Markers unchanged. Baseline effect: newly flagged EEx, remote, piped, multi-argument and nested calls; on one consumer project 23 issues in all, about 7 of them newly flagged (multi-argument and nested calls); a project fixes the new sites or marks them with a reason.

### Plugin

- Codex package: every hook event resolves the project the same way, the Git worktree of the directory the event runs in first and `GUARDRAILS_PROJECT_ROOT` only outside any Git repository (an inherited root no longer makes `apply_patch` skip every file of another worktree in silence); a patched file outside the worktree, an `apply_patch` without patch text or file headers, and a patch call outside Git are logged skips. A hook command whose script or `python3` is missing exits 0 instead of blocking every shell call. The no-digest message appears only in a Mix project or with `GUARDRAILS_PROJECT_ROOT`/`GUARDRAILS_DIGEST` set. Digest selection follows `digest-inject.sh` (`core/plugin/README.md`, the one written spec: no hidden files, sorted by name bytewise in every locale, newest `.worktrees/*` fallback, a dangling rules link skipped) plus the bundled Elixir digest, and a test pins equal results under a UTF-8 locale. The delivery logger's output is captured; a start runs one Git lookup. The README documents the checker's diff-since-`HEAD` scope: an unfixed blocking issue in a file's uncommitted changes blocks every later `apply_patch` on that file, and that Codex asks to approve the hooks after every install or upgrade (without the approval no hook runs).
- Codex package build inputs: `stacks/elixir/codex/package-sources.txt` lists every source with its place in the package; `build` copies exactly that list (a last line without a newline included), and `scripts/check-plugin-version` counts each listed source (also `stacks/elixir/rules/digest.md` and `core/plugin/hooks/instructions-log.sh`) as part of `buenzli-elixir`.
- `credo_changed.py`: with Mise installed but no `elixir` or `erlang` requested for the project (`mise ls --current --json elixir erlang` empty: Mise for other languages, Elixir from asdf, nix or the distro) it runs plain `mix` instead of skipping every check. When Mise does request them, the 0.3.1 rule stays: `mise exec`, and a skip when Mise cannot resolve Mix. A failed or slow `mise ls` (an untrusted config in paranoid mode, over 2 s) skips.
- `skill_names_test.sh` also covers the Codex package's skills as `build` assembles them and checks each skill's `name:` against its folder.
- Known open points of the Codex package: a real Codex install of 0.3.3 confirmed the `apply_patch` path (the hooks fire, `PLUGIN_ROOT` resolves, the edit payload parses, the Credo checks run). Not yet verified in a real Codex session: whether Codex sets `PLUGIN_DATA` for the shell-check snapshots (without it every shell check is a logged skip), and whether a resumed session gets the digest again (SessionStart is wired for `startup|clear` only). Both paths fail open with a logged skip.

## 0.3.2 — shared LiveView planning and worktree rules (2026-12-04)

### Plugin version

- Plugin `buenzli-elixir` is version 0.3.3, released as the tag `buenzli-elixir--v0.3.3`; buenzli-elixir 0.3.1 and 0.3.2 were never released (the public releases went from 0.3.0 straight to 0.3.3). This entry was published under the heading "Plugin 0.3.3" and with the package `@version` still at 0.3.1; by the version contract (`core/process/public-release.md` section 5) its stack version is 0.3.2 (patch: a tightened check and plugin changes). `buenzli-core` is 0.1.1.

### Checks

- `NoAssignsAsValue` also flags direct local HEEx calls such as `{panel(assigns)}`. Existing attribute checks and markers carry over. Baseline effect: newly detected calls only; downstream counts are unmeasured.

### Plugin

- Claude Code and Codex use the same LiveView pre-flight for cross-screen or cross-role changes and trace a concrete write and retry in review.
- The Codex adapter delivers the project digest to the main session and subagents. A lifecycle event inside a Git worktree uses its own rules; an explicitly configured root remains a fallback for launches outside Git.

## 0.3.1 — Codex package, Codex and Credo hook fixes (2026-12-04)

### Plugin version

- Plugin `buenzli-elixir` is version 0.3.0, released as the tag `buenzli-elixir--v0.3.0` (minor: a new Codex package of the plugin with its own hooks and skill, plus the fixes listed under Plugin below). The Claude Code plugin (`stacks/elixir/plugin/.claude-plugin/plugin.json`) and the Codex package (`stacks/elixir/codex/plugin.json`) carry one version and share that tag; `scripts/check-plugin-version` fails when the two differ and counts `stacks/elixir/codex/` as part of the plugin. The package `@version` follows this heading and is 0.3.1 (patch: rule text only, no check changes). `buenzli-core` is 0.1.1 (`core/CHANGELOG.md`).

### Rules

- LiveView and digest guidance preserves subscription guards, component-attribute and slot distinctions, the growing-list scope and the fallible-context return shapes. The modal rule explains pushed-event timing. No new ids.

### Plugin

- New: the Codex package, sources in `stacks/elixir/codex/` (outside the Claude Code plugin folder, so it stays out of the Claude Code plugin cache), assembled by `stacks/elixir/codex/build <dir>` (a rebuild replaces the generated folders and refuses a directory with other content). SessionStart runs the setup check. SubagentStart loads the nearest project digest, the bundled digest for an Elixir project without one (Mix apps nested below the Git root included), or a message on how to select the worktree (`GUARDRAILS_PROJECT_ROOT`, `GUARDRAILS_DIGEST`), and logs the delivery via `GUARDRAILS_INSTRUCTIONS_LOG`, even when that logger fails; `additionalContextLimit` is 16000 so project digests stay inline. PostToolUse runs the changed-line Credo checker on files an `apply_patch` touched (blocking issues exit 2) and on Elixir files a shell command newly dirtied or modified (Git snapshot before and after the call; root: the tool's `workdir`, then `GUARDRAILS_PROJECT_ROOT`, then the cwd; blocking issues arrive as additional context with exit 0, because a PostToolUse block would replace the command's output). Skips and errors go to `CREDO_HOOK_LOG`; any hook error exits 0. Skill `buenzli-phoenix`. Test: `stacks/elixir/test/plugin/codex_hooks_test.sh`.
- `credo_changed.py`: `CREDO_HOOK_LOG` records an explicit outcome (`checked`, `skipped`, `timeout` or `error`) and the runner; failed or incomplete runs no longer look like zero-issue checks. A failed run logs its exit code and stderr size, and `CREDO_HOOK_LOG_STDERR=1` adds the stderr tail (compiler output stays out by default). With Mise installed, Credo runs through `mise exec`, and a Mise that cannot resolve Mix within 2 s skips the check (`mise cannot resolve mix`) instead of compiling with a system Elixir; plain `mix` from the path only without Mise.
- `setup-check.sh` distinguishes generated Elixir rules (the `mix guardrails.rules_sync` header) from a core-only glob table, and a generated file no longer counts as a hand copy.
- Skills: the LiveView skill's YAML is corrected and it surfaces the existing real-browser test requirement; the `adopt` skill covers Codex adoption and host-specific verification.
- Baseline effect: none.

## 0.3.0 — new browser and clickable-row rules, core rules via fetch-rules, setup-check fixes (2026-12-01)

### Plugin version

- Plugin `buenzli-elixir` is version 0.2.1 (patch: fixes to the `setup-check.sh` hook and the `adopt` skill, listed under Plugin below); the package `@version` follows this heading and is 0.3.0 (minor: new rules, `rules_sync` refuses `core-` output names). `buenzli-core` is unchanged.

### Rules

- New: **TEST-26** (`testing.md`): timing, click-count, focus and text-selection behaviour is tested in a real browser with real input events (*review*). **A11Y-08**, **A11Y-09** and **A11Y-10** (`modules/accessibility.md`, `(policy)`): a clickable table row has a real control as its one tab stop and the row click only forwards to it (*review*); the forwarding handler waits a short delay, cancels on a double click or a new selection, compares a selection snapshot, ignores interactive targets (*test*); A11Y-10 (*test*): a pending forward flushes when another row is clicked and is skipped when its control is gone; the module now has ten rules and also loads on `assets/js/**`, as it did for `assets/css/**` with A11Y-07 (the handler is client JS). **JS-14** (`assets-js.md`, always loaded): a JS handler that depends on timing, click count, focus or selection is proven in a real browser (TEST-26) (*review*). Sources: WAI-ARIA APG (Disclosure pattern for the expanding button; Table pattern: a table is static; widgets inside it are tab stops), MDN `Selection` and `UIEvent.detail`, Playwright `Mouse` API. From a consuming project (project A). Baseline effect: none.

### Package

- `mix guardrails.rules_sync` refuses an output name that starts with `core-`: those files belong to `core/scripts/fetch-rules` (core-only mode), and two generators writing one file would overwrite each other. Baseline effect: none.
- Internal: the helpers of `PhoenixGuardrails.Credo.Common` moved to `Common.Markers`, `Slots`, `Aliases`, `Calls`, `Render`, `Writes` and `Heex`, and `RulesSync` is split into `Options`, `Sources`, `Render` and `Output`. `Common` keeps `marked?`, `marked_between?`, `marker_aliases`, `heex_texts`, `finish`, `issue`, `when_configured`, `placeholder?` and `unconfigured`; a project's own check that called another `Common` helper calls it on its new module. Output and behaviour are unchanged. Baseline effect: none.

### Plugin

- `adopt` skill step 6 and the README's Adopt step 6: core rules come from `fetch-rules` in core-only mode (`stacks = []`, `core_stack = "elixir"`, `otp_app`), not by hand. No check or marker change; baseline effect: none.
- `setup-check.sh`: the hand-copy exemption applies with or without the dependency, and only when `.claude/rules/` holds a file named like a playbook Elixir rule or module (the list is embedded and a test keeps it equal to `rules/` and `modules/`); an unrelated `.md` there no longer silences the check. The root is found by walking up from the cwd to the nearest `mix.exs` and on to the outermost enclosing umbrella root, without git (bounded by the git toplevel, else `$HOME`), so a session below the Mix root or in an umbrella outside git reads the right root; a git toplevel without `mix.exs` stays silent. The dependency is the tuple `{:phoenix_guardrails` on a non-comment line (prose, heredoc mentions and a bare atom no longer count; a `#` inside a string no longer hides it). The message says the plugin is enabled in this session instead of claiming the project uses it.
- `setup-check.sh`, follow-ups: an umbrella's apps are read from its `apps_path` value (not only `apps/`); a hand copy must also hold a playbook rule id (a project's own `testing.md` does not silence the check); a dependency tuple split over two lines counts; without git the walk stops below `$HOME` (a stray `~/mix.exs` is ignored); a symlinked umbrella app resolving outside the umbrella is a documented limit.
- `adopt` skill: step 0 lists everything the later steps change (including the scratch clone, the plugin install and its settings keys, commits) and that commits and the plugin install wait for a yes; step 5 proposes the commit; step 7 gives the exact install commands; steps 2 and 4 replace every placeholder name with a real module or function (umbrella globs per app) and step 8 verifies that each configured name exists.
- Baseline effect: none.

## 0.2.0 — setup check and adopt skill (2026-12-01)

### Plugin version

- Plugin `buenzli-elixir` is version 0.2.0 (minor: a new hook and a new skill); the package `@version` follows the newest heading (public-release.md section 5) and is 0.2.0 with no code change. `buenzli-core` is unchanged.
- New SessionStart hook `setup-check.sh`: in a project with a `mix.exs` that does not reference `:phoenix_guardrails` (root, or `apps/*/mix.exs` of an umbrella; a session in an umbrella app reads the umbrella root; commented-out lines do not count) it adds a context message pointing to the `buenzli-elixir:adopt` skill and telling the agent to inform the user and change nothing and run nothing unless the user asks (`SessionStart` matcher `startup|clear`); with the dependency but no `.claude/rules/glob-table.json` the message points to `mix guardrails.rules_sync`. Silent without a readable `mix.exs`, when set up, with hand-copied `.claude/rules/*.md`, with `BUENZLI_SETUP_CHECK=off` or the file `.claude/buenzli-setup-check-off`; text checks only, any error exits 0. Test: `stacks/elixir/test/plugin/setup_check_test.sh`.
- New skill `adopt`: the Adopt section of `stacks/elixir/README.md` as an agent checklist. `skill_names_test.sh` also allows `mix test` and `mix deps.get` in skills.
- Baseline effect: none.

## 0.1.0 — first public release (2026-12-01)

Status: **stable: used daily by agents in two actively developed Phoenix apps**. Consumers pin a commit sha (the latest of `main`); plugin tags are `buenzli-elixir--v<semver>`, a stack tag scheme is not decided yet. Baseline effects are per consumer: run `mix guardrails.credo_baseline --write` once after the bump, then read the diff of `config/guardrails_baseline.exs` (counts only fall from then on).

### Rules

- New: **WEB-22** (`security-web.md`): no inline `style` attributes in templates or components; use classes (CSP `style-src` without `'unsafe-inline'`). Enforced by the check NoInlineStyle, whose moduledoc cites it.
- Citations: a rule names a check of this package as `(check: X)` and one not built as `*(planned check: X)*`; ECTO-11 states the accepted `Ecto.Multi … |> Repo.transaction()` form, A11Y-03 the accepted operable form, TEST-06 the moduletag exemption, OTP-14 that only `:public` tables need the marker. OBAN-03's check is `ObanDiscardReturn`.
- FP-11 covers a create with a request id; every other write with an unknown outcome: WRITE-01, WRITE-02, WRITE-06 (core). SEC-10 links to INPUT-01..04, which assume its bound. ELX-03 points to TIME-01 (real-world time reads the system clock with a marker) and to the check NoSystemClock with `# clock-ok: <reason>`. FP-05 and `unsafe-apis.md` list `# rescue-ok: <boundary>: <reason>` as a two-slot form like `# unsafe-ok: <category>: <reason>`.
- `rules/digest.md` item 27 (UNSAFE-02) lists `rescue` with the two-slot `# rescue-ok: <boundary>: <reason>`.
- Marker forms in Elixir: `# <kind>-ok: <reason>`, `# unsafe-ok: <category>: <reason>` and `# rescue-ok: <boundary>: <reason>`; the README of the stack lists them.
- Core rules (`core/rules/core-*.md`) reach an Elixir project by the hand copy in `core/rules/README.md`; `mix guardrails.rules_sync` does not deliver them yet.
- A marker whose reason starts with `-` (`# tick-ok: - clock`) does not count; every check, `CatchAllRescue` and `NoPollingTick` included, reads markers through `Common.marked?/3`.

### Plugin version

- Plugin `buenzli-elixir` is version 0.1.0 (`plugin.json`); tags are `buenzli-elixir--v<semver>` (`claude plugin tag`), and `scripts/check-plugin-version <public clone>` fails a plugin change without a version bump (`core/process/public-release.md` section 5). The plugin tests are in `stacks/elixir/test/plugin/`.
- Plugin hook `credo-changed`: blocking issues come first in the message and the cut is counted; a Write of a staged file diffs against `HEAD`; a timeout kills the whole process group; a Credo run without a JSON report or a hook exception is written to `CREDO_HOOK_LOG`; the report is found as the JSON object that starts with `issues`.

### Rule delivery

- New: `mix guardrails.rules_sync` writes `.claude/rules/*.md` and `glob-table.json` from the `rules:` config in `mix.exs`: the playbook dependency (`stacks/elixir/rules/*.md`, `stacks/elixir/modules/*.md`; the short forms `rules/x.md`, `modules/x.md` are accepted), upstream `usage-rules` of other deps (`"phoenix:liveview"`), the project's overlays (`house_dir:`, default `rules/house/`) and optional upstream edits (`edits_file:`). Each file carries a versioned header (`<!-- GENERATED v1 by mix guardrails.rules_sync; …`) after its `paths:` frontmatter. `--check` exits 1 on drift (missing, changed, stale generated file), 2 on a setup or config error (`Mix.raise(…, exit_status: 2)`). A write removes the task's own generated files that are no longer configured; hand-written files and other generators' files are never touched. A header with an unknown version fails the run. A malformed `rules:` config (unknown key, missing `:files`/`:sources`, unknown per-file key, a `house_dir` outside the project, whitespace in a path) is a config error. The header and the table are contracts: `core/process/rule-delivery.md` section 5. Baseline effect: none. Migration from a hand copy: add a `rules:` config, run the task once, commit the output.
- `mix guardrails.rules_sync` hardening: the default playbook of the documented `sparse:`/`subdir:` dependency is its checkout root (the task walks up from `stacks/elixir/checks`), so no `playbook:` key is needed; a path dependency gets a clear config error (use a git dependency, e.g. `git: "file:///abs/path/to/clone", ref: "<sha>"`); output names must match `[a-z0-9][a-z0-9_.-]*\.md` and be unique, `out_dir:` must lie inside the project and not be (or lie inside) the overlay folder, the playbook or `deps/`, a symlink at a write target or in its folders fails the run and files are written via an exclusively created temp file and rename (the symlink check is not race-proof against a concurrent attacker); the default-playbook walk-up accepts only the existing dependency folder or the checkout root above `stacks/elixir/checks`, never a parent of the project; `paths:` elements (globs or `:oban_workers`) and upstream edits are validated; a `:drop` edit works at the end of a file and with CRLF, fails as stale when it changes nothing, and collapses blank lines (LF or CRLF) only at the drop site; any unexpected raise exits 2, never 1 (drift). `write/2` returns `:ok | {:error, {:symlink, path}}`.
- New: `checks/rules.config.exs.example`, a complete `rules:` config (every rule file and module with the globs of its frontmatter), pinned by a package test; the `rules:` key goes in the keyword list `project/0` returns. README "Install" has a "Trying a local checkout" note.
- `mix guardrails.gen.*`: bad arguments print the usage and exit 2 (no MatchError), module names must match `\A[A-Z]\w*(\.[A-Z]\w*)*\z`, names are `snake_case`, and the templates take the app and web prefix from the module arguments instead of the fixed `MyApp`/`MyAppWeb` (the `--helper` default is `<App>.Messages.ignore`).
- `mix guardrails.sync_usage_rules` is kept for compatibility; `guardrails.rules_sync` supersedes it and is the one extended.

### New checks

- ForbiddenCall: table-driven forbidden calls, keyword pairs and field reads per path scope (`rules:`, empty by default; `config.credo.exs.example` carries the generic set for ECTO-09, ECTO-11, FP-12, LV-08, OTP-09, OTP-14, OTP-15, OTP-16, OTP-19, OTP-20, TEST-13, UNSAFE-18, CFG-04, WEB-10, WEB-15). Row options: `paths:`/`except:` (a row without `paths:` is global), `marker`, `skip_pipe_from` (ECTO-11: a pipeline that starts at `Ecto.Multi` and ends in `Repo.transaction()` is exempt), `skip_in` (OTP-09: `Task.start_link` inside `def start_link/1` is exempt), `only_with_option` (OTP-14: only `:public` tables, or a non-literal options list). A field read needs the no-parens form.
- UnsafeApi (UNSAFE-01/03/04/06/07/08/09/15/19): every unsafe call carries `# unsafe-ok: <category>: <reason>`; a non-literal SQL string is never allowed (outside the baseline); every `# sobelow_skip` comment line and every `@sobelow_skip` attribute carries the matching marker. `categories:` empty by default; the example carries the table.
- HandleInfoCatchAllViaHelper (OTP-17): a catch-all `handle_info/2` calls the shared helper (`helper:`, example `MyApp.Messages.ignore/2`); a local callee counts as delegation only when its own catch-alls call the helper or delegate again (a callee defined only at arities the call cannot reach does not count; a callee not defined in the module, i.e. imported, is trusted); `{:cont, _}` hooks are exempt.
- InfinityNeedsReason (OTP-07): `:infinity` timeouts (by argument position) of `GenServer.call`/`multi_call`, `Task.await`/`await_many`/`yield`/`yield_many`, `Agent.get`/`update`/`get_and_update` carry `# infinity-ok: <reason>`.
- RenderSubmitWithValues (TEST-16, ratchet): `render_submit` with values (third argument, or a non-literal second one), also qualified `Phoenix.LiveViewTest.render_submit`.
- PhxClickOnlyOnButtonOrLink (A11Y-03, ratchet): `phx-click` only on `button`, `a` and native controls, or on an operable element (`role="button"`, a key binding and a non-negative `tabindex`; window key bindings need no `tabindex`). HEEx comments are not scanned (for every HEEx check).
- NoInlineStyle (for a CSP without `style-src 'unsafe-inline'`; WEB-22), NoApplicationPutEnvInTests (TEST-06; `exempt_moduletags:`), NoBareGetStateSyncInTests (TEST-02; `barrier:`, marker `# one-hop-ok: <reason>`).
- Baseline effect: all are hard and go through the per-file baseline. On the first consuming project, ForbiddenCall, RenderSubmitWithValues, PhxClickOnlyOnButtonOrLink, NoInlineStyle and UnsafeApi needed baseline entries; the others needed only markers or fixes.

### Check behaviour

- `Common.aliases/1`, `call_of/2` and `full_name` resolve per `defmodule`: `__MODULE__` is the innermost module around the call, an alias holds in its module and nested ones, not in a later sibling, and `alias __MODULE__.X` / `alias __MODULE__.{A, B}` resolve (also in calls, `__MODULE__.State.x()`). A `defmodule` nested in another module aliases the first segment of its name to the module it creates (`Repo` inside `Demo` is `Demo.Repo`). A non-atom part resolves to nil.
- HandleInfoCatchAllViaHelper also reports a catch-all `handle_info/2` head whose guard only checks types (`when is_tuple(msg)`); it expands default arguments of a local callee and treats a variable clause with only type guards as a catch-all.
- ForbiddenCall and UnsafeApi report once per file in scope, on line 1, while their `rules:` / `categories:` table still holds the `MyApp` placeholder (`placeholders: :allow` skips it); `config.credo.exs.example` builds the tables from its `ctx` and `web` variables. ForbiddenCall: `calls` defaults to `[]`, an unknown rule key is reported once on line 1.
- NoBareGetStateSyncInTests reports a bare `:sys.get_state(view.pid)` statement, the pipe form and `_state = …`, not the last expression of a block (a helper's return value, an `fn` result); the last expression of a `test`/`setup` body is discarded and reported. NoApplicationPutEnvInTests reports `Application.delete_env` and `:application.set_env/unset_env`; a `@moduletag` exempts its own module only, `@describetag` its describe, `@tag` the next test. NoProcessSleep's `allowed_files:` and SizeGuard's `excluded:` match whole path segments; SizeGuard's stale-entry message names the configured allowlist file.
- Markers count only in a real comment: text in a string, a charlist, or a heredoc line starting with `#` does not exempt, and neither does a HEEx marker inside an Elixir string. HEEx scanning blanks `<!-- -->` comments, offsets a `~H'''` heredoc like `~H"""` and keeps the width of a non-binary sigil part; the `raw_form_tags` and `inline_to_form` ratchets read HEEx through `Common.heex_texts/2`. The `for_without_key` ratchet and ComponentWithoutAttrs ignore HEEx comments; the tag-stack reader skips HTML comments and `script`/`style` bodies.
- The baseline file and the SizeGuard allowlist are cached by mtime, size and inode, so a same-second rewrite is read again.
- `QueryBudget` and `LiveAssert` compile without an "undefined" warning in a project without `:telemetry` (documented in `TEST_SUPPORT.md`).
- Every check honours `config/guardrails_baseline.exs`; a package test runs each check against a baseline allowance. Exceptions: UnsafeApi's non-literal SQL and SizeGuard's stale allowlist entries.
- NoProcessSleep also covers tests (`allowed_files:`; the message cites TEST-01 in `test/`). SizeGuard also checks file size (`excluded:`, `max_file` 800 lines for any file in scope, low priority).
- InfinityNeedsReason reads the timeout per arity (`GenServer.multi_call/4`; `Agent.get`/`update`/`get_and_update` at /3 and /5).
- ForWithoutKey: the message names `:key={row.id}`, a stream, or `<%!-- for-key-ok: <reason> --%>`. Accepted without a marker, as phx.new 1.8's generated `core_components.ex` writes them: `:for` over a slot declared by the same function component, rows with `id=` whose parent tag has `phx-update="stream"` or a dynamic `phx-update`, and `<.error :for={msg <- @errors}>` with `attr :errors, :list`. `phx-update="ignore"` does not exempt. ForBlockWithoutKey accepts a block `for` over a declared slot. A package test runs both checks over a reduced module in the shape of the generated `core_components.ex`.
- Placeholder params: `config.credo.exs.example` sets every param whose default names `MyApp`. A check whose app-specific param is still a placeholder (`context_prefix` of the write and render checks, SizeGuard's `web_path`/`context_path`/`web_module`, `forbidden:` of NoReadInBroadcastHandler and NoIoInInit) reports one issue per file naming the param, instead of silently matching nothing; `placeholders: :allow` opts out for an app really named `MyApp`. Copy the example's params and replace `MyApp`.
- NoReadInBroadcastHandler: `messages:` is required: the default is `[]` and an empty list reports one issue on line 1 of every file in scope (`placeholders: :allow` does not opt out), the example config sets it. A project sets `messages:` explicitly.
- `mix guardrails.gen.live_list`: the generated catch-all `handle_info/2` calls the shared helper (`--helper Mod.fun`, default `<App>.Messages.ignore`).

### Markers

- Legacy marker aliases are not built in; a project that uses `# system-clock:` (for `clock-ok`) or `# internal:` (for `state-peek-ok`) lists them per check, `marker_aliases: ["system-clock"]` on NoSystemClock and `marker_aliases: ["internal"]` on NoStatePeek (`config.credo.exs.example` shows both, commented).
- Kinds `for-key-ok` (ForWithoutKey; the marker trailing one `:for` line does not exempt the next), `one-hop-ok` (NoBareGetStateSyncInTests) and `infinity-ok`. `static-for:` is read through `Common` as an alias of `for-key` (same closed reasons), also by the `for_without_key` ratchet; its placement is the grammar's (the tag line or a comment line in the block directly above; a marker trailing code on the line above does not count). `Common.marker_aliases/0` may return `{name, reason_regex}` tuples next to plain names. `Common.marked?/3` takes the two-slot form `unsafe:<category>` and `unsafe:*`; a plain `unsafe` kind requires the category and a reason.

### Docs

- `checks/README.md`: in a mix alias, `hex.audit` runs before `format` or `compile` (otherwise Mix reports that the task could not be found).


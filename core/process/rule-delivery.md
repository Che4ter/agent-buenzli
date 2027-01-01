> **Status (2026-12-22):** current — draft v0.1, from a transcript audit and a harness probe (Claude Code 2.1, November 2026).

# Rule delivery

A rule an agent never sees does not exist. In two projects, rules that were
written down carefully reached almost no agent: a review of ~1,300 subagent
transcripts found that most agents editing the UI layer never read the rule text
their skill linked to, and in another run no agent had the worktree's current
CLAUDE.md.

Codex docs: hooks https://learn.chatgpt.com/docs/hooks. Claude Code docs: memory and rules https://code.claude.com/docs/en/memory,
skills https://code.claude.com/docs/en/skills, subagents
https://code.claude.com/docs/en/sub-agents, hooks
https://code.claude.com/docs/en/hooks, plugins
https://code.claude.com/docs/en/plugins.

## 1. Why rules do not arrive

| Cause | What happens |
|---|---|
| **Index-only skills** | A skill loads only its `SKILL.md` body on invoke; linked reference files load only if the agent Reads them. A generated skill that is a list of links delivers ~1.8k characters of links and no rules. |
| **Skill never invoked** | Agents invoke a skill late or never: in one audit most editors loaded it before their first edit, some after, some never. |
| **Worktree location** | Subagents in worktrees under `.claude/worktrees/` do not load the worktree's CLAUDE.md or rules, even after reading a worktree file. Under `.worktrees/` (git-ignored) the worktree CLAUDE.md loads as nested memory on the first Read of a file there (observed, not documented). |
| **Main checkout's files** | A session started in the main checkout loads main's CLAUDE.md and main's path-scoped rules, which can match worktree paths: stale rules for a branch that changed them. |
| **Built-in Explore/Plan agents** | start without the CLAUDE.md files, and without an `AGENTS.md` read as project instructions; a subdirectory's `CLAUDE.md` and matching path-scoped rules still load when they work with files there (https://code.claude.com/docs/en/sub-agents, "What loads at startup", read 2026-12-22). |
| **Cached at launch** | Some orchestrators cache CLAUDE.md when the run starts; an edit mid-run reaches no running agent. |
| **Plugins** | cannot ship rules or CLAUDE.md; only skills, hooks, agents, commands and MCP servers. |
| **Other agents' files** | Claude Code (v2.1.277 or later) reads `AGENTS.md` by default only when no `CLAUDE.md`, `.claude/CLAUDE.md` or `CLAUDE.local.md` is in the working directory or above it, so adding a `CLAUDE.md` stops it: put `@AGENTS.md` into the new `CLAUDE.md` (https://code.claude.com/docs/en/memory, "AGENTS.md", read 2026-12-22). Framework rule files are not loaded unless imported. |

## 2. The fix

1. **Short CLAUDE.md as a map plus binding norms.** Project map, the few
   norms every agent needs (done means checked, read narrowly, edits must
   match), and a "for X read Y" index. No rule text that belongs to one area.
   Template: [templates/agent-file.md](../templates/agent-file.md); the setup item `core.agent_file` offers it to a project that has neither `CLAUDE.md` nor `AGENTS.md`.
2. **Path-scoped rules.** `.claude/rules/<topic>.md` with `paths:` frontmatter
   loads when a matching file is read or edited, also in subagents. `@file`
   imports inside a rule load too. One topic per file; globs cover every path
   of the layer (code and tests). Example:
   [templates/claude-rules-example.md](../templates/claude-rules-example.md).
3. **Skills carry rules inline.** If a skill exists, its body holds the rules;
   it never only links to them. A generated skill gets a build step that
   inlines its references. When an official or third-party skill conflicts
   with a project rule, the rule wins, and the agent states the override in
   its report. A stack lists its known conflicts next to its skill table.
4. **Explicit Reads at the top of every brief.** "Before anything else, Read
   `<worktree>/CLAUDE.md` and `<worktree>/.claude/rules/<topic>.md`." This is
   the only delivery that survives caching, worktree location and agent type.
   Reviewers get the same list plus the decision logs.
5. **Worktrees under `.worktrees/`**, never under `.claude/`.
6. **Hook reminders** as a safety net. A PostToolUse hook on Edit/Write whose
   path matches a layer and whose transcript shows no rule load adds
   `additionalContext` ("Read …/rules/ui.md before the next edit"). Hooks fire
   for subagent tool calls. Path regexes must cover **every** path of the layer
   (in one audit a narrow regex missed a third of the editors) and every transcript
   location the orchestrator uses.
7. **A SubagentStart hook** can inject a short digest as `additionalContext`
   into Agent-tool subagents.

## 3. Verify in transcripts

Once per new setup, and after any change to the delivery, grep a run's
subagent transcripts:

```bash
T=~/.claude/projects/<project-key>          # session transcripts
MAIN=<main checkout path>; WT=<worktree root, e.g. $MAIN/.worktrees/x>
# All agent transcripts, including orchestrator (Workflow) agents under
# <session>/subagents/workflows/wf_*/ — a flat */subagents/*.jsonl glob misses those.
# Add -newer <file> to limit to one run.
A=$(find "$T" -path '*/subagents/*' -name 'agent-*.jsonl')
# 1. which CLAUDE.md copy loaded — split by copy; every agent has main's,
#    the question is whether worktree agents also got the worktree's
grep -l "Contents of $MAIN/CLAUDE.md" $A | wc -l
grep -l "Contents of $WT/.*CLAUDE.md"   $A | wc -l
#    ... or read it explicitly (Read tool or shell; about half use the shell)
grep -l -e "\"file_path\":\"$WT/CLAUDE.md\"" -e "cat $WT/CLAUDE.md" -e "sed [^|]*$WT/CLAUDE.md" $A | wc -l
# 2. agents that loaded a rule file (path-scoped or Read)
grep -l -e '\.claude/rules/ui\.md' $A | wc -l
# 3. agents that edited the layer
grep -l -E '"file_path":"[^"]*/(ui|web)/[^"]*"' $A | wc -l
```

Targets: every worktree agent has the worktree's CLAUDE.md (by load or by
an explicit read) before its first edit, and every agent in (3) is also in
(2) before its first edit. An `InstructionsLoaded` hook that logs file and
load reason makes this exact.
Record the ratio in the run metrics.

**Evidence and limits.**

- **Probe.** A real probe (two small tasks, six agents, two of them editors)
  found every editor had its layer's rules loaded: zero rule-less editors. The
  audit reads the session transcript and matches each edited path against the
  `paths:` globs of the copied rule files.
- **The audit sees only Edit and Write calls.** A file changed through a shell
  command (`sed -i`, a heredoc, a script) is invisible to it, so it cannot
  prove delivery for those edits.

**Making agents follow the rules** (once they arrive):

- **Make sure it actually reads them.** Subagents in worktrees may not
  auto-load the worktree's CLAUDE.md or rules, so start every prompt with
  explicit Reads, and verify that in transcripts.
- **Prefer a failing check to a sentence.** Ship each check with a baseline so
  it starts green, and ratchet the counts down ([checks.md](checks.md)).
- **Keep checks precise.** A check below ~80% precision teaches agents to add
  markers instead of fixing code. Honour the project's existing marker
  conventions.
- **Give it a correct starting point:** a generator or a named reference
  module per pattern. Agents copy what is nearby.
- **Use the strongest model as the reviewer for the hardest layer** (usually
  the UI), where idiom is hardest.

## 4. Token budget

- **Checks cost zero context.** A rule enforced by a linter or test needs no
  prose in any prompt ([checks.md](checks.md)). Move rules to checks first.
- **Tiering.** Always loaded: CLAUDE.md (short). On path: one rule file per
  layer. On demand: long references, read when the brief names them.
- **Prompt caching** makes a stable prefix cheap on repeated turns; put the
  stable rule Reads first and keep their text stable within a run.
- **Fixed start cost per agent**: an agent that Reads 10k tokens of rules pays
  them once per agent; many tiny agents multiply it. Size tasks (≤~600 lines)
  rather than splitting to the bone.
- **Measure tokens per task** across plans; a rise after a rule change is the
  rule's cost, weigh it against the review findings it removes.

## 5. Contracts for generated rules

A stack's rules reach a project as copies in `.claude/rules/`, written by one
generator, `buenzli fetch-rules` (a project with Elixir code starts it through
`mix buenzli.rules_sync` of the `:buenzli_elixir` package). Tools in the
consuming project parse the output (a rule-reminder hook, a transcript audit, a
drift test), so three things are contracts: the generated header, the
`glob-table.json` schema and the output file names. Changing one is a breaking
change (root `CLAUDE.md`). This section starts with how to use the
generator and ends with the contracts: [Using the generators](#using-the-generators),
then [the generated header](#generated-header-version-1), [`glob-table.json`](#glob-tablejson)
and [the output names](#output-names).

### Delivery per harness

A rule reaches an agent through three channels: the **always-on digest** (the short list of binding
rules, every session and every subagent), the **path-matched rule** (the full rule file when the agent
touches a matching path, selected through `glob-table.json`, and on Codex also through the `paths:` frontmatter of the project's own rule files) and the **changed-line check feedback**
(a stack check such as Credo on the lines an edit changed, as `additionalContext` or a blocking
result). The two harnesses deliver them differently; the hooks are one Go binary (`buenzli`,
`core/go/`) behind the launcher `bin/buenzli`, with a payload mapper per harness.

| Channel | Claude Code | Codex |
|---|---|---|
| Digest, session | Claude Code loads `.claude/rules/` itself at session start (CLAUDE.md memory); a hook adds nothing, except the bundled digest of a stack when the project has none | `SessionStart` hook (`startup`, `clear`, `compact`) sends `digest.md` and `*-digest.md` as `additionalContext`, limit 16,000 (approximate tokens) |
| Digest, subagent | `SubagentStart` hook sends the same digest. Most agents load `.claude/rules/` themselves, but from the folder the session started in: one that works in a worktree needs the worktree's rules, and the built-in Explore and Plan agents start without any. So some get one digest twice, which costs less than a missing one | `SubagentStart` hook, same text |
| Path rule | Claude Code loads a rule file with `paths:` frontmatter when an agent reads or edits a matching file, also in subagents | `PostToolUse` on `apply_patch`: `path_rules` matches the patched file against the `paths:` frontmatter of the project's own rule files (no generated header; subfolders included) and against `glob-table.json` (the generated files), takes a rule file without `paths:` as one for every file (a digest goes out at the session start), and sends the whole rule files, `core-structure.md` first when it matches, then the project's own, then the generated, each part sorted by name, each once per session and again after `clear` or `compact` (state in `PLUGIN_DATA`, cleared by `reported_reset`), up to 24,000 characters (the rest is named), limit 8,000 (approximate tokens) per handler |
| Check feedback | `PostToolUse` on `Edit`, `Write`, `MultiEdit` and on `Bash` (a `PreToolUse` hook snapshots the dirty files before the shell call) | `PostToolUse` on `apply_patch` and on `Bash`/`exec_command` (the same snapshot on `PreToolUse`) |

Each harness-event registration below comes from the `stack.toml` of the plugin; a test
(`harnesses/test/test_delivery_table.py`) fails when this table and the `stack.toml` files differ.
The neutral event is the name the hooks see; the native event is what the harness calls it.

| Harness | Neutral event | Hook | Native event |
|---|---|---|---|
| claude | `session_start` | `setup_check` | `SessionStart` |
| claude | `session_start` | `bundled_digest` | `SessionStart` |
| claude | `session_start` | `reported_reset` | `SessionStart` |
| claude | `subagent_start` | `digest` | `SubagentStart` |
| claude | `subagent_start` | `bundled_digest` | `SubagentStart` |
| claude | `instructions_loaded` | `instlog` | `InstructionsLoaded` |
| claude | `post_edit` | `spec_phase` | `PostToolUse` |
| claude | `pre_shell` | `credo_changed` | `PreToolUse` |
| claude | `post_edit` | `credo_changed` | `PostToolUse` |
| claude | `post_shell` | `credo_changed` | `PostToolUse` |
| claude | `pre_shell` | `vet_changed` | `PreToolUse` |
| claude | `post_edit` | `vet_changed` | `PostToolUse` |
| claude | `post_shell` | `vet_changed` | `PostToolUse` |
| claude | `pre_shell` | `staticcheck_commit` | `PreToolUse` |
| claude | `post_edit` | `flow_reminder` | `PostToolUse` |
| claude | `pre_shell` | `fmt_changed` | `PreToolUse` |
| claude | `post_edit` | `fmt_changed` | `PostToolUse` |
| claude | `post_shell` | `fmt_changed` | `PostToolUse` |
| claude | `pre_shell` | `clippy_commit` | `PreToolUse` |
| claude | `pre_shell` | `deny_commit` | `PreToolUse` |
| codex | `session_start` | `digest_session` | `SessionStart` |
| codex | `session_start` | `setup_check` | `SessionStart` |
| codex | `session_start` | `bundled_digest` | `SessionStart` |
| codex | `session_start` | `reported_reset` | `SessionStart` |
| codex | `subagent_start` | `digest` | `SubagentStart` |
| codex | `subagent_start` | `bundled_digest` | `SubagentStart` |
| codex | `post_edit` | `path_rules` | `PostToolUse` |
| codex | `post_edit` | `spec_phase` | `PostToolUse` |
| codex | `pre_shell` | `credo_changed` | `PreToolUse` |
| codex | `post_edit` | `credo_changed` | `PostToolUse` |
| codex | `post_shell` | `credo_changed` | `PostToolUse` |
| codex | `pre_shell` | `vet_changed` | `PreToolUse` |
| codex | `post_edit` | `vet_changed` | `PostToolUse` |
| codex | `post_shell` | `vet_changed` | `PostToolUse` |
| codex | `pre_shell` | `staticcheck_commit` | `PreToolUse` |
| codex | `post_edit` | `flow_reminder` | `PostToolUse` |
| codex | `pre_shell` | `fmt_changed` | `PreToolUse` |
| codex | `post_edit` | `fmt_changed` | `PostToolUse` |
| codex | `post_shell` | `fmt_changed` | `PostToolUse` |
| codex | `pre_shell` | `clippy_commit` | `PreToolUse` |
| codex | `pre_shell` | `deny_commit` | `PreToolUse` |

Limits. Claude Code caps each `additionalContext` string at 10,000 characters (a longer one is saved
to a file and replaced by its path and a 2,000-character preview; no setting raises it,
https://code.claude.com/docs/en/hooks, read 2026-12-05), so a digest stays under it. Codex sets the
limit per command handler with `additionalContextLimit` (default about 2,500 tokens; a positive
integer replaces it, `0` passes the full text, https://learn.chatgpt.com/docs/hooks, read
2026-12-05); the build writes it from `context_limit` in `stack.toml`.
The path-rule budget is in characters (`budget_chars`, 24,000), the Codex limit in approximate
tokens (`context_limit`, 8,000): the budget stays at or below three characters per token of the limit,
so the rules and the trailing "Read .claude/rules/<name>" lines are not cut (a test pins the bound).
Written limits (`context_limit`, one line per hook): `digest_session` 16000, `digest` 16000, `path_rules` 8000, `spec_phase` 8000, `bundled_digest` 16000, `setup_check` 16000, `flow_reminder` 4000.

Bundled fallback. A project without a digest file in `.claude/rules/` gets the digest a stack bundles
(Elixir: `rules/digest.md`, when `mix.exs` is found), in both harnesses, with one preamble. The core
hook stays silent then, so two installed packages send one digest.

Skill fallback. The Codex skill keeps one sentence that tells the agent to read the matching rule
files before editing. It stays until the path-rule injection is checked on a real Codex install
(open: whether the model receives the context a PostToolUse hook returns for `apply_patch`); until
then no delivery is claimed beyond what the docs state.

### Using the generators

One generator, the `buenzli` binary, writes every rule file
([ADR 0015](../../docs/decisions/0015-one-generator-for-the-rules.md)). A project with Elixir code starts it
through a Mix task, the others run it themselves:

| | `mix buenzli.rules_sync` | `buenzli fetch-rules` |
|---|---|---|
| For | a project with Elixir in `stacks`: the Elixir files, the core rules and every other listed stack (needs the `buenzli` binary: the package downloads and checks it, or `BUENZLI_BIN` names one) | every other project |
| Config | `buenzli.toml` at the project root | the same |
| Playbook | the `:buenzli_elixir` dependency's checkout (`deps/buenzli_elixir` unless `deps_path:` or `MIX_DEPS_PATH` moves it; the task walks up from the package directory `stacks/elixir/checks` to the checkout root), a full git checkout (`subdir: "stacks/elixir/checks"`, no `sparse:`), so the dependency holds `core/` too; a path dependency is refused, it has no commit | `repo` + `ref` fetched into `${XDG_CACHE_HOME:-~/.cache}/agent-buenzli/<sha>/` (a relative `XDG_CACHE_HOME` is ignored; with no home folder known it must be set), or `BUENZLI_CHECKOUT=<dir>` (see below) |
| Globs | the source's own, with `my_app` replaced by the name of the app (in an umbrella per app, below); then `[overrides."<name>"]` with `paths` (in place of them) or `add_paths` (beside them); core rules from the per-stack table of `core/rules/README.md` | the same, without the app's name |
| Text | the texts of `upstream`, then the playbook file, then the overlay `rules/house/<file>`; the playbook's text is the one for the project's `[spec] ui` | the playbook file's text for the project's `[spec] ui` (`core/rules/README.md`, "Text for projects with and without a UI"), under a frontmatter rewritten to its `paths:` only |
| Exit status | 0 ok; 1 drift (`--check` only); 2 every other failure (usage, config, a `rules:` key left in `mix.exs`, missing source, unknown header version; `Mix.raise` with `exit_status: 2`) | the same: 0, 1 drift (`--check` only), 2 config, fetch or usage error |
| Stale files | a write deletes files whose header names this generator and that the config no longer produces, and logs each | the same (each deletion on stderr) |

`--check` reports every file that is **missing**, **changed** (differs from what
a fresh run would write) or **extra** (carries this generator's header but is no
longer configured) and exits non-zero; run it in CI. Hand-written files without a
header are ignored.

`buenzli fetch-rules --init [--root ROOT] [--stack NAME]...` writes a first `buenzli.toml` for any project.
It lists the stacks it finds at the root (each stack registers a contributor; today `elixir`, present at a
Mix root, also an umbrella's; it writes no module and names them in a comment, and it writes nothing where `mix.lock` pins a version before 0.15, which does not read this file), then each other `--stack NAME`
(`^[a-z0-9_-]+$`; a name already found is listed once, with the found stacks, so `--stack android --stack go` at a Go module lists `go` first). With no Elixir part the file starts with `repo` (the
public playbook) and `ref = "v<version of the binary>"`, so a project with no stack gets the core-only file
`stacks = []`. It validates the text with the config parser, creates the file exclusively (never overwrites:
an existing file, a bad name or an invalid composed file is reported, nothing is written, exit status 2) and
takes no other option. The setup check tells the agent to run it when a project has no `buenzli.toml`. Go is never found on its own: `go` is added only by `--stack go`, after the stacks found at the root. Rust, like Go, is added only by `--stack rust`; its contributor writes nothing beside the stack and prints a note that names the opt-in modules (`library`, `cli`, `async`, `http-client`). The Go contributor then needs a `go.mod` under the root (at the root or nested): it walks the module and adds `[code] go = [...]` for the package folders the default code globs do not reach, with the unclear folders as `# not added (unclear): <dir>/` comment lines under it and as notes printed after the `wrote` line (`stacks/go/README.md`, "Package folders"); `--stack go` with no `go.mod` under the root lists `go` and writes no `[code]`.

**Elixir how-to.** Create `buenzli.toml` at the project root (`buenzli fetch-rules --init`; every key with its
meaning: `stacks/elixir/checks/buenzli.toml.example`). It holds only what the project decides:

```toml
stacks = ["elixir"]                 # every rule file, with its globs for the app

[modules]
elixir = ["oban", "pubsub-payload"] # opt-in rule files

[overrides."liveview.md"]
upstream = ["phoenix:liveview"]     # deps/phoenix/usage-rules/liveview.md, before our text

[overrides."oban.md"]
add_paths = [":oban_workers"]       # beside the playbook's globs; `paths` replaces them
```

then `mix buenzli.rules_sync` (write) and `mix buenzli.rules_sync --check` (CI). A rule file or glob that a later
release adds arrives without a change of the file.

- **App name.** It comes from Mix. `otp_app = "<name>"` is only for a folder below `lib/` with another name; an
  umbrella refuses it.
- **Umbrella.** The playbook's globs that start with `lib/`, `test/`, `priv/` or `assets/` are written for each app,
  with the folder Mix names; the others stay at the root. `lib/my_app/**` becomes `apps/shop/lib/shop/**`, and
  `lib/my_app_web/**` becomes `apps/shop_web/lib/shop_web/**`. An app whose name ends in `_web` gets the web globs,
  every other one the domain globs, and the web globs too where it has such a folder. A file that no app has a folder
  for is not written, and a note says so. A new app is drift until the next run.
- **Overrides**, per output name: `skip = true` leaves the file out; `paths` replaces the globs and `add_paths` adds to
  them (not both in one table); `upstream` lists texts of other packages as `"<package>:<name>"`
  (`usage-rules/<name>.md` of that dependency); `house` names another overlay than `<house_dir>/<file>`, and that one
  must exist. An overlay that no file takes is named in a warning (not a `README.md`, nor a file in a folder below
  `.claude/rules/`), and its rules replace none. A name the playbook does not have makes a file of the project's own; it needs `upstream` and `paths`.
  What the project writes here is taken as it stands, also in an umbrella.
- **`:oban_workers`** is the only shorthand in `paths` and `add_paths`: the files with `use Oban.Worker` or
  `use Oban.Pro.Worker` under `lib/` and in the apps of an umbrella. `paths` that expand to nothing are a config
  error, never a file without `paths:`; a shorthand that finds no file beside globs is named in one line, on a write
  and under `--check`.
- **`[elixir]`** takes `house_dir` (`rules/house`; inside the project) and `edits_file` (`rules/upstream_edits.exs`,
  drops or replaces upstream text). A folder or file you name must exist, the default may be missing.

The playbook is always the dependency's checkout, so there is no `repo` or `ref`. A `rules:` key left in `mix.exs`
is refused (exit 2) with a pointer to the 0.4.0 entry of the repo's `CHANGELOG.md` (the migration script of that
release); so is `.claude/buenzli.toml`. A file in the form before 0.15, which lists every rule file, is refused with
the command that rewrites it, `mix buenzli.rules_sync --convert`; `buenzli refresh` runs it on its branch.

**What the task and the binary say to each other.** `buenzli fetch-rules` alone reads the config, and it runs no
Elixir code. So the task asks first: `buenzli fetch-rules --needs` prints as JSON which packages, lists and edits the
config names. The task then writes what only Mix knows into one JSON file (`version` 1) and starts
`buenzli fetch-rules --request <file> [--check]`: the name of the app or the apps with their folders, the checkout of
the playbook with the commit of `mix.lock`, the folder and version of each package, the evaluated edits, and the files
behind each shorthand. An unknown version or key is refused: binary and package belong to one release. The checkout
must be a clean git work tree whose HEAD is that full 40-character sha (only the folders the config reads are looked
at). `BUENZLI_CHECKOUT` and the cache play no part. Code: `core/go/rulerequest/`, `Buenzli.RulesSync.Request`; notes on
the package's side: `stacks/elixir/checks/GENERATORS.md`.

**Other stacks how-to.** Create `buenzli.toml` at the project root:

```toml
repo   = "https://github.com/Che4ter/agent-buenzli.git"   # or a local path of a playbook checkout
ref    = "<40-character sha or tag>"            # resolved to a sha; the header carries it
stacks = ["android"]
core   = true                                   # core/rules/core-*.md (default true)

[modules]
android = ["room", "kmp"]                       # opt-in modules; every rules/*.md is taken

[overrides."android-testing.md"]
paths = ["app/src/test/**"]                     # replaces the globs; [] = always loaded
# skip = true                                   # leaves the file out
```

then `buenzli fetch-rules` (write) and `buenzli fetch-rules --check`
(CI). It fetches only `core/` and `stacks/<stack>/` of the sha. Run it
with a `buenzli` binary (built from `core/go/cmd/buenzli`, see `scripts/build-local`) as `buenzli fetch-rules --root <project>`
(`--root` defaults to the current directory). Module names (and stack names and
override keys) must match `[a-z0-9_-]+` (override keys `<name>.md`); `repo` and
`ref` must not start with `-`; a relative local `repo` path is resolved against
`--root`. No other runtime is needed (the 0.4.0 script needed Python >= 3.11.4). Exit
codes: 0 ok, 1 drift, 2 config, fetch or usage error. A plain run with
`stacks = ["elixir"]` is refused with a pointer to the mix task. Core rules need a row for the stack in
the table of `core/rules/README.md` ("Globs per stack"); without one the script
stops and names the gap (set `core = false` or add the row). Unknown top-level
keys and a non-boolean `core` are refused (exit 2), as is an output file that is a
symlink or a path that resolves outside the root (also with `--check`). A fetched copy in `<cache>/agent-buenzli/<sha>/` is trusted only with its
stamp in `.stamps/` (the tree sha of the folder, re-checked on every run).

**The `[code]` table.** An optional table in `buenzli.toml` for the code layer of a stack other than Elixir: `[code]` maps a stack listed in `stacks` to a non-empty list of non-empty globs (`[code] go = ["auth/**/*.go"]`). A rule file marks itself as code layer with `code: true` in its source frontmatter (a key beside `paths:`; it is not copied into the output frontmatter, which holds only `paths:`); today ten files carry it: the Go `api`, `errors`, `concurrency` and `security` files, the Go `library` module and `core-writes.md`, `core-time.md`, `core-input.md`, `core-fs.md`, `core-structure.md`. `fetch-rules` appends the listed globs to the `paths` of every marked file of that stack, and of every marked core file when a stack has a `[code]` entry; a glob already in the file is not added twice. `[overrides."<file>"] paths` wins: a file with its own paths keeps exactly them and `fetch-rules` prints `note: [overrides."<file>"] paths replaces the globs; [code] <stack> is not added to it`. Refusals (exit 2): `[code]` that is not a table; an empty `[code]` table (`[code] is empty: add <stack> = [...] or remove the table`); `[code] elixir` (`add_paths` of an override adds globs to an Elixir file); a key that is not a stack name or not in `stacks`; an empty list, a non-list or an empty glob; and, after the files are built, `no generated file takes [code] <stack> (the ref predates [code]); raise ref or remove the line`, `[code] <stack> reaches no file: every code-layer file has [overrides] paths or skip` and `[code] <stack> adds nothing: every glob is already in the defaults`. Version skew: a `buenzli` binary before v0.5.0-rc.8 refuses the `[code]` key as unknown; a `ref` before rc.8 has no marked files, so the third refusal names it. In an Elixir project the binary comes from the `:buenzli_elixir` dependency (its version in `mix.lock`), so that package must be rc.8 or newer too. Raise the binary (the plugin and the CI setup version) and `ref` together. `buenzli fetch-rules --init --stack go` writes the table (`stacks/go/README.md`, "Package folders").

**The `[spec]` table (spec phase).** An optional table in the same `buenzli.toml` sets where
`buenzli spec-check` and the spec hook look. The spec phase reads it with `projconfig.LoadSpec`: the
same reader, the same table validator as `fetch-rules`, but nothing else is required, so a project
with specs and no rule config can hold a `buenzli.toml` of only `[spec]`, and a refusal that concerns
the rule files (a stack, a module name, a stale `.claude/buenzli.toml`) never reaches it. `LoadSpec`
still refuses an unparsable file and an unknown top-level key (the same message as `fetch-rules`),
and `fetch-rules` itself accepts `spec` as a top-level key and validates the table the same way.
Keys `specs`, `plans`, `gate_allow`, each a non-empty list of non-empty strings, and `ui` (a boolean), each optional (an absent key keeps its default); an
unknown key is refused like the other tables (exit 2, `[spec]: unknown key(s) ...; allowed:
gate_allow, plans, specs, ui`), and so is a `spec` that is not a table:

```toml
[spec]
specs      = ["docs/**/specs/*.md"]                          # which files are specs (default)
plans      = ["docs/**/plans/*.md"]                          # which files are plans (default)
gate_allow = ["docs/**", "test/fixtures/**", "**/testdata/**"]  # what a spec commit may carry (default)
ui         = false                                           # no screens: "Structure and boundaries" in place of the data-flow table (default true)
```

Globs use the one matcher of `core/go/globs`. Its one
effect on a generated file is `ui = false`: `fetch-rules` then writes `core-spec.md`
without the screen rules (SPEC-01 to SPEC-04, SPEC-06 to SPEC-08, SPEC-12) and with SPEC-10, the section
`## Structure and boundaries`. A `ref` older than 0.8.0 has no such text: the file is written as it is
and a note on stderr says so. A missing file or table means the defaults; an invalid `[spec]` is exit 2 for the
CLI and a logged skip for the hook (`core/hooks/README.md`, "Spec checker").

**The `[docs]` table and the choice keys (docs and spec offers).** `buenzli.toml` also takes
`[docs]` with `choice` (`"own"` or `"playbook"`) and `format` (a positive integer, the docs format
the answer was given for), and `[spec]` takes the same two keys next to its globs. Both are
optional; `choice` alone is an answer without a format version, while `format` without `choice`
records no answer and is refused. An invalid value (`choice = "mine"`, `format = 0`, `format = "1"`,
`format` without `choice`) or an unknown `[docs]` key is exit 2 naming the table and key.
`projconfig.Parse` reads the file once and checks its top-level keys once; `Parsed.Choices`
(the one reader of the two answers; an absent file or table is zero) and `LoadSpec` read through it. A
0.4 reader refuses the answer keys, so an offer is made only when the Git-root config pins 0.5 or
newer. The answer is written by the agent, not the binary.

**The `[refresh]` table.** An optional table in `buenzli.toml` with one optional key, `auto`, a
boolean (absent: `false`). `auto = true` is the project's standing yes to run `buenzli refresh`
without asking when the pin is older than the plugin; merging its branch stays the project's
decision. Without it the setup check asks as soon as the pin's minor version is older. An unknown
key, another type or a `refresh` that is not a table is exit 2 naming the table. A `buenzli` binary
before 0.8.0 refuses the whole file for the unknown top-level key `refresh`, so set the table only
once every place that runs `buenzli` for the project, CI included, has 0.8.0 or later.
`buenzli fetch-rules --init` ends the file it writes with the table as a comment, and only when the version
the project pins is known to be 0.8.0 or later (a pre-release of 0.8 counts): the binary's own
version for a config with `ref`, the version in `mix.lock` for Elixir.

**Moving to a new release (`buenzli refresh [--root ROOT]`).** It moves the pin of the project at
`ROOT` (default: the current folder) to the version of the running binary: the `ref` of
`buenzli.toml`, or the `tag:` of `:buenzli_elixir` in `mix.exs` with `mix.lock`. It starts from the
commit `HEAD`, writes that version's rules in a temporary worktree, commits them there and makes the
branch `buenzli/refresh-v<X.Y.Z>` (for a root below the Git top with the folder added) as its last
step. The working tree, index, stash, current branch and existing branches stay as they are; it
never merges or pushes, and no hook runs it. Exit 0 the branch is made or there is nothing to do, 1
refused with the steps by hand, 2 usage, Git, network or generator failure
([ADR 0011](../../docs/decisions/0011-rule-refresh-on-a-branch.md)). Read the diff with
`git diff HEAD...<branch>`, then merge. CI installs `buenzli` from a version line of its own, which
the command never edits. It reads only `.github/workflows`, there the lines that name `buenzli` or
the install script, and reports those with another version and those that install it and do not say
which; a version set under a name in the same file is followed. Check other CI files, and a script
whose name and arguments do not name `buenzli`, by hand.

**A project's own rule that replaces one of ours.** The own rule carries an id with a prefix of the
project's own and names what it replaces, with the reason in its text:
`- **OWN-04** Times are stored in local time, because the till prints them. *(replaces TIME-01)*`, or
`*(replaces TIME-01, TIME-02)*` for several. They are read in the `.md` files below `.claude/rules/`
without a `GENERATED` header and in the house overlays of an Elixir project; a retired own rule replaces
nothing, and a file that is a link is not read ([ADR 0016](../../docs/decisions/0016-a-replaced-rule-says-so.md)).

- **The generator** keeps the playbook's rule and writes behind its id which one counts:
  ``- **TIME-01** *(replaced by OWN-04 in `.claude/rules/own.md`: follow that one)* …``. A digest line that
  cites the id, alone or in a range, gets such a note at its end. After a change of the own rule write the
  rules again; `--check` fails until then, so commit the own file with the generated ones. An id that no
  generated file has, an own file that cannot be read, and one that Git ignores while the generated files are
  committed, are warnings.
- **The checks of a replaced rule stay on.** An own rule often changes a rule and rests on the same check.
  A project that wants a check off says so where the tool reads it (`.credo.exs`, `staticcheck.conf`, the
  lint table, the row of the structure test), with the reason. Only the setup item `go.staticcheck_conf`
  no longer asks for a check when all rules that cite it are replaced.

`buenzli refresh` reads the own rules as committed in `HEAD`. Its report names
the own rules (id and file) whose replaced rule is changed, retired or gone with the refresh, so that
someone looks whether the reason still holds; an id that is in no rule file of the project is named as
unknown. An unchanged rule, and the words in code or in a comment, are not reported. It is advice:
the exit code stays the same.

A run that ends before its clean-up (`SIGKILL`, a power cut, a second Ctrl-C or `SIGTERM` after
the first, which ends the binary at once, or a closed terminal, whose `SIGHUP` it does not handle)
makes no branch unless it had already made it, but can leave
its folder `buenzli-refresh-<number>` in the system's temp folder and the entry of the worktree
`wt` in it, which `git worktree list` shows. `git worktree remove --force <that folder>/wt` removes
both; delete the empty folder then. When the folder is gone already, `git worktree prune` removes
the entry (git-worktree(1), DESCRIPTION and COMMANDS; Git 2.56.1, read 2026-12-24).

**Core-only projects.** `stacks = []` is valid (with `repo` and `ref`): the project gets the core
rules only, with the globs of the row `None` of "Globs per stack" in `core/rules/README.md`; a core
file whose `None` cell is `—` is not written (no error). With a non-empty `stacks` nothing changes.
A project adds a stack to the list when that stack exists. Until then, a stack with code beside a file
that says `stacks = []` gets no hooks and no setup items of the plugin either (`buenzli explain` names the file; the setup check offers to list the stack); each
edited file and each file of a commit follows the project it lies in.

**Several roots.** One `buenzli.toml` per stack root as before, plus one at the Git root: the Git-root
file holds the core rules, the stacks at the root (or `stacks = []`) and the `[docs]` and `[spec]`
answers; a stack below the root keeps its own file, carries no `[docs]` and never asks. Each root
generates its own `.claude/rules/` with the core rules.

**The files in `.claude/rules/`.**

- The header of a file names a `by` token: Elixir files `mix buenzli.rules_sync`,
  core and other-stack files `core/scripts/fetch-rules` (the token kept from 0.4.0, written by `buenzli fetch-rules`), also for an Elixir
  project's core files (readers never key on the token). A file stamped with the
  generator name of releases before 0.4.0 (the old package's `rules_sync` task) counts as
  the Elixir generator's own: a write overwrites or prunes it, its table entry
  goes with it, and `--check` reports it as changed or extra.
- One run writes all of them and the table. `glob-table.json` keeps the entries of files whose header names a
  generator that is not ours.
- A core file with no column in the "Globs per stack" table exits 2 naming the
  file, in every mode, unless `[overrides."core-<x>.md"] paths` supplies its
  globs. A target file whose header names another generator is refused (exit 2),
  also with `--check`.
  A generator never writes over a file without its GENERATED header either: a
  hand-written file (no header: also an empty, non-UTF-8 or over-cap one) at a name
  it would write is refused (exit 2, nothing written), also with `--check`. A
  non-UTF-8 file that carries the generator's own header is its generated file with
  a damaged body: drift, not hand-written. A file whose first line after the
  frontmatter opens an unversioned `<!-- GENERATED by ` header is an older
  generator's output (a project's own pre-playbook generator): it is refused the
  same way, and the message says to remove that generator and delete its files
  instead of naming the rules-migrate skill; `core.hand_copy` does not count it as
  a hand copy.
- A glob of `[code]` or of `[overrides."<file>"]` (`paths` or `add_paths`) that matches no file of the project (tracked,
  or new and not ignored) is named in a warning on stderr, also with `--check`; the exit code stays.
  Outside Git nothing is said.
- An Elixir app whose code is in another folder below `lib/` than its name says is named in a warning
  too, since the rules for its own code load for no file; `otp_app` sets the folder, in an umbrella
  `paths` in an override does.
- `buenzli fetch-rules` started by hand in a project that lists Elixir is refused with a pointer to the Mix task.

**A local `repo` path.** A full sha already in `<cache>/agent-buenzli/<sha>/`
(with its completion stamps) is used without contacting `repo`. On a cache miss
`repo` must be a git repository (a non-git folder of rule files is refused,
exit 2, with git's "does not appear to be a git repository"). `ref` then means what it means for a URL: a full sha, a
tag or a branch of that repository, resolved with `git ls-remote` and fetched
into the cache. The script reads that commit, not the folder's working tree, so
uncommitted edits are never delivered; to read the working tree, use
`BUENZLI_CHECKOUT` (below), which requires it to be clean at `ref`.

**`ref` and reproducibility.** Use a full sha or a tag (an annotated tag resolves to
its commit). A branch works but moves, so `--check` stops being reproducible: the
script warns on stderr. An abbreviated sha is refused unless a tag or branch of
that name exists. With `BUENZLI_CHECKOUT=<dir>` the script reads a local playbook
instead of fetching, and refuses (exit 2) unless the directory is a git work tree
whose HEAD is the commit `ref` names and whose `core/rules/`, `stacks/<stack>/rules/`
and `stacks/<stack>/modules/` (the folders the script reads) have no uncommitted changes and no
ignored files other than `__pycache__` (`git status --porcelain --ignored`): the header stamps a sha, and the text must be that
commit's.

### CI and machines without the plugin

Every gate (`mix buenzli.rules_sync --check`, `buenzli fetch-rules --check`) runs the binary the project pinned, never one the plugin carries. The trust anchor is the `SHA256SUMS` at the root of the tagged commit; the grammar is in `core/process/public-release.md`, "Release assets and SHA256SUMS".

- **Mix package:** `Buenzli.Binary.resolve/3` takes `BUENZLI_BIN` (an absolute path, checked against `SHA256SUMS` unless `BUENZLI_BIN_UNVERIFIED` is exactly `1`; an unverified run prints one warning), else a re-checked cache in `_build/<env>/buenzli/<version>/`, else a download from `https://github.com/<owner>/<repo>/releases/download/v<version>/<asset>`. Owner and repo come from the `:buenzli_elixir` git URL in `mix.lock`. Hosts allowed: `github.com` and `release-assets.githubusercontent.com`. `HTTPS_PROXY` and `NO_PROXY` are honoured (not `ALL_PROXY`; no proxy credentials, no `https://` proxy URL; a proxy URL without a port means 80, where curl uses 1080; a `NO_PROXY` CIDR entry such as `192.0.2.0/24` is dropped with one log line, so that traffic goes through the proxy). Downloads inside one Mix run share a lock around the HTTP profile start; waiting for it is bounded (half the download timeout, 30 s by default) and ends in exit 2 with `another download in this Mix run holds the download lock`. Separate Mix processes do not share that lock; they are safe through the temp file and the rename. A `:buenzli_elixir` pin that is not the tag `v<version>` still gets the `v<version>` release binary, which may lag the checkout, and the task prints one warning line per run. A failure is one line naming the cause and `BUENZLI_BIN`, exit 2, nothing written. Limits: the file is opened again after the check, so a build folder shared by projects with different `SHA256SUMS` can race; a close-delimited error page without a length is not size-bounded (see the module docs of `Buenzli.Binary` and `Buenzli.Binary.Download`).
- **Other stacks:** the composite action `setup/action.yml` (`uses: Che4ter/agent-buenzli/setup@<40-hex sha> # v<version>`; inputs `version`, `verify-attestation`, `repository`, `token`; output `path`), or `setup/install.sh` and `setup/install.ps1`. They read `SHA256SUMS` of the tag, check the sum, and check the attestation with `gh` when it is logged in (required in the action unless `verify-attestation` is `"false"`). Exit codes: 0, 1 verification failed, 2 usage or download. `install.ps1` calls no .NET method, so it runs under Constrained Language Mode; Windows PowerShell 5.1 downloads with `%SystemRoot%\System32\curl.exe` (CLM forbids enabling TLS 1.2 there; without that file it exits 2 naming TLS 1.2), PowerShell 7 with `Invoke-WebRequest`. The standalone scripts without `--sums`/`-Sums` fetch `SHA256SUMS` from the tag on `raw.githubusercontent.com`, the same origin as the asset, so without an attestation the sum gives integrity, not provenance; the action and `--sums` use the pinned checkout.
- **CI setup item:** a project that adds the setup step to its workflow uses the action for non-Elixir stacks and nothing for Elixir. The setup check offers it (done: the item `core.ci` for the other stacks and `elixir.ci` for Elixir, each listed only after the rules item is done).

### Generated header (version 1)

A generated file is: the optional YAML frontmatter (`paths:` globs only; a file
without `paths` is always loaded and has none), then the header, then a blank
line, then the rule text.

```
---
paths:
  - "lib/my_app_web/**"
---
<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:
  phoenix 1.8.1 usage-rules/liveview.md
  buenzli_elixir 0123456789abcdef0123456789abcdef01234567 stacks/elixir/rules/liveview.md
  house - rules/house/liveview.md
-->
```

Grammar:

- The **header is the first HTML comment after the optional frontmatter**, placed
  exactly: it begins at byte 0 of the file, or on the line right after the
  frontmatter's closing `---` line (the frontmatter itself begins at byte 0 with
  `---` and ends at its first following line that is exactly `---`; a later `---`
  line does not extend it). Line endings are LF. A comment anywhere else (after a blank line, after
  text, after CRLF frontmatter) is not a header, and the file counts as
  hand-written. The frontmatter stays first in the file because Claude Code reads
  it only there; "first line of the file" is therefore true only for files without
  `paths`.
- Its first line starts exactly `<!-- GENERATED v<N> by <generator>;`.
  `<N>` is the format version (now `1`); `<generator>` is
  `mix buenzli.rules_sync` or `core/scripts/fetch-rules` (the token names the generator, not a
  path; `buenzli fetch-rules` writes it unchanged so generated bytes stay equal); the rest of the line
  is free text for humans.
- Then one **source line** per source, in the order the text was concatenated:
  two spaces, then `<repo> <version> <path>`, three fields separated by single
  spaces, none containing a space. `repo` is a dependency name, `agent-buenzli`
  for `fetch-rules`, or `house` for a project overlay. `version` is the
  commit sha, the hex version, or `-` when there is none. `path` is relative to
  that repo's root (to the project for `house`): an upstream usage rule is
  `usage-rules/<name>.md`, whatever the dependency directory is called or where it lies.
- The header **ends at the first line that is exactly `-->`**.
- A **reader refuses a version it does not know**: it reports "unknown
  generated-header version" and does not guess at the lines. The generator
  applies this to every `.md` file in the output folder: one such header fails the
  run (`--check` too) before anything is written, exit 2 / `Mix.Error`, and the
  file is neither overwritten nor deleted. A reader that needs only the globs
  of the generated files reads `glob-table.json` and ignores the header. The
  Codex path-rules hook also reads the project's own rule files (every `.md`
  file under `.claude/rules/`, subfolders included, without a `GENERATED`
  header) by their `paths:` frontmatter, as Claude Code reads it (a YAML list,
  block or flow, or a comma-separated string), and sends them before the
  generated ones; at most 4096 entries (files, folders and links) and 256 `.md`
  files are looked at, the skipped ones included, and a link to a folder is not
  walked; a hand-written file is read to its first 64 KiB, where its
  frontmatter must end; a rule's globs share one brace-expansion budget of 1000
  patterns and 4 MiB, as in Claude Code (a glob without braces does not count),
  so a rule never expands more than that. A generated file is matched only
  through the table, and the table's schema is unchanged.
- A file whose first comment is not a `GENERATED` header is hand-written; a
  reader treats it as the project's own and does not touch it.

A change of the grammar raises `<N>`. The generator writes the version it
implements; there is no other negotiation.

### `glob-table.json`

`.claude/rules/glob-table.json`: one JSON object, written pretty (two spaces,
final newline; `{}` when empty). Key: the output file name (`liveview.md`).
Value: the list of `paths:` globs of that file, as in its frontmatter. Files
without `paths` have no entry. Key order and glob order are not part of the
contract (compare as JSON), but the order is the same on each run: the core rules (sorted by name), then for each
stack in the order of `stacks` its `rules/` (sorted by name) and its `[modules]` (in the order of the config), then
files of the project's own. Globs: for a core rule, the union of the stack rows of the "Globs per stack" table in the
order of `stacks`, duplicates dropped; otherwise the source file's own `paths:` order, or the override's (a shorthand
expands to its files, sorted). Entries of files that a generator of someone else's wrote (found by the header's `by`
value) stay, after ours, sorted by name. Compare two
tables as parsed JSON, not as bytes. Frontmatter globs are written as JSON strings
(valid YAML double-quoted scalars); a source path, overlay folder or playbook file name that contains
whitespace is refused, because the header's source lines are space-separated.

### Output names

Elixir keeps unprefixed names (`liveview.md`; existing consumers depend on
them). Every other stack prefixes its files with the stack (`android-testing.md`,
`android-digest.md`); core rules already carry `core-` in their source names
(`core-time.md`). `.claude/rules/` stays flat, so the audit and reminder regexes
keep working.

Adding a reader: it gets a fixture test over a folder the generator wrote
(`scripts/test/fetch-rules-test.sh` shows how to build one).

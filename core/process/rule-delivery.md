> **Status (2026-12-01):** current — draft v0.1, from a transcript audit and a harness probe (Claude Code 2.1, November 2026).

# Rule delivery

A rule an agent never sees does not exist. In two projects, rules that were
written down carefully reached almost no agent: a review of ~1,300 subagent
transcripts found that most agents editing the UI layer never read the rule text
their skill linked to, and in another run no agent had the worktree's current
CLAUDE.md.

Claude Code docs: memory and rules https://code.claude.com/docs/en/memory,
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
| **Built-in Explore/Plan agents** | get no CLAUDE.md at all. |
| **Cached at launch** | Some orchestrators cache CLAUDE.md when the run starts; an edit mid-run reaches no running agent. |
| **Plugins** | cannot ship rules or CLAUDE.md; only skills, hooks, agents, commands and MCP servers. |
| **Other agents' files** | `AGENTS.md` and framework rule files are not loaded by Claude Code unless imported. |

## 2. The fix

1. **Short CLAUDE.md as a map plus binding norms.** Project map, the few
   norms every agent needs (done means checked, read narrowly, edits must
   match), and a "for X read Y" index. No rule text that belongs to one area.
   Template: [templates/CLAUDE.md.template](../templates/CLAUDE.md.template).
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

A stack's rules reach a project as copies in `.claude/rules/`, written by a
generator: `mix guardrails.rules_sync` (Elixir, in the `:phoenix_guardrails`
package) or `core/scripts/fetch-rules` (every other stack, and the core rules of an Elixir project). Tools in the
consuming project parse the output (a rule-reminder hook, a transcript audit, a
drift test), so three things are contracts: the generated header, the
`glob-table.json` schema and the output file names. Changing one is a breaking
change (root `CLAUDE.md`). The two generators do not produce byte-identical
files; only these formats are shared. This section starts with how to use the
generators and ends with the contracts: [Using the generators](#using-the-generators),
then [the generated header](#generated-header-version-1), [`glob-table.json`](#glob-tablejson)
and [the output names](#output-names).

### Using the generators

| | `mix guardrails.rules_sync` | `core/scripts/fetch-rules` |
|---|---|---|
| For | Elixir (stack rules) | every other stack, and the core rules of an Elixir project (Python >= 3.11.4, standard library) |
| Config | `rules:` in `mix.exs` | `.claude/buenzli.toml` |
| Playbook | the `:phoenix_guardrails` dependency's checkout (`deps/phoenix_guardrails` unless `deps_path:` or `MIX_DEPS_PATH` moves it; the task walks up from the package directory `stacks/elixir/checks` to the checkout root), a sparse git dependency (`stacks/elixir/`); a path dependency is refused, it has no commit | `repo` + `ref` fetched into `${XDG_CACHE_HOME:-~/.cache}/agent-buenzli/<sha>/`, or `BUENZLI_CHECKOUT=<dir>` (see below) |
| Globs | per file in the config (`paths:`) | the source's own, replaced per file by `[overrides."<name>"] paths = [...]`; core rules from the per-stack table of `core/rules/README.md` |
| Text | upstream usage rules, then playbook rules or modules, then `rules/house/<file>` | the playbook file's text, under a frontmatter rewritten to its `paths:` only |
| Exit status | 0 ok; 1 drift (`--check` only); 2 every other failure (usage, config, a malformed `rules:` shape or an unknown per-file key, missing source, unknown header version; `Mix.raise` with `exit_status: 2`) | the same: 0, 1 drift (`--check` only), 2 config, fetch or usage error |
| Stale files | a write deletes files whose header names this generator and that the config no longer produces, and logs each | the same (each deletion on stderr) |

`--check` reports every file that is **missing**, **changed** (differs from what
a fresh run would write) or **extra** (carries this generator's header but is no
longer configured) and exits non-zero; run it in CI. Hand-written files without a
header are ignored.

**Elixir how-to.** In `mix.exs` of the project:

```elixir
rules: [
  files: [
    {"digest.md", sources: ["stacks/elixir/rules/digest.md"], paths: []},
    {"liveview.md",
     sources: ["phoenix:liveview", "stacks/elixir/rules/liveview.md"],
     paths: ["lib/my_app_web/**", "test/my_app_web/**"]},
    {"oban.md", sources: ["stacks/elixir/modules/oban.md"], paths: [:oban_workers]}
  ]
]
```

then `mix guardrails.rules_sync` (write) and `mix guardrails.rules_sync --check`
(CI). Optional keys: `playbook:` (default: the dependency's checkout root),
`house_dir:` (`rules/house`; inside the project, an outside path is a config error), `edits_file:` (`rules/upstream_edits.exs`, drops or
replaces upstream text), `out_dir:` (`.claude/rules`; inside the project, never through a symlink). A source is
`"<package>:<name>"` (the upstream `deps/<package>/usage-rules/<name>.md`) or a
path in the playbook; the short forms `rules/x.md` and `modules/x.md` also work.
Details: `PhoenixGuardrails.RulesSync` and `stacks/elixir/checks/GENERATORS.md`.

**Other stacks how-to.** Create `.claude/buenzli.toml`:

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

then `core/scripts/fetch-rules` (write) and `core/scripts/fetch-rules --check`
(CI). The script fetches only `core/` and `stacks/<stack>/` of the sha. Run it
from the playbook checkout or a copy as `<playbook>/core/scripts/fetch-rules --root <project>`
(`--root` defaults to the current directory). Module names (and stack names and
override keys) must match `[a-z0-9_-]+` (override keys `<name>.md`); `repo` and
`ref` must not start with `-`; a relative local `repo` path is resolved against
`--root`. Python >= 3.11.4 (the tar extraction filter; an older interpreter exits 2 with a message). Exit
codes: 0 ok, 1 drift, 2 config, fetch or usage error. `stacks = ["elixir"]` is
refused with a pointer to the mix task and to `core_stack` (below). Core rules need a row for the stack in
the table of `core/rules/README.md` ("Globs per stack"); without one the script
stops and names the gap (set `core = false` or add the row). Unknown top-level
keys and a non-boolean `core` are refused (exit 2), as is an output file that is a
symlink or a path that resolves outside the root. A fetched copy in `<cache>/agent-buenzli/<sha>/` is trusted only with its
stamp in `.stamps/` (the tree sha of the folder, re-checked on every run).

**Core rules for Elixir (core-only mode).** The Elixir dependency is a sparse
checkout of `stacks/elixir`, which does not hold `core/`, so
`mix guardrails.rules_sync` does not deliver `core/rules/`. An Elixir project
takes them from `fetch-rules` in core-only mode; the sparse dependency stays as
it is, and both generators cover the project under the same header and table
contract. Config:

```toml
repo       = "<the playbook, as for the dependency>"
ref        = "<the same 40-character sha or tag>"
stacks     = []
core_stack = "elixir"
otp_app    = "my_app"        # the OTP app name; replaces my_app in the stack's globs
```

then `fetch-rules` (and `--check` in CI), run from a playbook clone at the pinned
sha; the commands, the files to commit and the Python requirement are in
`core/rules/README.md`, "Elixir: the playbook clone and the command". It fetches only `core/` (no `stacks/`), writes `core-*.md` (names
prefixed `core-` as everywhere, see Output names) with the globs of the Elixir
row of "Globs per stack" in `core/rules/README.md`, `my_app` replaced by `otp_app`,
under the same header v1 (sources `agent-buenzli <sha> core/rules/<file>`), and
`[overrides."core-<x>.md"]` still replaces a file's globs. Rules of this mode:

- `core_stack` is allowed only with `stacks = []` and `core` true (an absent
  `core` counts as true); `stacks = []` without `core_stack` is the usual
  "non-empty list" error. `core_stack` must be `elixir` (the one stack whose own
  rules another generator delivers; any other value exits 2 naming it, other
  stacks go in `stacks`). `otp_app` is required with `core_stack` and refused without
  it (`[a-z][a-z0-9_]*`). `[modules]` is refused (no listed stack). A playbook
  without the Elixir row in the globs table exits 2 naming the gap.
  `stacks = ["elixir"]` stays refused, with a pointer to the mix task and to
  `core_stack`. Unknown keys stay refused.
- `glob-table.json` is one shared file; no schema change was needed. Each
  generator rewrites only its own entries and keeps the entries of files whose
  header names another generator (see `glob-table.json` below), so
  `rules_sync` and `fetch-rules` run in any order and the table stays one valid
  object. The two generators own disjoint file names (Elixir's unprefixed, core's
  `core-*`), and neither deletes the other's files.
- A core file with no column in the "Globs per stack" table exits 2 naming the
  file, in every mode, unless `[overrides."core-<x>.md"] paths` supplies its
  globs. A target file whose header names another generator is refused (exit 2),
  also with `--check`.
- Umbrellas: the Elixir row names one app's `lib/<otp_app>/**`. An umbrella sets
  `[overrides."core-<x>.md"] paths` per file (for example
  `apps/<app>/lib/<app>/**`; example in `core/rules/README.md`); with `apps_path`
  in `mix.exs` and no override, the script warns on stderr (not an error).
- `--check` and the exit codes (0, 1 drift, 2 error), the stale-file pruning and
  the symlink and root checks are the same as in the multi-stack mode; a file the
  mix task wrote is neither compared nor pruned.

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

### Generated header (version 1)

A generated file is: the optional YAML frontmatter (`paths:` globs only; a file
without `paths` is always loaded and has none), then the header, then a blank
line, then the rule text.

```
---
paths:
  - "lib/my_app_web/**"
---
<!-- GENERATED v1 by mix guardrails.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:
  phoenix 1.8.1 usage-rules/liveview.md
  phoenix_guardrails 0123456789abcdef0123456789abcdef01234567 stacks/elixir/rules/liveview.md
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
  `mix guardrails.rules_sync` or `core/scripts/fetch-rules`; the rest of the line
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
  generated-header version" and does not guess at the lines. Both generators
  apply this to every `.md` file in the output folder: one such header fails the
  run (`--check` too) before anything is written, exit 2 / `Mix.Error`, and the
  file is neither overwritten nor deleted. A reader that needs only the globs
  reads `glob-table.json` and ignores the header.
- A file whose first comment is not a `GENERATED` header is hand-written; a
  reader treats it as the project's own and does not touch it.

A change of the grammar raises `<N>`. Both generators write the version they
implement; there is no other negotiation.

### `glob-table.json`

`.claude/rules/glob-table.json`: one JSON object, written pretty (two spaces,
final newline; `{}` when empty). Key: the output file name (`liveview.md`).
Value: the list of `paths:` globs of that file, as in its frontmatter. Files
without `paths` have no entry. Key order and glob order are not part of the
contract (compare as JSON), but each generator is deterministic:

- `mix guardrails.rules_sync`: keys in the order of `files:` in `mix.exs`; globs in
  the order of that file's `paths:` (`:oban_workers` expands to the matching files,
  sorted).
- `core/scripts/fetch-rules`: keys in this order: the core rules (sorted by
  name), then for each stack in the order of `stacks`, its `rules/` (sorted by
  name) and then its `[modules]` (in the order listed in the config). Globs: for a core rule,
  the union of the stack rows of the "Globs per stack" table in the order of
  `stacks`, duplicates dropped; otherwise the source file's own `paths:` order, or
  the override's.

Entries of
files another generator wrote (found by the header's `by` value) are kept when a
generator rewrites the table, after its own entries, sorted by name; a
multi-stack project therefore runs both generators in any order. Compare two
tables as parsed JSON, not as bytes. Frontmatter globs are written as JSON strings
(valid YAML double-quoted scalars); a source path, overlay folder or playbook file name that contains
whitespace is refused, because the header's source lines are space-separated.

### Output names

Elixir keeps unprefixed names (`liveview.md`; existing consumers depend on
them). Every other stack prefixes its files with the stack (`android-testing.md`,
`android-digest.md`); core rules already carry `core-` in their source names
(`core-time.md`). `.claude/rules/` stays flat, so the audit and reminder regexes
keep working.

Adding a generator or a reader: a reader gets a fixture test over one directory
written by each generator (`test/mix/rules_sync_test.exs` in the checks package
and `scripts/test/fetch-rules-test.sh` show how to build one).

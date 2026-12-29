---
name: spec-upgrade
description: Use when the user said yes to the agent-buenzli spec format offer (the session-start setup item core.spec_format), or asks to upgrade the project's open specs to spec format 1 (status line, review line, the flow table or its not-applicable line, the plans' Flow lines). Works on a branch in its own worktree; never touches shipped specs, never approves, never pushes or merges.
---

# Upgrade the open specs to the agent-buenzli spec format

The format is spec format 1: the SPEC rules of [core/rules/core-spec.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/core-spec.md) (the section `## Screens, actors and data flow` or its not-applicable line, the plan's `Flow:` lines) and the spec status line of [core/docs-approach/README.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/docs-approach/README.md) section 2 with the `Spec review:` line under it. `buenzli docs template reference-spec.md` prints a reference spec in the format. `buenzli spec-check` checks a spec (SPEC-01, SPEC-02) and a plan (`--plan`, SPEC-08); it skips a spec whose status is history.

**A project without a UI** (`ui = false` in the `[spec]` table of `buenzli.toml`): SPEC-10 applies in place of SPEC-01. Wherever this skill says "the flow section", its table or its not-applicable line, read the section `## Structure and boundaries` (the columns `Unit (new/existing) | Responsibility | May depend on | Entry points | Owns data`, one row per unit the change adds or changes) or the line `Structure and boundaries: not applicable: <reason>`. In step 2 decide by whether the change adds or changes a unit (package, module, command, job), and fill the rows from the code. Such a spec has no flows, so step 4 writes no `Flow:` lines; the pre-commit gate at its end is still offered.

Only open specs are upgraded: their status is current and not shipped (draft, in review, approved, building). A shipped or history spec describes the past; a flow table added now would be fiction.

## Never

- Never rewrite, summarise, "improve" or translate decision text, product entries, spec bodies or plan bodies.
- Never renumber a decision record, a product entry or a spec, never reuse a number, never close a gap.
- Never delete a record, an entry, a spec or a plan (a withdrawn record becomes `rejected`).
- Never set `approved` or write an approval: only the owner approves a spec (SPEC-09).
- Never touch a spec whose status is shipped or history, except inserting its missing `history` status line above line 1 as the owner states it (step 5).
- Never edit a section other than the status line and the flow section.
- Never work on the main branch: every change is a commit on the migration branch in its own worktree.
- Never push.
- Never merge.

A plan gains only its `Flow:` lines (step 4) and, when it has none, its status line (step 5); nothing else in it changes.

## 0. Inventory, plan, a yes

Run, without writing anything:

```sh
buenzli docs inventory --root <git root> --json
```

An exit code other than 0 stops the skill (2 with "the inventory is incomplete" on stderr: the scan ran out of time or past its file cap): tell the user and plan nothing from that partial inventory.

The specs are the entries of its `docs` list with `kind` `spec` (the files the `[spec]` globs of `buenzli.toml` match, the one predicate `buenzli docs check` uses; never decide a spec by its folder name), each with its status (`current`, `history`, `own: <word>` for a status line in another shape, `none` without one). Its `spec_folders` list names the folders that hold specs (for example `docs/specs` or `docs/superpowers/specs`). A spec split into a folder is no `spec` entry: it appears in `owner_list` as `<folder>: a spec split into a folder`, is not upgraded (a spec is one file) and stays on the owner list. The files of that folder do not match the `[spec]` globs, so they are docs like any other and need a status line (`status_line` findings in `buenzli docs check`); the folder stays on the owner list for the spec format.

Sort each spec into open (current: draft, in review, approved, building) or closed (shipped, history, superseded) from its status line. A spec without a status line (status `none`), or with one whose life you cannot read, is never guessed: list it in the question to the owner below with its title and ask its life (draft, in review, approved by whom and when, building in which plan, or shipped or superseded). The owner's answer places it (an approval only as the owner states it, with who and date; never inferred); a spec the owner does not answer for goes on the owner list and is not touched, and so does a closed one without a status line unless the owner gives its life (its line is then inserted in step 5). For each open spec, find its plan (a plan whose `**Spec:**` line names it). Also list the plans (the entries of its `docs` list with `kind` `plan`) and the closed specs that have no status line: step 5 turns the status line on for them in the guard, so ask the owner their life now (a plan: draft, approved, building, or finished and shipped in which commit; a closed spec: shipped in which commit or superseded by which path).

Show the user the open specs, the closed ones that stay untouched, the owner list, and per open spec whether it will get the not-applicable line or a drafted flow table (step 2). Wait for a yes.

On a no: record the answer in the `[spec]` table of the `buenzli.toml` at the Git root, keeping every other line (add the table when it is missing):

```toml
[spec]
choice = "own"
format = 1
```

then propose the commit of `buenzli.toml`. That ends the skill.

If the branch `spec-upgrade` or its worktree already exists, stop and ask the owner: continue on it, or drop it first. Never reuse or delete it unasked.

On a yes: find the main branch `<main>` (`git symbolic-ref --short refs/remotes/origin/HEAD` prints `origin/<main>`; else ask). Then run `git fetch origin` (a project without a remote skips it and branches from the local main branch) and compare the local `<main>` with `origin/<main>` (`git rev-list --left-right --count <main>...origin/<main>`): when the local branch has no commits the remote lacks, the base is `origin/<main>`; when it has, tell the owner and branch from the tip the owner chooses. Never pull, push or reset the main branch yourself. Create the branch in its own worktree from that base, outside the current checkout's working tree:

```sh
git worktree add <folder outside the checkout> -b spec-upgrade <base>
```

Work only in that worktree. Refuse to continue when the current branch there is the main branch. Then run the decline command the setup check printed for `core.spec_format` (`buenzli setup decline core.spec_format --root <git root> ...`, exactly as printed; when the skill was started by a direct request and no setup line was printed, run `buenzli setup decline core.spec_format --root <git root>`), so this machine is not asked again before the merge.

Each step is a commit on that branch (`spec-upgrade: <what>`; step 1 has none of its own, its lines go into the step 2 commits), so each can be reverted alone. The commits carry only files under `docs/` and `buenzli.toml`, so a SPEC-09 pre-commit gate accepts them.

## 1. Status lines (no commit of its own)

This step has no commit of its own: `buenzli spec-check --staged` refuses a staged spec without a flow section (SPEC-01), so a status-only commit cannot pass the gate this skill recommends. Each spec's status line is committed together with its flow section in step 2.

For each open spec: when its first line is a status line, convert that line to the spec status line, keeping its date and meaning; when it has none, insert the spec status line above line 1 (today's date, the life word the owner gave in step 0), never replacing the title or any other line:

```text
> **Status (YYYY-MM-DD):** current — draft | in review | approved (<who>, <date>) | building in <plan path>
```

and add `Spec review: pending` as the second line when the spec has no review line. The conversion is mechanical: an approval the owner already recorded is carried over with its who and date; a spec without a recorded approval never becomes approved. Do not run `buenzli docs check` here: before step 5 writes `[spec] choice = "playbook"` it does not judge specs. Read each line against the format quoted above; step 5 verifies them with the guard after the write. Stage the line with the spec's flow section of step 2.

## 2. The flow section, per spec (one commit per spec: its status line and its flow section together)

Decide from the spec and the code whether the change adds or changes a route, a screen, a role's access to a screen, or data shown on more than one screen (SPEC-01).

- It does not: add, on its own line outside a code fence (for example directly under the title, after the status and review lines; `spec-check` reads it anywhere outside a code fence), `Screens, actors and data flow: not applicable: <reason>`, the reason one line in your words about what the spec changes.
- It does: add the section `## Screens, actors and data flow` (after the goals and constraints, before the approaches or design) with one row per (screen, actor) pair and the eight columns of SPEC-01, filled from the code, and put the line `drafted by the agent, unreviewed` directly under the heading. Every existing module or function a row names must exist; mark a new one `(new)`; leave a cell you cannot fill from the spec or the code as `open: <question>` for the review.

Then run `buenzli spec-check --root <git root> <spec path>` and fix the rows it reports (a name that does not resolve: the right existing name, or `(new)` when the spec plans it). Never both the line and the table. Commit the spec (`spec-upgrade: <spec path>: status line and flow section`) with its status line from step 1 and its flow section or not-applicable line in the same commit.

## 3. Spec review

An upgraded spec goes through the spec review of [core/process/spec-review.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/process/spec-review.md) like a new one: a fresh reviewer, not you; the verdict goes into the `Spec review:` line. Offer to start it; the status line stays as converted in step 1 until the owner changes it.

## 4. Plans (one commit per plan)

A spec with a plan: add one line `Flow: <flow name> (trace: <test name>; query-count: <test name>)` inside the `### Task N:` section of the task that owns each flow of the spec end to end (SPEC-08); `query-count: none: <reason>` when no work grows per row. Name an existing test when one traces the flow; otherwise the test the task will write, and tell the owner. A flow that another plan of the spec builds gets the line `Flow: <flow name> (elsewhere: <plan file>)` outside the tasks. When no single task owns a flow, put the flow on the owner list instead of splitting it. Run `buenzli spec-check --root <git root> --plan <plan path>` until it passes or reports only owner-list cases. Only then offer the opt-in pre-commit gate (the setup item `core.spec_gate`).

## 5. Record the answer and turn the spec status lines on

In the `buenzli.toml` at the Git root, keeping every other line (add the table when it is missing):

```toml
[spec]
choice = "playbook"
format = 1
```

One commit. From this answer on, `buenzli docs check` holds the specs and plans to the status line too (before it, the spec format was the project's own choice). Run `buenzli docs check --root <git root>` and work through every `status_line` finding on a spec or plan:

- an open spec: it has its line since step 1; fix a miss the same way;
- a plan or closed spec whose first line is an own-shape status line: convert that line to the format keeping its date and meaning, never insert a second line above it; when its meaning cannot be read, put it on the owner list;
- a plan or a closed spec without a status line: insert one above line 1 with the life word the owner gave in step 0 (`current — draft | approved (<who>, <date>) | building in <plan path>`, or `history — shipped in <sha> | superseded by <path>`), never replacing the title or any other line;
- one the owner gave no answer for: put it on the owner list and tell the owner it keeps the wired guard red until decided.

One commit for these lines (`spec-upgrade: status lines the guard asks for`). Then `buenzli docs check` must exit 0 or report only owner-list cases.

## 6. Hand over

Tell the owner: the branch and its worktree, one line per commit, which specs got a drafted table (each marked `drafted by the agent, unreviewed` until the review), which got the not-applicable line, the plans that gained `Flow:` lines, and the owner list (naming each case that leaves a `buenzli docs check` finding: it keeps the guard red until the owner decides it). The owner approves and merges, or drops the branch to undo everything; this skill never merges and never pushes. Dropping the branch undoes the files; to be asked again, run `buenzli setup reset core.spec_format --root <git root>` (typed in a terminal, add `--data-dir <plugin data folder>`; without it the command says that the plugin's record stays).

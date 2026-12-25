---
name: docs-migrate
description: Use when the user said yes to the agent-buenzli docs format offer (the session-start setup item core.docs), or asks to migrate the project's docs, decision records or docs index to the agent-buenzli docs format. Inventory first, then one commit per step on a branch in its own worktree; never renumbers, deletes or rewrites decision text, never pushes or merges.
---

# Migrate the docs to the agent-buenzli docs format

The format is docs format 1: [core/docs-approach/README.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/docs-approach/README.md) (section 2 the layout and the status line, section 3 the decision log, its numbering, amendments and status map, section 8 the guard, section 9 the migration, section 10 the format version). The `buenzli` binary of the plugin carries everything this skill needs: `buenzli docs inventory` reads the project, `buenzli docs check` is the guard, `buenzli docs template --list` and `buenzli docs template <name>` print the templates (`docs-README.md`, `decisions-README.md`, `adr-template.md`, `product-decisions.md`, `ideas.md`, ...). Nothing is copied from a clone of the playbook.

The migration changes form, never content: numbers, texts and meanings stay as they are, so a reverted migration leaves no dangling citation.

## Never

- Never rewrite, summarise, "improve" or translate decision text, product entries, spec bodies or plan bodies.
- Never renumber a decision record, a product entry or a spec, never reuse a number, never close a gap.
- Never delete a record, an entry, a spec or a plan (a withdrawn record becomes `rejected`).
- Never change a decision's meaning while mapping its status: a partial supersession stays partial, an unmappable status goes to the owner list and the record stays `proposed`.
- Never mark anything `accepted` that was not decided, never remove a `bulk-unchecked` or weak marker.
- Never move a plan, spec or ledger file that a live workflow or tool reads.
- Never touch a file outside `docs/`, the guard wiring and `buenzli.toml`, except the citation rewrite the user chose in step 0.
- Never work on the main branch: every change is a commit on the migration branch in its own worktree.
- Never push.
- Never merge.

When a step would need any of these, stop that step, put the case on the owner list and go on with the next item.

## Steps per style

`buenzli docs inventory` prints the style of the project's docs; the style decides which steps run:

| Style | Meaning | Steps |
|---|---|---|
| `none` | no docs tree to migrate | the skeleton: 0, 4 (the indexes from the templates), 6, 7 (without the history file) |
| `own` | docs in the project's own style | 0 to 8 |
| `close` | already close to the format | 0, then only the steps whose capability the inventory does not report as `present` (and the documents and records it lists as not in the format), then 6 (when `guard` is not `present`), 7 and 8 |

Capability to step: `status_lines` step 1, `decision_log` steps 2 and 3, `decision_index` and `docs_index` step 4, `product_log` step 5, `guard` step 6. `specs` is not this skill's: the spec format is the separate offer `core.spec_format` and its skill `spec-upgrade`. `architecture` (lean arc42) is never created by the migration.

## 0. Inventory, plan, a yes

Run, from the project, without writing anything:

```sh
buenzli docs inventory --root <git root>
buenzli docs inventory --root <git root> --json
```

An exit code other than 0 stops the skill (2 with "the inventory is incomplete" on stderr: the scan ran out of time or past its file cap): tell the user and plan nothing from that partial inventory.

The JSON is the same result for reading it reliably; the text is what the user sees. Show the user:

- the style and the counts per capability (the `capabilities` block);
- the mapping: every document with its status and destination, every decision record with its id, new id and mapped status (approach section 3, status map);
- the owner list (statuses the map cannot decide, unread records, spec folders): these records stay `proposed` and the owner decides them later;
- what was skipped (over the size or count caps, not valid UTF-8, symlinks: never followed) and what will not be touched (history, the product log entries, files that are not Markdown);
- the steps that will run for this style, and the files outside `docs/` that change (`buenzli.toml`, the guard wiring of step 6).

Say with the question that every decision record is renamed to `docs/decisions/NNNN-<title>.md` wherever the inventory's destination differs from its path (the prefix dropped, the number padded to four digits, a record outside `docs/decisions/` moved there; the number's value never changes): `buenzli docs check` holds records to that name, so it is not a choice. Ask one choice with the yes: old citations of a record id (kept as an alias, the default, or rewritten in one commit). Wait for a yes. Continue only after it.

On a no: write nothing else; record the answer in the `buenzli.toml` at the Git root, keeping every other line (add the table when it is missing):

```toml
[docs]
choice = "own"
format = 1
```

then propose the commit of `buenzli.toml`. That ends the skill.

If the branch `docs-migrate` or its worktree already exists, stop and ask the owner: continue on it, or drop it first. Never reuse or delete it unasked.

On a yes: find the main branch `<main>` (`git symbolic-ref --short refs/remotes/origin/HEAD` prints `origin/<main>`; else ask). Then run `git fetch origin` (a project without a remote skips it and branches from the local main branch) and compare the local `<main>` with `origin/<main>` (`git rev-list --left-right --count <main>...origin/<main>`): when the local branch has no commits the remote lacks, the base is `origin/<main>`; when it has, tell the owner and branch from the tip the owner chooses. Never pull, push or reset the main branch yourself. Create the branch in its own worktree from that base, outside the current checkout's working tree:

```sh
git worktree add <folder outside the checkout> -b docs-migrate <base>
```

Work only in that worktree from here on. Refuse to continue when the current branch there is the main branch. Then run the decline command the setup check printed for `core.docs` (`buenzli setup decline core.docs --root <git root> ...`, exactly as printed; when the skill was started by a direct request and no setup line was printed, run `buenzli setup decline core.docs --root <git root>`), so this machine is not asked again before the merge.

Every step below is one commit on that branch (`docs-migrate: step <n>, <what>`), so each can be reverted alone. Renames use `git mv`, so history follows.

## 1. Status lines

Give every document the inventory lists without a status line in the format (status `none` or `own: <word>`) the status line of approach section 2 on its first line:

```text
> **Status (YYYY-MM-DD):** current — <one line>
> **Status (YYYY-MM-DD):** history — <one line>
```

An existing status line is converted, keeping its one-line text and its date (an own "current" word maps to `current`, an own "historical" word to `history`); a document with none gets today's date and a one-line text taken from its title, nothing more. Files under a history folder get `history`. Decision records `docs/decisions/NNNN-*.md` get no status line (their front matter carries it). Specs and plans are not touched here (the entries with `kind` `spec` or `plan`: the files the `[spec]` globs of `buenzli.toml` match, never decided by folder name): the spec format is its own choice, so their status lines are `spec-upgrade`'s, and `buenzli docs check` does not judge them until the project records `[spec] choice = "playbook"`. List every spec without a status line in the hand-over (step 8) as left to `spec-upgrade`. One commit.

## 2. Decision record metadata

Convert the metadata of each record to MADR front matter (`buenzli docs template adr-template.md` shows the fields): `status` through the status map, from the bare word the inventory printed, `date` from the decision date, `decision-makers`, `category` lowercased, and `carried-over: <today>` on every converted record (keep `bulk-unchecked: true` where the record had a bulk marker). A status the map cannot decide stays `proposed` and the record goes on the owner list.

Carry the map's extras (approach section 3): `by-design` becomes `accepted` and the record gets its `category`; `accepted-risk` becomes `accepted` with `accepted-risk: true`; `deferred` becomes `proposed` with a "Revisit if" trigger under More Information. A `deferred` record whose text has no revisit trigger goes on the owner list for it; never invent one. The inventory prints such extras as an annotation (for example `accepted (+ category)`): never copy that annotation text into the front matter; `status` holds only the bare MADR word or the supersession form.

The body: re-head an existing section only where the mapping is mechanical (a "why" section to Context and Problem Statement, a cost or risk section to Consequences, "revisit if" and sources to More Information); the text inside every section stays byte-identical. A section MADR asks for that the record lacks (Considered Options) gets the placeholder line `not recorded at the time`, never invented content. One commit.

## 3. File names and ids

`git mv` each record whose destination the inventory printed differs from its path to that destination (`ADR-NNNN-<title>.md` or `DRNNNN-<title>.md` becomes `docs/decisions/NNNN-<title>.md`, a three-digit number is padded to four, a record in `docs/adr/`, `doc/adr/` or `adr/` moves into `docs/decisions/`). Only the prefix and the folder change; the number's value never changes; missing numbers stay missing. Old citations stay valid as an alias by default (say so in the index); only when the user chose the rewrite in step 0, rewrite every citation in one commit and prove with a grep for the old id pattern that none is left. One commit.

## 4. Indexes

Generate `docs/decisions/README.md` from the records (template `decisions-README.md`): number, title, category, status, date, and every extra column the old index had (for example `Answers`, `Revisit if`); keep the old index as a redirect or move it under `docs/history/`. Write or update `docs/README.md` (template `docs-README.md`) with every current document and its type. An index lists a document by a Markdown link; a backticked path does not count (`buenzli docs check` reports it as `index_missing`), and the decision index's legend names every record category. Style `none`: both from the templates, rows only for documents that exist. One commit.

## 5. Product log

Leave the entries exactly as they are when they match the accepted forms (`### D<n> — <title> (<date>, source)` or `- **D<n>.** <text>`); add only the header block of `product-decisions.md` above them. One commit.

## 6. The guard

Wire `buenzli docs check --root <git root>` into the project's tests or CI the way `buenzli spec-check` is wired (approach section 8): a CI step next to the one that runs `buenzli fetch-rules --check` (the setup action installs the binary), or a test in the project's own test framework that runs the command and fails on a non-zero exit. In an Elixir project with the Mix dependency `:buenzli_elixir`, the ExUnit or CI form is `mix buenzli.docs_check` (it resolves the pinned binary and runs `buenzli docs check --root <git root>`, exiting with its code), or `Buenzli.Binary.run/2` from an ExUnit test. Ask the user which when the project has both. Run it, and fix only what it reports, within the Never list; a finding that needs a decision (a cited record that does not exist, a status nobody decided) goes on the owner list instead. Tell the user which owner-list cases leave a `buenzli docs check` finding: each keeps the wired guard red until the owner decides it. One commit.

## 7. Record the migration

- `docs/history/README.md`: every old path and its new path (skip it when nothing moved).
- One decision record (template `adr-template.md`) that records the migration itself: the docs format number, the playbook version, the steps that ran, the alias or rewrite choice, the owner list.
- The docs index status line names the playbook version and the docs format.
- The answer in the `buenzli.toml` at the Git root, keeping every other line (add the table when it is missing):

  ```toml
  [docs]
  choice = "playbook"
  format = 1
  ```

  (the format is the number in the first line of `buenzli docs inventory`, `docs format 1` for this release).

One commit. Run `buenzli docs check --root <git root>` once more; it must exit 0 or report only the owner-list cases.

## 8. Hand over

Tell the owner: the branch and its worktree, one line per commit, the owner list (naming each case that leaves a `buenzli docs check` finding: it keeps the guard red until the owner decides it), the specs left to `spec-upgrade`, and a random sample of about 20 converted records (fewer when there are fewer) to read against their old text before the merge (approach section 9, step 8). The owner merges, or drops the branch to undo everything; this skill never merges and never pushes. Dropping the branch undoes the files; to be asked again, run `buenzli setup reset core.docs --root <git root>` (typed in a terminal, add `--data-dir <plugin data folder>`; without it the command says that the plugin's record stays).

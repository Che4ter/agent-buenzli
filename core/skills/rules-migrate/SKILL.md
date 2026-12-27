---
name: rules-migrate
description: Use when the user said yes to the agent-buenzli hand-copy offer (setup item core.hand_copy), or asks to switch hand-copied playbook rules to managed rules. Compares first and asks one question on the table, then three commits on a branch in its own worktree (the copies out of the way, the config, the generated rules); never touches the project's own rule lines, never pushes or merges.
---

# Switch hand-copied playbook rules to managed rules

A project that copied playbook rules into `.claude/rules` by hand gets no updates and blocks the generators: `buenzli fetch-rules` and `mix buenzli.rules_sync` refuse a file without a GENERATED header at a name they write (`<rel> has no GENERATED header (a hand-written file); <generator> will not overwrite or check it: run the rules-migrate skill if it holds rule ids of the playbook (a new name does not change them), else rename it`). This skill takes the copied lines the playbook carries out of the hand-written files, keeps everything else, and lets the generator write the managed files. The `buenzli` binary of the plugin carries everything it needs; nothing is copied from a clone of the playbook.

`<root>` is the root the setup line named (`--root` of its decline command: the Git root or a stack root such as a Mix root in a subfolder); when the skill was started by a direct request, it is the Git root, or the folder whose `.claude/rules` the user named.

## Never

- Never push.
- Never merge.
- Never work on the main branch: every change is a commit on the branch `buenzli/rules-migrate` in its own worktree.
- Never remove or change a line whose verdict is `own`, `foreign`, `unknown`, `unreadable` or `retired`, or any line outside a rule item (headings, prose, front matter); a `foreign` row that the owner called the same rule counts as `edited` here and in every step; deleting a file that step 2 leaves empty or holding only playbook lines (its `rest` is `playbook`) and dropping one of two blank lines that step 2 puts next to each other are no such changes either.
- Never remove or change anything before the owner's yes on the comparison table.
- Never overwrite a hand-written rule file: the generators refuse it, and a refusal stops the skill.

When a step would need any of these, stop that step, put the case on the owner list and tell the owner.

**Writes below `.claude/`.** Claude Code protects this folder: it asks before a write there, whatever the allow rules say, and refuses it where nobody can answer, as in a headless run ([protected paths](https://code.claude.com/docs/en/permission-modes#protected-paths)). In such a session say this before step 0. When a write is refused, do not look for a way around it: stop, and give the owner what is committed so far and the commands of the remaining steps, to run by hand or in an interactive session.

## 0. Compare, a table, a yes

Run, from the project, without writing anything:

```sh
buenzli rules compare --root <root> --json
```

An exit code other than 0 stops the skill (2 is an error, printed on stderr, with nothing on stdout): tell the user the error and plan nothing.

The JSON has `root`, `repo`, `checkout`, `ref`, `sha`, `stacks`, `rows`, `files` and `generated_ids`. Each row is one rule item of a hand-copied file: `file` (its path under `.claude/rules`, a subfolder included: `playbook/ecto.md`; every path in steps 2 and 4 is under that folder), `no` and `end` (the item is exactly lines `no`..`end` of that file: the rule line and its indented body), `id`, `verdict`, `local` and `playbook` (the item's text, one line each), `playbook_file` and `see`. Each entry of `files` has `file`, `generated_name` (the name is one the generator writes, so the file blocks it until it is out of the way) and the counts `covered`, `edited`, `foreign`, `retired`, `unknown`, `own` and `other_lines` (non-blank lines outside rule items), and `rest`: what the file keeps once every `covered` and `edited` item is removed (`none`: front matter, headings and blank lines only; `playbook`: also lines that are lines of the playbook's rule files, such as its source comment and notes; `own`: anything else, kept rows included). `checkout` is empty, or `BUENZLI_CHECKOUT=<dir>` when a local playbook folder was read instead of `repo`; `generated_ids` lists the rule ids of the files that already carry a GENERATED header (step 4 reads it).

Show the owner the playbook source (`repo`, `ref`, `sha`, and `checkout` when it is set: the table compares against the playbook at that ref, and step 3 pins the project to the same `ref` and `repo`, so the generated files carry exactly the text the owner approves) and one table per file, the rows sorted by verdict:

| Verdict | Meaning | What the skill does |
|---|---|---|
| `covered` | the playbook has this id with the same item | removed: the generated file carries it |
| `edited` | the playbook has this id with other text | show both texts (`local` and `playbook`); the owner picks per id: keep it as an own rule under an id of the project's own prefix (only the id changes: else one id has two texts), keep it as it is, or take the playbook text (removed: the generated file carries the playbook text) |
| `foreign` | the playbook has this id for a rule about something else | kept; it stops the skill (below) |
| `retired` | the playbook retired this id | kept; name its successors from `see`; on the owner list |
| `unknown` | a registered prefix with an id the playbook at that ref does not have, or has only for projects with another `[spec] ui` | kept; on the owner list |
| `own` | the project's own prefix | kept |
| `unreadable` | the file could not be read (`local` holds the reason) | the file is not touched; on the owner list |

**Own ids under the playbook's prefixes.** A `foreign` row says that the project wrote its own `RS-01`, say, before it knew the playbook: the texts of the two rules share too few words to be one rule. Read both texts of each such row, and those of the `edited` rows too: a rule of a few words is always called `edited`, and a translation of the playbook's rule is called `foreign`. For a `retired` row read the text of its successors in `see`: the retired line itself says nothing about the subject. When a pair really is about two different things, stop here and take no playbook text: it would replace a rule by an unrelated one. Tell the owner that the project's ids give way first, on a branch of their own; for Rust the steps are under [Migration](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/rust/README.md#migration). Start this skill again after that. When a `foreign` row looks like the same rule in other words, ask the owner; after a yes it is an `edited` row in every step below, with the same pick. The report does not know that: its `rest` still counts the row as kept, so judge the file again from what is left once such a row is removed.

For every row that would be removed, show the exact local lines `no`..`end` of the file (read them from the file, not from `local`), so an item that runs longer than the owner expects is visible before the yes. Under each table say what happens to the file: deleted (nothing left, or only playbook text: `rest` is `none` or `playbook` and every row goes), kept, or kept and renamed to `project-<name>` (step 2). Say which files outside `.claude/rules` change: `buenzli.toml` (step 3) and the generated files with `glob-table.json` (step 4); in an Elixir project (`<root>` holds `mix.exs`) also the files of the `elixir.package` setup item's fix.

### Preview before the question

Before you ask, show the owner what the switch will produce, from the report and the files as they are:

- **Planned generated files:** the name the generator writes for the `playbook_file` of every `covered` and `edited` row (an `edited` row comes back in the generated file whatever the owner picks, because the generator writes whole playbook files): `playbook_file` paths under `stacks/elixir/` (its `rules/<x>.md` or `modules/<x>.md`) give `<x>.md`; `stacks/<s>/rules/<x>.md` and `stacks/<s>/modules/<x>.md` of another stack give `<s>-<x>.md`; `core/rules/core-<x>.md` keeps `core-<x>.md`. One line per name with the hand-copied files whose rows it carries. Say that the generator also writes the other rule files of each stack in `stacks`, which this list does not name.
- **Collisions:** every planned name that is a file in `.claude/rules` today without a GENERATED header: a `files` entry with `generated_name` `true` that keeps lines (step 2 renames it to `project-<name>`), or a file compare does not list (step 3 asks about it).
- **Rules that load for other files:** for every `covered` and `edited` row, compare the `paths:` of the hand copy with those of the planned file (from the playbook checkout, or an `[overrides]` entry the project has). Name each rule that will load for fewer files than today, with both globs: a rule that loaded on every source file may come back in a review file that loads for specs and plans only. The owner then keeps the line as an own rule, or takes an override (step 3).
- **References to files that go or get a new name:** `git grep -nF '<name>'` for each file that step 2 deletes or renames. List the hits outside `.claude/rules` with the name each would get; the yes covers changing them in commit 3. A hit inside a rule line of the project goes on the owner list.
- **Kept ids that also appear upstream:** every `edited` id kept as it is (it stands beside the playbook text in the generated file), every `retired` id whose successor from `see` a planned file carries (find the successor's playbook file by its id line in the playbook checkout, then its planned name as above); an `unknown` id whose file is kept has no playbook text and stays only the project's own (name it, with no generated file); each with the kept file and the planned generated file, so the owner sees each duplicate before the yes.
- **Delivery for one path:** pick one path that a file which keeps lines and a removed row's file both match by their `paths:`, and say which files. In Codex, write the payload of step 4 for that path to a temp file outside the project and run `buenzli explain codex post_edit < <payload file>`; show its `match:` lines, then say what changes after the switch: a deleted file's line goes, a renamed file's line becomes `project-<name>`, and the planned generated file is added after the project's own files (Codex sends a project's own rule files first). In Claude Code there is no Codex report (its `buenzli` holds no Codex hooks): list the files whose `paths:` match that path, before and after the switch, and say that Claude Code loads all of them.

The preview changes nothing in the project (in Codex it writes only the payload file, a temporary file outside it); steps 3 and 4 check the real files again.

Ask one question for the whole table, with the `edited` picks in it (one pick per `edited` id; an id the owner does not pick is kept as it is). For each `edited` row you recommend to keep, propose the new id: the project's own prefix and its next free number, never a prefix or an id the playbook has (when the project has no prefix of its own, propose one); list the places that cite the old id (`git grep -nwF '<id>'`) and say which mean the project's rule. Recommend keeping a line that is stricter than the playbook's, or that names a test, a check or a file of the project: the playbook text would lose that. Wait for a yes. Continue only after it.

On a no: write nothing; run the decline command the setup check printed for `core.hand_copy`, exactly as printed (when no setup line was printed: `buenzli setup decline core.hand_copy --root <root>`), and tell the owner `buenzli setup reset core.hand_copy --root <root>` asks again (typed in a terminal, add `--data-dir <plugin data folder>`; without it the command says that the plugin's record stays). That ends the skill.

## 1. Branch

If the branch `buenzli/rules-migrate` or its worktree already exists, stop and ask the owner: continue on it, or drop it first. Never reuse or delete it unasked.

Find the main branch `<main>` (`git symbolic-ref --short refs/remotes/origin/HEAD` prints `origin/<main>`; a project with no remote, or no `origin/HEAD`, is normal: then the command fails and you ask the owner for the base branch). Then run `git fetch origin` (a project without a remote skips it and branches from the local main branch) and compare the local `<main>` with `origin/<main>` (`git rev-list --left-right --count <main>...origin/<main>`): when the local branch has no commits the remote lacks, the base is `origin/<main>`; when it has, tell the owner and branch from the tip the owner chooses. Never pull, push or reset the main branch yourself. Create the branch in its own worktree from that base, outside the current checkout's working tree:

```sh
git worktree add <folder outside the checkout> -b buenzli/rules-migrate <base>
```

Work only in that worktree from here on; `<root>` in steps 2 to 4 is the same folder inside it (the same path relative to the Git root). Refuse to continue when the current branch there is the main branch. Run `buenzli rules compare --root <root> --json` once more there: when its rows (`file`, `no`, `end`, `id`, `verdict`, `local`) differ from the table the owner said yes to, stop and show the owner the difference; ask again before step 2.

## 2. Own rules out of the way (commit 1)

Remove exactly lines `no`..`end` of each approved row, and only those: the `covered` rows, and the `edited` rows where the owner took the playbook text. Within a file, edit bottom-up (the highest `no` first), so the line numbers of the rows still to do stay valid. Never touch a `retired`, `unknown`, `own` or `unreadable` row, a `foreign` row the owner did not call the same rule, an `edited` row the owner kept, or any line outside a rule item, with one exception: where the owner said yes to a new id for an `edited` row, change the id at the start of that row, and nothing else in it, and the citations the owner confirmed; leave the blank lines around a removed item as they are unless two blank lines end up next to each other (then drop one).

Do every removal of a file first, then decide from what is left whether the file is deleted, renamed or kept. Per file, from what is left in it:

- Its `rest` is `none` or `playbook` (or would be without the removed `foreign` rows) and every one of its rows was removed: delete it (`git rm`); the playbook lines left in it (the playbook's source comment and notes) are text the generated file carries.
- Nothing left but Markdown headings, blank lines and front matter (front matter alone counts as empty, and so does a file with only headings): delete it (`git rm`).
- Lines left and `generated_name` is `true`: rename it with `git mv` to `project-<name>` in the same folder (`testing.md` becomes `project-testing.md`, a stack-prefixed `android-testing.md` becomes `project-android-testing.md`), keeping its front matter (its `paths:` globs) unchanged, so the generator can write that name. If `project-<name>` already exists in that folder, stop and ask the owner; never `git mv -f` over it.
- Lines left and `generated_name` is `false`: keep it under its name.

Check the diff before the commit: `git diff --cached` shows only the removed items and the new ids the owner approved, deletions and renames, nothing else. One commit: `rules-migrate: commit 1, hand-copied playbook rules out of the way`.

## 3. Config (commit 2)

Write the project's `buenzli.toml`:

```sh
buenzli fetch-rules --init --root <root>
```

adding one `--stack <name>` per stack of the report's `stacks` other than core and Elixir (a `buenzli.toml` that exists already is kept as it is, except for the module and file entries below; when none is needed, this step has nothing to commit). Then set `ref` in the new `buenzli.toml` to the `ref` of the compare report the owner approved, and `repo` to its `repo` when compare read another repository than the one `--init` wrote, wherever they differ (`--init` writes the binary's own version as the ref), keeping every other line; this goes into the same commit 2. The report's `checkout` is a folder on this machine: never write `checkout`, or any other local path, into `buenzli.toml` (when `repo` itself is a local path, keep the `repo` line `--init` wrote and tell the owner).

The generators must write back every item step 2 removed, so every removed row's `playbook_file` (the `covered` rows and the `edited` rows where the owner took the playbook text) must be a file the new config generates; set the config for each, keeping every other line: `stacks/<s>/modules/<x>.md` needs `<x>` in `[modules] <s>` (modules are opt-in: `--init` lists none), written as

```toml
[modules]
<s> = ["<x>"]
```

and the generated name is `<s>-<x>.md` (in an Elixir project `<x>.md`); `stacks/<s>/rules/<x>.md` needs `<s>` in `stacks`; `core/rules/core-<x>.md` needs `core` left true, and in a project with `stacks = []` the generator writes only the core files that have a glob in the core-only row of the playbook's [core/rules/README.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/README.md) table "Globs per stack", so a removed core row outside it is reported by step 4. For a stack other than Elixir the globs of the hand copy are not taken over: where the owner wants them kept, write `[overrides."<s>-<x>.md"]` with `paths = [...]`, which replaces the playbook's globs of that file. In an Elixir project, follow the fixes of the setup items `elixir.package` (the Mix dependency, as the setup check or the adopt skill gives it) and `elixir.config` instead, skipping one the project already has; when the dependency's tag is not the report's `ref`, tell the owner before commit 2 (the generated text would differ from the approved table). There, each removed row's `playbook_file` under `stacks/elixir/` needs an `[[elixir.files]]` entry whose `sources` name it (the form of the adopt skill and of `buenzli.toml.example`); the entry's `paths` are the globs of the hand copy's front matter when it had one (the project's own choice), else those of `buenzli.toml.example`. A config that lists `[[elixir.files]]` entries but none named `review.md` also gets that entry when the dependency is at v0.7.0 or newer (its `sources` and `paths` as in `buenzli.toml.example`; the setup item `elixir.review_file` offers the same; an older checkout has no `review.md`, and `mix buenzli.rules_sync` refuses a missing source), because the generator writes only the files the config names; every existing entry stays as it is. Commit 2 holds the dependency line in `mix.exs` and `mix.lock` (run `mix deps.get`), never the Credo config or the baseline of the adopt skill: those follow after the merge, as the setup items offer them. Tell the owner the modules and files this adds before commit 2. Before commit 2, list every name the new config generates and check `.claude/rules` for a file without a GENERATED header at that name (an own file, which compare does not list): show the owner each such file and ask whether to `git mv` it to `project-<name>` (and update the project's references to it), drop that entry from the config, or give the entry another `name`; never change the file unasked. One commit: `rules-migrate: commit 2, buenzli.toml`.

## 4. Generate (commit 3)

```sh
buenzli fetch-rules --root <root>
```

In an Elixir project instead the fix of the setup item `elixir.rules`, after the dependency is fetched:

```sh
mix deps.get
mix buenzli.rules_sync
```

A refusal that a file `has no GENERATED header (a hand-written file)` means step 2 missed that file (a hand copy the compare did not list, for example a file with no playbook rule line at a generated name): stop, show the owner the file and the refusal, and ask; never rename or delete it unasked. Any other non-zero exit stops the skill too.

Then run `buenzli rules compare --root <root> --json` once more: every id removed in step 2 must be in its `generated_ids`. If one is not, stop and do not commit: show the owner each missing id with its `playbook_file` (the generator does not write that file with this config, for example a module not listed or a core file the core-only row leaves out) and ask how to go on; the removed text is still in commit 1, so the owner can drop the branch. If that compare exits non-zero (2 is an error, printed on stderr), stop and do not commit: show the owner the error; commits 1 and 2 stay on the branch, so the owner can drop it.

Check that every `own`, `unknown`, `retired` and `unreadable` line and every `edited` or `foreign` item the owner kept is still in a file under `.claude/rules` (read the files of commit 1; only an id the owner approved changed). Then change the references the owner said yes to. One commit with the generated files, `glob-table.json` and these references: `rules-migrate: commit 3, generated rules`.

When a file was kept in step 2 with `paths:` in its front matter and this session runs in Codex, check Codex delivery after commit 3 (in Claude Code skip this: Claude Code loads both files itself by their `paths:`, and its plugin's `buenzli` holds no Codex hooks): pick a path that the kept file and a generated file both match, write the payload `{"cwd": "<root>", "session_id": "rules-migrate-check", "tool_name": "apply_patch", "tool_input": {"command": "*** Begin Patch\n*** Update File: <path>\n@@\n*** End Patch"}}` (`<path>` relative to `<root>`) to a temp file and run `buenzli explain codex post_edit < <payload file>`. Its report must hold a `match: <name>` line for both files, the kept file's first; it only reads, so it changes nothing. If one is missing or the generated file comes first, show the owner the report and ask before the hand-over.

## 5. Hand-over

Run the decline command the setup check printed for `core.hand_copy`, exactly as printed (when no setup line was printed: `buenzli setup decline core.hand_copy --root <root>`, with `<root>` the path in the current checkout, not the worktree), so this machine is not asked again before the merge: the files kept in step 2 still hold playbook ids.

Tell the owner: the branch `buenzli/rules-migrate` and its worktree, one line per commit (the three above), the owner list (each `retired` id with its successors from `see`, each `unknown` id, each `unreadable` file, each `edited` id kept, with its new id where it got one), and every kept id that also appears in the generated files (an `edited` item kept under its old id, a kept `retired` or `unknown` line whose id the generated file carries too, a kept `retired` id whose successor from `see` the generated files carry), so the owner sees each duplicate and its two files, and that the docs and spec format offers follow at the next session start once the branch is merged (they need the `buenzli.toml` of commit 2). The owner merges, or drops the branch to undo everything; this skill never merges and never pushes. To be asked again, run `buenzli setup reset core.hand_copy --root <root>` (typed in a terminal, add `--data-dir <plugin data folder>`; without it the command says that the plugin's record stays).

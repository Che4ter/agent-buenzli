---
status: accepted
date: 2026-12-31
decision-makers: owner
category: architecture
accepted-risk: false
---

# The binary builds every rule file, and an Elixir project lists only what differs

## Context and Problem Statement

Two programs write `.claude/rules/`. `buenzli fetch-rules` (Go) writes the core rules and the files of every stack but one. The Elixir files come from `mix buenzli.rules_sync`, about 1,100 lines of Elixir code in the Mix package, which then starts `fetch-rules` for the rest. [ADR-0001](0001-one-rule-config.md) gave both one config and put off the merge. Should Elixir keep a generator of its own?

What it costs today:

* **Two of everything.** Both read and write the header, refuse a hand-written file, a link or an unknown header version, compare for `--check`, delete stale files, replace files atomically and keep the other's rows of `glob-table.json`. The config is checked by the binary and then again by the package. A repair such as "refuse a hand-written file" was made twice.
* **A list the user has to keep.** For the other stacks, `stacks = ["go"]` brings every rule file with its globs, new ones included. An Elixir project names each file and copies its globs, 173 lines in the example config. The release notes of 0.7 and 0.8 therefore asked every Elixir project to edit `buenzli.toml` by hand, and the setup item `elixir.review_file` exists only to notice one missing entry.
* **Differences nobody sees.** In one project 9 of 20 entries have other globs than the playbook. Five of them leave out files of the project that the playbook's globs reach, the largest one 213 files. The config does not say whether that was meant.

## Decision Drivers

* One way: one generator, and one form of the config for every project, umbrellas included.
* A new rule file or glob reaches an Elixir project with the version, as it does everywhere else.
* No project has to rewrite its config by hand, and moving to the new form loses no choice it made.
* `mix buenzli.rules_sync` stays the one command of an Elixir project, and `mix.lock` the one pin for its rules and its checks.
* What only Mix or Elixir can know stays in the package: where a dependency lies, its locked version, the edits file, which is Elixir code.

## Considered Options

* The binary builds every file, and every Elixir project lists only what differs
* The same, with the list of today supported beside it
* The same, with `otp_app` as a list of names, with `apps/*/` before each glob
* The binary builds every file, the config stays as it is
* Elixir projects pin `repo` and `ref` and run `buenzli fetch-rules` like the others
* Keep both generators and the comparison test

## Decision Outcome

Chosen option: "the binary builds every file, and every Elixir project lists only what differs", because one generator alone helps only us, and two forms of the config would replace one double way by another.

### Who does what

| Part | What it does | What it does not do |
|---|---|---|
| `mix buenzli.rules_sync` | finds the verified binary; asks it what the config needs; collects what only Mix knows (the name of the app, in an umbrella each app with its folder, folder and locked version of each dependency the config names, the evaluated edits, the files behind `:oban_workers`); hands it over as one versioned JSON file; prints the answer and passes on the exit status | render, compare, write or delete a file, check the config |
| `buenzli fetch-rules` | plans all files of the project, refuses before the first write, then writes, compares and deletes | run Elixir code or look for dependencies itself |

* The request names packages, versions, folders and lists of files, nothing of Elixir. The words for it live in the package.
* Command, `--check`, exit codes, `BUENZLI_BIN`, the file names and the header with its token `mix buenzli.rules_sync` stay. `buenzli fetch-rules` started by hand in an Elixir project still points to the Mix task.

### The config

```toml
stacks = ["elixir"]

[modules]
elixir = ["oban", "i18n"]

[overrides."liveview.md"]
upstream = ["phoenix:liveview"]        # the package's own text, before ours

[overrides."unsafe-apis.md"]
add_paths = ["lib_dev/**"]             # beside the playbook's globs; `paths` replaces them
```

* An Elixir project gets every rule file with the globs of the playbook and the modules it names. The name of the app comes from Mix; `otp_app` is needed only where the folder below `lib/` has another name. An umbrella refuses the key, the conversion removes it, and an app there with another folder name uses `paths`.
* `[overrides]` takes `paths` and `skip` as for every stack, and new `add_paths` (every stack), `upstream` and `house` (Elixir). An overlay in `rules/house/` with the name of a rule file is found by its name, as today. The edits file stays.
* A name the playbook does not have makes an extra file. It needs `upstream` and `paths`.
* **What wins.** `skip` before everything. `paths` and `add_paths` for one file are refused. `add_paths` is added after `[code]`. `:oban_workers` may stand in both. What the user writes is taken as it stands; only the playbook's globs are fitted to the project.
* **Umbrella.** The playbook's globs that start with `lib/`, `test/`, `priv/` or `assets/` are written per app, with the folder Mix names; all others stay at the root. So `lib/my_app/**` becomes `apps/shop/lib/shop/**`, `lib/my_app_web/**` becomes `apps/shop_web/lib/shop_web/**`. An app that ends in `_web` gets the web globs, every other app the domain globs, and the web globs too where it has such a folder. This is what the adopt skill asks an umbrella to write by hand today. The same holds for the core rules, so their five overrides go. A new app shows as drift until the next run.
* `buenzli fetch-rules --init` writes this form, in an umbrella too. Where the project already pins a version that does not read it, it writes nothing and says to move the pin first.

### Moving an existing project

* `mix buenzli.rules_sync --convert` rewrites a config with `[[elixir.files]]`. Modules, upstream texts and overlays go to their new place. Globs that are not the playbook's become `add_paths` or `paths`, and a rule file the project left out becomes `skip = true`. It prints each difference it kept, so that someone can look whether it was meant.
* **What counts as a choice.** The conversion compares with the last list, that of 0.14.0, and the globs of earlier versions, shipped as fixed data. A glob list is the playbook's when one of these versions had it, or when both reach the same files of the project and at least one; the report names each list replaced for the second reason. A rule file counts as left out only if the version the project comes from had it. A newer one comes in and is named, and so does any where that version is unknown.
* **It checks itself.** It works out both forms with the same playbook and compares for each file the sources, the overlay and the globs. A difference it cannot name stops it, and nothing is changed.
* An own file name becomes the playbook's, and two playbook files in one output become two files. The report says so.
* `buenzli refresh` runs it on its branch before it writes the rules. The project sees the new config and the rules in one diff and merges both or neither. The steps it prints for a move by hand name `--convert` too.
* A project that raises its version by hand is told by `mix buenzli.rules_sync`: exit 2, nothing written, one line that names `--convert`.
* The plugin still recognises the old form, or it would go silent for the very projects that have to move: which stacks a project lists, which overlays it has, and that a refresh can be offered, planned and carried out. This reading and the conversion live in one package and stay as long as `buenzli refresh` accepts such a pin, whatever the supported range ([ADR-0009](0009-supported-version-range.md)) is by then.

### Consequences

* Good, because a repair of the generator is made once, and one plan holds all files of a project.
* Good, because a new rule file or glob needs no entry by hand, and an own choice stands in the config as a difference.
* Good, because an umbrella needs no globs by hand. Following the example config with only the app's name replaced leaves every glob below `lib/`, `test/` and `priv/` without a match there.
* Bad, because this breaks every `buenzli.toml` of an Elixir project. The conversion is code of ours that has to be right the first time.
* Bad, because comments inside the old list are lost in the conversion; it prints them.
* Bad, because a plugin older than this release cannot read the new form. Its hooks still deliver the rules, but its setup check says that the pin is too new, and for a second stack it would ask to put the old list back. The release notes say to update the plugin first.
* Bad, because a config that lists Elixir without any `[[elixir.files]]` gets the Elixir files, where it got only the core rules until now. The refresh names them.
* Bad, because the Elixir tests of the generator have to be carried over to Go case by case.

### Confirmation

* Before the old generator is removed, both run on the same checkout of the playbook: the old one with the old config, the new one with the converted config. The files are equal byte for byte, but for the order of globs, and each further difference is listed in the test by name. Projects: the example config, upstream texts with edits and overlays, a second stack, `core = false`, an umbrella set up by the adopt skill, a config of a real project.
* An umbrella made by `phx.new --umbrella` and set up as documented: each rule file reaches the files it is for.
* A rule file added to the playbook in the test arrives without a change of the config.
* `stacks/elixir/test/refresh_test.sh` moves a project with the old form.
* Each case of today's Elixir tests has a test on the new side or a line that says why it went. The comparison test of ADR-0001 goes, since there is nothing left to compare.

Two bars. **One way:** outside the package of the conversion no code, skill or text for users knows `[[elixir.files]]`; a test looks for it. **Less code:** without comments, docs, blank lines and tests, the Elixir generator (1,113 lines), `core/go/fetchrules/` (2,370), `core/go/projconfig/` (928) and the Elixir part of `--init` (168) are 4,579 today. Together with every new package they have at least 150 fewer afterwards, the conversion counted, and the Elixir generator at most 400. If a bar is missed or a file differs without a name, the work stops and goes back to the owner.

**The second bar was missed (2026-12-31).** With step 4 done, about 5,000 lines were expected against at most 4,429, about 810 of them the conversion and about 4,200 the rest. The work stopped, and the owner decided that the conversion does not count: it is there for the move and goes once `buenzli refresh` no longer accepts a pin with the old form. The bar of 4,429 holds for everything else.

## Pros and Cons of the Options

### The list of today supported beside the short form

* Good, because no project has to change.
* Bad, because the generator, the setup check, the skills and the docs would know two forms for good, and an umbrella only the longer one.

### The binary builds every file, the config stays as it is

* Good, because no user sees a change.
* Bad, because the list stays, and with it the only part of the problem that users feel.

### Elixir projects run `buenzli fetch-rules` like the others

* Good, because the Mix task would go as well.
* Bad, because the version would stand in `buenzli.toml` and in `mix.lock`, and rules and checks could come from different versions.
* Bad, because the texts of other packages lie where Mix puts them, and the edits file needs Elixir to be read.
* Bad, because every Elixir project would have to change its config, its CI and its habit.

### Keep both generators and the comparison test

* Good, because it costs nothing now.
* Bad, because the comparison test holds the rendered text of one file. The refusals, the comparison and the deletion of stale files are held by separate tests on each side.

### The same, with `otp_app` as a list of names, with `apps/*/` before each glob

* Good, because the binary could do it without Mix.
* Bad, because the user keeps a list by hand again, and `apps_path` can name another folder.

## More Information

[ADR-0001](0001-one-rule-config.md) is partly superseded (two generators): one config at the project's root stays. [ADR-0008](0008-gates-run-the-project-pinned-binary.md) stays: the gate still runs the binary the project pins.
Contracts of the root `CLAUDE.md` it touches: "Generated rules" (who writes, not what is written). The form of `buenzli.toml` for Elixir changes and needs an entry in the CHANGELOG with the way over. "Rule output names" stays, the Elixir files keep their names without a prefix.
Revisit if: a second stack needs texts from its own package manager; then the request of the Mix task is the place to start from.
Answers: whether Elixir keeps a delivery of its own (two independent architecture reviews of the project's own code, 2026-12-30, both named it).

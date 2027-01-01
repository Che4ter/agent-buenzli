# Go hooks

The hooks are [vet_changed](#vet_changed) and [staticcheck_commit](#staticcheck_commit). The packages beside them come first.

## `gonotice/`: modules that cannot be loaded

`gonotice/` words what the Go hooks tell about what they did not check (the line itself is `core/go/notchecked`). It recognises a Go tool run that checked nothing because the module's dependencies cannot be loaded (the hooks never download), in three causes, each with its own fix:

- **`modules_missing`**, not in the module cache. Text: `module lookup disabled by GOPROXY=off`, or a `go: downloading` line alone or next to it, never next to a compile error, since the go command prints it for cached modules too. Fix: `go mod download`.
- **`go_sum_missing`.** Text: `missing go.sum entry`, `go: updates to go.mod needed`. Fix: `go mod tidy`.
- **`package_not_provided`.** Text: `cannot find module providing package`, `no required module provides package`, `go: inconsistent vendoring`. Fix: `go get` the import path, `go mod vendor` where the module vendors.

How a run is classified:

- The most specific text wins: with `-mod=mod` one line holds both "cannot find module providing package" and "module lookup disabled by GOPROXY=off".
- A line naming a package of the module itself is a wrong import path or a package not written yet, so it is a compile error and no cause.
- No other load or compile error is classified.
- A symlinked module is named by its resolved path, so both hooks share one key.

How it is told:

- Both hooks log the cause and tell it, as one advisory line naming the module (relative to the project root) and the fix, once per agent of a session per module and cause. The two hooks share the key, so a module told by one is not told again by the other.
- Like the reasons under "Not checked" below it is told, not only logged: dependencies change mid-session (a `git pull` that raised one), which the session-start setup check cannot see, and the agent cannot tell it from its edits.

## `golayout/`: where the Go code lies

`golayout/` walks a Go project and suggests the `[code]` globs for the package folders the default code globs (`/*.go`, `internal/`, `cmd/`, `pkg/`) do not reach.

- **Two users:** `buenzli fetch-rules --init --stack go` writes the suggestion into `buenzli.toml`, and the session-start setup check warns about uncovered folders. Both only read.
- **Bounds:** the walk is bounded, reads at most the first 4 KiB of each `.go` file, and never runs `go list` or touches the network.
- **Skipped folders:** hidden, `_`, `testdata`, `vendor` and `node_modules` folders, what Git ignores, and folders that are a project of their own (a repository or worktree, a folder with its own `buenzli.toml`).
- **Unclear folders** (names like `examples`, `tools`, `scripts`; folders holding only `package main`) are listed for the user to decide, never turned into globs. A folder holding `go.mod` (a module root) is never unclear.
- **Also in the package:** `ModuleRoots` (the folders of the `go.mod` files Git tracks, at most 50, 2 s) and the setup detectors `go.code_globs`, `go.staticcheck_conf` and `go.gopls_lsp`.
- `staticcheckcommit/` holds `go.staticcheck_tool`, which reuses the hook's tool lookup and its too-old classification.

## `gotool/`: the tool children

`gotool/` is what the Go hooks add to `core/go/toolrun` for their tool children:

- the process group;
- one cap for both streams and the test for a module toolchain that is not installed;
- the environment that downloads nothing;
- the reading of the paths and lines a tool prints.

## `gowork/`: modules outside the workspace

`gowork/` answers one question for both hooks: does the `go.work` in effect list the module? The go command loads no package of a module that it does not list ("is contained in a module that is not one of the workspace modules listed in go.work"), so such a module was never checked.

- **Lookup:** `Excludes` runs `go env GOWORK` in the module (5 s at most, inside the hook's deadline, once per module and run) and reads the `use` lines of that file (https://go.dev/ref/mod#go-work-file).
- **Not listed:** the hook runs its tools with `GOWORK=off`.
- **Listed, no `go.work`, or the user set `GOWORK=off`:** the environment stays, so a module still finds its siblings.
- **Paths** are compared as the go command does: a `use` of a symbolic link to the module, or of an absolute path that is not clean (`/w/a/../b`, `/w/b/`), does not list the module.
- **No answer** (no `go`, a `go.work` with a syntax error, the time limit): the environment stays and `$BUENZLI_GO_LOG` gets one line with `step: go.work`.

## What the hooks did not check

**Not checked.** Both hooks run on [the shared check run](../../../core/hooks/README.md#the-shared-check-run). What a hook leaves unchecked for a reason nothing else reports is told: one line `Not checked by <tool> (<reason>): <package folders or files>`, relative to the working folder, once per agent of a session, after the findings.

- **A reason of the module or the machine** (no `go`, a git that fails) is told once per module.
- **One of the folder or file itself** (a package that does not load or that another stops, an analyzer that fails, a file this host does not build) is told for each folder or file.
- **What ran out of time** is told at every run.
- `gonotice/` holds the causes, one per hook and reason, so one hook's line does not silence the other's.
- `vet_changed` names the part that did not check: `gofmt`, `go vet`, or both.

One decision per reason:

| Reason | `vet_changed` | `staticcheck_commit` |
|---|---|---|
| output over the cap (none of it is read: part of it does not tell what was checked) | told | told |
| out of time | told on every run, with the files; a file from the queue goes back there instead, unless its package had at least half the time | told on every run, with the package folders |
| out of time while git lists the changed files | | told on every run, with the commit's root |
| git fails to list the changed files (`git failed`) | | told, with the commit's root |
| git cannot compare a changed file with `HEAD` (`git failed`; `git diff HEAD` in the project says why, and so does the log) | told, with the file | told, with the file |
| no `go` | told | told |
| module's toolchain not installed (neither on `PATH` nor in the module cache; the hooks download none) | told | told |
| no staticcheck (`no_tool`) | | log only: the setup item `go.staticcheck_tool` reports it |
| too old staticcheck (`too_old`) on `PATH` | | log only: the same item probes it |
| too old `go tool staticcheck` | | told: the item never runs it |
| failed run (`the go command failed`, `it failed`) | told (`go env`, `go list` or `go vet` that fails for another reason than code that does not load or parse) | told |
| package does not load or parse | log only: the agent sees it from its own edits | |
| a package it imports, directly or not, does not build (`a package it imports does not build`) | told, with the folder of the edited file | as the rows below |
| an analyzer of `go vet` ends with an error (`an analyzer failed`) | told, with the folder and the analyzers; the others ran | |
| no `gofmt` in the `bin` folder of the module's `GOROOT` (`not in this Go's GOROOT/bin, install it there`), a `gofmt` that fails (`it failed`) | told, with the file; `go vet` still runs | |
| a file that cannot be read or is larger than 16 MiB | told, with the file | |
| this host's build leaves a changed file out (`not in this host's build`): a build constraint, an import of `"C"` with cgo off, a name that starts with `_` or `.`; `go list -e -find` tells, with the tags and settings in effect | told, with the file; `gofmt` still runs on it | told, with the file, unless its folder is named |
| no package known to be loaded (`a package does not load`; `perhaps not loaded: a package does not load` when the errors do not name every folder) | | told |
| some packages loaded, one asked for does not (`does not load, nor do packages that import it`) | | told, with that folder |
| build constraints exclude every Go file of a folder asked for (`build constraints exclude it; packages that import it are not checked either`) | | told, with that folder |
| an error names a package not asked for, or none (`perhaps stopped by a package that does not load`) | | told, with the folders without a finding |
| `staticcheck.conf` cannot be read (`staticcheck.conf cannot be read`) | | told, with the folders below it |
| the same, for the other folders (`perhaps stopped by a staticcheck.conf that cannot be read`) | | told, with the folders without a finding |
| a test file or test variant does not compile | | log only: the package is checked without it |
| a file that does not parse | log only: the agent is mid-edit | |
| lock cannot be used (`lock unusable`) | told | |
| queue cannot be written behind a busy lock (`queue not writable`) | told | |
| busy lock, files queued (`another check of this project was running; …`) | told once: the run that holds the lock checks them and tells its own agent | |

## vet_changed

`vetchanged/` is the hook `go.vet_changed`. After an edit or a shell command that changed `.go` files it runs `gofmt -d` and `go vet` in the nearest `go.mod` above each file and reports, as advisory context, only the findings on the lines changed since HEAD, each once per agent of a session (at most 12).

- **Registration:** in `stack.toml` on `post_edit` and `post_shell`, with the `pre_shell` snapshot a shell hook needs; suffix `.go`, timeout 45 s.
- **Module:** a `go.work` does not count; a module that it does not list is checked outside the workspace, see `gowork/` above.
- **Never:** the hook never blocks and never downloads (children run with `GOPROXY=off`).
- **Dependencies:** a package `go list` or `go vet` cannot load because of the module's dependencies is the exception: logged with its cause and told once (see `gonotice/` above); `buenzli explain` says so without probing.
- **Log:** each step has a line in the log.

Which files:

- `gofmt` runs on every one of these files; `go vet` covers only the files this host builds, so a build constraint of another platform, an unset tag or cgo that is off stops vet, not gofmt.
- Files under `testdata/` (seen from the Git root, so a module of its own below it too) or under the `vendor/` of their module and generated files get neither, and a finding of `go vet` in a generated file of the package is dropped.
- Behind a `//line` that names a file that is not there, every finding counts as new: the hook cannot tell, and an old one told once does less harm than a new one lost.

How the tools are read:

- `gofmt` gets the file on standard input with `\n` line breaks, so a checkout with `\r\n` is not unformatted for that, and the message names the changed lines that it would change, not the whole file.
- Code that does not load or parse is told apart from a failed step by what the go command printed: a diagnostic's position in a `.go`, `go.mod` or `go.work` file (`file:line:`), or one of its load messages without a position.

Deadline and lock:

- At the deadline (option `budget_ms`, default 30000) its `go` children are killed with their process group on Unix, the tree on Windows. Without a job object only the started process is killed, and the line `job_object_unavailable` goes to `$BUENZLI_CREDO_LOG`, not `$BUENZLI_GO_LOG`.
- One run at a time per module: the lock and the queue of files edited meanwhile live in the plugin data folder, never in the project, and are the same for an agent that reaches the module through a symbolic link.

### Detection

- `go.module_root` walks up from the working folder (or, for an edit, from the edited file) to the Git root for a `go.mod` or `go.work`.
- A project whose Git root `buenzli.toml` lists `go` counts as a Go project even when the modules are nested, so a shell command run at the Git root still reaches a module below it.
- Without that file, shell events at the Git root are silent (no `git ls-files` per shell call); edits are always found through their own file.

### Repeats

- **Key:** a finding is told once per agent of a session, keyed by file, line and message. The main agent and each subagent have their own set (Claude Code's tool events of a subagent carry its `agent_id`; Codex has one agent per session), since none sees the hook messages of another.
- **What counts as told:** only the findings a message names. A finding cut by the harness budget (Claude Code 10,000 characters per event, Codex the event's `context_limit`) or counted past the 12 is told by a later run.
- **A subagent's set** is not cleared by `/clear` or a compaction (the session-start event carries no agent id); it ages out with the seven-day prune.
- **The gofmt finding** is one key per file, so a file that is unformatted, then formatted, then unformatted again in one session is told only the first time; the reset after `/clear` or a compaction tells it again.
- **`staticcheck_commit`** does not stay silent about what it told before: when such findings are still on the changed lines of a commit, it adds one line with their number, if there is room.

### Queue

- A run that holds the module lock drains the files queued meanwhile and checks them too, until the queue is empty or the deadline is within 5 s of ending.
- What a later round finds in a file or package replaces what an earlier one found there, so a finding that was repaired meanwhile is not told.
- Files of the queue that the run did not come to, for want of time or of a working `go`, go back into it.

### Env of vet_changed

`BUENZLI_GO_LOG` appends the outcome, tool, file, timing and finding count of each step as JSON lines.

## staticcheck_commit

`staticcheckcommit/` is the hook `go.staticcheck_commit` (registered in `stack.toml` on `pre_shell`, timeout 45 s). It runs before a shell command that runs `git commit`. It never blocks the commit; the project's Git hooks and CI do that.

- **Which files:** it lists the `.go` files changed against HEAD from the Git root of the commit's folder: staged, unstaged and untracked-not-ignored, none below `testdata/` or `vendor/`. That is a superset of what the commit takes (no `-a`, pathspec or earlier `git add` is modelled; the hook is advisory).
- **The run:** it groups the files by the nearest `go.mod` and runs staticcheck once per module on the package folders holding them (`staticcheck -f json ./pkg …` in the module root, `GOPROXY=off`). A package whose only change is a deleted file is checked too.
- **The report:** as advisory context, only the findings on the lines changed since HEAD, each once per agent of a session (at most 12, as `vet_changed` repeats), with the check's code.
- **No commit yet:** every tracked `.go` file counts only in a repository without a commit yet. Any other failure of that `git diff` (a required filter that is not installed, an unreadable file) is logged as `error` and told as `Not checked by staticcheck (git failed)` with the commit's root.

### Finding the commit

The commit is found by `core/go/gitcmd`:

- **Seen:** `git` with the subcommand `commit` across `&&`, `||`, `;`, `|`, `&` and newlines, `git -C <dir>` and a literal `cd <dir>` before it honoured; see "Folder of the commit" below.
- **Not looked into:** `sh -c`, `( … )`, `$(…)`, backticks, heredoc bodies, aliases and wrappers such as `env`.

**Folder of the commit.** `cd <dir>` with a literal folder holds for the commands after it across `&&`, `;` and newlines, and `git -C <dir>` is taken relative to it (`cd app && git -C sub commit` is `app/sub`). Where the folder or the repository is not known, the commit is not checked, so that no finding comes from another repository.

Only this commit:

- `git --git-dir` or `--work-tree`;
- `GIT_DIR=x git commit` or `GIT_WORK_TREE=x git commit`;
- `git -C` with a variable, substitution or glob.

This and every later commit of the command:

- after a `cd` with a variable, substitution, glob, `~`, `-` or no folder;
- after a `cd` in a pipe, after `!`, `until` or `||`, or in a list that goes on with `||` or ends with `&`;
- after the branch, loop or `{ … }` that held a `cd`;
- after `pushd`, `popd`, `command cd` or `builtin cd`;
- after `export` or an assignment of `GIT_DIR` or `GIT_WORK_TREE`;
- after a `case` or a function definition;
- after a `( … )` or `$(…)` that holds an unquoted word `case`, and after a `)` without its `(`.

Not seen, so the folder can be wrong:

- a `cd` made by `eval`, a sourced file, a command name from a variable or substitution, an alias or a function defined elsewhere, and `CDPATH`.
- A `cd` is taken to run and to succeed: in `make && cd x; git commit` the folder is `x`, also when `make` fails and the commit runs in the working folder.

### Tool

In this order:

1. `go tool staticcheck` when the module's `go.mod` has a `tool honnef.co/go/tools/cmd/staticcheck` line (and `go` is on `PATH`);
2. else `staticcheck` on `PATH`;
3. else the hook is silent and logs `no_tool`.

Never `go run …@version`.

- **`go tool staticcheck`** builds and runs the tool that the module names, also a folder of the repository that a `replace` puts in its place, as a test of the repository would. It is trusted without a test run.
- **A tool module missing from the module cache** makes the run fail with no output, with `GOPROXY=off`. The hook recognises that as `modules_missing` (logged and told once, see `gonotice/` above), and `go mod download` in the module fixes it. A missing `go.sum` entry or `require` line of the tool is told as its own cause.
- **A staticcheck built with an older Go** than the installed toolchain fails reading the standard library's export data ("export data", "unsupported version", on stderr or in its `compile` entries). The hook treats it as absent and logs `too_old` (told for `go tool staticcheck`, see "Not checked").
- **`buenzli explain`** does not probe the tool: it says so and names the setup item `go.staticcheck_tool`, which runs the probe.
- **Logged and told** (see "Not checked"): a run that fails, a module whose toolchain is not installed, a run without a `go` command and output over the cap.
- **Workspace:** a module that `go.work` does not list is checked outside the workspace (see `gowork/` above).

### Packages that do not compile

Packages that do not compile (staticcheck's `compile` entries) add no finding; the log counts them as `not_compiling`. staticcheck prints such an entry for the package that fails and none for the packages that import it. So the log names the outcome like this:

| Entries of a run | Outcome |
|---|---|
| no findings, and the entries name every package it was asked for | `skipped` with `no package loaded` |
| no findings, and an entry names another package, such as a shared dependency, or none | `skipped` with `perhaps no package loaded` |
| otherwise | `checked` |

- An entry for a test file or a test variant does not count: the package itself is checked without its tests.
- In the second case the output does not say which packages that stopped.
- The two `skipped` cases are also told, with the package folders of the module: the first as `a package does not load`, the second as `perhaps not loaded: a package does not load`.
- With `checked`, a package that imports one of those counted as `not_compiling` was then not checked either. The record has `importers_unchecked: true` when some of the packages asked for failed and not all.

What the message then names:

- each failed folder as `does not load, nor do packages that import it`, also when its test variants have findings;
- when an entry names another package or none, the other folders without a finding outside test files as `perhaps stopped by a package that does not load`.

Both have their own cause, so neither silences a later `a package does not load`.

Two entries have their own treatment:

- A folder whose Go files build constraints all exclude (the entry `build constraints exclude all Go files in <folder>`) is told in words of its own.
- A run whose every entry is a `compile` entry and one of them names dependencies that cannot be loaded is logged with that cause (not `checked`) and told once (see `gonotice/` above). A run with real findings besides stays `checked`. `buenzli explain` says so without probing.

### A `staticcheck.conf` that cannot be read

- **Does not parse:** it gives a `config` entry naming the file. staticcheck then checks nothing below its folder, nor the packages that import one there, directly or not.
- **A value of the wrong type** gives a `compile` entry (`toml: …`) naming no file.
- Neither is a finding.
- **Told:** the folders below the named file as `staticcheck.conf cannot be read`, the others without a finding as `perhaps stopped by a staticcheck.conf that cannot be read`.
- **Logged:** the record has `config_unreadable: true` and the file in `detail`. A run without any finding is `skipped`, with `config not readable` when every folder asked for is below the file, else `perhaps nothing checked`.

### Budget

30 s for all modules (option `budget_ms`, default 30000).

- **Then** the running staticcheck is killed with everything it started (its process group on Unix, its process tree on Windows), no further module starts, and the message has the line `Not checked by staticcheck (time): <package folders>`, relative to the working folder.
- **Without a job object** only the started process is killed, and the line `job_object_unavailable` goes to `$BUENZLI_CREDO_LOG`, not `$BUENZLI_GO_LOG`.
- **Room:** that line takes at most half of the room when there are findings to show; a list that does not fit names as many folders as do and counts the rest.
- **Changed lines** are looked up after staticcheck, for the files with a finding, with 5 s for it when the budget is used up; a file whose lookup does not finish is named in that line.
- **Registration:** the hook stops at its 30 s budget. The registration's timeout (45 s for this entry, summed with the other `pre_shell` hooks in the built plugin's merged registration) is only the harness's upper bound.

### Detection of a commit's project

- Detection is that of `vet_changed` on shell events, and also starts from the folder of each `git commit` of the command (up to the root of its own repository), so `cd <repo> && git commit` is checked from anywhere.
- For a commit made in the Git root, a module nested below it still counts only when the root `buenzli.toml` lists `go`.

### Env of staticcheck_commit

`BUENZLI_GO_LOG` appends one line per module and one line when a commit changed no Go file. A module's line holds:

- **Outcome:** `checked`, `skipped` with a reason, `timeout` or `error`.
- **Reasons of `skipped`:** `no_tool`, `too_old`, `modules_missing`, `go_sum_missing`, `package_not_provided`, `toolchain not available`, `no go binary`, `output over the cap`, `no package loaded`, `perhaps no package loaded`, `config not readable`, `perhaps nothing checked`.
- **Other fields:** tool source, package count, finding count (`issues`, and `dropped` for those on unchanged lines), timing.

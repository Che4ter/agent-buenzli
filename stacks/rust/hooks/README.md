# Rust hooks

Three hooks check what an agent changes in a Rust project. All are advice: they add text to the agent's context and never block an edit or a commit. Your own Git hooks and CI stay the place that enforces.

| Hook | Runs | Runs what | Time budget (option `budget_ms`) |
|---|---|---|---|
| `rust.fmt_changed` | after an edit or a shell command (`post_edit`, `post_shell`) | `rustfmt --check` on each changed `.rs` file | 10 s for all files |
| `rust.clippy_commit` | before a shell command that runs `git commit` (`pre_shell`) | `cargo clippy` on the packages with changed `.rs` files, then on the workspace when others use them | 30 s for the whole run |
| `rust.deny_commit` | before a shell command that runs `git commit` (`pre_shell`) | `cargo deny` (bans, licenses, sources) in the workspaces that have a `deny.toml` and whose manifests, `Cargo.lock` or `deny.toml` changed | 20 s for the whole run |

The harness bounds the time of all `pre_shell` hooks together: its limit is the sum over every stack's hooks, so this stack's hooks make it longer in every project that has the plugin. It is 275 s: 180 s for the other stacks, 45 s for `clippy_commit`, 30 s for `deny_commit` and 20 s for the snapshot that `fmt_changed` takes before a shell command.

`fmt_changed` and `clippy_commit` report only what touches a line that differs from `HEAD`. An untracked file, or a repository without a commit, counts as changed on every line. `deny_commit` reports on the whole workspace.

A crate that `cargo vendor` copied is not yours: a file whose nearest `Cargo.toml` has `.cargo-checksum.json` beside it is not checked, and the setup items leave its manifest out. The `Cargo.toml` at the Git root never counts as vendored. If you maintain such a copy, delete its `.cargo-checksum.json`; Cargo does not need it for a path dependency.

The hooks never download. They set `RUSTUP_AUTO_INSTALL=0`, so rustup installs no toolchain or component for them, and Cargo runs with `--offline`.

**A project that builds in a container.** The hooks start `cargo` and `rustfmt` from `PATH` on the host. Put two small scripts with these names first on the `PATH` of the agent's session; each runs its tool in the container and passes on all arguments, standard input and output, and the exit code. The repository must have the same path inside the container, because the hooks compare the paths Cargo prints, and the working folder must be the caller's.

**A project without these hooks.** `stacks = []` in the `buenzli.toml` beside the `Cargo.toml` switches them off for the files of that project, also in a commit that holds files of others; the project then gets the core rules only.

The oldest Cargo tried is 1.75. `rust.fmt_changed` needs the `rustfmt` of Rust 1.61 or newer: older ones refuse standard input.

## What a message means

The hooks run on [the shared check run](../../../core/hooks/README.md#the-shared-check-run): their `Not checked` lines name the tool (`Not checked by cargo clippy (<reason>): …`).

A finding is told once per agent of a session. The main agent and each subagent have their own memory of what they were told. `rust.fmt_changed` tells a file once, whatever is unformatted in it later. A finding that did not fit in the message is told by a later run. When a commit still holds findings on changed lines that were told before, `rust.clippy_commit` only counts them; `rust.deny_commit` does the same with its errors.

| Message | Meaning |
|---|---|
| `rustfmt on the Rust lines this change touches (…):` | rustfmt would change lines you changed. The message lists the files and line numbers. It names at most 12 files, and 10 line ranges per file. |
| `cargo clippy on the Rust lines this commit changes:` | Clippy findings on changed lines, at most 12 |
| `cargo clippy: <n> findings told before are still open on the lines this commit changes.` | So many findings of earlier messages are neither fixed nor suppressed |
| `cargo deny finds these errors in the workspace (some may be older than this commit):` | Errors of cargo-deny with their code, at most 12, and through which packages the crate comes in. cargo-deny judges the workspace, not the commit, so one can be older. Warnings are not told. |
| `cargo deny: <n> errors told before are still open in the workspace.` | So many errors of earlier messages are still there |
| `<tool>: <n> findings have no room in this message.` | Other lines filled the message. A later commit tells them. |
| `Rust check skipped in <folder>: <reason>. <fix>, then the checks resume.` | A file, or some or all of a workspace, was not checked for this reason. Findings can stand beside it. See the reasons below. |
| `Does not compile with the whole workspace (…): <package> (<file>:<line>: <error>)` | The package has a compile error when the whole workspace is built. It uses a package this commit changes, or it is one and compiled alone. Most often the commit broke it; the hook cannot tell whether it compiled before. |
| `Not checked by cargo clippy (time), though they use a package this commit changes: <packages>` | The changed packages were checked, but the budget ran out before all packages that use them were built. The message names the command that builds them once. |
| `Not checked by cargo clippy (not built), though they use a package this commit changes: <packages>` | The same, for another reason: a denied lint, a build script or a missing download stopped the build. A package that uses one whose compile error is told is not named. |
| `Not checked by cargo clippy (does not compile): <package> (<file>:<line>: <error>)` | The package has a compile error, or its build script failed or reported an error with `cargo::error=` |
| `Not checked by cargo clippy (a denied lint stopped the build): <package> (<files>)` | A lint at `deny` or `forbid` stopped the build, so the targets named were not checked |
| `Not checked by cargo clippy (a crate it depends on was not built): <package>` | A dependency failed, so Clippy never reached the package |
| `Not checked by cargo clippy (part of the output could not be read): <package>` | The output was too long or had a form the hook does not know |
| `Not checked by cargo clippy (a target that this check does not build): <file>` | The changed file is the root of a target that the command leaves out, such as a bench. After a failed dependency this can be named for a target that another package's features would have switched on. |
| `Not checked by <tool> (git failed): <files>` | Git could not compare these files with `HEAD`, list the changed files, or name the root of the repository. Run `git diff HEAD` to see its error. Each hook tells it once per agent. |
| `Not checked by <tool> (time): …` | The budget ran out before the changed packages, or a workspace of `deny_commit`, were checked. At most five workspaces are named, the rest is counted. This is told every time it happens. |
| `Not checked by cargo deny (its output is too long for this hook): <folder>` | More than 32 MiB; none of it is read. Run the command in the message. |

A `Rust check skipped` reason is told once per agent for each workspace, and the hooks share that memory: what `fmt_changed` told, `clippy_commit` does not repeat.

| Reason | What to do |
|---|---|
| `cargo is not on PATH` | Put `cargo` on `PATH` |
| `rustfmt is not installed`, `Clippy is not installed` | `rustup component add rustfmt` or `clippy`, or install the system's package. A custom toolchain needs its own. |
| `cargo-deny is not installed` | `cargo install --locked cargo-deny`, or its release binary on `PATH` ([installation](https://embarkstudios.github.io/cargo-deny/cli/index.html)) |
| `the toolchain rust-toolchain.toml names is not installed` | `rustup toolchain install` |
| `<manifest> is below a workspace that does not list it` | Add the folder to `members` or `exclude` of that workspace |
| `Cargo.lock is missing` | `cargo generate-lockfile` |
| `Cargo.lock does not match the manifests` | `cargo check`, then commit `Cargo.lock` |
| `a dependency is not downloaded` | `cargo fetch`, then commit `Cargo.lock` if it changed. A crate name that does not exist reads the same; `cargo fetch` then shows the real error. |
| `the edition could not be read from <manifest>` | Fix that file, or set `edition` in it |
| `rustfmt cannot parse <file> as edition <year>` | Fix the syntax error, or `edition` in `Cargo.toml`. Told once per file. |
| `<file> is larger than 4 MiB…` or `is too large for this check…` | See "Large files" |
| any other text | The first error line of `cargo`, cargo-deny or `rustfmt`. Run the command in that folder to see the whole error. A broken `rustfmt.toml`, `clippy.toml` or `deny.toml` shows up here, for `deny.toml` with the lines and what stands there. |

## `rust.fmt_changed`

The hook gives `rustfmt` each changed file on standard input, in the file's folder. So a `rustfmt.toml` above the file applies, and modules that the file declares are not read (a missing one does not stop the check). The edition comes from the nearest `Cargo.toml` (2015 without one there). When the workspace sets it (`edition.workspace = true`), the hook asks `cargo metadata`.

A change that rustfmt would make is reported when its group of lines holds a changed line, and the message then names the whole group. Changed are the lines that your edit wrote and that differ from `HEAD`; after a shell command, all that differ from `HEAD`. Lines that were unformatted before your edit stay silent.

Skipped without a message: files outside the project root, files in a `target` folder beside a `Cargo.toml`, files of vendored crates (above), and files without a package above them.

Limits:

- The `ignore` list of `rustfmt.toml` has no effect: a file listed there is checked too. A file with `#![rustfmt::skip]` is left alone, and so is everything under `disable_all_formatting`.
- **Large files.** `rustfmt --check` can need gigabytes of memory. The hook does not run it on a file over 4 MiB, or on one with very many lines and much punctuation (in ordinary code, several thousand lines); such a file is told once. For a file it does run on, `rustfmt` can take about 2 GiB for an extreme generated file; ordinary code stays well below 0.5 GiB.

## `rust.clippy_commit`

**Which commits.** A `git commit` in the shell command, with the folder that `cd` and `git -C` name. It is read as the Go hook reads it: a commit inside `sh -c`, `$(…)` or a wrapper such as `env` is not seen, and where the folder is not known the commit is not checked. The folder may be outside the session's working folder, and in another repository; it must be in a Rust project (a `Cargo.toml` at or above it, or `rust` in the `stacks` of the `buenzli.toml` at the Git root). See [the Go hooks](../../go/hooks/README.md#staticcheck_commit).

**Which files.** All `.rs` files of the Git worktree that are staged, unstaged or untracked and not ignored. This is more than the commit takes: with partial staging or `git commit <path>` you also hear about files that are not in it. With `--amend`, the lines of the commit you amend do not count as changed. A deleted file and one that only lost lines count too: they hold no finding, but what used them may no longer compile. `target` folders and vendored crates are left out; a changed symbolic link is named as not checked, once per agent.

**The command.** For each workspace, in its folder:

```sh
cargo clippy --offline --locked --keep-going --message-format=json -p <each changed package> [--lib] --bins --tests --examples
```

`--lib` is added when one of the packages has a library. The hook leaves out `--all-targets`, which [the gate](../README.md#the-gate) uses, because it builds the benches too, and they may need a nightly toolchain. It never passes `-D` or feature flags either; your `clippy.toml` and lint tables apply. A finding that several builds report, as a library and its test build do, is told once.

The hook reads Clippy's messages, not the exit code, so `build.warnings = "deny"` changes nothing. With `-Dwarnings` in `rustflags` it does: an old warning fails the build of its package, and the packages that depend on it are told as not checked.

**The first commit in a new worktree is often unchecked.** A new worktree has its own `target` folder, so the build starts from nothing and can take longer than the budget. The message then names the packages and a command. Run it once in that folder; Cargo keeps what it built, and the next commit goes on from there. When the budget runs out, the running Cargo is killed with what it started, and the findings read until then are still told.

**Build lock.** While the hook's Cargo builds, a `cargo` of yours in the same workspace waits. When yours holds the lock, the hook's Cargo waits, which counts against the budget; the message says so.

**Build scripts and procedural macros run** when the hook runs Clippy, as they do in your own builds, and can write what they like. Cargo itself leaves `Cargo.lock` as it is (`--locked`).

**Lock file.** Because of `--locked`, a project that does not commit `Cargo.lock` meets `Cargo.lock is missing` in every new worktree.

**Packages that use a changed one.** Rename a public function of a library, and the application that still calls the old name no longer compiles, though none of its files changed. So the hook runs the command a second time, in the time that is left, with `--workspace` in place of `-p`. It does so when a changed file may be part of a library or its build script and another package of the workspace uses that library, directly or through others. From this run it tells the compile errors of those packages, each once per agent; their lints are not told. A member that is for another platform only is told as well: `cargo clippy --workspace` fails on it here too. When the time runs out it names the packages it did not get to, once per agent for the same changed libraries. Run the command in the message once: Cargo keeps what it built, and it is the same build as `cargo clippy --workspace` of [the gate](../README.md#the-gate).

**A package that only builds with its workspace.** When a package, or a library it uses, needs a feature that only another member of the workspace switches on, `cargo clippy -p <package>` fails, also by hand. After such an error the hook runs on the workspace too, and what compiles there is checked there. When the time runs out before that, the package is told as not checked.

What the hook does not see:

- A package in another workspace that uses a changed one.
- Code behind a feature that is not on, and code for another platform (`--target`). On are the package's `default` features, those it asks of itself as its own dev-dependency, and those another package of the same run switches on. For `required-features`, `dependency/feature` also counts when the package declares or switches it on. What a dependency's own `default` switches on is not seen.
- Targets whose `required-features` are not on, and benches (unless a bench sets `test = true`). A changed root file of such a target is told as not built; when the run did not finish, its package is named as not checked (time) instead. Another file of it, under the folder of a target that was built, is silent.
- A feature of a dependency that is declared for one platform only (`[target.….dependencies]`) is never counted as on, on any platform.
- A new `.rs` file that no `mod` line names: the compiler does not read it, and nothing is said.
- A finding whose place is on an unchanged line. `clippy::too_many_lines` points at the function's signature, so making the body longer reports nothing. The same holds when your change makes an unchanged item unused.
- An alias `clippy` in the project's Cargo configuration replaces the real command, and then no lint is reported. That is no more than a `build.rs` of the project may do.

## `rust.deny_commit`

**Which commits and files.** The same commits as `rust.clippy_commit`. A workspace is checked when it has a cargo-deny configuration and one of these differs from `HEAD`, staged or not: a `Cargo.toml` of the workspace, its `Cargo.lock`, or the configuration (`deny.toml`, `.deny.toml`, `.cargo/deny.toml`, `.config/deny.toml`, also `deny.exceptions.toml`). A project without such a file hears nothing.

**Which configuration.** The one cargo-deny finds: in the workspace's folder, else in the nearest folder above it. One case is left out: a workspace below another package that has the configuration, such as a `fuzz` crate, is not judged by it. When a configuration above several workspaces changes, each workspace below it that has none of its own is checked, as far as the time goes. A workspace in a project that switches the hooks off (`stacks = []`) is left out.

**The command.** For each workspace, in its folder:

```sh
cargo deny --offline --locked --format json check bans licenses sources
```

The advisories are left out: they need a database from the network, so they belong in CI (RSDEP-15). `--locked` keeps the hook from writing `Cargo.lock`. `--offline` needs the crates of every platform on the machine, also those your build does not use: run `cargo fetch` once.

The hook can run code of the repository, also in a commit that changes no Rust file: Cargo follows an alias `deny` and a `rustc-wrapper` of the project's `.cargo/config.toml`. As with Clippy, use the plugin only in repositories whose code you would build.

On six public workspaces with a `deny.toml` a run took 0.4 to 2.5 s with the crates downloaded, and each clean `HEAD` gave no error.

What the hook does not see:

- Members outside the graph of the root package: in a workspace whose root is a package, cargo-deny looks at that package and what it depends on, unless it is called with `--workspace`. Your own gate decides that for your project; the hook keeps cargo-deny's default.
- Dependencies behind a feature that is not on by default, unless the configuration sets `[graph] all-features`.
- Warnings. A rule that should be heard is set to `deny`.

## Setup items

At the start of a session the setup check reads the Rust project and may offer:

- `rust.lints_table`: no lint table at all, or a `[workspace.lints]` and a member without a `[lints]` table. It looks at the workspace of the `Cargo.toml` you work in, and only there. If there is none above the start folder and your `buenzli.toml` lists `rust`, it asks once for the repository, about the first workspace with a finding.
- `rust.min_publish_age`: Cargo is 1.100 or newer, and no `.cargo` configuration of the repository sets `registry.global-min-publish-age` or `registries.crates-io.min-publish-age`. One offer per repository, for the file at the Git root; a key in any one workspace ends it too. A configuration that only includes other files is not judged. A configuration inside the repository counts, also where its folder is your Cargo home; a Cargo home outside the repository does not count: it protects nobody else.

The workspaces of a repository are those of the manifests Git tracks (at most 200 manifests and 20 workspaces; none below `testdata`, `fixtures`, `vendor` or `target`; one below another workspace, such as a fuzz crate or an example, is left out).

The detectors only read. Declining a lint offer covers that workspace; where the offer was one for the repository, no other workspace is offered there. Declining the age offer covers the whole repository.

## Log and explain

`buenzli explain <harness> <event> < payload.json` tells what the hooks would do for an event, without running `rustfmt`, Cargo or cargo-deny (see [explain](../../../core/hooks/README.md#debugging-buenzli-explain)).

Set `BUENZLI_RUST_LOG` to a file. The hooks and the setup detectors then append JSON lines: what was checked or skipped and why, the time taken and the number of findings. This is where to look when a hook is silent and you expected a message.

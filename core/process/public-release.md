> **Status (2026-12-22):** current — draft v0.3, the scrub contract this repo itself follows.

# Public release

How a private workspace becomes a public repo without leaking anything. The
private repo follows the same contract all along, so it stays public-ready.

## 1. Never public

| Kind | Examples of the kind (never the real values) |
|---|---|
| project names | product, codename, repo names of private projects |
| company, customer, person names | employer, clients, colleagues, the owner's real name outside the license line |
| contact data | e-mail addresses, phone numbers |
| hosts and domains | machine names, internal domains, tenant or subscription ids, IPs |
| absolute paths | anything under a home directory or a local source folder |
| code from a project | module names, file:line references, snippets |
| ids from private logs | plan, ledger, decision, board, finding, question ids |
| costs tied to a project | spend per run or plan of a named project |
| customer content | scenario, persona or case material, in any repo, ever |

## 2. Allowed

- Generic names: "a Phoenix app", "a mobile app", "a web app", `MyApp`.
- Anonymised numbers: "a review of ~1,300 agent transcripts found …".
- Relative cost statements ("roughly halves the controller's share").
- Public sources and their URLs: official docs, standards, published practice.
- The copyright holder's handle in LICENSE.

## 3. Mechanics

1. **Allow-list build.** The public tree is built from an explicit list of
   files; nothing is published by default. Folders of private material and
   files about private history (old repo names, SHAs) are never on the list.
2. **File copy, fresh history.** The export is a plain copy of the
   allow-listed files into the public repo, committed there as new commits.
   Private history is never pushed and never transformed: no `git subtree
   split`, no `filter-repo` or `filter-branch`, no clone or fetch from the
   private repo. Old commits hold private material at paths that look
   harmless today, so any history-preserving tool would publish it. The
   export check asserts that no public commit exists in the private repo.
   The public `main` is overwritten by every export, so a public commit must
   never be needed: the pre-export check refuses (exit 2) when the public
   clone has commits since the last export (section 4), and external
   contributions arrive as issues only (CONTRIBUTING.md).
3. **Public identity.** Export commits use an explicit public author and
   committer, never the local git config. The public identity
   (the name and address in the public-identity file, section 4) is a
   deliberate owner choice, not an oversight.
   The local denylist holds the owner's real name and personal e-mail
   addresses, each one spelled out; it does not hold the whole domain, because
   the public address shares it. At that domain only the public local part is
   allowed, so the scan catches any other address in text; that check runs in
   `--export` and `--public-repo`, not in `--tree`. The
   scan treats only the exact name and e-mail of the public-identity file
   (section 4) as public, so a checkout whose git config uses them does not
   flag its own repo links; any other git config value is a term, and without
   that file nothing is exempt. `--public-repo` requires every author and
   committer of the public repo to equal that file.
4. **Rewrites at export time.** Private remotes and SSH host aliases become
   the public HTTPS URL (scp, `ssh://` and https forms); sections marked
   private are dropped. A check then asserts no private repo name and no
   private marker survives. The copy is read from the committed files (HEAD),
   never the working tree, and every selected path must be in the committed
   manifest `export/manifest.txt`, so each new file is a reviewed diff.
5. **Denylist scan before every public commit.** One extended regex per line
   (names, id patterns, path patterns, e-mail and GUID patterns). The scan
   prints **only `file:line`**, never the matched text (matching path
   components are masked), so its output is safe to paste anywhere. A hit
   blocks the commit; a missing or broken list is a setup error, never a pass.
6. **Local denylist for confidential terms**: a file outside all repos (e.g.
   under the user's config directory), read by the scan, never committed.
   Terms that must not appear even in a denylist go there.
7. **Owner diff.** The owner reads the full diff of the public tree against the
   last public commit.
8. **Owner approves every public push.** No agent pushes to a public remote on
   its own.

## 4. Running the export (this repo; maintainers only)

The export tooling (`scripts/public-release`, `scripts/export-stage`,
`scripts/denylist-scan` and their tests) is maintainer tooling, published for transparency: it needs private
lists and does not run in a public clone.

Owner setup once: the local denylist
`~/.config/agent-buenzli/denylist.local.txt` (at least two patterns plus one
matching the canary line `buenzli-denylist-canary`; include the owner's real
name and personal e-mail addresses, section 3) and the public identity
`~/.config/agent-buenzli/public-identity` (two lines: name, e-mail; a
deliberate choice, section 3). The private repo names the export rewrites and
refuses are read from the unexported repo list, one `# private-repo: NAME`
line each, so no script spells them.

Commit everything first: the export refuses a selected file that differs from
HEAD. After adding or moving files, review what the allow-list now selects and
run `scripts/export-stage --update-manifest`, read the added and removed paths,
commit `export/manifest.txt`.

Export log: each run appends the date, the source commit and the public tree
hash (the tree the clone's own `git add -A` makes) to `export/exports.log` in
this private repo (`BUENZLI_EXPORT_LOG` overrides the path, for tests). The log
is private: the allow-list cannot select it (exit 2). `scripts/public-release`
commits it alone after each export (`export log: <short source sha>`) and refuses
a run while it has uncommitted changes; a later failure keeps that commit. The
rows of the old per-machine log (`~/.config/agent-buenzli/exports.log`) are
merged in on every run without the override, each well-formed row once (whole-row
equality), the old file never written; lines of it that are not rows are counted
and reported. A dry run merges them into its copy of the log, so its history
check sees the rows the real run would. A row is not repeated: a run whose
public tree equals the last row's adds none, and `scripts/public-release`
makes no log commit when the file did not change. A failed log commit leaves
nothing staged. A
clone with a commit passes only when its `HEAD^{tree}` equals some logged tree,
so a row of a run that was never pushed does no harm, and a public commit not
ported here yields a tree in no row: the run refuses (exit 2). A clone with a
commit and no log is refused too; once, after checking that the public repo
holds only what an export of this repo produced, run
`scripts/export-stage --record-current <clone>` to log its tree. A clone
without a commit (the first export) passes. A run whose copy or log write
fails removes what it copied again.

Agents never export by hand: the only way to the public repo is `scripts/public-release`, run by the owner.

Run the export and the release with `scripts/public-release` on a clone of
the public repo whose `.git` is its own folder (not a worktree, submodule or
separate git dir); it fetches first and stops before the push:

```bash
scripts/public-release --dry-run <public clone>   # every step on a copy; changes nothing
scripts/public-release <public clone>              # commit in the clone, then prints the review
                                                  # and the push to release/v<VERSION>
scripts/public-release --ci-green <public commit> <public clone>
                                                  # after a green CI there: the tag, then
                                                  # the pushes of main and tag
```

The CI of the public repo runs before the tag. A push to the private repo
starts no job on Windows or macOS, because their minutes cost money there; in the public
repo every push to `main` or `release/**` starts all jobs. So the first run makes the
export commit, prints the push to `release/v<VERSION>` and the next command, and
stops without a tag. When that CI is red, repair in the private repo and run
it again without `--ci-green`: a second commit goes onto the same branch, and there
is no tag to delete. A clone that lost the first try (a reset, a fresh clone) gets
a push that replaces the branch. When it is green, `--ci-green SHA` with that public commit
makes the tag and prints the pushes of `main` and tag and the deletion of the
branch, joined so that a rejected push stops the rest. The script refuses a commit
that is not `HEAD` of the clone after the
export (exit 1, the changed files are named) or not on
`release/v<VERSION>` of the remote, and a release tag that was made for an earlier
export and never pushed (exit 2, with the commands that delete it). The branch of
a version you give up is yours to delete. It does not ask GitHub: the option
is your word that you looked at the run, and the first run prints the `gh run list` of that commit.
An export that changes only the install pin, the catalogue or the pin
exemptions of a tagged version, whatever the change in those files, needs no CI first and prints the push of `main` at once.

`--commit REV` to refuse a HEAD that is not the commit meant for release,
`--message TEXT` for the commit message (default `export <date>`),
`--confirm-exemption NAME` (repeatable) to let an exempted pin through (step 1),
`--no-fetch` to leave the clone's remote alone (the pin check of step 1 still
needs the network; the upstream is then as of the last fetch, the
verdict says the push state is unknown and the tags are not checked against
the remote, and a real run refuses when the clone has no remote-tracking ref
for its branch). A failed fetch refuses a real run ("rerun when it works, or
pass --no-fetch"); a dry run warns and goes on.
A clone with no remote is allowed: the push lines are left out with a note.
Exit 0 done
or nothing to do, 1 hits, a version mismatch, an outdated pin or a stamp to commit, 2 refusal
or setup error; each failure names its step. Its tests are `scripts/test/public-release-test.sh`.
What it does, in order (the reference for a run by hand):

1. Preconditions. This checkout has no tracked change. Then the stamp:
   `scripts/check-plugin-version --stamp` on this checkout writes `VERSION`
   into every `plugin.json` and `@version` and checks every version source
   (section 5). When the stamp changed a file, the run stops with exit 1,
   naming the files: commit the stamp, then rerun. It never commits in this
   repo, and it stops before anything is staged or logged, so the export tree
   is always a committed tree. `--dry-run` runs the check without `--stamp`,
   reports what the stamp would change and stops (exit 1) without writing.
   Then, also in a dry run, `scripts/check-freshness --release`: a pinned tool
   with a known security problem that a newer version fixes, one whose newer
   version has been out for more than 14 days, or a failed lookup stops the run
   (exit 1). A dated line of `harnesses/toolchain-exemptions.txt` lets a pin
   through only with `--confirm-exemption NAME`, given for each run: every line
   of the file needs its own, needed or not, the runner images included. A line covers a known security problem only when its reason names
   every advisory id the run reports.
   The public clone is on
   a branch with no change, untracked or ignored file. Then
   `git fetch --prune --no-tags <remote>` (only remote-tracking refs change)
   and `git ls-remote --tags <remote>` (the remote's tags; the current release
   tag only the remote has, or one whose object differs between clone and
   remote, is refused). The clone's own ssh settings apply; otherwise ssh runs
   in batch mode. Every commit any ref of the clone reaches
   (branches, remote-tracking refs, tags) has its tree in the export log, every
   tag points at a commit, and the branch's upstream is an ancestor of `HEAD`
   (else `git pull --ff-only` first). When this run will make the release tag
   (step 6), a tag `v<VERSION>` of this checkout on another commit is refused
   (exit 2).
2. Empty the clone except `.git` and run `scripts/export-stage <clone>` (the
   scan of the copy and the log row are part of it).
3. `git add -A` and one commit under the public identity: author and
   committer set explicitly, signing and the clone's hooks off; no commit when
   the tree is unchanged.
   The committed tree must be the logged one.
4. `scripts/denylist-scan --public-repo <clone>`: fresh history, identities,
   tags and file contents of every commit; must print nothing.
5. `scripts/check-plugin-version --release <clone>` (section 5).
6. The CI (above): without `--ci-green`, and with more than pin files changed
   since the release tag or the upstream, the run makes no tag, skips step 7
   and prints the push of `release/v<VERSION>` in step 8.
   One release tag: when the clone has no `v<VERSION>` tag yet (`VERSION` read
   from the clone, `X.Y.Z` or `X.Y.Z-<pre>`),
   `git tag -a v<VERSION> -m "release v<VERSION>"` on `HEAD` under the public
   identity. An unchanged version gets no tag. Older `<plugin>--v<semver>`
   tags stay as history; the run neither requires nor deletes them.
7. `scripts/denylist-scan --public-repo <clone>` again: it also scans tags.
   Then, only when step 6 made the release tag, the source tag: an annotated,
   unsigned `v<VERSION>` in this checkout on the commit this run exported
   (after the first run's export-log commit, whose export is the same), under the checkout's own identity and without
   hooks. One already on that commit is kept. It names the source of a release
   for the maintainers and is never pushed. `--dry-run` prints `would tag the
   source commit <sha>`.
8. Print the upstream it compared against (its sha, and whether as of this
   run's fetch or the last one), the release tag's state (created now; the
   remote lacks it, never pushed or deleted there, where a withdrawn version
   needs a version bump, not a re-push; on the remote; not checked), the review command
   (`git -C '<clone>' diff --stat <remote>/<branch> HEAD`, or
   `git -C '<clone>' show --stat HEAD` before the first push) and the push
   commands: `release/v<VERSION>` while the tag waits for its CI; else the branch
   when it is ahead of its upstream, then the release
   tag when the remote lacks it (`refs/tags/v<VERSION>`), then the deletion of
   `release/v<VERSION>`. The owner pushes by hand.

A failure after step 1 resets the clone to where it started (unpushed export
commits stay) and deletes the tags of the run, the source tag included (never an older one); the export log keeps the row and its commit, which does no harm. A run with
nothing new (and nothing waiting to be pushed) makes no commit and no tag and
exits 0.

Rules the script encodes, from earlier runs:

- **The public repo starts empty.** Create it with no README, LICENSE or
  `.gitignore`: a host-generated first commit has an identity that fails
  step 4 and is a tree no export produced; replacing it takes a one-time
  force push, an owner decision outside the script. When step 1 refuses a
  commit no export produced, it names each ref that reaches it, and the fix
  goes in this order: (1) fetch with `--prune` and rerun (the script does that
  unless `--no-fetch`); (2) a remote-tracking ref that still reaches it shows a
  commit really on the remote: port it into the private repo, do not hide it;
  (3) `git update-ref -d` only for a tracking ref of a branch the remote no
  longer has; (4) a hand commit on the checked-out branch is saved (a branch
  or `git format-patch`), ported, and the branch reset to the last export
  commit, never deleted; another local branch or a local-only tag is saved and
  then deleted.
- **No hand-run shell block.** `set -e` is ignored inside `( ... )` when the
  subshell is part of an `&&` or `||` list, so a failed step goes unnoticed.
  The script checks each step's status explicitly. An orphan checkout keeps
  the index, so emptying the clone with `git rm` fails; the script deletes the
  files and lets `git add -A` record the deletions.
- **Tags carry the public identity.** A tag made by hand (or by
  `claude plugin tag`) records the local git identity as tagger; the script
  tags with `git tag -a` under the public identity, and step 7 checks the
  tagger.

**A CI workflow that never ran is untested.** Before announcing a release with
a new or changed workflow, run it once (a manual dispatch on a private mirror,
or a private fork; `release.yml` through a release candidate, section 5). Pin the runner image (`ubuntu-26.04`, not `ubuntu-latest`)
for every action that maps the image to prebuilt toolchains, and keep action
pins current. In a private repo the macOS and Windows jobs of `ci.yml`
(`setup-scripts`, `go-windows`) are skipped on a push; a release waits for them on
the public release branch (above), whatever it changes: which change breaks
Windows is known only afterwards. By hand, for a fault that needs it before:
`gh workflow run ci.yml -f only=windows --ref <branch>` starts these two and no
other.

`scripts/denylist-scan --export PATH` fails closed: exit 2 when a list is
missing, the local list is short or fails the canary self-test, any path
has a path component starting with `evidence` (any case), PATH does not exist or a folder below it
cannot be read; symlinks (files and folders), unreadable files, `_build/`,
`deps/`, `node_modules/` folders and any `.git` folder below the top of PATH
are hits. While the pin is the placeholder, the old plugin folders export-stage keeps from the public clone (section 5, step 1; the list comes from `scripts/held_back.py`, which must sit next to the scan, else exit 2) are exempt from the dead-link rule only: they are byte copies of the public tree, whose links point into it. The dead-link rule also reads no link inside a fenced code block (`scripts/md_fence.py`, which must sit next to the scan, else exit 2); every other rule reads fenced blocks. Exit 0 clean, 1 hits, 2 setup error.

## 5. Releases (plugin versions and tags)

The repo has one release version: the single line of `VERSION` (`X.Y.Z`). It is equal in every `plugin.json` (the Claude Code and Codex manifests; found by file name, excluding `evidence/` and `fixtures/`), in `@version` of `stacks/elixir/checks/mix.exs`, in the newest release heading `## v<X.Y.Z> (<date>|unreleased)` of the root `CHANGELOG.md` outside a code fence, and in the marker on line 1 of the root `README.md` (`<!-- checked: v<X.Y.Z> -->`). A release changes `VERSION` and stamps the rest (`scripts/check-plugin-version --stamp`; it never edits the CHANGELOG or the README, which a person writes). The per-stack CHANGELOGs are frozen; every entry goes to the root `CHANGELOG.md` under the release heading, in the subsection of its area. The marketplace entries carry no version.

Consumers update a plugin only when its version changes, and every plugin carries the release version, so a release bumps all of them together (major for a breaking change to a hook contract or a marker, minor for a new hook, skill or check, patch for a fix). The Codex package carries the same version in its `harnesses/codex/manifests/agent-buenzli/plugin.json`. Every build input of a plugin is declared in `core/stack.toml` or `stacks/<stack>/stack.toml` and read by `harnesses/build_lib.py`.

Tag scheme: one annotated tag `v<VERSION>` per release, for example `v0.4.0`, on the release commit of the public repo, under the public identity, pushed by hand like every public push; `scripts/public-release` creates it when the clone has none yet (section 4, step 6), and tags the exported commit in the private checkout with the same name (step 7; local, never pushed). Releases before 0.4.0 were tagged per plugin (`<plugin>--v<semver>`, for example a tag of one of the retired per-plugin names); those tags stay as history, and no new ones are made. The entry for the version goes in the root `CHANGELOG.md` under its release heading (the per-stack CHANGELOGs are frozen).

`scripts/check-plugin-version [--stamp] [--release] [ROOT]` fails when any version source above differs from `VERSION` (exit 1, one line `<file>: <found> != <VERSION>` per mismatch; exit 2 on a missing `VERSION` or an unreadable or unparsable source; there is no tag diff). With a final `VERSION` it also reports (exit 1) a README line that calls that version a candidate (`v<VERSION>-rc.`, or the version on a line that says "release candidate"). `--stamp` writes `VERSION` into every `plugin.json` and `@version`, then checks. `--release` also refuses an `(unreleased)` newest heading, and a newest section without a non-empty `### Upgrading from <previous final release>` (a heading inside a code fence does not count; a candidate names the previous final release too). Every release section carries that subsection, with the steps a consumer takes per stack, or `No migration.`. `scripts/public-release` runs it with `--stamp` on the private checkout (step 1; a stamp that changes a file stops the run until it is committed) and with `--release` on the public clone (step 5) before every push. Its tests are `scripts/test/test_check_plugin_version.py`.

The supported range of the setup check is not stamped: the release commit of a new minor version raises it by hand (the decision record on the supported version range: the last two minors). Set `versions.Newest` in `core/go/versions/versions.go` to the new minor and `versions.Oldest` to the one before, change the range lines in `core/hooks/README.md` ("Version range") and the root `README.md` (setup check) and the `Supported range:` line of the new CHANGELOG section (`TestRangeFollowsVersionFile` and the CHANGELOG test of `core/go/versions/` fail until they agree with `VERSION`), and update the golden cases of `harnesses/test/fixtures/golden/setup_check/` that print the range and those that pin the current minor version so that the setup check stays silent (an older minor gets the refresh offer).

### Release assets and SHA256SUMS

One definition for every reader of the file (`scripts/verify-binaries`, `scripts/publish-install-source`, `scripts/build-release-zip`, the Mix package, `install.sh`, `install.ps1`); each reader cites this section.

- **Asset names:** `buenzli-<goos>-<goarch>` for `linux` and `darwin`, `buenzli-windows-<goarch>.exe` for Windows, with `<goarch>` one of `amd64`, `arm64`. That makes six names: `buenzli-darwin-amd64`, `buenzli-darwin-arm64`, `buenzli-linux-amd64`, `buenzli-linux-arm64`, `buenzli-windows-amd64.exe`, `buenzli-windows-arm64.exe`. No other name is valid in `SHA256SUMS`.
- **Line format:** the input format of `sha256sum --check` in GNU coreutils (`sha256sum(1)`): 64 lowercase hex digits, then two spaces (text mode) or a space and `*` (binary mode), then the asset name. Only `\n` ends a line (a form feed or U+2028 is not a line end, so a line holding one is an error). One trailing `\r` is stripped (CRLF files). The final newline is optional.
- **Errors:** an empty line, a duplicate name, a name outside the asset grammar (a path, another arch, a Windows name without `.exe`) or any other shape is an error naming the line number (INPUT-02). No reader skips a line and none lets a later line win.
- **NUL:** a NUL byte anywhere in the file refuses the whole file ("contains a NUL byte", no line number): a shell `read` would drop it and a PowerShell regex would see it as an ordinary character. Every reader refuses it.
- **Two layers:** the grammar above is the parser; completeness is a rule of the caller. An empty file is valid grammar. `publish-install-source` and `verify-binaries` (full run) need all six assets; the Mix package and the install scripts need the host asset only.
- **Cases:** `scripts/test/fixtures/sha256sums/cases.json` is the one case table every reader is tested against; the Python readers share one implementation, `build_lib.parse_sha256sums` (`scripts/test/test_sha256sums_cases.py`). `scripts/verify-binaries --parse-only --sums <file>` is the format check a user can run on a download.

### The setup action and the live release checks

`setup/action.yml` is exported with the tag like `install.sh`: a workflow pins `<owner>/<repo>/setup@<40-hex sha> # v<version>`, and the action reads `VERSION` and `SHA256SUMS` from its own checkout (the pinned commit is the trust anchor). The action reads the `github.action_repository` context (the env variable `GITHUB_ACTION_REPOSITORY` is empty inside a composite step and is not read); when that is empty it uses its `repository` input and otherwise fails with `setup: cannot tell the release repository; set the repository input`. CI proves the wiring on a fixture copy only (job `setup-scripts`).

Items that only a published release can prove run on a **release candidate in the public repo** before the real version (owner decision 2026-12-09; no fork, no extra repo):

1. Set `VERSION` to `<version>-rc.<n>` (for example `0.5.0-rc.1`), stamp and export as in steps 1 and 2 of the release order below, and push the tag `v<version>-rc.<n>`. `release.yml` runs unchanged (same repository, the trigger takes every `v*` tag) and drafts the release with binaries and attestations.
2. `release.yml` marks the draft as **pre-release** itself (any tag with a `-`), so "Latest" stays on the last real version; the owner only publishes the draft, with `scripts/publish-release <version>-rc.<n>` (step 4 of the release order).
3. Skip steps 5 and 6 of the release order (install source and pin commit): plugin users see nothing of a release candidate.
4. Run the checks below against the candidate; write down what `github.action_repository` gives the resolve step for the remote `uses:`; the GitHub release draft shows Pre-release.
5. A failure is fixed on the private side and shipped as `rc.<n+1>`; a candidate's tag never moves. When a candidate passes, set `VERSION` to `<version>` and run the whole release order below.

Checks, on the published candidate:

1. A fixture Elixir project pinned to the candidate tag runs `mix buenzli.rules_sync --check` with no `BUENZLI_BIN` (source `:download`).
2. A workflow uses `Che4ter/agent-buenzli/setup@<sha of the candidate tag>` with attestation on (`verify-attestation` left at `"true"`); run it with no `repository` input, it must pass.
3. `install.sh` and `install.ps1` run with `--version <version>-rc.<n>` (`-Version` for PowerShell) and attestation required; `install.ps1` also runs under Constrained Language Mode on Windows PowerShell 5.1 (`$ExecutionContext.SessionState.LanguageMode = 'ConstrainedLanguage'` first) and downloads the candidate through the system `curl.exe` (the fake-curl test covers the arguments, only this check covers the real download).

Newest-tag pickers skip a candidate: the adopt skill filters tags with a `-`, and `scripts/check-plugin-version` accepts `X.Y.Z-rc.N` in `VERSION`, `@version`, the manifests, the CHANGELOG heading and the README marker.

### Release order with the binaries

A release ships six binaries (`scripts/build-binaries`), the plugin trees and the Go source. Two public repos take part: the source repo (this export, default branch `main`) and the separate install-source repo (`agent-buenzli-marketplace`, default branch `main`), which only `scripts/publish-install-source` writes and which holds no build of its own: its content is the release zip, unpacked. The order, with the owner's steps marked:

1. **Stamp** (`scripts/public-release`, step 1): besides the version sources, the stamp holds the root `SHA256SUMS` (the digests of a fresh `scripts/build-binaries`). A stale or missing file is written and the run stops with exit 1: commit it (with `export/manifest.txt` if the allow-list changed), then rerun. `--dry-run` reports the difference and writes nothing. Untracked Go source or module files are refused first (the build would read them). While the catalogue to export (`.claude-plugin/marketplace.json`) still carries the all-zero placeholder pin, step 2 of the run keeps the public clone's own catalogue (`HEAD`) in the export instead, before the scan and before the log tree is computed, so the logged tree is the committed one; a clone without that file is refused. The local plugin folders that kept catalogue names (the two 0.4 plugin folders) are kept the same way, taken from the clone's `HEAD` (a missing folder refuses), because the export no longer holds them and the clone is emptied before the copy; and the exported README says at the top of its Install section that agent-buenzli is not installable yet. So public `main` stays installable for 0.4 users until the pin export, and the notice and the old folders go with it. The placeholder catalogue (with `renames`) never goes public: a 0.4 user's `marketplace update` would drop the old plugins with nothing installable behind them. The new catalogue goes public with the pin export of step 6.
2. **Export, CI, tag** (owner): `scripts/public-release <clone>`, the push of `release/v<VERSION>` it prints, a green `ci.yml` there (`go-windows` included), then `scripts/public-release --ci-green <commit> <clone>` and the push commands it prints: `main`, the tag `v<VERSION>`, the deletion of the branch (section 4).
3. **Public CI drafts**: the pushed tag starts `.github/workflows/release.yml` in the public repo only. Job `build` (read-only token) builds the six binaries, runs `scripts/verify-binaries --sums SHA256SUMS dist` against the committed file, and builds `agent-buenzli-<version>.zip` with `scripts/build-release-zip` (the Claude tree, the Codex package, the Codex catalogue and `SHA256SUMS` in the install-source layout; each tree keeps its own `src/`, because a Claude git-subdir install fetches only `claude/agent-buenzli/`; sorted entries, the commit time of the tag commit as the one mtime, modes 755 for `bin/*` and for the files that are executable in git (`src/scripts/*`), 644 else, so a rerun gives the same hash on one Python/zlib toolchain, which is all the workflow needs). Job `draft-release` (the only job with `contents`, `id-token` and `attestations` write) attests the six binaries and the zip (`actions/attest`, SLSA build provenance) and creates a **draft** release with the binaries as standalone assets named `buenzli-<goos>-<goarch>[.exe]`, `SHA256SUMS` and the zip. The notes of the draft are the version's section of the root `CHANGELOG.md` plus the verify lines, printed by `scripts/release-notes <version>` (the section `scripts/check-plugin-version --release` already requires). The notes of releases published before this workflow (the rc.1 to rc.4 releases) are edited by hand; `scripts/release-notes <version>` prints the text. Nothing pushes a branch.
4. **Publish** (owner): `scripts/publish-release <version>`; never create or publish a release in the GitHub UI. It checks the draft (named as the tag, notes not empty, prerelease flag matches the version, exactly the six binaries, `SHA256SUMS` and `agent-buenzli-<version>.zip`) and that the repo has immutable releases on (a token that may not read that setting is a warning), publishes it with `gh release edit --draft=false` and reads it again (not a draft, immutable, the same assets). Immutable releases are switched on in the public repo settings: a published release's assets and tag cannot change, so the pin below stays true, and one published without its files (as rc.8 was) is deleted, its version burned and the next rc stamped. Needs gh 2.76.0 or newer.
5. **Install source** (owner): `scripts/publish-install-source <version> <source clone> <install-source clone>` downloads the published (not draft) assets with `gh release download` (it also reads `isImmutable` through `gh release view --json`: gh 2.76.0 or newer, the release whose notes added that field; 2.106.1 tested), checks every binary, and the one inside each tree of the zip, against `SHA256SUMS` of the tag commit (`git show v<version>:SHA256SUMS` in the source clone), unpacks the zip into the install-source clone (the Codex catalogue `.agents/plugins/marketplace.json`, local source `./codex/agent-buenzli`, comes from the zip; a root `src/` is refused), commits under the public identity (the binary sizes in the message, the trailer `Release: v<version>`) and prints the commit id and the push command. A re-run with the same content makes no commit (exit 0); the same version with different content exits 1. The owner pushes the install-source repo by hand.
6. **Pin commit and second export** (owner): put the printed commit id into `sha` of `harnesses/install-source.json`, regenerate the Claude catalogue with `harnesses/claude/build --catalogue`, commit both, then run `scripts/public-release <clone>` again (only pin files changed, so it asks for no CI first) and push the branch only: the version has its tag, so the run makes no second tag. When a pin turned red since the tag, the check of step 1 stays and the pin is **not** raised here: a raised Go pin changes `SHA256SUMS` for a version that is already tagged. Add a dated exemption with its question number to `harnesses/toolchain-exemptions.txt` (for a security problem the reason names every advisory id), commit it, run `scripts/public-release <clone>` with one `--confirm-exemption NAME` for each line of that file, the runner images included, and raise the pin in the next version. Claude users get the new install source when `claude plugin marketplace update agent-buenzli` sees the new pin; Codex users with `codex plugin marketplace upgrade`. A version whose pin is wrong is fixed by a new version, never by moving a tag.

A user checks a download in two steps: `scripts/verify-binaries --sums SHA256SUMS <downloaded folder>` (the binaries against the committed digests; it also rebuilds from a checkout of the tag) and `gh attestation verify <file> --repo Che4ter/agent-buenzli` for any binary or the zip (the file was built by this repo's release workflow).

The workflow follows the rule of section 4: it has never run until the first tag, so the first release goes through a release candidate first (section 5, "The setup action and the live release checks"). Tests: `scripts/test/test_build_release_zip.py`, `scripts/test/test_release_workflow.py` and `scripts/test/test_publish_install_source.py` (a local folder stands in for `gh release download` through `BUENZLI_RELEASE_ASSETS_DIR`; nothing touches the network), and the `SHA256SUMS` and placeholder cases of `scripts/test/public-release-test.sh`.

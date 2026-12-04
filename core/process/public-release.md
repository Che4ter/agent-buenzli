> **Status (2026-12-01):** current — draft v0.3, the scrub contract this repo itself follows.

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
hash (the tree the clone's own `git add -A` makes) to
`~/.config/agent-buenzli/exports.log`, a file outside every repo, next to the
public-identity file (`BUENZLI_EXPORT_LOG` overrides the path, for tests). A
clone with a commit passes only when its `HEAD^{tree}` equals some logged tree,
so a row of a run that was never pushed does no harm, and a public commit not
ported here yields a tree in no row: the run refuses (exit 2). A clone with a
commit and no log is refused too; once, after checking that the public repo
holds only what an export of this repo produced, run
`scripts/export-stage --record-current <clone>` to log its tree. A clone
without a commit (the first export) passes. A run whose copy or log write
fails removes what it copied again.

Run the export and the release with `scripts/public-release` on a clone of
the public repo whose `.git` is its own folder (not a worktree, submodule or
separate git dir); it fetches first and stops before the push:

```bash
scripts/public-release --dry-run <public clone>   # every step on a copy; changes nothing
scripts/public-release <public clone>             # commit and tags in the clone, then
                                                  # prints the review and push commands
```

`--first-release` for the very first release (nothing tagged yet, step 5),
`--commit REV` to refuse a HEAD that is not the commit meant for release,
`--message TEXT` for the commit message (default `export <date>`),
`--no-fetch` to work offline (the upstream is then as of the last fetch, the
verdict says the push state is unknown and the tags are not checked against
the remote, and a real run refuses when the clone has no remote-tracking ref
for its branch). A failed fetch refuses a real run ("rerun when it works, or
pass --no-fetch"); a dry run warns and goes on.
A clone with no remote is allowed: the push lines are left out with a note.
Exit 0 done
or nothing to do, 1 hits or a missing version bump, 2 refusal or setup error;
each failure names its step. Its tests are `scripts/test/public-release-test.sh`.
What it does, in order (the reference for a run by hand):

1. Preconditions. This checkout has no tracked change; the public clone is on
   a branch with no change, untracked or ignored file. Then
   `git fetch --prune --no-tags <remote>` (only remote-tracking refs change)
   and `git ls-remote --tags <remote>` (the remote's tags; a current plugin
   tag only the remote has, or one whose object differs between clone and
   remote, is refused). The clone's own ssh settings apply; otherwise ssh runs
   in batch mode. Every commit any ref of the clone reaches
   (branches, remote-tracking refs, tags) has its tree in the export log, every
   tag points at a commit, and the branch's upstream is an ancestor of `HEAD`
   (else `git pull --ff-only` first).
2. Empty the clone except `.git` and run `scripts/export-stage <clone>` (the
   scan of the copy and the log row are part of it).
3. `git add -A` and one commit under the public identity: author and
   committer set explicitly, signing and the clone's hooks off; no commit when
   the tree is unchanged.
   The committed tree must be the logged one.
4. `scripts/denylist-scan --public-repo <clone>`: fresh history, identities,
   tags and file contents of every commit; must print nothing.
5. `scripts/check-plugin-version [--first-release] <clone>` (section 5).
6. For each plugin whose `plugin.json` version has no `<plugin>--v<version>`
   tag yet: `claude plugin tag <plugin dir> --dry-run`, then
   `git tag -a <plugin>--v<semver> -m "<plugin> <semver>"` on `HEAD` under the
   public identity. An unchanged version gets no tag.
7. `scripts/denylist-scan --public-repo <clone>` again: it also scans tags.
8. Print the upstream it compared against (its sha, and whether as of this
   run's fetch or the last one), each plugin tag's state (created now; the
   remote lacks it, never pushed or deleted there, where a withdrawn version
   needs a version bump, not a re-push; on the remote; not checked), the review command
   (`git -C '<clone>' diff --stat <remote>/<branch> HEAD`, or
   `git -C '<clone>' show --stat HEAD` before the first push) and the push
   commands: the branch when it is ahead of its upstream, then every current
   plugin tag the remote lacks (`refs/tags/...`). The owner pushes by hand.

A failure after step 1 resets the clone to where it started (unpushed export
commits stay) and deletes the tags of the run; the export log keeps the row, which does no harm. A run with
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
- **Tags carry the public identity.** `claude plugin tag` without `--dry-run`
  records the local git identity as tagger; the script tags with `git tag -a`
  under the public identity, and step 7 checks the tagger.

**A CI workflow that never ran is untested.** Before announcing a release with
a new or changed workflow, run it once (a manual dispatch on a private mirror,
or a private fork). Pin the runner image (`ubuntu-24.04`, not `ubuntu-latest`)
for every action that maps the image to prebuilt toolchains, and keep action
pins current.

`scripts/denylist-scan --export PATH` fails closed: exit 2 when a list is
missing, the local list is short or fails the canary self-test, any path
has a path component starting with `evidence` (any case), PATH does not exist or a folder below it
cannot be read; symlinks (files and folders), unreadable files, `_build/`,
`deps/`, `node_modules/` folders and any `.git` folder below the top of PATH
are hits. Exit 0 clean, 1 hits, 2 setup error.

## 5. Releases (plugin versions and tags)

Versions live in three kinds of place, and two pairs must agree. A plugin's `version` in its `plugin.json` is its own semver and agrees with its tag (`<plugin>--v<version>`). The Elixir package's `@version` in `stacks/elixir/checks/mix.exs` equals the version of the newest heading of `stacks/elixir/CHANGELOG.md`. The headings of every CHANGELOG are versions (`0.1.0`), newest first; the marketplace entries carry no version. One CHANGELOG per stack: its newest heading is the stack's release version, and the package `@version` follows it. A plugin-only change (a hook or skill, no code in `checks/`) still gets a new heading under which the plugin change is listed, so it bumps the package `@version` too, with no code change; consumers pin a sha, so that bump is cosmetic. A plugin's own `version` is bumped by its own rule below and need not equal the heading. Tags exist only for plugins (below); stacks have no tag scheme yet.

Each plugin carries its own semver `version` in its `plugin.json` (`buenzli-core`, `buenzli-elixir`; both start at 0.1.0). Consumers update a plugin only when its version changes, so a change under a plugin's folder needs a bump: patch for a fix, minor for a new hook or skill, major for a breaking change to a hook contract. A plugin packaged for another host (the Codex package `stacks/elixir/codex/plugin.json` of `buenzli-elixir`) is a companion: a `plugin.json` with the same `name` in a sibling folder of the plugin folder. It carries the plugin's version and shares its tag, and a change in its folder needs the same bump. A companion built from files outside its folder lists every build input in `package-sources.txt` in its folder (`<source> <destination>` per line, read by its build and by `scripts/check-plugin-version`), and a change to any listed source needs the same bump.

Tag scheme: `<plugin>--v<semver>`, for example `buenzli-core--v0.1.0`. Check it with `claude plugin tag <plugin dir> --dry-run` (it checks that `plugin.json` and the marketplace entry agree), then create the annotated tag with `git tag -a` under the public identity (`claude plugin tag` without `--dry-run` would record the local git identity as tagger), in the public repo on the release commit, and push it by hand like every public push. `scripts/public-release` does both for every plugin whose version has no tag yet (section 4, step 6). Add a line to the plugin's CHANGELOG (`core/CHANGELOG.md`, `stacks/elixir/CHANGELOG.md`) under the version it ships.

`scripts/check-plugin-version` fails when files under a plugin folder changed since that plugin's last tag while `plugin.json` still has the tagged version. It runs after `scripts/export-stage` has filled the public clone and before every push (`scripts/public-release` step 5): the tags exist only there. The changed set is the plugin folder as it is on disk (modified, staged and untracked files) against the tag, built with a temporary index, so a fresh export with unchanged files passes and a new file counts. Exit 2 on a missing argument, a non-repository or any git error, and on a clone with no `*--v*` tag at all (tags not fetched): pass `--first-release` for the very first release, where nothing is tagged yet. Its tests are `scripts/test/check-plugin-version-test.sh`. Once any plugin has a tag, a plugin without one passes (first release of that plugin).

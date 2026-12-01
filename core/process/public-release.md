> **Status (2026-12-01):** current — draft v0.2, the scrub contract this repo itself follows.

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

The export tooling (`scripts/export-stage`, `scripts/denylist-scan` and their
tests) is maintainer tooling, published for transparency: it needs private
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

Run the block in a subshell (the parentheses): `set -e` would otherwise end an
interactive shell on the first error.

```bash
(
set -euo pipefail
# 1. a clean clone of the public repo, emptied (history stays its own)
pub=$(mktemp -d)
git clone <public-https-url> "$pub"
git -C "$pub" rm -rq --ignore-unmatch .
# 2. copy the allow-listed files (export/allow-list.txt) as committed in HEAD,
#    rewrite, strip, scan with scripts/denylist-scan --export in a temporary
#    folder, and copy into $pub only when the scan is clean; any failure stops
#    here, before git add
scripts/export-stage "$pub"
# 3. commit with the public identity, never the local git config
{ read -r name; read -r email; } < ~/.config/agent-buenzli/public-identity
git -C "$pub" add -A
git -C "$pub" -c user.name="$name" -c user.email="$email" commit -m "export $(date +%F)"
# 4. fresh history, identities, tags and file contents of every public commit;
#    must print nothing
scripts/denylist-scan --public-repo "$pub"
# 5. a plugin whose files changed since its last tag needs a version bump
#    (section 5; the tags exist only in the public clone); exit 0 means clean.
#    First export, nothing tagged yet:
scripts/check-plugin-version --first-release "$pub"
#    Every later export (once any plugin has a tag): the plain form
#    scripts/check-plugin-version "$pub"
# 6. owner reads the diff, approves, pushes by hand
# 7. on a release commit: tag each released plugin in "$pub" (section 5), push the tags by hand
#    claude plugin tag "$pub/<plugin dir>" --dry-run   # checks versions, prints the tag
#    the tag itself with the public identity (an annotated tag records a tagger):
#    git -C "$pub" -c user.name="$name" -c user.email="$email" tag -a <plugin>--v<semver> -m "<plugin> <semver>"
#    scripts/denylist-scan --public-repo "$pub"   # rerun: it also scans tags
echo "public clone: $pub"
)
```

`scripts/denylist-scan --export PATH` fails closed: exit 2 when a list is
missing, the local list is short or fails the canary self-test, any path
has a path component starting with `evidence` (any case), PATH does not exist or a folder below it
cannot be read; symlinks (files and folders), unreadable files, `_build/`,
`deps/`, `node_modules/` folders and any `.git` folder below the top of PATH
are hits. Exit 0 clean, 1 hits, 2 setup error.

## 5. Releases (plugin versions and tags)

Versions live in three kinds of place, and two pairs must agree. A plugin's `version` in its `plugin.json` is its own semver and agrees with its tag (`<plugin>--v<version>`). The Elixir package's `@version` in `stacks/elixir/checks/mix.exs` equals the version of the newest heading of `stacks/elixir/CHANGELOG.md`. The headings of every CHANGELOG are versions (`0.1.0`), newest first; the marketplace entries carry no version. One CHANGELOG per stack: its newest heading is the stack's release version, and the package `@version` follows it. A plugin-only change (a hook or skill, no code in `checks/`) still gets a new heading under which the plugin change is listed, so it bumps the package `@version` too, with no code change; consumers pin a sha, so that bump is cosmetic. A plugin's own `version` is bumped by its own rule below and need not equal the heading. Tags exist only for plugins (below); stacks have no tag scheme yet.

Each plugin carries its own semver `version` in its `plugin.json` (`buenzli-core`, `buenzli-elixir`; both start at 0.1.0). Consumers update a plugin only when its version changes, so a change under a plugin's folder needs a bump: patch for a fix, minor for a new hook or skill, major for a breaking change to a hook contract.

Tag scheme: `<plugin>--v<semver>`, for example `buenzli-core--v0.1.0`. Check it with `claude plugin tag <plugin dir> --dry-run` (it checks that `plugin.json` and the marketplace entry agree), then create the annotated tag with `git tag -a` under the public identity (section 4, step 7; `claude plugin tag` without `--dry-run` would record the local git identity as tagger), in the public repo on the release commit, and push it by hand like every public push. Add a line to the plugin's CHANGELOG (`core/CHANGELOG.md`, `stacks/elixir/CHANGELOG.md`) under the version it ships.

`scripts/check-plugin-version` fails when files under a plugin folder changed since that plugin's last tag while `plugin.json` still has the tagged version. Run `scripts/check-plugin-version <public clone>` after `scripts/export-stage` has filled the public clone and before every push: the tags exist only there. The changed set is the plugin folder as it is on disk (modified, staged and untracked files) against the tag, built with a temporary index, so a fresh export with unchanged files passes and a new file counts. Exit 2 on a missing argument, a non-repository or any git error, and on a clone with no `*--v*` tag at all (tags not fetched): pass `--first-release` for the very first release, where nothing is tagged yet. Its tests are `scripts/test/check-plugin-version-test.sh`. Once any plugin has a tag, a plugin without one passes (first release of that plugin).

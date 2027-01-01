---
status: accepted
date: 2026-12-09
decision-makers: owner
category: process
accepted-risk: false
---

# The release builds the binaries once and a separate repo serves as the install source

## Context and Problem Statement

0.5.0 ships a Go binary in the plugin. Binaries must not enter the private repo or the history of the public `agent-buenzli` repo, Claude Code and Codex must both install from one place, and a user must be able to check a downloaded binary. Where do the binaries live, who writes them, and how does the user prove them?

## Decision Drivers

* Codex installs only from a git or local marketplace; it cannot take a zip.
* A plain clone of the public repo must stay small (the Mix git dependency, contributors).
* Claude Code must pin a commit, so an install is reproducible.
* CI must not push; the pipeline has exactly one write.

## Considered Options

* A. One public git install source written by the release script from the published assets: a `dist` branch of `agent-buenzli`, else a separate repo `agent-buenzli-marketplace`
* B. Claude installs the release zip as an `archive` source with its `sha256`; Codex keeps a git marketplace
* Binaries committed in the plugin trees of the public repo

## Decision Outcome

Chosen option: "A, as a separate repo `agent-buenzli-marketplace`", because Claude Code pins a commit through a `git-subdir` source (option B is not needed) and the `dist` branch fails the size check.

* **Evidence** (`p2-install-source.md`, maintainers' evidence): the Mix git dependency, Claude Code and Codex all work from a branch. The branch fails because a plain `git clone` of `agent-buenzli` and a Codex `marketplace add` without `--ref` pull the whole `dist` history (174 MB for three fixture releases), and `scripts/public-release` and `denylist-scan --public-repo` would need more than a one-ref exception. A separate repo leaves both scripts unchanged. The owner chose it on 2026-12-08.
* **The install source** holds `claude/agent-buenzli/` and `codex/agent-buenzli/` (each with its own `bin/`, manifest and `src/`) and `.agents/plugins/marketplace.json`. The Claude catalogue is `.claude-plugin/marketplace.json` of `agent-buenzli` `main`: one plugin entry, a `git-subdir` source pinned by `ref` and a 40-character `sha`, and `renames` from the two 0.4 plugin names. Update: `claude plugin marketplace update agent-buenzli`, then `claude plugin update agent-buenzli@agent-buenzli`; a catalogue change is the only thing that moves the pin.
* **Release order**: (1) export commit with source and `SHA256SUMS`, tag (since 0.16 the tag waits for a green public CI on the branch `release/v<X.Y.Z>`, `core/process/public-release.md` section 4); (2) public CI on the tag (`.github/workflows/release.yml`) builds the six binaries, verifies them against the committed sums, builds the release zip, attests the build provenance and creates a **draft** release; (3) the owner publishes the release; (4) `scripts/publish-install-source` writes the install-source commit from the published assets; (5) a catalogue commit on `agent-buenzli` `main` changes only the `sha`. While the pin is the all-zero placeholder, the export keeps the public clone's existing 0.4 catalogue, the local plugin folders it points at (taken from the clone's `HEAD`) and says in the exported README that `agent-buenzli` is not installable yet, so public `main` stays installable for 0.4 users until the pin export.
* **The one-write rule**: CI never pushes to a branch. Creating the draft release is the pipeline's single write, scoped to that job's token (top-level permissions empty). A failure in step 2 leaves no published release.
* **The user's proof**: every plugin tree carries `src/`. `scripts/verify-binaries --sums SHA256SUMS <folder>` (on a checkout of the release tag `v<X.Y.Z>`: the root `SHA256SUMS` is stamped at release and is stale on any other commit) rebuilds the six targets from the checkout or from `src/` (inside `src/` it needs `--sums`) and compares each digest and a folder of downloaded binaries; `gh attestation verify <file> --repo <repo>` checks the provenance. The build is reproducible (`-trimpath`, fixed flags, one build script, `scripts/build-binary`). Every hook log line carries the binary's `version`.
* **Migration from 0.4**: `renames` removes the two old plugins when `agent-buenzli` is installed (observed: `p2-verify.md`, both old ids gone from `installed_plugins` and `enabledPlugins`). A 0.4 plugin that stays installed runs its own hooks; the new binary stays silent but for one session-start line naming the command. No tombstone 0.4.x release is published (owner, 2026-12-08).

### Consequences

* Good, because `agent-buenzli` `main` stays small and export-only.
* Good, because Claude Code installs only one folder per version (29 MB in the fixture) and Codex gets a plain git marketplace.
* Bad, because the install source holds each release's binaries and its history grows with every release, and Codex clones the whole history (230 MB for three fixture releases). Open item for the owner after the first release shows the real size: smaller binaries, a periodically squashed history (breaks old pins) or accepting the growth.
* Bad, because `src/` is duplicated in both trees per release, since a Claude `git-subdir` install fetches only its own folder.
* Bad, because Codex users are not pinned to a commit: the Codex marketplace follows `main` of `agent-buenzli-marketplace`, so a push there reaches them with no second step, where Claude users install a reviewed `sha` through the catalogue. This is a trust difference between the two harnesses, accepted; the deploy key for that repo stays only in the owner's publish clone.
* Bad, because `release.yml` and the pin export have never run for real; test them on a private mirror before the first tag.

### Confirmation

`scripts/test/test_build_release_zip.py`, `scripts/test/test_release_workflow.py`, `scripts/test/test_publish_install_source.py`, `harnesses/claude/test/test_build.py` (the placeholder refusal) and `scripts/test/build-binaries-test.sh`, all in `scripts/check`. The live checks are in `p2-verify.md` (maintainers' evidence).

## Pros and Cons of the Options

### A, separate repo

* Good, because the public repo and its export scripts stay unchanged.
* Bad, because a second repo to administer.

### A, `dist` branch

* Good, because one repo.
* Bad, because a plain clone pulls the binary history and the export checks need a new path.

### B, archive source

* Good, because no extra history.
* Bad, because Codex cannot use it, so it needs a git marketplace anyway.

## More Information

Revisit if: the first release shows an install-source size the owner will not accept, or Claude Code stops pinning a `git-subdir` commit.
Growth accepted by the owner (2026-12-09): about 12 MB per release with the real binaries (4.2 MB each, about 1.9 MB compressed). The limit is a fresh Codex marketplace clone of 250 MB; above it the plugin stops shipping binaries and downloads its binary on first use, checked against the `SHA256SUMS` it ships (the mechanism of the Mix package), instead of squashing the history (which breaks old Claude pins).
Answers: the choice of install source (option A, a separate repo) and the open question of the install-source place.
Sources: owner rulings of 2026-12-08, `p2-install-source.md` and `p2-verify.md` (maintainers' evidence).

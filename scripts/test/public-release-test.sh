#!/bin/sh
# Tests for scripts/public-release (core/process/public-release.md sections 4, 5).
# Builds a throwaway private repo with the scripts, a repo list, an allow-list,
# two invented plugins (one release version, `VERSION`), and a public clone of a local bare repo; no real list
# is read (BUENZLI_DENYLIST_LOCAL, BUENZLI_PUBLIC_IDENTITY and BUENZLI_EXPORT_LOG
# point at temp files).
# Cases added for the stamp and the one release tag say what they fail on with
# the change reverted ("revert:").
# Every case runs in a subshell on its own copy of one of two templates
# ("base": nothing released; "released": the first release made and pushed),
# so one regression does not cascade; each line names its case. The cases run in
# four parts beside each other.
# Usage: scripts/test/public-release-test.sh   Exit 0 when every case passes.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT
# a global commit.gpgsign would prompt for a passphrase: a test-only global config with an identity, no signing
printf "[user]\n\tname = Test Host\n\temail = host@example.invalid\n" > "$tmp/gitconfig"
export GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1
: > "$tmp/failed"
case=setup
ok() { echo "ok   [$case] $1"; }
bad() { echo "FAIL [$case] $1"; echo x >> "$tmp/failed"; }

printf 'name-one\nname-two\nbuenzli-denylist-canary\n' > "$tmp/local.txt"
printf 'Public Bot\nbot@example.invalid\n' > "$tmp/ident"
export BUENZLI_DENYLIST_LOCAL="$tmp/local.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/ident"
ev=evidence

# --- the "base" template: private repo, empty bare remote, empty clone -------
d="$tmp/base"; repo="$d/repo"
mkdir -p "$repo/scripts" "$repo/$ev/denylist" "$repo/export" "$repo/docs" "$repo/.claude-plugin" \
  "$repo/pa/.claude-plugin" "$repo/pb/.claude-plugin" "$repo/stacks/elixir/checks"
cp "$here/denylist-scan" "$here/export-stage" "$here/git_env.py" "$here/check-plugin-version" "$here/held_back.py" "$here/md_fence.py" "$here/changelog_sections.py" "$here/public-release" "$repo/scripts/"
# stand-in for scripts/build-binaries (the real one builds six Go targets): its SHA256SUMS is the file
# binaries-src of the repo, so a case changes "the binaries" by editing that file
cat > "$repo/scripts/build-binaries" <<'S'
#!/bin/sh
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$1" && cp "$root/binaries-src" "$1/SHA256SUMS"
S
chmod +x "$repo/scripts/build-binaries"
# stand-in for scripts/check-freshness (the real one asks the network): it logs its arguments, one per line, to
# freshness.args next to the repo; a file freshness.outdated there is an outdated pin, the lines of freshness.exempt
# are exempted pins that need their confirmation
cat > "$repo/scripts/check-freshness" <<'S'
#!/bin/sh
state=$(cd "$(dirname "$0")/../.." && pwd)
printf '%s\n' "$@" > "$state/freshness.args"
git config --get-regexp '^kept\.' > "$state/freshness.config"
[ ! -e "$state/freshness.outdated" ] || { echo "RED go 1.0.0: outdated"; exit 1; }
[ -e "$state/freshness.exempt" ] || exit 0
while read -r name; do
  grep -qxF -e "--confirm-exemption=$name" "$state/freshness.args" || { echo "RED $name: the release needs --confirm-exemption $name"; exit 1; }
done < "$state/freshness.exempt"
S
chmod +x "$repo/scripts/check-freshness"
git -C "$repo" init -q
git -C "$repo" config user.name "Repo Author"
git -C "$repo" config user.email "author@example.invalid"
printf '# private-repo: acme-vault\ncanary-zq7x\n' > "$repo/$ev/denylist/repo-list.txt"
printf 'docs/*\n.claude-plugin/*\npa/*\npb/*\nVERSION\nREADME.md\nCHANGELOG.md\nSHA256SUMS\nharnesses/*\nstacks/elixir/checks/mix.exs\n' > "$repo/export/allow-list.txt"
cat > "$repo/.claude-plugin/marketplace.json" <<'J'
{ "name": "m", "owner": { "name": "o" },
  "plugins": [ { "name": "pa", "source": "./pa" }, { "name": "pb", "source": "./pb" } ] }
J
ver() { printf '{ "name": "%s", "version": "%s" }\n' "$1" "$2" > "$repo/$1/.claude-plugin/plugin.json"; }
# bump X.Y.Z: the one release version in every source (VERSION, both manifests, @version, heading, README marker)
bump() {
  printf '%s\n' "$1" > "$repo/VERSION"; ver pa "$1"; ver pb "$1"
  printf '  @version "%s"\n' "$1" > "$repo/stacks/elixir/checks/mix.exs"
  printf '# Changelog\n\n## v%s (2026-12-05)\n' "$1" > "$repo/CHANGELOG.md"
  printf '<!-- checked: v%s -->\n' "$1" > "$repo/README.md"
}
commit() { git -C "$repo" add -A && git -C "$repo" commit -qm "$1" >/dev/null 2>&1; true; }
regen() { "$repo/scripts/export-stage" --update-manifest >/dev/null 2>&1; commit "manifest $1"; }
bump 0.4.0
printf 'sums-one\n' > "$repo/binaries-src"; cp "$repo/binaries-src" "$repo/SHA256SUMS"
echo 'hook a' > "$repo/pa/hook.sh"; echo 'hook b' > "$repo/pb/hook.sh"
mkdir -p "$repo/harnesses"; echo '[]' > "$repo/harnesses/install-source.json"; echo 'none' > "$repo/harnesses/toolchain-exemptions.txt"
echo 'first doc' > "$repo/docs/a.md"; echo 'old doc' > "$repo/docs/old.md"
commit base; regen base
git -c init.defaultBranch=main init -q --bare "$d/remote.git"
git -c init.defaultBranch=main clone -q "$d/remote.git" "$d/pub" 2>/dev/null

parts=4 part=""
# use NAME TEMPLATE: a fresh copy of the template for one case
use() {
  case=$1
  # a case of another part ends here, before it did anything (every case is a subshell)
  [ -z "$part" ] || [ $(($(printf '%s' "$1" | cksum | cut -d ' ' -f 1) % parts)) = "$part" ] || exit 0
  d="$tmp/case-$1"; repo="$d/repo"; pub="$d/pub"; remote="$d/remote.git"
  cp -a "$tmp/$2" "$d"
  git -C "$pub" remote set-url origin "$remote" 2>/dev/null
  BUENZLI_EXPORT_LOG="$d/exports.log"; export BUENZLI_EXPORT_LOG
}
# rel ARG...: a whole release: the run that waits for the public CI, the push it prints, and the run with --ci-green;
# any other end of the first run (a failure, a dry run, only pins) is the answer. The cases of ci-green call the script itself.
rel() {
  rel_rc=0
  "$repo/scripts/public-release" "$@" >"$d/rel.out" 2>&1 || rel_rc=$?
  cat "$d/rel.out"
  green=$(sed -n 's/^  scripts\/public-release.* --ci-green \([0-9a-f]*\) .*/\1/p' "$d/rel.out")
  [ "$rel_rc" = 0 ] && [ -n "$green" ] || return "$rel_rc"
  push=$(sed -n 's/^  \(git -C .* push .*:refs\/heads\/release\/.*\)$/\1/p' "$d/rel.out")
  [ -z "$push" ] || eval "$push" >/dev/null 2>&1 || return 99
  "$repo/scripts/public-release" --ci-green "$green" "$@" 2>&1
}
# push OUTPUT: runs the push lines of OUTPUT as they are printed, joined ones as one command
push() { eval "$(printf '%s\n' "$1" | sed -n "s/^  \(git -C .* push .*\)$/\1/p")" >/dev/null 2>&1; }
state() { # refs, status, files and log rows: equal before and after = untouched
  git -C "$pub" for-each-ref --format='%(refname) %(objectname)'
  git -C "$pub" status --porcelain --ignored -uall
  find "$pub" -path "$pub/.git" -prune -o -type f -print | sort
  [ -f "$BUENZLI_EXPORT_LOG" ] && wc -l < "$BUENZLI_EXPORT_LOG"
}
ntags() { git -C "$pub" tag --list | wc -l | tr -d ' '; }
ncommits() { git -C "$pub" rev-list --count HEAD 2>/dev/null || echo 0; }
clean() { [ -z "$(git -C "$pub" status --porcelain --ignored -uall)" ]; }

# --- the "released" template: first release made and pushed ----------------
use mk-released base
if ! out=$(rel "$pub" 2>&1) || ! push "$out"; then echo "FAIL template: first release"; exit 1; fi
[ "$(git -C "$remote" for-each-ref --format='%(refname)' | tr '\n' ' ')" = "refs/heads/main refs/tags/v0.4.0 " ] || { echo "FAIL template: the printed lines leave main and the tag"; exit 1; }
git -C "$pub" fetch -q --prune origin
mv "$d" "$tmp/released"

cases() {
# ============================================================================
( use dry-first base
before=$(state)
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'would tag: nothing' && echo "$out" | grep -q 'v0.4.0 and main follow with --ci-green'; then ok "dry run passes and says what waits for the CI"; else bad "$rc $out"; fi
if echo "$out" | grep -q "push origin HEAD:refs/heads/release/v0.4.0$" && ! echo "$out" | grep -q 'refs/tags'; then ok "dry run lists the push of the release branch"; else bad "push line: $out"; fi
if [ "$before" = "$(state)" ] && [ ! -e "$BUENZLI_EXPORT_LOG" ]; then ok "changes nothing, writes no log"; else bad "changed"; fi
)
( use mid-fail base
# README.md is not exported: step 1 passes in the private checkout, step 5 cannot read the clone's README marker
sed -i '/^README.md$/d' "$repo/export/allow-list.txt"; commit noreadme; regen noreadme
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'check-plugin-version: exit 2'; then ok "a failing mid step stops with its status, naming the step"; else bad "$rc $out"; fi
if [ "$(ntags)" = 0 ] && [ "$(ncommits)" = 0 ] && [ "$(ls -A "$pub")" = .git ]; then ok "no tag, no commit, no file left"; else bad "left: $(ntags) $(ncommits) $(ls -A "$pub")"; fi
)
( use first base
priv_head=$(git -C "$repo" rev-parse HEAD)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(ncommits)" = 1 ]; then ok "one commit"; else bad "$rc $(ncommits) $out"; fi
who=$(git -C "$pub" log -1 --format='%an|%ae|%cn|%ce')
if [ "$who" = "Public Bot|bot@example.invalid|Public Bot|bot@example.invalid" ]; then ok "author and committer are the public identity"; else bad "identity: $who"; fi
# revert: the per-plugin loop tags pa--v0.4.0 and pb--v0.4.0
if [ "$(git -C "$pub" tag --list | tr '\n' ' ')" = "v0.4.0 " ]; then ok "one release tag v0.4.0"; else bad "tags: $(git -C "$pub" tag --list)"; fi
if [ "$(git -C "$pub" rev-parse 'v0.4.0^{commit}')" = "$(git -C "$pub" rev-parse HEAD)" ]; then ok "the tag is on HEAD"; else bad "tag target"; fi
# revert: no stamp step leaves nothing to check here; with it, a consistent checkout passes step 1 untouched
if [ -z "$(git -C "$repo" status --porcelain)" ] && [ "$(git -C "$repo" rev-parse HEAD)" = "$priv_head" ]; then ok "a committed, consistent private checkout passes step 1 unchanged"; else bad "private: $(git -C "$repo" status --porcelain)"; fi
tg=$(git -C "$pub" for-each-ref refs/tags --format='%(objecttype) %(taggername) %(taggeremail)' | sort -u)
if [ "$tg" = "tag Public Bot <bot@example.invalid>" ]; then ok "annotated tags, public tagger"; else bad "tagger: $tg"; fi
if echo "$out" | grep -q "git -C '$pub' push origin main &&$" && echo "$out" | grep -q "git -C '$pub' push origin refs/tags/v0.4.0 &&$"; then ok "prints the branch and tag push commands, path quoted"; else bad "push lines: $out"; fi
if echo "$out" | grep -q 'origin has no branch main yet (as of fetch at '; then ok "names the upstream state and the fetch time"; else bad "upstream line: $out"; fi
if [ "$(git -C "$remote" for-each-ref --format='%(refname)')" = refs/heads/release/v0.4.0 ] && clean; then ok "nothing pushed but the release branch (by this test), clone clean"; else bad "pushed or dirty"; fi
)
( use env-config base
# revert: unsetting the whole --local-env-vars list loses both settings
GIT_CONFIG_PARAMETERS="'kept.param=one'" GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=kept.count GIT_CONFIG_VALUE_0=two \
  rel --dry-run "$pub" >/dev/null 2>&1; rc=$?
got=$(sort "$d/freshness.config" 2>/dev/null | tr '\n' ' ')
if [ "$rc" = 0 ] && [ "$got" = "kept.count two kept.param one " ]; then ok "git settings passed through the environment reach the tools"; else bad "$rc $got"; fi
)
( use identity base
out=$(BUENZLI_PUBLIC_IDENTITY="$d/none" rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'identity: '; then ok "a missing public identity is refused"; else bad "$rc $out"; fi
)
( use gitfile base
rm -rf "$pub"; git -c init.defaultBranch=main clone -q --separate-git-dir "$d/sep.git" "$remote" "$pub" 2>/dev/null
before=$(git -C "$pub" for-each-ref; ls "$d/sep.git/refs/heads" "$d/sep.git/refs/tags")
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q "must be its own folder" && [ "$before" = "$(git -C "$pub" for-each-ref; ls "$d/sep.git/refs/heads" "$d/sep.git/refs/tags")" ]; then ok "a clone whose .git is a file is refused; its git dir is untouched"; else bad "$rc $out"; fi
)
( use noremote base
git -C "$pub" remote remove origin
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'no remote configured' && ! echo "$out" | grep -q 'git -C .* push' && [ "$(ntags)" = 1 ]; then ok "no remote: release made, push lines left out with a note"; else bad "$rc $out"; fi
)
( use tree-not-logged base
mv "$repo/scripts/export-stage" "$repo/scripts/export-stage.real"
# shellcheck disable=SC2016 # reason: writes a script; its $0, $@ and $? must stay literal
printf '#!/bin/sh\n"$(dirname "$0")/export-stage.real" "$@" || exit $?\n: > "$BUENZLI_EXPORT_LOG"\n' > "$repo/scripts/export-stage"
chmod +x "$repo/scripts/export-stage"; commit wrapper
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'committed tree is not a logged tree' && [ "$(ncommits)" = 0 ] && [ "$(ntags)" = 0 ]; then ok "a committed tree missing from the log stops the run, commit undone"; else bad "$rc $out"; fi
)
( use private-dirty base
echo edit >> "$repo/docs/a.md"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'private: .*uncommitted'; then ok "uncommitted private changes are refused"; else bad "$rc $out"; fi
)
( use commit-flag released
out=$(rel --commit HEAD~1 "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'HEAD is not --commit'; then ok "--commit refuses another HEAD"; else bad "$rc $out"; fi
out=$(rel --commit "$(git -C "$repo" rev-parse HEAD)" "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release'; then ok "--commit with the HEAD sha passes"; else bad "$rc $out"; fi
)
# ============================================================================
( use noop released
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release' && [ "$(ncommits)" = 1 ] && [ "$(ntags)" = 1 ]; then ok "a re-run with nothing new is a no-op"; else bad "$rc $out"; fi
if echo "$out" | grep -q 'upstream origin/main at .* (as of fetch at ' && echo "$out" | grep -q 'release tag v0.4.0 is on the remote'; then ok "names the upstream sha and the remote's tags"; else bad "report: $out"; fi
)
( use next released
git -C "$repo" rm -q docs/old.md; echo 'hook a2' > "$repo/pa/hook.sh"; bump 0.4.1; commit next; regen next
before=$(state)
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'v0.4.1 and main follow' && echo "$out" | grep -q 'push origin HEAD:refs/heads/release/v0.4.1$' && [ "$before" = "$(state)" ]; then ok "dry run names the tag to come and the branch, changes nothing"; else bad "$rc $out"; fi
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(ncommits)" = 2 ]; then ok "one more commit"; else bad "$rc $out"; fi
if [ ! -e "$pub/docs/old.md" ] && ! git -C "$pub" cat-file -e HEAD:docs/old.md 2>/dev/null; then ok "a deleted file is removed"; else bad "old.md"; fi
if [ "$(git -C "$pub" tag --list | tr '\n' ' ')" = "v0.4.0 v0.4.1 " ] && [ "$(git -C "$pub" rev-parse 'v0.4.1^{commit}')" = "$(git -C "$pub" rev-parse HEAD)" ]; then ok "one version: v0.4.1 on HEAD, v0.4.0 kept"; else bad "tags: $(git -C "$pub" tag --list)"; fi
if echo "$out" | grep -q "diff --stat origin/main HEAD"; then ok "review line diffs against the upstream"; else bad "review: $out"; fi
)
( use unpushed-tag released
echo 'hook a2' > "$repo/pa/hook.sh"; bump 0.4.1; commit bump; rel "$pub" >/dev/null 2>&1
git -C "$pub" push -q origin main 2>/dev/null
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'release tag v0.4.1: the remote lacks it (never pushed' && echo "$out" | grep -q 'push origin refs/tags/v0.4.1 &&$' \
  && ! echo "$out" | grep -q 'push origin main'; then ok "local tags the remote lacks get a push line, the pushed branch none"; else bad "$rc $out"; fi
)
( use stamp released
# revert: without the stamp step the stale manifest is exported and step 5 fails after staging, the private checkout unstamped
echo 'doc 2' > "$repo/docs/a.md"; ver pb 0.4.2; commit stale
before=$(state)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'check-plugin-version --stamp: .*pb/.claude-plugin/plugin.json.*commit the stamp, then rerun'; then ok "a stale plugin.json is stamped and the run stops (exit 1), naming the file"; else bad "$rc $out"; fi
if grep -q '"version": "0.4.0"' "$repo/pb/.claude-plugin/plugin.json" && [ "$(git -C "$repo" status --porcelain)" = " M pb/.claude-plugin/plugin.json" ]; then ok "the stamp is left uncommitted in the private checkout"; else bad "private: $(git -C "$repo" status --porcelain)"; fi
if [ "$before" = "$(state)" ]; then ok "before staging and logging: clone and log untouched"; else bad "clone or log changed"; fi
git -C "$repo" commit -qam stamp; regen stamp
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(ncommits)" = 2 ]; then ok "after the owner commits the stamp, the rerun releases"; else bad "rerun: $rc $out"; fi
)
( use stamp-space released
# revert: the list cut from `git status --porcelain` shows the path quoted ("p c/.claude-plugin/plugin.json")
mkdir -p "$repo/p c/.claude-plugin"; printf '{ "name": "pc", "version": "0.3.0" }\n' > "$repo/p c/.claude-plugin/plugin.json"
cat > "$repo/.claude-plugin/marketplace.json" <<'J'
{ "name": "m", "owner": { "name": "o" },
  "plugins": [ { "name": "pa", "source": "./pa" }, { "name": "pb", "source": "./pb" }, { "name": "pc", "source": "./p c" } ] }
J
commit spaced
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'check-plugin-version --stamp: stamped p c/.claude-plugin/plugin.json; commit the stamp'; then ok "a stamped path with a space is named unquoted"; else bad "$rc $out"; fi
)
( use stamp-dry released
# revert: without the dry-run check the stale manifest reaches the clone copy and step 5 names it there; with --stamp on a dry run the private file changes
ver pb 0.4.2; commit stale
before=$(state); pbefore=$(cat "$repo/pb/.claude-plugin/plugin.json")
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'dry run: the stamp would change' && echo "$out" | grep -q 'pb/.claude-plugin/plugin.json: 0.4.2 != 0.4.0'; then ok "dry run reports what the stamp would change (exit 1)"; else bad "$rc $out"; fi
if [ -z "$(git -C "$repo" status --porcelain)" ] && [ "$pbefore" = "$(cat "$repo/pb/.claude-plugin/plugin.json")" ] && [ "$before" = "$(state)" ]; then ok "dry run writes nothing in the private checkout, the clone or the log"; else bad "changed: $(git -C "$repo" status --porcelain)"; fi
)
( use unreleased-heading base
printf '# Changelog\n\n## v0.4.0 (unreleased)\n' > "$repo/CHANGELOG.md"; commit unreleased; regen unreleased
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'still (unreleased)' && [ "$(ntags)" = 0 ] && [ "$(ncommits)" = 0 ]; then ok "an (unreleased) heading in the clone stops step 5 (exit 1), no tag, no commit"; else bad "$rc $out"; fi
)
( use no-upgrading base
printf '# Changelog\n\n## v0.4.0 (2026-12-05)\n\n- x\n\n## v0.3.0 (2026-12-01)\n' > "$repo/CHANGELOG.md"; commit noupgrading; regen noupgrading
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q "has no '### Upgrading from 0.3.0' section" && [ "$(ntags)" = 0 ] && [ "$(ncommits)" = 0 ]; then ok "a release without its upgrading section stops step 5 (exit 1), no tag, no commit"; else bad "$rc $out"; fi
)
( use unstampable base
printf '<!-- checked: v0.3.9 -->\n' > "$repo/README.md"; commit readme; regen readme
before=$(state)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'README.md: 0.3.9 != 0.4.0' && echo "$out" | grep -q 'check-plugin-version --stamp: exit 1' \
  && [ -z "$(git -C "$repo" status --porcelain)" ] && [ "$before" = "$(state)" ]; then ok "a source the stamp does not write stops step 1 (exit 1), nothing staged"; else bad "$rc $out"; fi
)
( use restore-keeps released
echo 'doc 2' > "$repo/docs/a.md"; commit doc2; rel "$pub" >/dev/null 2>&1
head=$(git -C "$pub" rev-parse HEAD)
echo 'doc 3' > "$repo/docs/a.md"; printf '# Changelog\n\n## v0.4.0 (unreleased)\n' > "$repo/CHANGELOG.md"; commit unreleased
rel "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 1 ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] && [ "$(ncommits)" = 2 ]; then ok "restore keeps an unpushed export commit"; else bad "$rc $(ncommits)"; fi
)
( use version-guard released
# revert: M7 (the step-6 regex loosened to `grep -Eq '.*'`) tags "v0.4.1 x"; M14 (`|| true` on the read) tags "v"
# Step 1 and step 5 are stubbed to pass, so only step 6 stands between a bad VERSION and the tag name.
mv "$repo/scripts/check-plugin-version" "$repo/scripts/check-plugin-version.real"
printf '#!/bin/sh\nexit 0\n' > "$repo/scripts/check-plugin-version"
chmod +x "$repo/scripts/check-plugin-version"
echo 'hook b2' > "$repo/pb/hook.sh"; printf '0.4.1 x\n' > "$repo/VERSION"; commit badver; regen badver
head=$(git -C "$pub" rev-parse HEAD)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'tags: VERSION in the clone is not X.Y.Z\[-pre\]' && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] \
  && [ "$(git -C "$pub" tag --list | tr '\n' ' ')" = "v0.4.0 " ] && clean; then ok "a malformed VERSION in the clone is refused (exit 2), no tag, HEAD restored"; else bad "$rc $(git -C "$pub" tag --list) $out"; fi
: > "$repo/VERSION"; commit emptyver; regen emptyver
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'tags: cannot read VERSION in the clone' && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] \
  && [ "$(git -C "$pub" tag --list | tr '\n' ' ')" = "v0.4.0 " ] && clean; then ok "an empty VERSION in the clone is refused (exit 2), no tag, HEAD restored"; else bad "$rc $(git -C "$pub" tag --list) $out"; fi
)
( use tag-rollback released
# revert: the old per-plugin loop creates pa--v0.4.1/pb--v0.4.1, never v0.4.1, so the scan wrapper never fails
mv "$repo/scripts/denylist-scan" "$repo/scripts/denylist-scan.real"
# shellcheck disable=SC2016 # reason: writes a script; its $2 and $0 must stay literal
printf '#!/bin/sh\n[ -z "$(git -C "$2" tag -l v0.4.1)" ] || { echo "stub hit"; exit 1; }\nexec "$(dirname "$0")/denylist-scan.real" "$@"\n' > "$repo/scripts/denylist-scan"
chmod +x "$repo/scripts/denylist-scan"
bump 0.4.1; echo 'hook b2' > "$repo/pb/hook.sh"; commit bump; regen bump
"$repo/scripts/public-release" "$pub" >/dev/null 2>&1; head=$(git -C "$pub" rev-parse HEAD)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'denylist-scan --public-repo (tags): exit 1' && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] \
  && [ "$(git -C "$pub" tag --list | tr '\n' ' ')" = "v0.4.0 " ] && clean; then ok "a failure after the tag deletes this run's tag only, HEAD restored"; else bad "$rc $(git -C "$pub" tag --list) $out"; fi
)
( use dirty-clone released
echo stray > "$pub/stray.txt"
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'clone: .*untracked or ignored' && [ -e "$pub/stray.txt" ]; then ok "a dirty clone is refused"; else bad "$rc $out"; fi
)
( use stale-ref released
echo 'doc 2' > "$repo/docs/a.md"; commit doc2; rel "$pub" >/dev/null 2>&1; git -C "$pub" push -q origin main 2>/dev/null
git -C "$pub" reset -q --hard HEAD~1; git -C "$pub" update-ref refs/remotes/origin/main HEAD
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'upstream: .*pull --ff-only'; then ok "the fetch shows the remote is ahead: refused"; else bad "$rc $out"; fi
git -C "$pub" update-ref refs/remotes/origin/main HEAD
out=$(rel --dry-run --no-fetch "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q '(as of the last fetch (--no-fetch))'; then ok "--no-fetch says its upstream is as of the last fetch"; else bad "$rc $out"; fi
)
( use missing-ref released
git -C "$pub" update-ref -d refs/remotes/origin/main
out=$(rel --no-fetch "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'run git fetch origin first'; then ok "--no-fetch with no tracking ref: a real run refuses"; else bad "$rc $out"; fi
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release'; then ok "with the fetch the ref is back and the run is a no-op"; else bad "$rc $out"; fi
)
( use l12-remote released
git clone -q "$remote" "$d/other" 2>/dev/null; echo extra > "$d/other/extra.md"; git -C "$d/other" add extra.md
git -C "$d/other" -c user.name=Host -c user.email=host@example.invalid commit -qm extra; git -C "$d/other" push -q origin main 2>/dev/null
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'refs/remotes/origin/main: it is on the remote' && ! echo "$out" | grep -q 'update-ref -d'; then ok "a non-export commit on the remote is refused: port it, not hide it"; else bad "$rc $out"; fi
)
( use l12-local released
c=$(git -C "$pub" commit-tree "$(git -C "$pub" mktree </dev/null)" -p HEAD -m x)
git -C "$pub" tag foreign "$c"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'refs/tags/foreign: a tag not made by an export'; then ok "a tag reaching a non-export commit is refused"; else bad "tag: $rc $out"; fi
git -C "$pub" tag -d foreign >/dev/null; git -C "$pub" branch side "$c"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'refs/heads/side: a local branch'; then ok "a local branch reaching one is refused"; else bad "branch: $rc $out"; fi
git -C "$pub" branch -D side >/dev/null; git -C "$pub" reset -q --hard "$c"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'checked-out branch is not an export' && ! echo "$out" | grep -q 'branch -D main'; then ok "a hand commit on the checked-out branch: save and reset, never delete"; else bad "head: $rc $out"; fi
git -C "$pub" reset -q --hard HEAD~1; git -C "$pub" tag treetag "$(git -C "$pub" rev-parse 'HEAD^{tree}')"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'refs/tags/treetag does not point at a commit'; then ok "a tag on a non-commit is refused"; else bad "treetag: $rc $out"; fi
)
( use fetch-fails released
git -C "$pub" remote set-url origin "$d/gone.git"
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'fetch: fetch from origin failed; rerun when it works, or pass --no-fetch'; then ok "a failed fetch refuses a real run"; else bad "$rc $out"; fi
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'warning: fetch from origin failed' && echo "$out" | grep -q 'push state unknown: as of the last fetch at [0-9a-f]\{12\}$'; then ok "a dry run warns and says the push state is unknown"; else bad "dry: $rc $out"; fi
)
( use no-fetch released
out=$(rel --no-fetch "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release: .*push state unknown: as of the last fetch at [0-9a-f]\{12\}$' \
  && ! echo "$out" | grep -q 'nothing is waiting to be pushed' && echo "$out" | grep -q 'release tag v0.4.0 has a local tag; on the remote: not checked'; then ok "--no-fetch: verdict says push state unknown, tags not checked"; else bad "$rc $out"; fi
)
( use tags-remote released
git -C "$pub" fetch -q origin; git clone -q "$remote" "$d/other" 2>/dev/null
git -C "$d/other" -c user.name="Public Bot" -c user.email=bot@example.invalid tag -a v0.4.1 -m "v0.4.1" HEAD
git -C "$d/other" push -q origin refs/tags/v0.4.1 2>/dev/null
echo 'hook a2' > "$repo/pa/hook.sh"; bump 0.4.1; commit bump
head=$(git -C "$pub" rev-parse HEAD)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'the remote has release tag v0.4.1 but the clone does not' && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] \
  && ! git -C "$pub" rev-parse -q --verify refs/tags/v0.4.1 >/dev/null; then ok "the fetch brings no tags; a remote-only current tag is refused"; else bad "remote-only: $rc $out"; fi
)
( use tags-differ released
git -C "$pub" -c user.name="Public Bot" -c user.email=bot@example.invalid tag -f -a v0.4.0 -m "again" HEAD >/dev/null
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'release tag v0.4.0 differs between the clone and the remote'; then ok "a tag that differs from the remote's is refused"; else bad "$rc $out"; fi
)
( use l12-two released
t=$(git -C "$pub" mktree </dev/null)
c1=$(git -C "$pub" commit-tree "$t" -m one); c2=$(git -C "$pub" commit-tree "$t" -m two)
git -C "$pub" branch side1 "$c1"; git -C "$pub" tag stray2 "$c2"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'refs/heads/side1: ' && echo "$out" | grep -q 'refs/tags/stray2: '; then ok "two unrelated bad commits: both refs named"; else bad "$rc $out"; fi
)

# --- the export log is the private repo's own export/exports.log -------------
# Each case unsets the override and gives HOME to a temp folder, so the real old log is never read.
repolog() { unset BUENZLI_EXPORT_LOG; HOME="$d/home"; export HOME; mkdir -p "$HOME/.config/agent-buenzli"; rlog="$repo/export/exports.log"; }
phead() { git -C "$repo" rev-parse HEAD; }
( use log-committed base; repolog
before=$(phead)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(wc -l < "$rlog")" = 1 ] && git -C "$repo" log -1 --format=%s | grep -q '^export log: ' \
  && [ "$(git -C "$repo" show --name-only --format= HEAD)" = "export/exports.log" ] && [ "$(git -C "$repo" rev-list --count "$before..HEAD")" = 1 ] \
  && [ -z "$(git -C "$repo" status --porcelain)" ]; then ok "log committed: one commit holding only export/exports.log"; else bad "$rc $out"; fi
)
( use dirty-log base; repolog
rel "$pub" >/dev/null 2>&1; echo 'junk' >> "$rlog"
h=$(git -C "$pub" rev-parse HEAD); ph=$(phead)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'export log: uncommitted changes in export/exports.log; commit or restore it first' \
  && [ "$(git -C "$pub" rev-parse HEAD)" = "$h" ] && clean && [ "$(phead)" = "$ph" ]; then ok "dirty log refused, clone untouched"; else bad "$rc $out"; fi
)
( use dry-log base; repolog
push "$(rel "$pub" 2>&1)"; echo 'doc 2' > "$repo/docs/a.md"; commit doc2
ph=$(phead); sum=$(cksum < "$rlog")
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'would commit export/exports.log' && [ "$(phead)" = "$ph" ] && [ "$sum" = "$(cksum < "$rlog")" ] \
  && [ -z "$(git -C "$repo" status --porcelain)" ]; then ok "dry run commits nothing and leaves the log bytes"; else bad "$rc $out"; fi
)
( use log-fail-later base; repolog
printf '# Changelog\n\n## v0.4.0 (unreleased)\n' > "$repo/CHANGELOG.md"; commit unreleased; regen unreleased
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && git -C "$repo" log -1 --format=%s | grep -q '^export log: ' && [ "$(ncommits)" = 0 ] && [ "$(ntags)" = 0 ] && clean; then ok "a failure after staging keeps the log commit; the clone is back at its old HEAD"; else bad "$rc $out"; fi
bump 0.4.0; commit fixed; regen fixed
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(ncommits)" = 1 ] && [ -z "$(git -C "$repo" status --porcelain)" ]; then ok "the rerun without the fault passes"; else bad "rerun: $rc $out"; fi
)
( use old-log-merge released; repolog
# the clone's tree is only in the old per-machine log (a release made elsewhere)
cp "$d/exports.log" "$HOME/.config/agent-buenzli/exports.log"
echo 'doc 2' > "$repo/docs/a.md"; commit doc2
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'merged 1 row(s)' && [ "$(ncommits)" = 2 ] && [ -z "$(git -C "$repo" status --porcelain)" ]; then ok "old log rows are merged before the history check, so the clone passes"; else bad "$rc $out"; fi
)
( use old-log-dry released; repolog
# a dry run merges the old log into its COPY, so its history check sees what the real run would
cp "$d/exports.log" "$HOME/.config/agent-buenzli/exports.log"
echo 'doc 2' > "$repo/docs/a.md"; commit doc2
ph=$(phead); h=$(git -C "$pub" rev-parse HEAD)
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'merged 1 row(s)' && [ ! -e "$rlog" ] && [ "$(phead)" = "$ph" ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$h" ] \
  && [ -z "$(git -C "$repo" status --porcelain)" ]; then ok "a dry run merges the old log into its copy: exit 0, repo log and HEADs unchanged"; else bad "$rc $out"; fi
)
( use commit-fails base; repolog
printf '#!/bin/sh\nexit 1\n' > "$repo/.git/hooks/pre-commit"; chmod +x "$repo/.git/hooks/pre-commit"
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'cannot commit export/exports.log' && [ -z "$(git -C "$repo" status --porcelain -- export/exports.log)" ] && [ ! -e "$rlog" ]; then ok "a failed log commit leaves nothing staged"; else bad "$rc $out $(git -C "$repo" status --porcelain)"; fi
rm -f "$repo/.git/hooks/pre-commit"
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "the rerun is not refused for the earlier failure"; else bad "rerun: $rc $out"; fi
)
( use noop-rerun base; repolog
rel "$pub" >/dev/null 2>&1
ph=$(phead); sum=$(cksum < "$rlog")
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(phead)" = "$ph" ] && [ "$sum" = "$(cksum < "$rlog")" ] && [ -z "$(git -C "$repo" status --porcelain)" ]; then ok "a rerun with nothing new adds no log row and no private commit"; else bad "$rc $out"; fi
)
( use fail-before-commit released; repolog
cp "$d/exports.log" "$HOME/.config/agent-buenzli/exports.log"
echo stray > "$pub/stray.txt"
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && [ ! -e "$rlog" ]; then ok "a refusal before the log commit leaves no merged log behind"; else bad "$rc $out"; fi
)

# --- the freshness of the pins, right after the version stamp ----------------
( use freshness-red released
# revert: without the check the outdated pin is released
echo 'doc 2' > "$repo/docs/a.md"; commit doc2; : > "$d/freshness.outdated"
before=$(state); ph=$(git -C "$repo" rev-parse HEAD)
for mode in "" --dry-run; do
  out=$(rel ${mode:+"$mode"} "$pub" 2>&1); rc=$?
  if [ "$rc" = 1 ] && echo "$out" | grep -q '^RED go 1.0.0' && echo "$out" | grep -q 'check-freshness --release: exit 1; stopped' \
    && [ "$before" = "$(state)" ] && [ "$(git -C "$repo" rev-parse HEAD)" = "$ph" ]; then ok "an outdated pin stops the run before staging${mode:+ ($mode)}"; else bad "$mode $rc $out"; fi
done
)
( use freshness-exempt base
# revert: a run that does not pass the option on never gets past the exemption
printf 'ubuntu\nactions/checkout\n' > "$d/freshness.exempt"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'the release needs --confirm-exemption ubuntu'; then ok "an exemption needs its confirmation"; else bad "$rc $out"; fi
out=$(rel --dry-run --confirm-exemption ubuntu --confirm-exemption actions/checkout "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(cat "$d/freshness.args")" = "--release
--confirm-exemption=ubuntu
--confirm-exemption=actions/checkout
$repo" ]; then ok "each confirmation is passed on with --release and this checkout"; else bad "$rc $(cat "$d/freshness.args") $out"; fi
out=$(rel --dry-run --confirm-exemption "a 'b" "$pub" 2>&1); rc=$?
if grep -qxF -e "--confirm-exemption=a 'b" "$d/freshness.args"; then ok "a name with a space and a quote stays one argument"; else bad "$rc $(cat "$d/freshness.args") $out"; fi
out=$(rel "$pub" --confirm-exemption 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q '^usage: '; then ok "--confirm-exemption without a name is a usage error"; else bad "$rc $out"; fi
)
( use freshness-pin-export released
# the second run of a release: the pin commit, no new version, and a pin that turned red since the tag
echo 'pin' > "$repo/docs/a.md"; commit pin; printf 'ubuntu\nmacos\ngo\n' > "$d/freshness.exempt"
before=$(state)
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && [ "$before" = "$(state)" ]; then ok "the pin export with a pin gone red is refused without the confirmation"; else bad "$rc $out"; fi
out=$(rel --confirm-exemption go "$pub" 2>&1); rc=$?
# revert: confirming only the new exemption is not enough while the runner images have theirs
if [ "$rc" = 1 ] && [ "$before" = "$(state)" ]; then ok "the pin export is refused while another exemption is unconfirmed"; else bad "$rc $out"; fi
out=$(rel --confirm-exemption ubuntu --confirm-exemption macos --confirm-exemption go "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(ncommits)" = 2 ] && [ "$(ntags)" = 1 ]; then ok "the pin export with a pin gone red passes with a confirmed exemption"; else bad "$rc $out"; fi
)

# --- the source tag: the exported commit of the private repo -----------------
stag() { git -C "$repo" rev-parse -q --verify "refs/tags/$1^{commit}"; }
( use source-tag base; repolog
src=$(phead); before=$(git -C "$repo" for-each-ref)
out=$(rel --dry-run "$pub" 2>&1); rc=$?
# revert: a dry run that tags for real changes the refs
if [ "$rc" = 0 ] && ! echo "$out" | grep -q 'source tag\|source commit' && [ "$before" = "$(git -C "$repo" for-each-ref)" ]; then ok "a dry run before the CI makes no source tag"; else bad "$rc $out"; fi
out=$(rel "$pub" 2>&1); rc=$?
# the run that tags exports the export-log commit of the run before it: the same export
if [ "$rc" = 0 ] && [ "$(phead)" != "$src" ] && [ "$(stag v0.4.0)" = "$(phead)" ] && [ "$(git -C "$repo" diff --name-only "$src" v0.4.0)" = export/exports.log ]; then ok "source tag on the commit whose export was green"; else bad "$rc $src $(stag v0.4.0) $out"; fi
if [ "$(git -C "$repo" for-each-ref refs/tags --format='%(objecttype) %(taggername) %(taggeremail)')" = "tag Repo Author <author@example.invalid>" ]; then ok "annotated, under the checkout's own identity"; else bad "tagger"; fi
if echo "$out" | grep -q "source tag v0.4.0 created on the exported commit .*never push it"; then ok "the report says the source tag stays local"; else bad "$out"; fi
)
( use source-tag-other released
bump 0.4.1; commit bump; git -C "$repo" tag v0.4.1 HEAD~1
before=$(state); refs=$(git -C "$repo" for-each-ref)
for mode in --dry-run ""; do
  out=$(rel ${mode:+"$mode"} "$pub" 2>&1); rc=$?
  if [ "$rc" = 2 ] && echo "$out" | grep -q 'source-tag: the tag v0.4.1 of this checkout is not on the exported commit' \
    && [ "$before" = "$(state)" ] && [ "$refs" = "$(git -C "$repo" for-each-ref)" ]; then ok "a source tag on another commit is refused before staging${mode:+ ($mode)}"; else bad "$mode $rc $out"; fi
done
git -C "$repo" tag -f v0.4.1 "$(git -C "$repo" rev-parse 'HEAD^{tree}')" >/dev/null
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'source-tag: ' && [ "$before" = "$(state)" ]; then ok "a source tag on no commit is refused too"; else bad "$rc $out"; fi
)
( use source-tag-pin-export released
# revert: a refusal that does not look at the clone's tag stops every pin export
old=$(stag v0.4.0); echo pin > "$repo/docs/a.md"; commit pin
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ -n "$old" ] && [ "$(ncommits)" = 2 ] && [ "$(stag v0.4.0)" = "$old" ] && [ "$(phead)" != "$old" ]; then ok "the pin export after the release passes with the tag on the older commit"; else bad "$rc $old $out"; fi
# without the fetch only the clone's own tag tells that the release was made
out=$(rel --dry-run --no-fetch "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && ! echo "$out" | grep -q 'source tag'; then ok "so does a run that cannot see the remote's tags"; else bad "$rc $out"; fi
)
( use source-tag-remote-only released
# revert: a refusal that does not look at the remote's tags tells the owner to delete the source tag of a published release
old=$(stag v0.4.0); echo pin > "$repo/docs/a.md"; commit pin; git -C "$pub" tag -d v0.4.0 >/dev/null
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'the remote has release tag v0.4.0 but the clone does not' && ! echo "$out" | grep -q 'source-tag:' \
  && [ -n "$old" ] && [ "$(stag v0.4.0)" = "$old" ]; then ok "a release tag only the remote has asks for the fetch, not for deleting the source tag"; else bad "$rc $old $out"; fi
)
( use source-tag-signal released
# a git that ends the run right after the tag is written; revert: the tag stays when it is noted only afterwards.
# The hook refuses every tag change; revert: a removal that runs hooks leaves the source tag
bump 0.4.1; commit bump; "$repo/scripts/public-release" "$pub" >/dev/null 2>&1; mkdir "$d/bin"; real=$(command -v git); head=$(git -C "$pub" rev-parse HEAD)
printf '#!/bin/sh\n! grep -q refs/tags/\n' > "$repo/.git/hooks/reference-transaction"; chmod +x "$repo/.git/hooks/reference-transaction"
for where in "$repo" "$pub"; do
  # shellcheck disable=SC2016 # reason: writes a script; its variables must stay literal
  printf '#!/bin/sh\nrc=0; %s "$@" || rc=$?\ncase "$1 $2 $* " in "-C %s "*" tag -a "*) kill -TERM "$PPID" ;; esac\nexit $rc\n' "$real" "$where" > "$d/bin/git"
  chmod +x "$d/bin/git"
  out=$(PATH="$d/bin:$PATH" rel "$pub" 2>&1); rc=$?
  if [ "$rc" = 2 ] && echo "$out" | grep -q 'interrupted: signal received' && [ -z "$(stag v0.4.1)" ] && [ -n "$(stag v0.4.0)" ] \
    && [ "$(git -C "$pub" tag --list)" = v0.4.0 ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] && clean; then
    ok "a failure after the $([ "$where" = "$pub" ] && echo release || echo source) tag removes it"; else bad "$where $rc $(git -C "$repo" tag) $(git -C "$pub" tag) $out"; fi
done
)
( use source-tag-raced released
# a git that finds the tag made by someone else just before the run's own; revert: the restore deletes that foreign tag
bump 0.4.1; commit bump; "$repo/scripts/public-release" "$pub" >/dev/null 2>&1; mkdir "$d/bin"; real=$(command -v git); head=$(git -C "$pub" rev-parse HEAD); other=$(git -C "$repo" rev-parse HEAD~1)
# shellcheck disable=SC2016 # reason: writes a script; its variables must stay literal
printf '#!/bin/sh\ncase "$1 $2 $* " in "-C %s "*" tag -a "*) %s -C "$2" tag v0.4.1 %s ;; esac\nexec %s "$@"\n' "$repo" "$real" "$other" "$real" > "$d/bin/git"
chmod +x "$d/bin/git"
out=$(PATH="$d/bin:$PATH" rel "$pub" 2>&1); rc=$?
if [ "$rc" != 0 ] && echo "$out" | grep -q 'source-tag: git tag: exit' && [ "$(stag v0.4.1)" = "$other" ] \
  && [ "$(git -C "$pub" tag --list)" = v0.4.0 ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] && clean; then
  ok "a source tag that appears during the run fails it, stays, and the clone is restored"; else bad "$rc $(git -C "$repo" tag) $(git -C "$pub" tag) $out"; fi
)
( use source-tag-kept released
# revert: a restore that deletes the tag of the version whoever made it; the scan fails once the clone has its tag
mv "$repo/scripts/denylist-scan" "$repo/scripts/denylist-scan.real"
# shellcheck disable=SC2016 # reason: writes a script; its $2 and $0 must stay literal
printf '#!/bin/sh\n[ -z "$(git -C "$2" tag -l v0.4.1)" ] || exit 1\nexec "$(dirname "$0")/denylist-scan.real" "$@"\n' > "$repo/scripts/denylist-scan"
chmod +x "$repo/scripts/denylist-scan"; bump 0.4.1; commit bump; git -C "$repo" tag v0.4.1
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '(tags): exit 1' && [ "$(stag v0.4.1)" = "$(phead)" ]; then ok "a failure keeps a tag that was there before"; else bad "$rc $out"; fi
)
( use source-tag-same released
bump 0.4.1; commit bump; git -C "$repo" tag v0.4.1
"$repo/scripts/public-release" "$pub" >/dev/null 2>&1; green=$(git -C "$pub" rev-parse HEAD); git -C "$pub" push -q origin "$green:refs/heads/release/v0.4.1" 2>/dev/null
for mode in --dry-run ""; do
  out=$("$repo/scripts/public-release" --ci-green "$green" ${mode:+"$mode"} "$pub" 2>&1); rc=$?
  if [ "$rc" = 0 ] && echo "$out" | grep -q 'source tag v0.4.1 is already on the exported commit' && ! echo "$out" | grep -q 'would tag the source' \
    && [ "$(git -C "$repo" cat-file -t v0.4.1)" = commit ]; then ok "a source tag on the same commit is kept and reported${mode:+ ($mode)}"; else bad "$mode $rc $out"; fi
done
)
( use source-tag-unsigned base
# revert: without the overrides git asks gpg.program for a signature, or the hook refuses the tag
git -C "$repo" config tag.gpgSign true; git -C "$repo" config tag.forceSignAnnotated true; git -C "$repo" config gpg.program false
printf '#!/bin/sh\n! grep -q refs/tags/\n' > "$repo/.git/hooks/reference-transaction"; chmod +x "$repo/.git/hooks/reference-transaction"
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ -n "$(stag v0.4.0)" ] && ! git -C "$repo" cat-file tag v0.4.0 | grep -q 'BEGIN '; then ok "tag.gpgSign=true makes no signed tag, and no hook runs"; else bad "$rc $out"; fi
)

# --- SHA256SUMS in the stamp, the placeholder refusal (ADR 0007) -------------
( use sums-stage base
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "dry run with matching SHA256SUMS passes"; else bad "$rc $out"; fi
rel "$pub" >/dev/null 2>&1
if [ "$(git -C "$pub" show HEAD:SHA256SUMS)" = "sums-one" ]; then ok "SHA256SUMS is exported to the root of the clone"; else bad "not in the export"; fi
)
( use sums-stale base
printf 'sums-two\n' > "$repo/binaries-src"; commit newsums
before=$(state)
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'SHA256SUMS differs from a fresh build' && [ "$before" = "$(state)" ] && [ "$(cat "$repo/SHA256SUMS")" = "sums-one" ]; then ok "dry run: a stale SHA256SUMS exits 1 and writes nothing"; else bad "$rc $out"; fi
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'stamped SHA256SUMS; commit the stamp, then rerun' && [ "$(cat "$repo/SHA256SUMS")" = "sums-two" ] \
  && [ "$(ncommits)" = 0 ] && [ ! -e "$BUENZLI_EXPORT_LOG" ]; then ok "a stale SHA256SUMS is stamped, then exit 1 before anything is staged or logged"; else bad "$rc $out"; fi
commit stamp; regen stamp
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "after the stamp is committed the run goes through"; else bad "$rc $out"; fi
)
( use sums-missing base
git -C "$repo" rm -q SHA256SUMS; commit nosums
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'SHA256SUMS'; then ok "a missing SHA256SUMS exits 1"; else bad "$rc $out"; fi
)
( use sums-untracked base
git -C "$repo" rm -q --cached SHA256SUMS; git -C "$repo" commit -qm untrack
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'not committed'; then ok "an untracked SHA256SUMS (not exported) is refused"; else bad "$rc $out"; fi
)
( use placeholder released
cp "$pub/.claude-plugin/marketplace.json" "$d/catalogue.before"
cat > "$repo/.claude-plugin/marketplace.json" <<'J'
{ "name": "m", "owner": { "name": "o" }, "renames": { "old": "pa" },
  "plugins": [ { "name": "pa", "source": { "source": "git-subdir", "url": "https://example.invalid/x.git", "path": "p", "ref": "main",
  "sha": "0000000000000000000000000000000000000000" } } ] }
J
echo 'more' >> "$repo/docs/a.md"
# the release is a new version, and 0.5 no longer carries the 0.4 plugin folders the kept catalogue points at: those
# stay at 0.4.0 in the clone (step 5's version check must skip exactly them); the README has an Install section
bump 0.5.0
printf '{ "sha": "0000000000000000000000000000000000000000" }\n' > "$repo/harnesses/install-source.json"
git -C "$repo" rm -rqf pa pb; sed -i '/^pa\/\*$/d;/^pb\/\*$/d' "$repo/export/allow-list.txt"
printf '\n## Install\n\nclaude plugin install agent-buenzli\n' >> "$repo/README.md"
commit placeholder; regen placeholder
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q "placeholder pin: the public clone's own file is kept"; then ok "dry run keeps the clone's catalogue and says so"; else bad "$rc $out"; fi
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && cmp -s "$d/catalogue.before" "$pub/.claude-plugin/marketplace.json" && ! grep -q renames "$pub/.claude-plugin/marketplace.json" \
  && git -C "$pub" diff --quiet HEAD; then ok "a placeholder pin: the clone's catalogue is byte-unchanged after the export, the rest is exported"; else bad "$rc $out"; fi
if git -C "$pub" show HEAD:docs/a.md | grep -q more; then ok "the other files are exported"; else bad "docs not exported"; fi
if [ "$(git -C "$pub" show HEAD:pa/hook.sh)" = "hook a" ] && [ "$(git -C "$pub" show HEAD:pb/hook.sh)" = "hook b" ]; then ok "the 0.4 plugin folders the kept catalogue points at stay in the export (taken from the clone's HEAD)"; else bad "0.4 folders gone"; fi
# end to end of the step-5 check on that clone: the kept folders are still 0.4.0 next to VERSION 0.5.0
out=$("$repo/scripts/check-plugin-version" --release "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "step 5's version check passes on the held-back clone (the kept 0.4 folders are skipped)"; else bad "version check on the held-back clone: $rc $out"; fi
# with a real pin nothing is skipped: the same clone fails on the kept folders
sed -i 's/0000000000000000000000000000000000000000/1111111111111111111111111111111111111111/' "$pub/harnesses/install-source.json"
out=$("$repo/scripts/check-plugin-version" --release "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'pa/.claude-plugin/plugin.json: 0.4.0 != 0.5.0'; then ok "with a real pin the kept folders are checked again (nothing is skipped)"; else bad "real pin: $rc $out"; fi
git -C "$pub" checkout -q -- harnesses/install-source.json
if git -C "$pub" show HEAD:README.md | grep -q 'agent-buenzli is not installable yet'; then ok "the exported README says agent-buenzli is not installable yet while the catalogue is held back"; else bad "no README notice"; fi
)
( use placeholder-empty base
cat > "$repo/.claude-plugin/marketplace.json" <<'J'
{ "name": "m", "owner": { "name": "o" }, "plugins": [ { "name": "pa", "source": { "source": "git-subdir", "url": "https://example.invalid/x.git", "path": "p", "ref": "main",
  "sha": "0000000000000000000000000000000000000000" } } ] }
J
commit placeholder; regen placeholder
out=$(rel "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'placeholder pin and the public clone has no' && [ "$(ncommits)" = 0 ]; then ok "a clone without a catalogue is refused"; else bad "$rc $out"; fi
)
# --- the CI of the public repo, asked for before the tag -----------------------
( use ci-green released
pr() { "$repo/scripts/public-release" "$@"; }
bump 0.4.1; echo 'doc 2' > "$repo/docs/a.md"; commit doc2
out=$(pr --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'would tag: nothing' && echo "$out" | grep -q 'stops for the CI of release/v0.4.1'; then ok "a dry run says that the real run stops for the CI"; else bad "$rc $out"; fi
out=$(pr "$pub" 2>&1); rc=$?; one=$(git -C "$pub" rev-parse HEAD)
if [ "$rc" = 0 ] && echo "$out" | grep -q "push origin $one:refs/heads/release/v0.4.1\$" && echo "$out" | grep -q -e "--ci-green $one" && ! echo "$out" | grep -q 'push origin main' \
  && [ "$(ntags)" = 1 ] && ! git -C "$repo" rev-parse -q --verify refs/tags/v0.4.1 >/dev/null; then ok "the first run commits, names the branch and the next command, and makes no tag in either repo"; else bad "$rc $out"; fi
out=$(pr --ci-green "$one" "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'no CI ran on it' && [ "$(ntags)" = 1 ]; then ok "a commit that is not on the release branch is refused"; else bad "$rc $out"; fi
git -C "$pub" push -q origin "$one:refs/heads/release/v0.4.1" 2>/dev/null
out=$(pr "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && ! echo "$out" | grep -q 'refs/heads/release' && echo "$out" | grep -q -e "--ci-green $one"; then ok "after the push a run without the option only names the next command"; else bad "$rc $out"; fi
echo 'doc 3' > "$repo/docs/a.md"; commit doc3
out=$(pr --ci-green "$one" "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'docs/a.md' && [ "$(ntags)" = 1 ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$one" ] && clean; then ok "an export that changed since the green CI is refused, the file is named, the clone is back"; else bad "$rc $out"; fi
for rev in HEAD "$(git -C "$pub" rev-parse --short HEAD)"; do
  out=$(pr --ci-green "$rev" "$pub" 2>&1); rc=$?
  if [ "$rc" = 2 ] && echo "$out" | grep -q 'takes the full id of the commit'; then ok "a name or a short id is refused"; else bad "$rev $rc $out"; fi
done
out=$(pr --ci-green 1111111111111111111111111111111111111111 "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q '1111 is not a commit of the clone'; then ok "an unknown commit is refused"; else bad "$rc $out"; fi
# the repair after a red run: a second commit on the same branch, no force, no tag to delete
pr "$pub" >/dev/null 2>&1; two=$(git -C "$pub" rev-parse HEAD)
if [ "$two" != "$one" ] && git -C "$pub" push -q origin "$two:refs/heads/release/v0.4.1" 2>/dev/null; then ok "the repair goes onto the same branch without force"; else bad "$one $two"; fi
echo note > "$repo/$ev/note.txt"; commit note
out=$(pr --dry-run --ci-green "$two" "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'would tag: v0.4.1$' && echo "$out" | grep -q "would tag the source commit $(git -C "$repo" rev-parse HEAD)$" && [ "$(ntags)" = 1 ]; then ok "a dry run with the green commit names both tags and makes none"; else bad "$rc $out"; fi
out=$(pr --ci-green "$two" "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(git -C "$pub" rev-parse 'v0.4.1^{commit}')" = "$two" ] && echo "$out" | grep -q 'push origin main &&$' && echo "$out" | grep -q 'push origin refs/tags/v0.4.1 &&$' \
  && echo "$out" | grep -q 'push origin --delete release/v0.4.1$'; then ok "with the green commit: the tag on it, then the pushes of main and tag and the end of the branch; a private note between the runs does no harm"; else bad "$rc $out"; fi
out=$(pr "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'push origin main &&$' && echo "$out" | grep -q 'push origin --delete release/v0.4.1$' && ! echo "$out" | grep -q 'refs/heads/release'; then ok "a rerun before the push still names the pushes and the end of the branch"; else bad "$rc $out"; fi
if push "$out" && [ "$(git -C "$remote" for-each-ref --format='%(refname)' | tr '\n' ' ')" = "refs/heads/main refs/tags/v0.4.0 refs/tags/v0.4.1 " ]; then ok "the printed lines leave main and the tags"; else bad "$(git -C "$remote" for-each-ref)"; fi
# the pin export after publishing: no job outside Linux reads these files
sed -i 's/"name": "o"/"name": "o2"/' "$repo/.claude-plugin/marketplace.json"
echo '{}' > "$repo/harnesses/install-source.json"; echo 'go' > "$repo/harnesses/toolchain-exemptions.txt"; commit pin
out=$(pr "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'push origin main$' && ! echo "$out" | grep -q -e --ci-green; then ok "an export of pin files only needs no CI first"; else bad "$rc $out"; fi
git -C "$pub" push -q origin main 2>/dev/null
echo 'doc 4' > "$repo/docs/a.md"; commit doc4
out=$(pr "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && ! echo "$out" | grep -q 'push origin main$' && echo "$out" | grep -q 'refs/heads/release/v0.4.1$'; then ok "any other file after the release goes over the branch too"; else bad "$rc $out"; fi
push "$out"; four=$(git -C "$pub" rev-parse HEAD); push "$(pr --ci-green "$four" "$pub" 2>&1)"
echo '{"a":1}' > "$repo/harnesses/install-source.json"; commit pin2
out=$(pr "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'push origin main$' && ! echo "$out" | grep -q -e --ci-green; then ok "pins after such an export need no CI either: main had it"; else bad "$rc $out"; fi
)
( use ci-green-old-tag released
pr() { "$repo/scripts/public-release" "$@"; }
bump 0.4.1; commit bump
rel "$pub" >/dev/null 2>&1; one=$(git -C "$pub" rev-parse HEAD) # tagged on the word that the CI was green, not pushed
echo 'repair' > "$repo/docs/a.md"; commit repair
for args in "" "--ci-green $one"; do
  # shellcheck disable=SC2086 # reason: $args is an option and its value, or nothing
  out=$(pr $args "$pub" 2>&1); rc=$?
  if [ "$rc" != 0 ] && ! echo "$out" | grep -q ' push '; then ok "a tag of an earlier export that was never pushed is not pushed with the repair${args:+ (with the old commit)}"; else bad "$rc $out"; fi
done
out=$(pr "$pub" 2>&1); rc=$?
undo=$(echo "$out" | sed -n 's/.*delete it and rerun: \(.*\)\. If the version.*/\1/p')
if [ "$rc" = 2 ] && echo "$out" | grep -q "is on $one, not on this export" && eval "$undo" >/dev/null 2>&1; then ok "the refusal names the commit and the commands that delete the tag"; else bad "$rc $out"; fi
out=$(rel "$pub" 2>&1); rc=$?; two=$(git -C "$pub" rev-parse HEAD)
if [ "$rc" = 0 ] && [ "$two" != "$one" ] && [ "$(git -C "$pub" rev-parse 'v0.4.1^{commit}')" = "$two" ] && push "$out" \
  && [ "$(git -C "$remote" rev-parse 'v0.4.1^{commit}')" = "$two" ]; then ok "after that the repair gets the tag"; else bad "$rc $out"; fi
)
( use ci-green-lost-try released
pr() { "$repo/scripts/public-release" "$@"; }
bump 0.4.1; commit bump
push "$(pr "$pub" 2>&1)"; one=$(git -C "$pub" rev-parse HEAD)
git -C "$pub" reset -q --hard origin/main
out=$(GIT_COMMITTER_DATE='2026-12-05T10:00:00Z' pr --ci-green "$one" "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'with the same files as'; then ok "another commit with the same files is said to be one"; else bad "$rc $out"; fi
echo 'repair' > "$repo/docs/a.md"; commit repair
out=$(pr "$pub" 2>&1); rc=$?; two=$(git -C "$pub" rev-parse HEAD)
if [ "$rc" = 0 ] && echo "$out" | grep -q 'holds an earlier try' && push "$out" && [ "$(git -C "$remote" rev-parse release/v0.4.1)" = "$two" ]; then ok "a clone that lost the first try replaces it on the branch"; else bad "$rc $out"; fi
)
( use ci-green-command base
printf 'go\n' > "$d/freshness.exempt"
out=$("$repo/scripts/public-release" --confirm-exemption go "$pub" 2>&1); rc=$?; one=$(git -C "$pub" rev-parse HEAD)
if [ "$rc" = 0 ] && echo "$out" | grep -qF "scripts/public-release '--confirm-exemption=go' --ci-green $one"; then ok "the next command keeps the confirmed exemption"; else bad "$rc $out"; fi
if echo "$out" | grep -q "gh run list --repo '.*/remote' --workflow ci.yml --commit $one$"; then ok "the run names the look-up of the CI of that commit"; else bad "$out"; fi
)
( use untracked-go base
mkdir -p "$repo/core"; echo 'package x' > "$repo/core/x.go"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'untracked Go source'; then ok "an untracked Go file is refused before the build"; else bad "$rc $out"; fi
)
}
for part in $(seq 0 $((parts - 1))); do cases > "$tmp/part-$part" 2>&1 & done
wait
cat "$tmp"/part-*

n=$(wc -l < "$tmp/failed" | tr -d ' ')
[ "$n" = 0 ] && echo "all cases passed" || echo "$n check(s) failed"
[ "$n" = 0 ]

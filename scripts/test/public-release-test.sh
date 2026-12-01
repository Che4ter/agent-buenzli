#!/bin/sh
# Tests for scripts/public-release (core/process/public-release.md sections 4, 5).
# Builds a throwaway private repo with the scripts, a repo list, an allow-list,
# two invented plugins, and a public clone of a local bare repo; no real list
# is read (BUENZLI_DENYLIST_LOCAL, BUENZLI_PUBLIC_IDENTITY and BUENZLI_EXPORT_LOG
# point at temp files) and `claude` is a stub (BUENZLI_CLAUDE).
# Every case runs in a subshell on its own copy of one of two templates
# ("base": nothing released; "released": the first release made and pushed),
# so one regression does not cascade; each line names its case.
# Usage: scripts/test/public-release-test.sh   Exit 0 when every case passes.
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT
: > "$tmp/failed"
case=setup
ok() { echo "ok   [$case] $1"; }
bad() { echo "FAIL [$case] $1"; echo x >> "$tmp/failed"; }

mkdir -p "$tmp/bin"
printf '#!/bin/sh\nexit 0\n' > "$tmp/bin/claude-ok"
printf '#!/bin/sh\necho refused\nexit 1\n' > "$tmp/bin/claude-no"
chmod +x "$tmp/bin/claude-ok" "$tmp/bin/claude-no"
printf 'name-one\nname-two\nbuenzli-denylist-canary\n' > "$tmp/local.txt"
printf 'Public Bot\nbot@example.invalid\n' > "$tmp/ident"
export BUENZLI_DENYLIST_LOCAL="$tmp/local.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/ident" BUENZLI_CLAUDE="$tmp/bin/claude-ok"
ev=evidence

# --- the "base" template: private repo, empty bare remote, empty clone -------
d="$tmp/base"; repo="$d/repo"
mkdir -p "$repo/scripts" "$repo/$ev/denylist" "$repo/export" "$repo/docs" "$repo/.claude-plugin" \
  "$repo/pa/.claude-plugin" "$repo/pb/.claude-plugin"
cp "$here/denylist-scan" "$here/export-stage" "$here/check-plugin-version" "$here/public-release" "$repo/scripts/"
git -C "$repo" init -q
git -C "$repo" config user.name "Repo Author"
git -C "$repo" config user.email "author@example.invalid"
printf '# private-repo: acme-vault\ncanary-zq7x\n' > "$repo/$ev/denylist/repo-list.txt"
printf 'docs/*\n.claude-plugin/*\npa/*\npb/*\n' > "$repo/export/allow-list.txt"
cat > "$repo/.claude-plugin/marketplace.json" <<'J'
{ "name": "m", "owner": { "name": "o" },
  "plugins": [ { "name": "pa", "source": "./pa" }, { "name": "pb", "source": "./pb" } ] }
J
ver() { printf '{ "name": "%s", "version": "%s" }\n' "$1" "$2" > "$repo/$1/.claude-plugin/plugin.json"; }
commit() { git -C "$repo" add -A && git -C "$repo" commit -qm "$1" >/dev/null 2>&1; true; }
regen() { "$repo/scripts/export-stage" --update-manifest >/dev/null 2>&1; commit "manifest $1"; }
ver pa 0.1.0; ver pb 0.1.0
echo 'hook a' > "$repo/pa/hook.sh"; echo 'hook b' > "$repo/pb/hook.sh"
echo 'first doc' > "$repo/docs/a.md"; echo 'old doc' > "$repo/docs/old.md"
commit base; regen base
git -c init.defaultBranch=main init -q --bare "$d/remote.git"
git -c init.defaultBranch=main clone -q "$d/remote.git" "$d/pub" 2>/dev/null

# use NAME TEMPLATE: a fresh copy of the template for one case
use() {
  case=$1; d="$tmp/case-$1"; repo="$d/repo"; pub="$d/pub"; remote="$d/remote.git"
  cp -a "$tmp/$2" "$d"
  git -C "$pub" remote set-url origin "$remote" 2>/dev/null
  BUENZLI_EXPORT_LOG="$d/exports.log"; export BUENZLI_EXPORT_LOG
}
rel() { "$repo/scripts/public-release" "$@"; }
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
rel --first-release "$pub" >/dev/null 2>&1 || { echo "FAIL template: first release"; exit 1; }
git -C "$pub" push -q origin main --tags 2>/dev/null; git -C "$pub" fetch -q origin
mv "$d" "$tmp/released"

# ============================================================================
( use dry-first base
before=$(state)
out=$(rel --dry-run --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'would tag: pa--v0.1.0 pb--v0.1.0' && ok "dry run passes and names the tags" || bad "$rc $out"
echo "$out" | grep -q "push origin refs/tags/pa--v0.1.0 refs/tags/pb--v0.1.0$" && ok "dry run lists the tag push" || bad "tag push line: $out"
[ "$before" = "$(state)" ] && [ ! -e "$BUENZLI_EXPORT_LOG" ] && ok "changes nothing, writes no log" || bad "changed"
)
( use mid-fail base
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'check-plugin-version: exit 2' && ok "a failing mid step stops with its status, naming the step" || bad "$rc $out"
[ "$(ntags)" = 0 ] && [ "$(ncommits)" = 0 ] && [ -z "$(ls -A "$pub" | grep -v '^\.git$')" ] && ok "no tag, no commit, no file left" || bad "left: $(ntags) $(ncommits) $(ls -A "$pub")"
)
( use first base
out=$(rel --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && [ "$(ncommits)" = 1 ] && ok "one commit" || bad "$rc $(ncommits) $out"
who=$(git -C "$pub" log -1 --format='%an|%ae|%cn|%ce')
[ "$who" = "Public Bot|bot@example.invalid|Public Bot|bot@example.invalid" ] && ok "author and committer are the public identity" || bad "identity: $who"
[ "$(git -C "$pub" tag --list | tr '\n' ' ')" = "pa--v0.1.0 pb--v0.1.0 " ] && ok "a tag per plugin" || bad "tags: $(git -C "$pub" tag --list)"
tg=$(git -C "$pub" for-each-ref refs/tags --format='%(objecttype) %(taggername) %(taggeremail)' | sort -u)
[ "$tg" = "tag Public Bot <bot@example.invalid>" ] && ok "annotated tags, public tagger" || bad "tagger: $tg"
echo "$out" | grep -q "git -C '$pub' push origin main$" && echo "$out" | grep -q "git -C '$pub' push origin refs/tags/pa--v0.1.0 refs/tags/pb--v0.1.0$" \
  && ok "prints the branch and tag push commands, path quoted" || bad "push lines: $out"
echo "$out" | grep -q 'origin has no branch main yet (as of fetch at ' && ok "names the upstream state and the fetch time" || bad "upstream line: $out"
[ -z "$(git -C "$remote" for-each-ref)" ] && clean && ok "nothing pushed, clone clean" || bad "pushed or dirty"
)
( use identity base
out=$(BUENZLI_PUBLIC_IDENTITY="$d/none" rel --dry-run --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'identity: ' && ok "a missing public identity is refused" || bad "$rc $out"
)
( use gitfile base
rm -rf "$pub"; git -c init.defaultBranch=main clone -q --separate-git-dir "$d/sep.git" "$remote" "$pub" 2>/dev/null
before=$(git -C "$pub" for-each-ref; ls "$d/sep.git/refs/heads" "$d/sep.git/refs/tags")
out=$(rel --dry-run --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q "must be its own folder" && [ "$before" = "$(git -C "$pub" for-each-ref; ls "$d/sep.git/refs/heads" "$d/sep.git/refs/tags")" ] \
  && ok "a clone whose .git is a file is refused; its git dir is untouched" || bad "$rc $out"
)
( use noremote base
git -C "$pub" remote remove origin
out=$(rel --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'no remote configured' && ! echo "$out" | grep -q 'git -C .* push' && [ "$(ntags)" = 2 ] \
  && ok "no remote: release made, push lines left out with a note" || bad "$rc $out"
)
( use tree-not-logged base
mv "$repo/scripts/export-stage" "$repo/scripts/export-stage.real"
printf '#!/bin/sh\n"$(dirname "$0")/export-stage.real" "$@" || exit $?\n: > "$BUENZLI_EXPORT_LOG"\n' > "$repo/scripts/export-stage"
chmod +x "$repo/scripts/export-stage"; commit wrapper
out=$(rel --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'committed tree is not a logged tree' && [ "$(ncommits)" = 0 ] && [ "$(ntags)" = 0 ] \
  && ok "a committed tree missing from the log stops the run, commit undone" || bad "$rc $out"
)
( use private-dirty base
echo edit >> "$repo/docs/a.md"
out=$(rel --dry-run --first-release "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'private: .*uncommitted' && ok "uncommitted private changes are refused" || bad "$rc $out"
)
( use commit-flag released
out=$(rel --commit HEAD~1 "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'HEAD is not --commit' && ok "--commit refuses another HEAD" || bad "$rc $out"
out=$(rel --commit "$(git -C "$repo" rev-parse HEAD)" "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release' && ok "--commit with the HEAD sha passes" || bad "$rc $out"
)
# ============================================================================
( use noop released
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release' && [ "$(ncommits)" = 1 ] && [ "$(ntags)" = 2 ] && ok "a re-run with nothing new is a no-op" || bad "$rc $out"
echo "$out" | grep -q 'upstream origin/main at .* (as of fetch at ' && echo "$out" | grep -q 'pa--v0.1.0 is on the remote' && ok "names the upstream sha and the remote's tags" || bad "report: $out"
)
( use next released
git -C "$repo" rm -q docs/old.md; echo 'hook a2' > "$repo/pa/hook.sh"; ver pa 0.2.0; commit next; regen next
before=$(state)
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'would tag: pa--v0.2.0$' && echo "$out" | grep -q 'push origin refs/tags/pa--v0.2.0$' && [ "$before" = "$(state)" ] \
  && ok "dry run names one tag and its push, changes nothing" || bad "$rc $out"
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && [ "$(ncommits)" = 2 ] && ok "one more commit" || bad "$rc $out"
[ ! -e "$pub/docs/old.md" ] && ! git -C "$pub" cat-file -e HEAD:docs/old.md 2>/dev/null && ok "a deleted file is removed" || bad "old.md"
git -C "$pub" rev-parse -q --verify refs/tags/pa--v0.2.0 >/dev/null && [ "$(git -C "$pub" tag --list 'pb--*' | wc -l | tr -d ' ')" = 1 ] \
  && ok "the bumped plugin is tagged, the unchanged one is not" || bad "tags: $(git -C "$pub" tag --list)"
echo "$out" | grep -q "diff --stat origin/main HEAD" && ok "review line diffs against the upstream" || bad "review: $out"
)
( use unpushed-tag released
echo 'hook a2' > "$repo/pa/hook.sh"; ver pa 0.2.0; commit bump; rel "$pub" >/dev/null 2>&1
git -C "$pub" push -q origin main 2>/dev/null
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'pa--v0.2.0: the remote lacks it (never pushed' && echo "$out" | grep -q 'push origin refs/tags/pa--v0.2.0$' \
  && ! echo "$out" | grep -q 'push origin main$' && ok "a local tag the remote lacks gets a push line, the pushed branch none" || bad "$rc $out"
)
( use nobump released
echo 'hook b2' > "$repo/pb/hook.sh"; commit nobump
head=$(git -C "$pub" rev-parse HEAD); before=$(git -C "$pub" for-each-ref)
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 1 ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] && [ "$before" = "$(git -C "$pub" for-each-ref)" ] && clean && grep -q 'hook b$' "$pub/pb/hook.sh" \
  && ok "a missing bump stops (exit 1) and restores HEAD, refs and files" || bad "$rc $out"
)
( use restore-keeps released
echo 'doc 2' > "$repo/docs/a.md"; commit doc2; rel "$pub" >/dev/null 2>&1
head=$(git -C "$pub" rev-parse HEAD)
echo 'hook b2' > "$repo/pb/hook.sh"; commit nobump
rel "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 1 ] && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] && [ "$(ncommits)" = 2 ] && ok "restore keeps an unpushed export commit" || bad "$rc $(ncommits)"
)
( use claude-no released
ver pb 0.1.1; echo 'hook b2' > "$repo/pb/hook.sh"; commit bump-pb
head=$(git -C "$pub" rev-parse HEAD)
out=$(BUENZLI_CLAUDE="$tmp/bin/claude-no" rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'claude plugin tag --dry-run' && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] && [ "$(ntags)" = 2 ] \
  && ok "a refused tag check stops (exit 2), no tag, no commit" || bad "$rc $out"
)
( use dirty-clone released
echo stray > "$pub/stray.txt"
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'clone: .*untracked or ignored' && [ -e "$pub/stray.txt" ] && ok "a dirty clone is refused" || bad "$rc $out"
)
( use stale-ref released
echo 'doc 2' > "$repo/docs/a.md"; commit doc2; rel "$pub" >/dev/null 2>&1; git -C "$pub" push -q origin main 2>/dev/null
git -C "$pub" reset -q --hard HEAD~1; git -C "$pub" update-ref refs/remotes/origin/main HEAD
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'upstream: .*pull --ff-only' && ok "the fetch shows the remote is ahead: refused" || bad "$rc $out"
git -C "$pub" update-ref refs/remotes/origin/main HEAD
out=$(rel --dry-run --no-fetch "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q '(as of the last fetch (--no-fetch))' && ok "--no-fetch says its upstream is as of the last fetch" || bad "$rc $out"
)
( use missing-ref released
git -C "$pub" update-ref -d refs/remotes/origin/main
out=$(rel --no-fetch "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'run git fetch origin first' && ok "--no-fetch with no tracking ref: a real run refuses" || bad "$rc $out"
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release' && ok "with the fetch the ref is back and the run is a no-op" || bad "$rc $out"
)
( use l12-remote released
git clone -q "$remote" "$d/other" 2>/dev/null; echo extra > "$d/other/extra.md"; git -C "$d/other" add extra.md
git -C "$d/other" -c user.name=Host -c user.email=host@example.invalid commit -qm extra; git -C "$d/other" push -q origin main 2>/dev/null
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'refs/remotes/origin/main: it is on the remote' && ! echo "$out" | grep -q 'update-ref -d' \
  && ok "a non-export commit on the remote is refused: port it, not hide it" || bad "$rc $out"
)
( use l12-local released
c=$(git -C "$pub" commit-tree "$(git -C "$pub" mktree </dev/null)" -p HEAD -m x)
git -C "$pub" tag foreign "$c"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'refs/tags/foreign: a tag not made by an export' && ok "a tag reaching a non-export commit is refused" || bad "tag: $rc $out"
git -C "$pub" tag -d foreign >/dev/null; git -C "$pub" branch side "$c"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'refs/heads/side: a local branch' && ok "a local branch reaching one is refused" || bad "branch: $rc $out"
git -C "$pub" branch -D side >/dev/null; git -C "$pub" reset -q --hard "$c"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'checked-out branch is not an export' && ! echo "$out" | grep -q 'branch -D main' && ok "a hand commit on the checked-out branch: save and reset, never delete" || bad "head: $rc $out"
git -C "$pub" reset -q --hard HEAD~1; git -C "$pub" tag treetag "$(git -C "$pub" rev-parse 'HEAD^{tree}')"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'refs/tags/treetag does not point at a commit' && ok "a tag on a non-commit is refused" || bad "treetag: $rc $out"
)
( use fetch-fails released
git -C "$pub" remote set-url origin "$d/gone.git"
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'fetch: fetch from origin failed; rerun when it works, or pass --no-fetch' && ok "a failed fetch refuses a real run" || bad "$rc $out"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'warning: fetch from origin failed' && echo "$out" | grep -q 'push state unknown: as of the last fetch at [0-9a-f]\{12\}$' \
  && ok "a dry run warns and says the push state is unknown" || bad "dry: $rc $out"
)
( use no-fetch released
out=$(rel --no-fetch "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && echo "$out" | grep -q 'nothing to release: .*push state unknown: as of the last fetch at [0-9a-f]\{12\}$' \
  && ! echo "$out" | grep -q 'nothing is waiting to be pushed' && echo "$out" | grep -q 'pa--v0.1.0 has a local tag; on the remote: not checked' \
  && ok "--no-fetch: verdict says push state unknown, tags not checked" || bad "$rc $out"
)
( use tags-remote released
git -C "$pub" fetch -q origin; git clone -q "$remote" "$d/other" 2>/dev/null
git -C "$d/other" -c user.name="Public Bot" -c user.email=bot@example.invalid tag -a pa--v0.2.0 -m "pa 0.2.0" HEAD
git -C "$d/other" push -q origin refs/tags/pa--v0.2.0 2>/dev/null
echo 'hook a2' > "$repo/pa/hook.sh"; ver pa 0.2.0; commit bump
head=$(git -C "$pub" rev-parse HEAD)
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'the remote has pa--v0.2.0 but the clone does not' && [ "$(git -C "$pub" rev-parse HEAD)" = "$head" ] \
  && ! git -C "$pub" rev-parse -q --verify refs/tags/pa--v0.2.0 >/dev/null && ok "the fetch brings no tags; a remote-only current tag is refused" || bad "remote-only: $rc $out"
)
( use tags-differ released
git -C "$pub" -c user.name="Public Bot" -c user.email=bot@example.invalid tag -f -a pa--v0.1.0 -m "pa again" HEAD >/dev/null
out=$(rel "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'pa--v0.1.0 differs between the clone and the remote' && ok "a tag that differs from the remote's is refused" || bad "$rc $out"
)
( use l12-two released
t=$(git -C "$pub" mktree </dev/null)
c1=$(git -C "$pub" commit-tree "$t" -m one); c2=$(git -C "$pub" commit-tree "$t" -m two)
git -C "$pub" branch side1 "$c1"; git -C "$pub" tag stray2 "$c2"
out=$(rel --dry-run "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'refs/heads/side1: ' && echo "$out" | grep -q 'refs/tags/stray2: ' && ok "two unrelated bad commits: both refs named" || bad "$rc $out"
)

n=$(wc -l < "$tmp/failed" | tr -d ' ')
[ "$n" = 0 ] && echo "all cases passed" || echo "$n check(s) failed"
[ "$n" = 0 ]

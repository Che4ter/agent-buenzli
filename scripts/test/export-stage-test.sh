#!/bin/sh
# Tests for scripts/export-stage (core/process/public-release.md).
# Builds a throwaway git repo with the scripts, a repo list, an allow-list and
# invented files; no real list is read (BUENZLI_DENYLIST_LOCAL and
# BUENZLI_PUBLIC_IDENTITY point at temp files).
# Usage: scripts/test/export-stage-test.sh   Exit 0 when every case passes.
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }

printf 'name-one\nname-two\nbuenzli-denylist-canary\n' > "$tmp/local.txt"
printf 'Public Bot\nbot@example.invalid\n' > "$tmp/ident"
exlog="$tmp/cfg/exports.log"
export BUENZLI_DENYLIST_LOCAL="$tmp/local.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/ident" BUENZLI_EXPORT_LOG="$exlog"
ev=evidence
priv="acme-vault"
mp="private"   # marker words are assembled so this file stays exportable
b="<!-- $mp:begin -->"; e="<!-- $mp:end -->"

repo="$tmp/repo"
mkdir -p "$repo/scripts" "$repo/$ev/denylist" "$repo/export" "$repo/docs"
cp "$here/denylist-scan" "$here/export-stage" "$repo/scripts/"
git -C "$repo" init -q
git -C "$repo" config user.name "Test Author"
git -C "$repo" config user.email "test@example.invalid"
printf '# private-repo: %s\ncanary-zq7x\n' "$priv" > "$repo/$ev/denylist/repo-list.txt"
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"
cat > "$repo/docs/a.md" <<DOC
# A
git: "git@some-alias:owner/$priv.git"
ssh: ssh://alias/owner/$priv.git
web: https://host.example.org/owner/$priv
see $priv
## Hidden (private)
secret section
## Shown
kept
$b
secret block
$e
end
DOC
echo 'plain' > "$repo/docs/b.md"
commit() { git -C "$repo" add -A && git -C "$repo" commit -qm "$1" >/dev/null 2>&1; true; }
stage() { "$repo/scripts/export-stage" "$@"; }
nolog() { rm -f "${exlog:?}"; }
gitp() { git -C "$pub" -c user.name=x -c user.email=x@example.invalid "$@"; }
emptydest() { git -C "$1" rm -rq --ignore-unmatch . 2>/dev/null; find "$1" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +; }
regen() { stage --update-manifest >/dev/null 2>&1; commit "manifest $1"; }
commit base
regen base

# a clean export: HEAD bytes, rewrites, strips, source sha on stdout
pub="$tmp/pub"
out=$(stage "$pub" 2>"$tmp/err"); rc=$?
[ "$rc" = 0 ] && ok "export-stage stages a clean copy (exit 0)" || bad "stage: $rc $out $(cat "$tmp/err")"
sha=$(git -C "$repo" rev-parse HEAD)
echo "$out" | grep -q "files staged from $sha$" && ok "the source sha is on the staged line (stdout)" || bad "sha line: $out"
grep -rq "$sha" "$pub" && bad "private sha reached the export" || ok "the private sha is not in the export"
[ "$(grep -c 'https://github.com/owner/agent-buenzli' "$pub/docs/a.md")" = 3 ] && ok "scp, ssh:// and https remotes all rewritten" || bad "rewrite forms: $(cat "$pub/docs/a.md")"
grep -q "$priv" "$pub/docs/a.md" && bad "private name survived" || ok "bare private name rewritten"
grep -q 'secret' "$pub/docs/a.md" && bad "private text survived" || ok "private sections and blocks stripped"
grep -q '^kept$' "$pub/docs/a.md" && grep -q '^end$' "$pub/docs/a.md" && ok "public sections kept" || bad "kept"
[ ! -e "$pub/export" ] && ok "only allow-listed files staged" || bad "selection"
[ -f "$exlog" ] && grep -q "$sha" "$exlog" && ok "the export is logged outside the repo with the source sha" || bad "log"
[ ! -e "$repo/$ev/runs" ] && ok "nothing is logged inside the repo" || bad "repo log"

# the logged tree is the public tree; the next export needs a clone at that tree
gitp -C "$pub" init -q 2>/dev/null
git -C "$pub" add -A; gitp commit -qm e1
want=$(git -C "$pub" rev-parse 'HEAD^{tree}')
tail -1 "$exlog" | grep -q "$want" && ok "the logged tree equals the public tree" || bad "tree: $(tail -1 "$exlog") vs $want"
git -C "$pub" rm -rq --ignore-unmatch .
stage "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "a clone at the last exported tree is accepted" || bad "second export: $rc"
git -C "$pub" add -A; gitp commit -qm e2 --allow-empty
echo extra > "$pub/extra.md"; git -C "$pub" add extra.md; gitp commit -qm outside
git -C "$pub" rm -rq --ignore-unmatch .
out=$(stage "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'commits since the last export' && ok "a public clone with a commit since the last export is refused (exit 2)" || bad "foreign commit: $rc $out"
out=$(stage "$tmp/nonclone" 2>&1); rc=$?
[ "$rc" = 0 ] && ok "a DEST without a commit passes (the first export, or one never pushed)" || bad "no clone: $rc $out"
rm -rf "${tmp:?}/nonclone"
# a DEST with a commit needs the log: missing log is exit 2 naming the bootstrap
cp "$exlog" "$tmp/log.keep"; nolog
out=$(stage "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q -e '--record-current' && ok "a DEST with a commit and no log is refused, naming --record-current" || bad "no log: $rc $out"
out=$(stage --record-current "$tmp/nonclone2" 2>&1); rc=$?
[ "$rc" = 2 ] && [ ! -e "$exlog" ] && ok "--record-current refuses a DEST without a commit" || bad "record no commit: $rc $out"
cur=$(git -C "$pub" rev-parse 'HEAD^{tree}')
out=$(stage --record-current "$pub" 2>&1); rc=$?
[ "$rc" = 0 ] && grep -q "$cur" "$exlog" && ok "--record-current logs the DEST's HEAD tree" || bad "record: $rc $out"
emptydest "$pub"
stage "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "after the bootstrap the export passes" || bad "after bootstrap: $rc"
# a log row from a run that was never pushed does not block (any logged tree passes)
echo 'second version' > "$repo/docs/b.md"; commit b2
stage "$tmp/never-pushed" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && [ "$(wc -l < "$exlog")" -ge 3 ] && ok "a run that is never pushed leaves a row" || bad "never pushed: $rc"
emptydest "$pub"
stage "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "a stale row does not block: the clone's tree is in an earlier row" || bad "stale row: $rc"
rm -rf "${tmp:?}/never-pushed" "${tmp:?}/nonclone"
cp "$tmp/log.keep" "$exlog"; rm -rf "${pub:?}"; nolog
stage "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "the first export (no log, no commit) passes" || bad "first export: $rc"
rm -rf "${pub:?}"; nolog

# a failed scan leaves DEST unchanged and does not log
echo 'name-two' > "$repo/docs/leak.md"; commit leak; regen leak
mkdir -p "$tmp/dest2/.git"
out=$(stage "$tmp/dest2" 2>&1); rc=$?
[ "$rc" = 1 ] && [ -z "$(ls -A "$tmp/dest2" | grep -v '^\.git$')" ] && ok "a failing scan (exit 1) leaves DEST untouched" || bad "dest after scan fail: $rc $(ls -A "$tmp/dest2")"
[ ! -e "$exlog" ] && ok "a failed export is not logged" || bad "logged a failure"
git -C "$repo" rm -q docs/leak.md; commit unleak; regen unleak
printf 'one\n' > "$tmp/short.txt"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/short.txt" stage "$tmp/dest3" 2>&1); rc=$?
[ "$rc" = 2 ] && [ ! -e "$tmp/dest3" ] && ok "a setup error (exit 2) leaves DEST uncreated" || bad "dest3: $rc"
nolog

# a dirty tree is refused; a deleted file is exit 2 without a traceback
echo changed >> "$repo/docs/b.md"
out=$(stage "$tmp/d4" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'docs/b.md' && [ ! -e "$tmp/d4" ] && ok "an edited selected file is refused" || bad "dirty: $rc $out"
git -C "$repo" add docs/b.md
out=$(stage "$tmp/d4" 2>&1); rc=$?
[ "$rc" = 2 ] && ok "a staged but uncommitted selected file is refused" || bad "staged: $rc"
git -C "$repo" reset -q docs/b.md; git -C "$repo" checkout -q docs/b.md
rm "$repo/docs/b.md"
out=$(stage "$tmp/d4" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'deleted: docs/b.md' && ! echo "$out" | grep -q Traceback && ok "a deleted selected file is exit 2 with a message" || bad "deleted: $rc $out"
git -C "$repo" checkout -q docs/b.md
echo untracked > "$repo/docs/new.md"
stage "$tmp/d4" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ] && [ ! -e "$tmp/d4/docs/new.md" ]; then ok "an untracked file is not exported"; else bad "untracked: $rc"; fi
rm -rf "${tmp:?}/d4"; rm -f "$repo/docs/new.md"; nolog

# the manifest: a new selected file and a stale line are both listed
echo 'newfile' > "$repo/docs/c.md"; commit c
out=$(stage "$tmp/d5" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'not in the manifest: docs/c.md' && ok "a selected path missing from the manifest is listed, exit 2" || bad "manifest new: $rc $out"
out=$(stage --update-manifest 2>&1)
echo "$out" | grep -q 'added: docs/c.md' && ok "--update-manifest prints what it added" || bad "update: $out"
commit m3
git -C "$repo" rm -q docs/c.md; commit rmc
out=$(stage "$tmp/d5" 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'selects nothing: docs/c.md' && ok "a manifest line that selects nothing is listed, exit 2" || bad "manifest stale: $rc $out"
regen stale
stage "$tmp/d5" >/dev/null 2>&1; rc=$?; [ "$rc" = 0 ] && ok "the regenerated manifest passes" || bad "regen: $rc"
rm -rf "${tmp:?}/d5"; nolog

# the copy is read from the HEAD blob, not the working tree: an edit hidden from
# git status (assume-unchanged, skip-worktree) must not be exported
git -C "$repo" update-index --assume-unchanged docs/b.md
echo WORKTREE-EDIT >> "$repo/docs/b.md"
stage "$tmp/dh" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ! grep -q WORKTREE-EDIT "$tmp/dh/docs/b.md" && ok "an assume-unchanged edit is not exported (HEAD blob)" || bad "assume-unchanged: $rc"
rm -rf "${tmp:?}/dh"
git -C "$repo" update-index --no-assume-unchanged docs/b.md
git -C "$repo" update-index --skip-worktree docs/b.md
stage "$tmp/dh" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ! grep -q WORKTREE-EDIT "$tmp/dh/docs/b.md" && ok "a skip-worktree edit is not exported (HEAD blob)" || bad "skip-worktree: $rc"
rm -rf "${tmp:?}/dh"
git -C "$repo" update-index --no-skip-worktree docs/b.md; git -C "$repo" checkout -q docs/b.md; nolog

# the tree logged for DEST is the tree the clone's own `git add -A` makes: a
# clone with an ignore file and autocrlf (its local config) must still be accepted
printf 'one\r\ntwo\r\n' > "$repo/docs/crlf.md"; echo ignored > "$repo/docs/ignored.md"; commit crlf; regen crlf
pubg="$tmp/pubg"; git init -q "$pubg"
git -C "$pubg" config core.autocrlf true; git -C "$pubg" config core.excludesFile "$tmp/gi"; echo 'docs/ignored.md' > "$tmp/gi"
stage "$pubg" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "export into a clone with ignore rules and autocrlf" || bad "pubg stage: $rc"
git -C "$pubg" add -A 2>/dev/null; git -C "$pubg" -c user.name=x -c user.email=x@example.invalid commit -qm g1 >/dev/null 2>&1
wantg=$(git -C "$pubg" rev-parse 'HEAD^{tree}')
grep -q "$wantg" "$exlog" && ok "the logged tree equals the clone's own tree (ignore file, autocrlf)" || bad "tree g: $(tail -1 "$exlog") vs $wantg"
emptydest "$pubg"
stage "$pubg" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "that clone is accepted for the next export" || bad "pubg again: $rc"
rm -rf "${pubg:?}"; git -C "$repo" rm -q docs/crlf.md docs/ignored.md; commit nocrlf; regen nocrlf; nolog

# a failure while copying or logging puts DEST back as it was (nothing half-written)
py_stage() { python3 -c "
import runpy, shutil, os, sys
def bad(src, dst, **k):
    os.makedirs(os.path.join(dst, 'docs'), exist_ok=True)
    open(os.path.join(dst, 'docs', 'half.md'), 'w').write('x')
    raise OSError('boom')
shutil.copytree = bad
runpy.run_path('$repo/scripts/export-stage', run_name='__main__')
" "$1" 2>&1; }
out=$(py_stage "$tmp/half1"); rc=$?
[ "$rc" = 2 ] && [ ! -e "$tmp/half1" ] && echo "$out" | grep -q 'unexpected OSError' && ! echo "$out" | grep -q Traceback \
  && ok "an error while copying: exit 2 without a traceback, a new DEST is removed" || bad "copy fail: $rc $out"
mkdir -p "$tmp/half2/.git"
out=$(py_stage "$tmp/half2"); rc=$?
[ "$rc" = 2 ] && [ "$(ls -A "$tmp/half2")" = ".git" ] && [ ! -e "$exlog" ] && ok "an error while copying leaves a .git-only DEST as it was, nothing logged" || bad "copy fail 2: $rc $(ls -A "$tmp/half2")"
rm -rf "${tmp:?}/half2"
: > "$tmp/notadir"
out=$(BUENZLI_EXPORT_LOG="$tmp/notadir/exports.log" stage "$tmp/half3" 2>&1); rc=$?
[ "$rc" = 2 ] && [ ! -e "$tmp/half3" ] && echo "$out" | grep -q 'export log' && ! echo "$out" | grep -q Traceback \
  && ok "a log that cannot be written: exit 2, the copied files are removed again" || bad "log fail: $rc $out"
mkdir -p "$tmp/half4/.git"
BUENZLI_EXPORT_LOG="$tmp/notadir/exports.log" stage "$tmp/half4" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && [ "$(ls -A "$tmp/half4")" = ".git" ] && ok "a log failure leaves a .git-only DEST as it was" || bad "log fail 2: $rc $(ls -A "$tmp/half4")"
rm -rf "${tmp:?}/half4"

# marker probes (P:I2, F:I1): each must refuse (exit 2) and never publish
echo keep > "$repo/docs/keep.txt"
mkdir -p "$repo/core/process"; echo 'plain public text' > "$repo/core/process/public-release.md"
printf 'docs/*.md\ndocs/*.txt\nscripts/*\ncore/process/*.md\n' > "$repo/export/allow-list.txt"; commit al; regen al
probe() { # name, content, file
  f="${3:-docs/p.md}"; printf '%s\n' "$2" > "$repo/$f"
  commit "probe $1"; regen "$1"
  out=$(stage "$tmp/pp" 2>&1); rc=$?
  if [ "$rc" = 2 ] && [ ! -e "$tmp/pp" ] && ! echo "$out" | grep -q Traceback && ! echo "$out" | grep -q secretword; then ok "probe refused: $1"; else bad "probe $1: $rc $out"; fi
  if [ "$f" = core/process/public-release.md ]; then echo 'plain public text' > "$repo/$f"; commit "restore $1"
  else git -C "$repo" rm -q "$f"; commit "rm $1"; fi
  regen "rm $1"; rm -rf "${tmp:?}/pp"; nolog
}
probe "stray end" "x
$e
y"
probe "nested begin" "$b
$b
$e
$e"
probe "nested begin, no stray end" "$b
$b
$e"
probe "malformed marker in the contract text" "x
<!-- $mp:begin extra -->
y" core/process/public-release.md
probe "begin marker without a colon" "x
<!-- $mp begin -->
secretword
<!-- $mp end -->
y"
probe "comment naming private over several lines" "x
<!--
$mp
secretword
-->
y"
probe "setext (private) heading, equals underline" "Title ($mp)
=====
secretword"
probe "setext (private) heading, dash underline" "Title ($mp)
-----
secretword"
probe "unclosed begin" "x
$b
y"
probe "open fence at the end" '```sh
code'
probe "marker in a .txt" "line
$b
secret" docs/p.txt
probe "(private) heading in a .txt" "# Section ($mp)
secretword" docs/h.txt
# a marker inside a fence is not stripped, so it survives and is refused
probe "marker inside a fence" "~~~
$b
~~~"
# lenient forms are dropped, not refused
lenient() { # name, content
  printf '%s\n' "$2" > "$repo/docs/l.md"; commit "lenient $1"; regen "$1"
  out=$(stage "$tmp/pl" 2>&1); rc=$?
  if [ "$rc" = 0 ] && ! grep -q 'secretword' "$tmp/pl/docs/l.md" && grep -q '^kept$' "$tmp/pl/docs/l.md"; then ok "lenient form dropped: $1"; else bad "lenient $1: $rc $out"; fi
  rm -rf "${tmp:?}/pl"; nolog
}
codespan() { # name, content: an HTML comment opener inside code is text, not a comment
  printf '%s\n' "$2" > "$repo/docs/c.md"; commit "codespan $1"; regen "$1"
  out=$(stage "$tmp/pc" 2>&1); rc=$?
  if [ "$rc" = 0 ] && grep -q '^kept$' "$tmp/pc/docs/c.md"; then ok "code is not a comment: $1"; else bad "codespan $1: $rc $out"; fi
  rm -rf "${tmp:?}/pc" "$repo/docs/c.md"; commit "codespan cleanup $1"; regen "cleanup $1"; nolog
}
codespan "inline code" "a header (\`<!-- GENERATED v1 ...\`) is written
the $mp workspace keeps it
kept"
codespan "fenced code" "\`\`\`
<!-- GENERATED v1
\`\`\`
the $mp workspace keeps it
kept"
lenient "no spaces in the marker" "<!--$mp:begin-->
secretword
<!--$mp:end-->
kept"
lenient "upper-case marker" "<!-- PRIVATE:BEGIN -->
secretword
<!-- $mp : end -->
kept"
lenient "(Private) heading" "## X (Private)
secretword
## Y
kept"
lenient "heading with closing hashes" "## X ($mp) ##
secretword
## Y
kept"
lenient "setext heading ends the private section" "## X ($mp)
secretword
Y
---
kept"
lenient "heading with a colon" "## X ($mp):
secretword
## Y
kept"

# evidence guard: case-insensitive, by prefix
for glob in "$ev/*" "Evidence/*" "evidence-notes/*"; do
  d=$(echo "$glob" | cut -d/ -f1); mkdir -p "$repo/$d"; echo x > "$repo/$d/n.md"
  printf '%s\n' "$glob" > "$repo/export/allow-list.txt"; commit "ev $d"
  out=$(stage "$tmp/pe" 2>&1); rc=$?
  [ "$rc" = 2 ] && [ ! -e "$tmp/pe" ] && echo "$out" | grep -q 'component starting with evidence' && ok "export-stage itself refuses an allow-list selecting $d/" || bad "evidence $d: $rc $out"
done
# a symlink selection is refused
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"; ln -s b.md "$repo/docs/link.md"; commit link
stage "$tmp/ps" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "export-stage refuses a selected symlink" || bad "symlink: $rc"
# an allow-list line that selects nothing
git -C "$repo" rm -q docs/link.md; printf 'nothing/*\n' > "$repo/export/allow-list.txt"; commit nothing
stage "$tmp/ps" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "an allow-list line that selects nothing is refused" || bad "empty line: $rc"

# private repo names come from the repo list; none there is a setup error
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"; printf 'canary-zq7x\n' > "$repo/$ev/denylist/repo-list.txt"
commit nonames; regen nonames
stage "$tmp/pn" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && [ ! -e "$tmp/pn" ] && ok "a repo list without a private-repo line is a setup error" || bad "no names: $rc"

exit $fail

#!/bin/sh
# Tests for scripts/export-stage (core/process/public-release.md).
# Builds a throwaway git repo with the scripts, a repo list, an allow-list and
# invented files; no real list is read (BUENZLI_DENYLIST_LOCAL and
# BUENZLI_PUBLIC_IDENTITY point at temp files).
# Usage: scripts/test/export-stage-test.sh   Exit 0 when every case passes.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1  # a global commit.gpgsign would prompt for a passphrase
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
cp "$here/denylist-scan" "$here/export-stage" "$here/git_env.py" "$here/held_back.py" "$here/md_fence.py" "$repo/scripts/"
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
if [ "$rc" = 0 ]; then ok "export-stage stages a clean copy (exit 0)"; else bad "stage: $rc $out $(cat "$tmp/err")"; fi
sha=$(git -C "$repo" rev-parse HEAD)
if echo "$out" | grep -q "files staged from $sha$"; then ok "the source sha is on the staged line (stdout)"; else bad "sha line: $out"; fi
if grep -rq "$sha" "$pub"; then bad "private sha reached the export"; else ok "the private sha is not in the export"; fi
if [ "$(grep -c 'https://github.com/owner/agent-buenzli' "$pub/docs/a.md")" = 3 ]; then ok "scp, ssh:// and https remotes all rewritten"; else bad "rewrite forms: $(cat "$pub/docs/a.md")"; fi
if grep -q "$priv" "$pub/docs/a.md"; then bad "private name survived"; else ok "bare private name rewritten"; fi
if grep -q 'secret' "$pub/docs/a.md"; then bad "private text survived"; else ok "private sections and blocks stripped"; fi
if grep -q '^kept$' "$pub/docs/a.md" && grep -q '^end$' "$pub/docs/a.md"; then ok "public sections kept"; else bad "kept"; fi
if [ ! -e "$pub/export" ]; then ok "only allow-listed files staged"; else bad "selection"; fi
if [ -f "$exlog" ] && grep -q "$sha" "$exlog"; then ok "the export is logged outside the repo with the source sha"; else bad "log"; fi
if [ ! -e "$repo/$ev/runs" ]; then ok "nothing is logged inside the repo"; else bad "repo log"; fi

# the logged tree is the public tree; the next export needs a clone at that tree
gitp -C "$pub" init -q 2>/dev/null
git -C "$pub" add -A; gitp commit -qm e1
want=$(git -C "$pub" rev-parse 'HEAD^{tree}')
if tail -1 "$exlog" | grep -q "$want"; then ok "the logged tree equals the public tree"; else bad "tree: $(tail -1 "$exlog") vs $want"; fi
git -C "$pub" rm -rq --ignore-unmatch .
stage "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "a clone at the last exported tree is accepted"; else bad "second export: $rc"; fi
# in a git hook the variables name another repository: the clone given as DEST is still the one read
hooked="$tmp/hooked"; git init -q "$hooked"; echo own > "$hooked/own.md"; git -C "$hooked" add own.md
git -C "$hooked" -c user.name=x -c user.email=x@example.invalid commit -qm own
emptydest "$pub"
out=$(GIT_DIR="$hooked/.git" GIT_INDEX_FILE="$hooked/.git/index" stage "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "an export in a git hook reads this checkout and the clone it was given"; else bad "export in a hook: $rc $out"; fi
git -C "$pub" add -A; gitp commit -qm e2 --allow-empty
echo extra > "$pub/extra.md"; git -C "$pub" add extra.md; gitp commit -qm outside
git -C "$pub" rm -rq --ignore-unmatch .
out=$(stage "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'commits since the last export'; then ok "a public clone with a commit since the last export is refused (exit 2)"; else bad "foreign commit: $rc $out"; fi
out=$(stage "$tmp/nonclone" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "a DEST without a commit passes (the first export, or one never pushed)"; else bad "no clone: $rc $out"; fi
rm -rf "${tmp:?}/nonclone"
# a DEST with a commit needs the log: missing log is exit 2 naming the bootstrap
cp "$exlog" "$tmp/log.keep"; nolog
out=$(stage "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q -e '--record-current'; then ok "a DEST with a commit and no log is refused, naming --record-current"; else bad "no log: $rc $out"; fi
out=$(stage --record-current "$tmp/nonclone2" 2>&1); rc=$?
if [ "$rc" = 2 ] && [ ! -e "$exlog" ]; then ok "--record-current refuses a DEST without a commit"; else bad "record no commit: $rc $out"; fi
cur=$(git -C "$pub" rev-parse 'HEAD^{tree}')
out=$(stage --record-current "$pub" 2>&1); rc=$?
if [ "$rc" = 0 ] && grep -q "$cur" "$exlog"; then ok "--record-current logs the DEST's HEAD tree"; else bad "record: $rc $out"; fi
emptydest "$pub"
stage "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "after the bootstrap the export passes"; else bad "after bootstrap: $rc"; fi
# a log row from a run that was never pushed does not block (any logged tree passes)
echo 'second version' > "$repo/docs/b.md"; commit b2
stage "$tmp/never-pushed" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ] && [ "$(wc -l < "$exlog")" -ge 3 ]; then ok "a run that is never pushed leaves a row"; else bad "never pushed: $rc"; fi
emptydest "$pub"
stage "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "a stale row does not block: the clone's tree is in an earlier row"; else bad "stale row: $rc"; fi
rm -rf "${tmp:?}/never-pushed" "${tmp:?}/nonclone"
cp "$tmp/log.keep" "$exlog"; rm -rf "${pub:?}"; nolog
stage "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "the first export (no log, no commit) passes"; else bad "first export: $rc"; fi
rm -rf "${pub:?}"; nolog

# a failed scan leaves DEST unchanged and does not log
echo 'name-two' > "$repo/docs/leak.md"; commit leak; regen leak
mkdir -p "$tmp/dest2/.git"
out=$(stage "$tmp/dest2" 2>&1); rc=$?
if [ "$rc" = 1 ] && [ "$(ls -A "$tmp/dest2")" = .git ]; then ok "a failing scan (exit 1) leaves DEST untouched"; else bad "dest after scan fail: $rc $(ls -A "$tmp/dest2")"; fi
if [ ! -e "$exlog" ]; then ok "a failed export is not logged"; else bad "logged a failure"; fi
git -C "$repo" rm -q docs/leak.md; commit unleak; regen unleak
printf 'one\n' > "$tmp/short.txt"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/short.txt" stage "$tmp/dest3" 2>&1); rc=$?
if [ "$rc" = 2 ] && [ ! -e "$tmp/dest3" ]; then ok "a setup error (exit 2) leaves DEST uncreated"; else bad "dest3: $rc"; fi
nolog

# a dirty tree is refused; a deleted file is exit 2 without a traceback
echo changed >> "$repo/docs/b.md"
out=$(stage "$tmp/d4" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'docs/b.md' && [ ! -e "$tmp/d4" ]; then ok "an edited selected file is refused"; else bad "dirty: $rc $out"; fi
git -C "$repo" add docs/b.md
out=$(stage "$tmp/d4" 2>&1); rc=$?
if [ "$rc" = 2 ]; then ok "a staged but uncommitted selected file is refused"; else bad "staged: $rc"; fi
git -C "$repo" reset -q docs/b.md; git -C "$repo" checkout -q docs/b.md
rm "$repo/docs/b.md"
out=$(stage "$tmp/d4" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'deleted: docs/b.md' && ! echo "$out" | grep -q Traceback; then ok "a deleted selected file is exit 2 with a message"; else bad "deleted: $rc $out"; fi
git -C "$repo" checkout -q docs/b.md
echo untracked > "$repo/docs/new.md"
stage "$tmp/d4" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ] && [ ! -e "$tmp/d4/docs/new.md" ]; then ok "an untracked file is not exported"; else bad "untracked: $rc"; fi
rm -rf "${tmp:?}/d4"; rm -f "$repo/docs/new.md"; nolog
# a selected file renamed in the index is refused, naming the old path (PY-7)
git -C "$repo" mv docs/b.md docs/b-moved.md
out=$(stage "$tmp/d5" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'renamed away: docs/b.md' && [ ! -e "$tmp/d5" ]; then ok "a selected file renamed in the index is refused"; else bad "renamed: $rc $out"; fi
git -C "$repo" mv docs/b-moved.md docs/b.md; rm -rf "${tmp:?}/d5"; nolog
# a DEST reached through a symlink into the checkout is refused (PY-21)
ln -s "$repo" "$tmp/repo-link"
out=$(stage "$tmp/repo-link/inside" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'outside this checkout' && [ ! -e "$repo/inside" ]; then ok "a DEST through a symlink into the checkout is refused"; else bad "symlinked dest: $rc $out"; fi
rm -rf "${repo:?}/inside" "$tmp/repo-link"; nolog
# a missing sibling module is exit 2 with one line, never a traceback (fail closed)
mv "$repo/scripts/held_back.py" "$tmp/held_back.keep"
out=$(stage "$tmp/d6" 2>&1); rc=$?
if [ "$rc" = 2 ] && ! echo "$out" | grep -q Traceback && echo "$out" | grep -q 'held_back.py' && [ ! -e "$tmp/d6" ]; then ok "a missing scripts/held_back.py is exit 2 without a traceback"; else bad "missing held_back: $rc $out"; fi
mv "$tmp/held_back.keep" "$repo/scripts/held_back.py"
mv "$repo/scripts/md_fence.py" "$tmp/md_fence.keep"
out=$(stage "$tmp/d6" 2>&1); rc=$?
if [ "$rc" = 2 ] && ! echo "$out" | grep -q Traceback && [ "$(echo "$out" | wc -l)" = 1 ] && echo "$out" | grep -q 'md_fence.py' && [ ! -e "$tmp/d6" ]; then ok "a missing scripts/md_fence.py is exit 2 with one line"; else bad "missing md_fence: $rc $out"; fi
mv "$tmp/md_fence.keep" "$repo/scripts/md_fence.py"
# usage errors exit 2, never 1 (1 means scan hits) (PY-8)
stage >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "no arguments is a usage error, exit 2"; else bad "no args: $rc"; fi
stage --record-current >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--record-current without DEST is a usage error, exit 2"; else bad "record no dest: $rc"; fi

# the manifest: a new selected file and a stale line are both listed
echo 'newfile' > "$repo/docs/c.md"; commit c
out=$(stage "$tmp/d5" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'not in the manifest: docs/c.md'; then ok "a selected path missing from the manifest is listed, exit 2"; else bad "manifest new: $rc $out"; fi
out=$(stage --update-manifest 2>&1)
if echo "$out" | grep -q 'added: docs/c.md'; then ok "--update-manifest prints what it added"; else bad "update: $out"; fi
commit m3
git -C "$repo" rm -q docs/c.md; commit rmc
out=$(stage "$tmp/d5" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'selects nothing: docs/c.md'; then ok "a manifest line that selects nothing is listed, exit 2"; else bad "manifest stale: $rc $out"; fi
regen stale
stage "$tmp/d5" >/dev/null 2>&1; rc=$?; if [ "$rc" = 0 ]; then ok "the regenerated manifest passes"; else bad "regen: $rc"; fi
rm -rf "${tmp:?}/d5"; nolog

# the copy is read from the HEAD blob, not the working tree: an edit hidden from
# git status (assume-unchanged, skip-worktree) must not be exported
git -C "$repo" update-index --assume-unchanged docs/b.md
echo WORKTREE-EDIT >> "$repo/docs/b.md"
stage "$tmp/dh" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ] && ! grep -q WORKTREE-EDIT "$tmp/dh/docs/b.md"; then ok "an assume-unchanged edit is not exported (HEAD blob)"; else bad "assume-unchanged: $rc"; fi
rm -rf "${tmp:?}/dh"
git -C "$repo" update-index --no-assume-unchanged docs/b.md
git -C "$repo" update-index --skip-worktree docs/b.md
stage "$tmp/dh" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ] && ! grep -q WORKTREE-EDIT "$tmp/dh/docs/b.md"; then ok "a skip-worktree edit is not exported (HEAD blob)"; else bad "skip-worktree: $rc"; fi
rm -rf "${tmp:?}/dh"
git -C "$repo" update-index --no-skip-worktree docs/b.md; git -C "$repo" checkout -q docs/b.md; nolog

# the tree logged for DEST is the tree the clone's own `git add -A` makes: a
# clone with an ignore file and autocrlf (its local config) must still be accepted
printf 'one\r\ntwo\r\n' > "$repo/docs/crlf.md"; echo ignored > "$repo/docs/ignored.md"; commit crlf; regen crlf
pubg="$tmp/pubg"; git init -q "$pubg"
git -C "$pubg" config core.autocrlf true; git -C "$pubg" config core.excludesFile "$tmp/gi"; echo 'docs/ignored.md' > "$tmp/gi"
stage "$pubg" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "export into a clone with ignore rules and autocrlf"; else bad "pubg stage: $rc"; fi
git -C "$pubg" add -A 2>/dev/null; git -C "$pubg" -c user.name=x -c user.email=x@example.invalid commit -qm g1 >/dev/null 2>&1
wantg=$(git -C "$pubg" rev-parse 'HEAD^{tree}')
if grep -q "$wantg" "$exlog"; then ok "the logged tree equals the clone's own tree (ignore file, autocrlf)"; else bad "tree g: $(tail -1 "$exlog") vs $wantg"; fi
emptydest "$pubg"
stage "$pubg" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "that clone is accepted for the next export"; else bad "pubg again: $rc"; fi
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
if [ "$rc" = 2 ] && [ ! -e "$tmp/half1" ] && echo "$out" | grep -q 'unexpected OSError' && ! echo "$out" | grep -q Traceback; then ok "an error while copying: exit 2 without a traceback, a new DEST is removed"; else bad "copy fail: $rc $out"; fi
mkdir -p "$tmp/half2/.git"
out=$(py_stage "$tmp/half2"); rc=$?
if [ "$rc" = 2 ] && [ "$(ls -A "$tmp/half2")" = ".git" ] && [ ! -e "$exlog" ]; then ok "an error while copying leaves a .git-only DEST as it was, nothing logged"; else bad "copy fail 2: $rc $(ls -A "$tmp/half2")"; fi
rm -rf "${tmp:?}/half2"
: > "$tmp/notadir"
out=$(BUENZLI_EXPORT_LOG="$tmp/notadir/exports.log" stage "$tmp/half3" 2>&1); rc=$?
if [ "$rc" = 2 ] && [ ! -e "$tmp/half3" ] && echo "$out" | grep -q 'export log' && ! echo "$out" | grep -q Traceback; then ok "a log that cannot be written: exit 2, the copied files are removed again"; else bad "log fail: $rc $out"; fi
mkdir -p "$tmp/half4/.git"
BUENZLI_EXPORT_LOG="$tmp/notadir/exports.log" stage "$tmp/half4" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ] && [ "$(ls -A "$tmp/half4")" = ".git" ]; then ok "a log failure leaves a .git-only DEST as it was"; else bad "log fail 2: $rc $(ls -A "$tmp/half4")"; fi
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
# a byte order mark before a (private) heading does not hide the heading (PY-4)
bom=$(printf '\357\273\277')
lenient "byte order mark before the heading" "$bom## X ($mp)
secretword
## Y
kept"
# ... and nor does one further down the file, before the heading or inside it
lenient "byte order mark before a later heading" "intro
$bom## X ($mp)
secretword
## Y
kept"
lenient "byte order mark inside the heading" "intro
## X$bom ($mp)
secretword
## Y
kept"
# a fence of the other character inside a fenced block does not close it, so the
# prose after the block is still checked for private comments (PY-5)
probe "private comment after a mixed-fence block" "~~~
\`\`\`
~~~
x <!-- $mp note secretword -->"

# evidence guard: case-insensitive, by prefix
for glob in "$ev/*" "Evidence/*" "evidence-notes/*"; do
  d=$(echo "$glob" | cut -d/ -f1); mkdir -p "$repo/$d"; echo x > "$repo/$d/n.md"
  printf '%s\n' "$glob" > "$repo/export/allow-list.txt"; commit "ev $d"
  out=$(stage "$tmp/pe" 2>&1); rc=$?
  if [ "$rc" = 2 ] && [ ! -e "$tmp/pe" ] && echo "$out" | grep -q 'component starting with evidence'; then ok "export-stage itself refuses an allow-list selecting $d/"; else bad "evidence $d: $rc $out"; fi
done
# a symlink selection is refused
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"; ln -s b.md "$repo/docs/link.md"; commit link
stage "$tmp/ps" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "export-stage refuses a selected symlink"; else bad "symlink: $rc"; fi
# an allow-list line that selects nothing
git -C "$repo" rm -q docs/link.md; printf 'nothing/*\n' > "$repo/export/allow-list.txt"; commit nothing
stage "$tmp/ps" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "an allow-list line that selects nothing is refused"; else bad "empty line: $rc"; fi

# private repo names come from the repo list; none there is a setup error
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"; printf 'canary-zq7x\n' > "$repo/$ev/denylist/repo-list.txt"
commit nonames; regen nonames
stage "$tmp/pn" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ] && [ ! -e "$tmp/pn" ]; then ok "a repo list without a private-repo line is a setup error"; else bad "no names: $rc"; fi


# the export log lives in the repo (export/exports.log) and the old per-machine
# log is merged in. Every case here leaves BUENZLI_EXPORT_LOG unset and HOME in
# a temp folder, so the real old log is never read.
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"
printf '# private-repo: %s\ncanary-zq7x\n' "$priv" > "$repo/$ev/denylist/repo-list.txt"
commit relog; regen relog
home="$tmp/home"; oldlog="$home/.config/agent-buenzli/exports.log"; replog="$repo/export/exports.log"
mkdir -p "$home/.config/agent-buenzli"
stage_h() { env -u BUENZLI_EXPORT_LOG HOME="$home" "$repo/scripts/export-stage" "$@"; }
t1=$(printf '%040d' 1); t2=$(printf '%040d' 2); t3=$(printf '%040d' 3)
r1="2026-01-01 bootstrap $t1"; r2="2026-01-02 bootstrap $t2"; r3="2026-01-03 bootstrap $t3"
reset_logs() { rm -f "$replog" "$oldlog"; rm -rf "${tmp:?}/nd"; }

reset_logs
out=$(stage_h "$tmp/nd" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(wc -l < "$replog")" = 1 ] && grep -q "$(git -C "$repo" rev-parse HEAD)" "$replog" && [ ! -e "$oldlog" ] && [ ! -e "$exlog" ]; then ok "log default is the repo file: one row appended there, nothing under HOME"; else bad "log default: $rc $out"; fi

reset_logs
printf '%s\n%s\n' "$r1" "$r2" > "$oldlog"; printf '%s\n' "$r1" > "$replog"
before=$(cksum < "$oldlog")
out=$(stage_h "$tmp/nd" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'merged 1 row(s)' && [ "$(grep -cxF "$r2" "$replog")" = 1 ] && [ "$(grep -cxF "$r1" "$replog")" = 1 ]; then ok "old log merged: only the row the repo log lacks is added"; else bad "merge 1: $rc $out"; fi
rm -rf "${tmp:?}/nd"; rows=$(wc -l < "$replog")
out=$(stage_h "$tmp/nd" 2>&1); rc=$?
if [ "$rc" = 0 ] && ! echo "$out" | grep -q 'merged' && [ "$(grep -cxF "$r2" "$replog")" = 1 ] && [ "$(wc -l < "$replog")" = "$rows" ] \
  && [ "$before" = "$(cksum < "$oldlog")" ]; then ok "a second run merges nothing and adds no duplicate row; the old file's bytes are unchanged"; else bad "merge 2: $rc $out"; fi
reset_logs
stage_h "$tmp/nd" >/dev/null 2>&1; rm -rf "${tmp:?}/nd"; stage_h "$tmp/nd" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ] && [ "$(wc -l < "$replog")" = 1 ]; then ok "two stages of the same commit and tree add one log row (WRITE-01)"; else bad "dup row: $rc $(wc -l < "$replog")"; fi
rm -rf "${tmp:?}/nd"
# two rows only the old log holds: both are merged, each once
reset_logs
printf '%s\n' "$r1" "$r2" "$r3" > "$oldlog"; printf '%s\n' "$r1" > "$replog"
out=$(stage_h "$tmp/nd" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'merged 2 row(s)' && [ "$(grep -cxF "$r2" "$replog")" = 1 ] && [ "$(grep -cxF "$r3" "$replog")" = 1 ] \
  && [ "$(grep -cxF "$r1" "$replog")" = 1 ]; then
  ok "two rows only the old log holds are both merged, each once"
else
  bad "merge 2 rows: $rc $out"
fi
rm -rf "${tmp:?}/nd"
# --merge-old-log LOG merges into that file even when BUENZLI_EXPORT_LOG is set (the dry run's copy)
reset_logs
printf '%s\n' "$r1" "$r2" > "$oldlog"; printf '%s\n' "$r1" > "$tmp/copy.log"
out=$(HOME="$home" BUENZLI_EXPORT_LOG="$tmp/copy.log" "$repo/scripts/export-stage" --merge-old-log "$tmp/copy.log" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q 'merged 1 row(s)' && [ "$(grep -cxF "$r2" "$tmp/copy.log")" = 1 ] && [ ! -e "$replog" ]; then ok "--merge-old-log LOG merges into LOG although BUENZLI_EXPORT_LOG is set; the repo log is untouched"; else bad "merge target: $rc $out"; fi
out=$(HOME="$home" BUENZLI_EXPORT_LOG="$tmp/copy.log" "$repo/scripts/export-stage" --merge-old-log 2>&1); rc=$?
if [ "$rc" = 0 ] && ! echo "$out" | grep -q merged; then ok "--merge-old-log without LOG still does nothing under the override"; else bad "merge no target: $rc $out"; fi

reset_logs
printf '%s\nthis is junk\n\n' "$r1" > "$oldlog"
out=$(stage_h "$tmp/nd" 2>&1); rc=$?
if [ "$rc" = 0 ] && echo "$out" | grep -q '1 line(s) of the old log are not rows' && echo "$out" | grep -q 'merged 1 row(s)' && ! grep -q junk "$replog"; then ok "lines of the old log that are not rows are counted and reported, not merged"; else bad "junk: $rc $out"; fi

# a tree only another machine logged does not block DEST
reset_logs
fm="$tmp/fm"; rm -rf "${fm:?}"; git init -q "$fm"
BUENZLI_EXPORT_LOG="$tmp/fm.log" stage "$fm" >/dev/null 2>&1
git -C "$fm" add -A; git -C "$fm" -c user.name=x -c user.email=x@example.invalid commit -qm fm1
ft=$(git -C "$fm" rev-parse 'HEAD^{tree}'); emptydest "$fm"
printf '%s\n' "$r1" > "$replog"
out=$(stage_h "$fm" 2>&1); rc=$?
if [ "$rc" != 2 ] || ! echo "$out" | grep -q 'in no row of the export log'; then bad "foreign control: $rc $out"; fi
printf '2026-01-03 bootstrap %s\n' "$ft" > "$oldlog"; rm -f "$replog"
out=$(stage_h "$fm" 2>&1); rc=$?
if [ "$rc" = 0 ]; then ok "a foreign machine's row in the old log unblocks DEST"; else bad "foreign: $rc $out"; fi
rm -rf "${fm:?}" "$tmp/fm.log"

# the log is private: an allow-list that selects it is refused
reset_logs
printf 'row\n' > "$replog"; printf 'docs/*.md\nscripts/*\nexport/exports.log\n' > "$repo/export/allow-list.txt"; commit logsel
out=$(stage_h "$tmp/nd" 2>&1); rc=$?
if [ "$rc" = 2 ] && [ ! -e "$tmp/nd" ] && echo "$out" | grep -q 'the export log is private and cannot be selected'; then ok "an allow-list line selecting export/exports.log is refused (exit 2)"; else bad "log selected: $rc $out"; fi
git -C "$repo" rm -q export/exports.log; printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"; commit logunsel; regen logunsel
out=$(stage --update-manifest 2>&1)
if ! echo "$out" | grep -q -e '^added' -e '^removed'; then ok "--update-manifest reports nothing added or removed"; else bad "update after: $out"; fi
reset_logs

# a deny line may select nothing (and may name the private log)
printf 'docs/*.md\nscripts/*\n!nothing/*\n!export/exports.log\n' > "$repo/export/allow-list.txt"; commit denynone; regen denynone
out=$(stage_h "$tmp/dn" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ -d "$tmp/dn" ]; then ok "deny line may select nothing"; else bad "deny nothing: $rc $out"; fi
printf 'docs/*.md\nscripts/*\n' > "$repo/export/allow-list.txt"; commit denyoff; regen denyoff
reset_logs

# the placeholder hold-back keeps the clone's catalogue, the local plugin folders it names (from the clone's HEAD,
# modes included) and says in the README that agent-buenzli is not installable yet
printf 'docs/*.md\nscripts/*\n.claude-plugin/*\nREADME.md\n' > "$repo/export/allow-list.txt"
mkdir -p "$repo/.claude-plugin"
printf '# T\n\n## Install\n\nclaude plugin install agent-buenzli\n' > "$repo/README.md"
cat > "$repo/.claude-plugin/marketplace.json" <<'J'
{ "name": "m", "owner": { "name": "o" }, "renames": { "old": "pa" },
  "plugins": [ { "name": "pa", "source": { "source": "git-subdir", "url": "https://example.invalid/x.git", "path": "p", "ref": "main",
  "sha": "0000000000000000000000000000000000000000" } } ] }
J
commit placeholder; regen placeholder
hb="$tmp/hb"; mkdir -p "$hb"; git -C "$hb" init -q -b main
mkdir -p "$hb/.claude-plugin" "$hb/old-a/hooks" "$hb/old-b"
printf '{ "name": "m", "plugins": [ { "name": "old-a", "source": "./old-a" }, { "name": "old-b", "source": "./old-b" } ] }\n' > "$hb/.claude-plugin/marketplace.json"
echo 'run' > "$hb/old-a/hooks/run.sh"; chmod +x "$hb/old-a/hooks/run.sh"; echo 'b' > "$hb/old-b/plugin.txt"
git -C "$hb" add -A; git -C "$hb" -c user.name=x -c user.email=x@example.invalid commit -qm old
stage --record-current "$hb" >/dev/null 2>&1; emptydest "$hb"
out=$(stage "$hb" 2>&1); rc=$?
if [ "$rc" = 0 ] && [ "$(cat "$hb/old-a/hooks/run.sh")" = run ] && [ -x "$hb/old-a/hooks/run.sh" ] && [ "$(cat "$hb/old-b/plugin.txt")" = b ]; then ok "hold-back: the local source folders of the kept catalogue stay (from the clone's HEAD, exec bit kept)"; else bad "keep sources: $rc $out"; fi
if grep -q old-a "$hb/.claude-plugin/marketplace.json" && ! grep -q renames "$hb/.claude-plugin/marketplace.json"; then ok "hold-back: the clone's catalogue is kept"; else bad "catalogue not kept"; fi
if grep -q 'agent-buenzli is not installable yet' "$hb/README.md" && [ "$(grep -c '## Install' "$hb/README.md")" = 1 ]; then ok "hold-back: the README says agent-buenzli is not installable yet"; else bad "README notice: $(cat "$hb/README.md")"; fi
hm="$tmp/hm"; mkdir -p "$hm"; git -C "$hm" init -q -b main; mkdir -p "$hm/.claude-plugin"
printf '{ "name": "m", "plugins": [ { "name": "old-a", "source": "./old-a" } ] }\n' > "$hm/.claude-plugin/marketplace.json"
git -C "$hm" add -A; git -C "$hm" -c user.name=x -c user.email=x@example.invalid commit -qm old
stage --record-current "$hm" >/dev/null 2>&1; emptydest "$hm"
out=$(stage "$hm" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'points at ./old-a but the public clone has no such folder'; then ok "hold-back: a source folder the clone does not hold is refused"; else bad "missing source: $rc $out"; fi
reset_logs

exit $fail

#!/bin/sh
# Canary tests for scripts/denylist-scan (core/process/public-release.md).
# Builds a throwaway git repo with the scripts, a repo list and canary files;
# no real list is read (every run sets BUENZLI_DENYLIST_LOCAL or HOME, and
# BUENZLI_PUBLIC_IDENTITY points at a temp file).
# Usage: scripts/test/denylist-scan-test.sh   Exit 0 when every case passes.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1  # a global commit.gpgsign would prompt for a passphrase
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }

repo="$tmp/repo"
mkdir -p "$repo/scripts" "$repo/evidence/denylist" "$repo/evidence/projects" "$repo/stacks/x"
cp "$here/denylist-scan" "$here/git_env.py" "$here/held_back.py" "$here/md_fence.py" "$repo/scripts/"
git -C "$repo" init -q
git -C "$repo" config user.name "Test Author"
git -C "$repo" config user.email "test@example.invalid"
printf '# private-repo: acme-vault\ncanary-zq7x\n' > "$repo/evidence/denylist/repo-list.txt"
printf 'neutral\nsays canary-zq7x here\n' > "$repo/stacks/x/rule.md"
echo 'canary-zq7x in evidence' > "$repo/evidence/projects/p.md"
echo 'clean' > "$repo/stacks/x/canary-zq7x-name.md"
printf 'bin\000ary' > "$repo/stacks/x/blob.dat"
nolocal="$tmp/missing.txt"
# spelled out in parts: the export rules flag literal links into evidence
ev=evidence
priv="acme-vault"
scan() { "$repo/scripts/denylist-scan" "$@"; }
# never read the real public identity
export BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity"

out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>"$tmp/err"); rc=$?
if [ "$rc" = 1 ]; then ok "--tree exits 1 on hits"; else bad "--tree exit $rc"; fi
if echo "$out" | grep -q '^hit in stacks/x/rule.md:2 (repo list)$'; then ok "canary under stacks/ hits with file:line"; else bad "stacks canary: $out"; fi
if echo "$out" | grep -q 'evidence/'; then bad "evidence/ was scanned in --tree"; else ok "canary under evidence/ does not hit"; fi
if echo "$out" | grep -q '^hit in stacks/x/<masked>:0 (repo list, file name)$'; then ok "file name hit, name masked"; else bad "file name: $out"; fi
if echo "$out" | grep -q '^hit in stacks/x/blob.dat: non-text'; then ok "non-text file reported"; else bad "non-text: $out"; fi
if cat "$tmp/err" | grep -q 'canary-zq7x' || echo "$out" | grep -q 'canary-zq7x'; then bad "matched term printed"; else ok "matched term never printed"; fi
if grep -q 'WARNING' "$tmp/err"; then ok "--tree --allow-missing-local warns when the local list is missing"; else bad "no warning"; fi

# a missing list blocks --tree unless --allow-missing-local
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'local list missing'; then ok "--tree exits 2 when the local list is missing"; else bad "tree missing local: $rc $out"; fi
mv "$repo/evidence/denylist/repo-list.txt" "$tmp/repo-list.keep"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/repo-list.keep" scan --tree 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'repo list missing'; then ok "--tree exits 2 when the repo list is missing"; else bad "tree missing repo list: $rc $out"; fi
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/repo-list.keep" scan --tree --allow-missing-local 2>&1 >/dev/null)
if echo "$out" | grep -q 'WARNING.*repo list missing'; then ok "--allow-missing-local warns loudly for the repo list"; else bad "repo list warning: $out"; fi
mv "$tmp/repo-list.keep" "$repo/evidence/denylist/repo-list.txt"

# a folder named after a term, content hits inside it, an outside folder named after a term
mkdir -p "$repo/stacks/canary-zq7x-dir" "$tmp/out-canary-zq7x/sub"
echo 'canary-zq7x again' > "$repo/stacks/canary-zq7x-dir/f.md"
echo 'canary-zq7x outside' > "$tmp/out-canary-zq7x/sub/g.md"
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>&1; BUENZLI_DENYLIST_LOCAL="$nolocal" scan --allow-missing-local "$tmp/out-canary-zq7x" 2>&1)
if echo "$out" | grep -q 'canary-zq7x'; then bad "term printed through a path: $out"; else ok "no term printed through folder paths"; fi
if echo "$out" | grep -q '^hit in stacks/<masked>/f.md:1 (repo list)$'; then ok "content hit under a masked folder"; else bad "masked content: $out"; fi
if echo "$out" | grep -q '^hit in <masked>/sub/g.md:1 (repo list)$'; then ok "outside folder masked"; else bad "outside masked: $out"; fi
rm -r "$repo/stacks/canary-zq7x-dir"

rm "$repo/stacks/x/canary-zq7x-name.md" "$repo/stacks/x/blob.dat"
echo 'Test Author wrote this' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)'; then ok "git user name hits"; else bad "git config: $rc $out"; fi
echo 'neutral' > "$repo/stacks/x/rule.md"
if BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local >/dev/null 2>&1; then ok "clean tree exits 0"; else bad "clean tree"; fi
# only the exact name and e-mail of the public-identity file are public, never an
# origin owner; a missing identity file exempts nothing
ident="$tmp/public-identity"
printf 'PubHandle\npub@example.invalid\n' > "$ident"
git -C "$repo" config user.name "PubHandle"
echo 'see github.com/PubHandle/some-repo' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 0 ]; then ok "public-identity name is exempt"; else bad "public name: $rc $out"; fi
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)'; then ok "missing identity file: no exemption"; else bad "missing identity: $rc $out"; fi
git -C "$repo" remote add origin "/srv/git/PubHandle/some-repo.git"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ]; then ok "local-path origin owner is not exempt"; else bad "local-path origin: $rc $out"; fi
git -C "$repo" remote set-url origin "https://git.example.invalid/PubHandle/some-repo.git"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ]; then ok "non-GitHub origin owner is not exempt"; else bad "non-GitHub origin: $rc $out"; fi
git -C "$repo" remote remove origin
git -C "$repo" config user.name "PubHandle Extra"
echo 'by PubHandle Extra' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ]; then ok "a name that only contains the public name still hits"; else bad "inexact name: $rc $out"; fi
# case variants of the identity are not exempt (exact comparison, terms match case-insensitively)
git -C "$repo" config user.name "pubhandle"
echo 'by pubhandle' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)'; then ok "case variant of the public name still hits"; else bad "name case: $rc $out"; fi
git -C "$repo" config user.name "PubHandle"
git -C "$repo" config user.email "PUB@example.invalid"
echo 'mail pub@example.invalid' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)'; then ok "case variant of the public e-mail still hits"; else bad "email case: $rc $out"; fi
git -C "$repo" config user.email "test@example.invalid"
# a non-UTF-8 identity file is a setup error: exit 2, no term, no traceback
printf 'Pub\377Handle\npub@example.invalid\n' > "$tmp/bad-identity"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/bad-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'public identity unreadable' && ! echo "$out" | grep -q 'Traceback\|Pub'; then ok "non-UTF-8 identity file exits 2, no traceback, no term"; else bad "bad identity: $rc $out"; fi
echo 'mail test@example.invalid' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)'; then ok "e-mail still scanned when the name is exempt"; else bad "email: $rc $out"; fi
git -C "$repo" config user.email "pub@example.invalid"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
if [ "$rc" = 0 ]; then ok "public-identity e-mail is exempt"; else bad "public email: $rc $out"; fi
git -C "$repo" config user.email "test@example.invalid"
echo 'neutral' > "$repo/stacks/x/rule.md"
git -C "$repo" config user.name "Test Author"

# a malformed pattern or an unreadable list is a setup error without a traceback
printf 'fine\n(unclosed\n' > "$tmp/badrx.txt"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/badrx.txt" scan --tree 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q '^denylist-scan: local list:2: invalid pattern$' && ! echo "$out" | grep -q 'Traceback\|unclosed'; then ok "malformed pattern exits 2 with list:line, no traceback"; else bad "bad regex: $rc $out"; fi
mkdir "$tmp/dirlist"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/dirlist" scan --tree 2>&1); rc=$?
if [ "$rc" = 2 ] && ! echo "$out" | grep -q 'Traceback'; then ok "unreadable list exits 2, no traceback"; else bad "dir list: $rc $out"; fi

# setup messages show ~/..., not the expanded home
mkdir -p "$tmp/home"
out=$(env -u BUENZLI_DENYLIST_LOCAL HOME="$tmp/home" "$repo/scripts/denylist-scan" --tree 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'tried ~/.config/agent-buenzli/denylist.local.txt' && ! echo "$out" | grep -q "$tmp/home"; then ok "setup message prints ~/..., not the home path"; else bad "home path: $rc $out"; fi

# the scan prints a path under $HOME as ~/... (above); the temp folder may be there
shown=$(printf '%s' "$nolocal" | sed "s|^$HOME/|~/|")
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --export 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -qF "tried $shown"; then ok "--export fails closed without the local list, prints the path tried"; else bad "export missing list: $rc $out"; fi
printf 'name-one\nname-two\n' > "$tmp/nocanary.txt"
BUENZLI_DENYLIST_LOCAL="$tmp/nocanary.txt" scan --export >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export fails the canary self-test without a canary pattern"; else bad "self-test: $rc"; fi
printf 'name-one\n' > "$tmp/short.txt"; echo 'buenzli-denylist-canary' >> "$tmp/short.txt"
BUENZLI_DENYLIST_LOCAL="$tmp/short.txt" scan --export >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export fails below the minimum pattern count"; else bad "minimum: $rc"; fi
printf 'name-one\nname-two\nbuenzli-denylist-canary\n' > "$tmp/good.txt"
export BUENZLI_DENYLIST_LOCAL="$tmp/good.txt"
scan --export >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "--export passes with a full local list on a clean tree"; else bad "export good: $rc"; fi
asset_stage="$tmp/asset-stage"
mkdir -p "$asset_stage/docs/assets/buenzli"
printf 'binary\000fixture' > "$asset_stage/docs/assets/buenzli/buenzli-256.png"
scan --export "$asset_stage" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "--export permits a reviewed binary at its staged path"; else bad "staged binary: $rc"; fi
cp "$asset_stage/docs/assets/buenzli/buenzli-256.png" "$asset_stage/buenzli-256.png"
out=$(scan --export "$asset_stage" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'buenzli-256.png: non-text'; then
  ok "--export refuses an unreviewed path with the same binary name"
else
  bad "unreviewed binary: $rc $out"
fi
echo 'name-two' > "$repo/stacks/x/leak.md"
out=$(scan --export 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'leak.md:1 (local list)'; then ok "--export hits the local list"; else bad "export local hit: $rc $out"; fi
rm "$repo/stacks/x/leak.md"
ln -s rule.md "$repo/stacks/x/link.md"
scan --export >/dev/null 2>&1; rc=$?
if [ "$rc" = 1 ]; then ok "--export refuses symlinks"; else bad "symlink: $rc"; fi
rm "$repo/stacks/x/link.md"
scan --export "$repo/evidence/projects" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export refuses an evidence/ path"; else bad "evidence guard: $rc"; fi

# a nested evidence folder in a staging dir, outside and inside the checkout
mkdir -p "$tmp/stage/evidence" "$repo/stage2/evidence"
echo 'plain' > "$tmp/stage/evidence/e.md"; echo 'plain' > "$repo/stage2/evidence/e.md"
scan --export "$tmp/stage" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export refuses a nested evidence/ outside the checkout"; else bad "nested outside: $rc"; fi
scan --export "$repo/stage2" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export refuses a nested evidence/ inside the checkout"; else bad "nested inside: $rc"; fi
rm -r "$tmp/stage" "$repo/stage2"

# build and dependency folders are hits in an export, not skipped
mkdir -p "$tmp/stage3/deps/x" "$tmp/stage3/a/node_modules"
echo 'plain' > "$tmp/stage3/deps/x/d.ex"; echo 'plain' > "$tmp/stage3/ok.md"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage3/deps: build or dependency folder' && echo "$out" | grep -q 'stage3/a/node_modules: build'; then ok "--export reports deps/ and node_modules/ as hits"; else bad "build dirs: $rc $out"; fi

# fail closed: a missing PATH, an option in a path slot, a symlinked folder,
# an unreadable file or folder, a nested .git folder
scan --export "$tmp/no-such-stage" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export exits 2 on a PATH that does not exist"; else bad "missing path: $rc"; fi
scan --export --public-repo "$tmp/stage3" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export exits 2 on an option in the PATH slot"; else bad "option as path: $rc"; fi
mkdir -p "$tmp/linked-canary-zq7x"; echo 'canary-zq7x behind a link' > "$tmp/linked-canary-zq7x/l.md"
mkdir -p "$tmp/stage4"; echo 'plain' > "$tmp/stage4/ok.md"; ln -s "$tmp/linked-canary-zq7x" "$tmp/stage4/linkdir"
out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage4/linkdir: symlink' && ! echo "$out" | grep -q 'canary-zq7x'; then ok "--export reports a symlinked folder as a hit, naming no term"; else bad "symlinked dir: $rc $out"; fi
rm "$tmp/stage4/linkdir"
if [ "$(id -u)" != 0 ]; then
  echo 'plain' > "$tmp/stage4/locked.md"; chmod 000 "$tmp/stage4/locked.md"
  out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
  if [ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage4/locked.md: file cannot be read'; then ok "--export reports an unreadable file"; else bad "unreadable file: $rc $out"; fi
  rm -f "$tmp/stage4/locked.md"
  mkdir "$tmp/stage4/lockdir"; echo 'plain' > "$tmp/stage4/lockdir/x.md"; chmod 000 "$tmp/stage4/lockdir"
  out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
  if [ "$rc" = 2 ] && echo "$out" | grep -q 'cannot be read'; then ok "--export exits 2 on an unreadable folder"; else bad "unreadable dir: $rc $out"; fi
  chmod 755 "$tmp/stage4/lockdir"; rm -r "$tmp/stage4/lockdir"
else
  ok "unreadable file and folder cases skipped (running as root)"
fi
mkdir -p "$tmp/stage4/.git" "$tmp/stage4/sub/.git"; echo 'x' > "$tmp/stage4/sub/.git/config"
out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage4/sub/.git: nested .git folder' && ! echo "$out" | grep -q 'stage4/.git'; then ok "--export skips only the top-level .git, reports a nested one"; else bad "nested git: $rc $out"; fi
rm -r "$tmp/stage4" "$tmp/linked-canary-zq7x"

# export rules: the private repo name and links into evidence
printf 'see %s\n[x](../%s/a.md)\n' "$priv" "$ev" > "$tmp/stage3/ok.md"; rm -r "$tmp/stage3/deps" "$tmp/stage3/a"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'ok.md:1 (export rule, private repo name)' && echo "$out" | grep -q 'ok.md:2 (export rule, link into evidence)'; then ok "--export rules catch the private repo name and evidence links"; else bad "export rules: $rc $out"; fi
old_priv="sample-playbook""-private"
mkdir -p "$tmp/stage3/sub" "$tmp/stage3/core/templates"
printf 'was %s\n' "$old_priv" > "$tmp/stage3/ok.md"
printf '[up](../ok.md) [anchor](#x) [web](https://example.invalid/a.md) [dir](../sub/)\n[gone](../MOVED.md)\n[out](../../elsewhere.md)\n' > "$tmp/stage3/sub/s.md"
printf '[project file](../../docs/README.md)\n' > "$tmp/stage3/core/templates/t.md"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'ok.md:1 (export rule, private-suffixed name)'; then ok "--export rules catch any <name>-private name"; else bad "old repo name: $rc $out"; fi
if [ "$(echo "$out" | grep -c 'link to a file not in the export')" = 2 ] && echo "$out" | grep -q 's.md:2 (export rule, link to a file not in the export)' \
  && echo "$out" | grep -q 's.md:3 (export rule, link'; then ok "--export reports links to unstaged files, not live links or templates"; else bad "dead links: $rc $out"; fi
rm -r "$tmp/stage3/sub" "$tmp/stage3/core"

# The dead-link rule skips fenced code blocks (scripts/md_fence.py), and only it: every other rule reads them.
mkdir -p "$tmp/stage3/docs"; rm "$tmp/stage3/ok.md"
cat > "$tmp/stage3/docs/f.md" <<'DOC'
```go
Name[T](arg)
says canary-zq7x
```
Name[T](arg)
DOC
# a byte order mark hides no fence, as in export-stage's strip: else the closing line would open a block
printf '\357\273\277~~~\n[a](gone.md)\n~~~\n[b](gone.md)\n' > "$tmp/stage3/docs/bom.md"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 1 ] && ! echo "$out" | grep -q 'docs/f.md:2' && ! echo "$out" | grep -q 'docs/bom.md:2'; then ok "--export: a link-like call in a fence is silent"; else bad "fenced link: $rc $out"; fi
if echo "$out" | grep -q 'docs/f.md:5 (export rule, link to a file not in the export)' \
  && echo "$out" | grep -q 'docs/bom.md:4 (export rule, link to a file not in the export)'; then ok "--export: the same text after the closing fence is reported"; else bad "link after fence: $out"; fi
if echo "$out" | grep -q 'docs/f.md:3 (repo list)'; then ok "--export: a private term in a fence is still reported"; else bad "term in fence: $out"; fi
mv "$repo/scripts/md_fence.py" "$tmp/md_fence.keep"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'md_fence.py cannot be loaded' && ! echo "$out" | grep -q Traceback; then ok "--export: a missing scripts/md_fence.py is exit 2, no traceback"; else bad "missing md_fence: $rc $out"; fi
mv "$tmp/md_fence.keep" "$repo/scripts/md_fence.py"
rm -r "$tmp/stage3/docs"
mv "$repo/scripts/git_env.py" "$tmp/git_env.keep"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'git_env.py cannot be loaded (ModuleNotFoundError); scan refused' && ! echo "$out" | grep -q Traceback; then ok "a missing scripts/git_env.py refuses the scan"; else bad "missing git_env: $rc $out"; fi
mv "$tmp/git_env.keep" "$repo/scripts/git_env.py"

# The md_links fixture path is exempt from the dead-link rule only.
fx="$tmp/stage3/scripts/test/fixtures/md_links/a"
mkdir -p "$fx" "$tmp/stage3/docs"; rm "$tmp/stage3/ok.md"
printf '[gone](../MOVED.md)\n' > "$fx/F.md"
printf '[gone](../MOVED.md)\n' > "$tmp/stage3/docs/F.md"
printf 'addr %s\n' "$(printf '%s%s' ::1 :2)" > "$fx/G.md"  # the address is built at run time: this file is scanned
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
if [ "$rc" = 1 ] && ! echo "$out" | grep -q 'md_links/a/F.md' && echo "$out" | grep -q 'docs/F.md:1 (export rule, link to a file not in the export)' \
  && echo "$out" | grep -q 'md_links/a/G.md:1 (export rule, IPv6 address)'; then ok "--export exempts the md_links fixtures from the dead-link rule only"; else bad "md_links exemption: $rc $out"; fi
rm -r "$tmp/stage3/scripts" "$tmp/stage3/docs"

# The kept old plugin folders (placeholder pin, catalogue without agent-buenzli) are exempt from the dead-link rule
# only: they are byte copies of the public clone's HEAD. Every other rule still applies there, and outside them
# (and without the placeholder) a dead link is still a hit.
hb3="$tmp/stage3"
mkdir -p "$hb3/.claude-plugin" "$hb3/harnesses" "$hb3/old-a" "$hb3/docs"
printf '{ "name": "m", "plugins": [ { "name": "old-a", "source": "./old-a" } ] }\n' > "$hb3/.claude-plugin/marketplace.json"
printf '{ "sha": "%s" }\n' 0000000000000000000000000000000000000000 > "$hb3/harnesses/install-source.json"
printf '[gone](../codex/README.md)\naddr %s\n' "$(printf '%s%s' ::1 :2)" > "$hb3/old-a/README.md"
printf '[gone](../MOVED.md)\n' > "$hb3/docs/F.md"
out=$(scan --export "$hb3" 2>&1); rc=$?
if [ "$rc" = 1 ] && ! echo "$out" | grep -q 'old-a/README.md:1' && echo "$out" | grep -q 'old-a/README.md:2 (export rule, IPv6 address)' \
  && echo "$out" | grep -q 'docs/F.md:1 (export rule, link to a file not in the export)'; then ok "--export exempts the kept old plugin folders from the dead-link rule only"; else bad "held-back links: $rc $out"; fi
printf '{ "sha": "%s" }\n' 1111111111111111111111111111111111111111 > "$hb3/harnesses/install-source.json"
out=$(scan --export "$hb3" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'old-a/README.md:1 (export rule, link to a file not in the export)'; then ok "--export: with a real pin nothing is held back, the dead link is a hit"; else bad "real pin links: $rc $out"; fi
rm -r "$hb3/.claude-plugin" "$hb3/harnesses" "$hb3/old-a" "$hb3/docs"
mkdir -p "$hb3/docs"; printf '# ok\n' > "$hb3/docs/ok.md"
mv "$repo/scripts/held_back.py" "$tmp/held_back.keep"
out=$(scan --export "$hb3" 2>&1); rc=$?
if [ "$rc" = 2 ] && echo "$out" | grep -q 'held_back.py cannot be loaded' && ! echo "$out" | grep -q Traceback; then ok "--export: a missing scripts/held_back.py is exit 2, no traceback"; else bad "missing held_back: $rc $out"; fi
mv "$tmp/held_back.keep" "$repo/scripts/held_back.py"; rm -r "$hb3/docs"

git -C "$repo" add -A

# --public-repo: fresh history and a public identity
git -C "$repo" commit -qm private
printf 'Public Bot\nbot@example.invalid\n' > "$tmp/pub-ident"
export BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident"
pub="$tmp/public"; git init -q "$pub"; echo 'x' > "$pub/x.md"; git -C "$pub" add x.md
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 1"
scan --public-repo "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "--public-repo passes a fresh history with a public identity"; else bad "public clean: $rc"; fi
# a binary file in a public commit: a reviewed path passes, any other is a hit
bin="$tmp/public-binary"; git init -q "$bin"
git -C "$bin" config user.name "$(git -C "$pub" log -1 --format=%an)"
git -C "$bin" config user.email "$(git -C "$pub" log -1 --format=%ae)"
mkdir -p "$bin/docs/assets/buenzli"; printf 'binary\000fixture' > "$bin/docs/assets/buenzli/buenzli-256.png"
git -C "$bin" add -A; git -C "$bin" commit -qm add
scan --public-repo "$bin" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "--public-repo permits a reviewed binary"; else bad "public reviewed binary: $rc"; fi
cp "$bin/docs/assets/buenzli/buenzli-256.png" "$bin/blob.dat"; git -C "$bin" add -A; git -C "$bin" commit -qm blob
out=$(scan --public-repo "$bin" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'blob.dat: non-text'; then ok "--public-repo refuses an unreviewed binary"; else bad "public binary: $rc $out"; fi
echo 'y' > "$pub/y.md"; git -C "$pub" add y.md
git -C "$pub" -c user.name="Test Author" -c user.email="bot@example.invalid" commit -qm "export 2"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '(git config, author name)' && ! echo "$out" | grep -q 'Test Author'; then ok "--public-repo hits a private identity without printing it"; else bad "public identity: $rc $out"; fi
# in a git hook the variables name another repository: the scan still reads the clone it was given
hooked="$tmp/hooked"; git init -q "$hooked"; echo 'x' > "$hooked/x.md"; git -C "$hooked" add x.md
git -C "$hooked" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm own
out=$(GIT_DIR="$hooked/.git" GIT_INDEX_FILE="$hooked/.git/index" scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '(git config, author name)'; then ok "--public-repo in a git hook scans the clone it was given"; else bad "scan in a hook: $rc $out"; fi
git clone -q "$repo" "$tmp/carried"
out=$(scan --public-repo "$tmp/carried" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'also in this repo (history carried over)'; then ok "--public-repo refuses carried-over history"; else bad "carried: $rc $out"; fi

# ---- generic export rules (P:I1): one case per shape, probes spelled in parts
# so this file scans clean
stg="$tmp/rules"; mkdir -p "$stg"
probe() { printf '%s\n' "$1" > "$stg/p.md"; scan --export "$stg" 2>&1; }
hit_rule() { # name, text, expected label
  out=$(probe "$2"); if echo "$out" | grep -q "p.md:1 (export rule, $3)"; then ok "rule: $1 hits"; else bad "rule $1: $out"; fi; }
clean_rule() { out=$(probe "$2"); if [ -z "$out" ]; then ok "rule: $1 is clean"; else bad "rule $1 clean: $out"; fi; }
at="@"
hit_rule "e-mail" "mail person${at}corp.test now" "e-mail address"
clean_rule "reserved e-mail domain" "mail person${at}example.invalid or a${at}b.example.org or c${at}host.example"
printf 'Pub Handle\npub%scorp.test\n' "$at" > "$tmp/ident2"
out=$(printf 'x pub%scorp.test\n' "$at" > "$stg/p.md"; BUENZLI_PUBLIC_IDENTITY="$tmp/ident2" scan --export "$stg" 2>&1)
if [ -z "$out" ]; then ok "rule: the public address from the identity file is exempt"; else bad "public address: $out"; fi
out=$(printf 'x other%scorp.test\n' "$at" > "$stg/p.md"; BUENZLI_PUBLIC_IDENTITY="$tmp/ident2" scan --export "$stg" 2>&1)
if echo "$out" | grep -q 'e-mail address'; then ok "rule: another address at the public domain hits"; else bad "same domain: $out"; fi
hit_rule "IPv4" "server 10.20.30"".40 up" "IPv4 address"
clean_rule "documentation and loopback IPv4" "192.0.2.7 198.51.100.9 203.0.113.250 127.0.0.1 0.0.0.0 version 1.2.3.4.5"
hit_rule "macOS home path" "see /Us""ers/someone/x" "home path"
hit_rule "Windows home path" "see C:\\Us""ers\\someone" "home path"
hit_rule "GitHub token" "tok gh""p_abcdefghij0123456789" "token or key"
hit_rule "fine-grained token" "tok github""_pat_abcdefghij0123456789" "token or key"
hit_rule "API key" "key s""k-abcdefghijklmnopqrstuv" "token or key"
hit_rule "AWS key" "key AK""IAABCDEFGHIJKLMNOP" "token or key"
hit_rule "Slack token" "key xo""xb-abcdefghij12" "token or key"
hit_rule "PEM block" "-----BEG""IN PRIVATE KEY-----" "token or key"
hit_rule "private-suffixed name" "repo some-thing-priv""ate here" "private-suffixed name"
# cargo-hack's --ignore-private (rule RS-42) is the one exempt word, and only as that whole option.
clean_rule "cargo-hack's option for unpublished crates" "run \`cargo hack check --all-targets --ignore-priv""ate\` in CI"
hit_rule "a name after the exempt option" "--ignore-priv""ate some-thing-priv""ate" "private-suffixed name"
hit_rule "a name that starts like the exempt option" "--ignore-priv""ate-x-priv""ate" "private-suffixed name"
hit_rule "a name that ends like the exempt option" "acme--ignore-priv""ate" "private-suffixed name"
hit_rule "the exempt option in upper case" "--IGNORE-PRIV""ATE" "private-suffixed name"
hit_rule "the exempt option without its dashes" "repo ignore-priv""ate here" "private-suffixed name"
hit_rule "another option with the suffix" "--some-thing-priv""ate" "private-suffixed name"
hit_rule "a name glued to a short option" "gh -Rsome-thing-priv""ate" "private-suffixed name"
hit_rule "a name after an option's equals sign" "gh --repo=some-thing-priv""ate" "private-suffixed name"
hit_rule "non-GitHub ssh remote" "git@host.test:o/r.git" "non-GitHub ssh remote"
hit_rule "ssh Host line" "Host mybox" "ssh Host line"
clean_rule "GitHub ssh remote" "git@github.com:o/r.git"
hit_rule "capitalised evidence path" "see Evidence/runs/x.md for more" "path into evidence"
hit_rule "Linux home path" "see /ho""me/someone/x" "home path"
hit_rule "scp shape with a host without a TLD" "scp f.txt deploy${at}buildbox:/srv/x" "ssh user@host"
hit_rule "ssh shape with a slash" "deploy${at}buildbox/srv" "ssh user@host"
clean_rule "a version after an at sign" "pkg${at}1.2.3/x and name${at}host.example:y and git${at}my-alias:o/r.git"
priv_us=$(echo "$priv" | tr - _); priv_none=$(echo "$priv" | tr -d -)
hit_rule "private repo name with an underscore" "see $priv_us here" "private repo name"
hit_rule "private repo name without a separator" "see $priv_none here" "private repo name"
hit_rule "IPv6 address" "host 2a02:1234:5678:"":1 up" "IPv6 address"
hit_rule "full IPv6 address" "host 2a02:1234:5678:9abc:def0:1234:5678"":9abc up" "IPv6 address"
clean_rule "documentation, loopback and look-alike IPv6" "2001:db8::1 ::1 :: std::vector Foo::Bar at 12:30:45 mac aa:bb:cc:dd:ee:ff x :: t"
hit_rule "Google API key" "key AI""zaSyA1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6" "token or key"
clean_rule "a version with a build number is no IPv4" "jdk-25.0.5.1+2 and 25.0.5.1_2-jdk"
hit_rule "IPv4 before a plus" "10.20.30"".40 + 1" "IPv4 address"
hit_rule "IPv4 after a host word" "server 10.20.30"".40 up" "IPv4 address"
clean_rule "dotted version strings" "version 1.2.3.4 and v1.2.3.4 and ~> 1.2.3.4 and release 5.6.7.8"
hit_rule "plain evidence path" "see ${ev}/runs/x.md for more" "path into evidence"
hit_rule "backticked evidence path" "see \`${ev}/runs/\` for more" "path into evidence"
clean_rule "the word evidence without a path" "good evidence for this; evidence, then more"
mkdir -p "$stg/scripts"; printf 'see %s/runs/\n' "$ev" > "$stg/scripts/export-stage"
out=$(scan --export "$stg/scripts" 2>&1)
printf 'ok\n' > "$stg/p.md"; out=$(scan --export "$stg" 2>&1)
if echo "$out" | grep -q 'scripts/export-stage'; then bad "evidence path in the export tooling should be exempt: $out"; else ok "rule: export tooling is exempt from the evidence path rule"; fi
rm -r "$stg/scripts"

# case-insensitive evidence guard (P:M3)
mkdir -p "$tmp/stg5/Evidence-notes"; echo plain > "$tmp/stg5/Evidence-notes/a.md"
scan --export "$tmp/stg5" >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "--export refuses Evidence-notes/ (case-insensitive prefix)"; else bad "evidence case: $rc"; fi
rm -r "$tmp/stg5"

# a term across a line break (P:M5)
printf 'alpha beta\nbuenzli-denylist-canary\nother-one\n' > "$tmp/wrap-list.txt"
printf 'about alpha\nbeta here\n' > "$stg/p.md"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/wrap-list.txt" scan --export "$stg" 2>&1)
if echo "$out" | grep -q '^hit in rules/p.md:1 (local list)$'; then ok "a term wrapped over a line break hits at the paragraph start"; else bad "wrapped: $out"; fi
printf 'alpha\n\nbeta\n' > "$stg/p.md"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/wrap-list.txt" scan --export "$stg" 2>&1); if [ -z "$out" ]; then ok "separate paragraphs are not joined"; else bad "paragraphs: $out"; fi

# NFC on both sides (C:M16): decomposed text meets a precomposed pattern
printf 'caf\303\251-term\n' > "$tmp/nfc-list.txt"; echo 'buenzli-denylist-canary' >> "$tmp/nfc-list.txt"; echo 'other-one' >> "$tmp/nfc-list.txt"
printf 'x cafe\314\201-term y\n' > "$stg/p.md"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/nfc-list.txt" scan --export "$stg" 2>&1)
if echo "$out" | grep -q 'p.md:1 (local list)'; then ok "decomposed text hits a precomposed pattern (NFC)"; else bad "nfc: $out"; fi

# an unexpected exception exits 2, no traceback, no message text (C:M16)
out=$(python3 -c "
import runpy, subprocess, sys
subprocess.run = lambda *a, **k: 1 / 0
sys.argv = ['denylist-scan', '--tree']
runpy.run_path('$repo/scripts/denylist-scan', run_name='__main__')
" 2>&1); rc=$?
if [ "$rc" = 2 ] && ! echo "$out" | grep -q Traceback && echo "$out" | grep -q 'unexpected ZeroDivisionError'; then ok "an unexpected exception exits 2 without a traceback"; else bad "exit 2: $rc $out"; fi

# --public-repo: identity must match positively, tags and file contents are scanned (P:M1, C:M16)
mkpub() { rm -rf "$pub"; git init -q "$pub"; echo "$1" > "$pub/x.md"; git -C "$pub" add x.md
  git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 1"; }
mkpub 'fine'
scan --public-repo "$pub" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then ok "--public-repo passes author == committer == identity"; else bad "public ok: $rc"; fi
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -q --amend --no-edit --author="Other Person <other@example.invalid>"
out=$(GIT_COMMITTER_NAME="Public Bot" GIT_COMMITTER_EMAIL="bot@example.invalid" scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'not the public identity, author name' && ! echo "$out" | grep -q 'Other Person'; then ok "--public-repo hits an author that is not the identity, without printing it"; else bad "author: $rc $out"; fi
mkpub 'fine'
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" tag -a v1 -m "release canary-zq7x"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'tag.*(repo list, tag message)'; then ok "--public-repo scans tag messages"; else bad "tag msg: $rc $out"; fi
git -C "$pub" tag -d v1 >/dev/null
git -C "$pub" -c user.name="Someone Else" -c user.email="else@example.invalid" tag -a v2 -m "ok"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'tagger name'; then ok "--public-repo checks the tagger against the identity"; else bad "tagger: $rc $out"; fi
git -C "$pub" tag -d v2 >/dev/null
echo 'canary-zq7x in a file' > "$pub/y.md"; git -C "$pub" add y.md
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 2"
git -C "$pub" rm -q y.md; git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 3"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'y.md:1 (repo list)' && ! echo "$out" | grep -q 'canary-zq7x'; then ok "--public-repo scans file contents of every commit, also deleted files"; else bad "public contents: $rc $out"; fi
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 2 ]; then ok "--public-repo exits 2 without an identity file"; else bad "no identity: $rc"; fi


# --public-repo: a failing git query is exit 2, never a silent pass (the fake
# fails the named git subcommand with exit status 1)
mkpub 'fine'
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" tag -a v9 -m ok
failing() { # subcommand, then the --public-repo path
  python3 -c "
import runpy, subprocess, sys
real = subprocess.run
def fake(cmd, *a, **k):
    out = real(cmd, *a, **k)
    if '$1' in cmd:
        out.returncode = 1
    return out
subprocess.run = fake
sys.argv = ['denylist-scan', '--public-repo', sys.argv[1]]
runpy.run_path('$repo/scripts/denylist-scan', run_name='__main__')
" "$2" 2>&1
}
for sub in --batch-check for-each-ref rev-list ls-tree; do
  out=$(failing "$sub" "$pub"); rc=$?
  if [ "$rc" = 2 ] && ! echo "$out" | grep -q Traceback; then ok "--public-repo exits 2 when git $sub fails"; else bad "public $sub fail: $rc $out"; fi
done

# --tree and --export without PATH: a failing `git ls-files` (a corrupt index) is exit 2,
# never an empty file list that passes (PY-1)
cp -R "$repo" "$tmp/brokenidx"
printf 'not an index' > "$tmp/brokenidx/.git/index"
for m in --tree --export; do
  out=$("$tmp/brokenidx/scripts/denylist-scan" $m 2>&1); rc=$?
  if [ "$rc" = 2 ] && echo "$out" | grep -q 'git ls-files failed'; then ok "$m exits 2 when git ls-files fails"; else bad "broken index $m: $rc $out"; fi
done
rm -rf "$tmp/brokenidx"

# --public-repo: a record separator byte in a commit message cannot hide the rest
# of the message from the scan (PY-2)
mkpub 'fine'
printf 'ok\n\036canary-zq7x after the separator\n' > "$tmp/rs-msg"
echo 'z' > "$pub/z.md"; git -C "$pub" add z.md
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -q --cleanup=verbatim -F "$tmp/rs-msg"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '(repo list, message)' && ! echo "$out" | grep -q 'canary-zq7x'; then ok "--public-repo scans a message past a record separator byte"; else bad "separator message: $rc $out"; fi

# --public-repo: a gitlink (submodule) is reported, and its path is name-checked (PY-3)
mkpub 'fine'
git -C "$pub" update-index --add --cacheinfo "160000,$(git -C "$pub" rev-parse HEAD),sub-canary-zq7x"
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 2"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '<masked>: submodule (refused in export)' \
  && echo "$out" | grep -q '<masked>:0 (repo list, file name)' && ! echo "$out" | grep -q 'canary-zq7x'; then ok "--public-repo reports a gitlink and checks its path"; else bad "gitlink: $rc $out"; fi

# --public-repo: a symlink is reported, and its path is name-checked like any file
mkpub 'fine'
ln -s x.md "$pub/link-canary-zq7x"; git -C "$pub" add "link-canary-zq7x"
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 2"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '<masked>: symlink (refused in export)' \
  && echo "$out" | grep -q '<masked>:0 (repo list, file name)' && ! echo "$out" | grep -q 'canary-zq7x'; then ok "--public-repo reports a symlink and checks its path"; else bad "symlink path: $rc $out"; fi

# usage errors exit 2, never 1 (1 means hits) (PY-8)
scan >/dev/null 2>&1; rc=$?
if [ "$rc" = 2 ]; then ok "no arguments is a usage error, exit 2"; else bad "no args: $rc"; fi

# ---- (?allow-in:<prefix>/): a pattern skips files under the prefix, relative to
# the scanned root, in every mode; a file just outside the prefix still hits
r2="$tmp/allow"; mkdir -p "$r2/scripts" "$r2/evidence/denylist" "$r2/docs" "$r2/xdocs" "$r2/core/docs"
cp "$here/denylist-scan" "$here/git_env.py" "$here/held_back.py" "$here/md_fence.py" "$r2/scripts/"
git -C "$r2" init -q
git -C "$r2" config user.name "Public Bot"; git -C "$r2" config user.email "bot@example.invalid"
printf '# private-repo: acme-vault\n(?allow-in:docs/)zqid-[0-9]+\n(?allow-in:docs/)(?-i)ZqCase\n' > "$r2/evidence/denylist/repo-list.txt"
for f in docs/a.md xdocs/a.md core/docs/a.md docs.md docs-tmp; do echo "see zqid-12 in $f" > "$r2/$f"; done
echo 'ZqCase in docs' > "$r2/docs/c.md"; echo 'zqcase lower' > "$r2/xdocs/c.md"; echo 'ZqCase upper' > "$r2/core/c.md"
echo 'see zqid-12 in core/x.md' > "$r2/core/x.md"
scan2() { "$r2/scripts/denylist-scan" "$@"; }
allow_expect() { # label, output; hits expected in xdocs/a.md, core/docs/a.md, docs.md, docs-tmp, core/c.md, core/x.md, none in docs/
  out=$2
  for f in xdocs/a.md core/docs/a.md docs.md core/c.md core/x.md; do
    echo "$out" | grep -q "$f:1 (repo list)" || { bad "$1: no hit in $f: $out"; return; }
  done
  echo "$out" | grep -q 'docs-tmp:1 (repo list)' || { bad "$1: no hit in docs-tmp: $out"; return; }
  for f in docs/a.md docs/c.md; do
    echo "$out" | grep -qx "hit in $f:1 (repo list)" && { bad "$1: hit inside docs/: $out"; return; }
  done
  echo "$out" | grep -q '^hit in docs/' && { bad "$1: hit inside docs/: $out"; return; }
  echo "$out" | grep -q 'xdocs/c.md' && { bad "$1: (?-i) lost after the directive: $out"; return; }
  ok "$1: allow-in skips docs/ only, (?-i) still case-sensitive"
}
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/good.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident" scan2 --tree 2>&1); rc=$?
if [ "$rc" = 1 ]; then allow_expect "--tree" "$out"; else bad "--tree allow-in: $rc $out"; fi
mkdir -p "$tmp/allow-stage"; cp -R "$r2/docs" "$r2/xdocs" "$r2/core" "$r2/docs.md" "$r2/docs-tmp" "$tmp/allow-stage/"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/good.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident" scan2 --export "$tmp/allow-stage" 2>&1); rc=$?
out=$(echo "$out" | sed 's|hit in allow-stage/|hit in |')
if [ "$rc" = 1 ]; then allow_expect "--export <staging>" "$out"; else bad "--export allow-in: $rc $out"; fi
rm -r "$tmp/allow-stage"
# a top-level file named `docs` is not under docs/
mkdir -p "$tmp/fileroot"; echo 'see zqid-12 here' > "$tmp/fileroot/docs"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/good.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident" scan2 --export "$tmp/fileroot" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'fileroot/docs:1 (repo list)'; then ok "a top-level file named docs still hits"; else bad "file named docs: $rc $out"; fi
pub2="$tmp/allow-pub"; git init -q "$pub2"
cp -R "$r2/docs" "$r2/xdocs" "$r2/core" "$r2/docs.md" "$r2/docs-tmp" "$pub2/"; git -C "$pub2" add -A
git -C "$pub2" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 1"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/good.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident" scan2 --public-repo "$pub2" 2>&1); rc=$?
out=$(echo "$out" | sed 's|hit in commit [0-9a-f]* |hit in |')
if [ "$rc" = 1 ]; then allow_expect "--public-repo" "$out"; else bad "--public-repo allow-in: $rc $out"; fi
# the same content inside and outside docs/: --public-repo scans the blob again
# where another set of allow prefixes applies (one blob id, two verdicts)
pub3="$tmp/allow-pub-same"; git init -q "$pub3"; mkdir -p "$pub3/docs" "$pub3/xdocs"
echo 'see zqid-12 here' > "$pub3/docs/a.md"; echo 'see zqid-12 here' > "$pub3/xdocs/a.md"
git -C "$pub3" add -A; git -C "$pub3" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 1"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/good.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident" scan2 --public-repo "$pub3" 2>&1); rc=$?
out=$(echo "$out" | sed 's|hit in commit [0-9a-f]* |hit in |')
if [ "$rc" = 1 ] && echo "$out" | grep -qx 'hit in xdocs/a.md:1 (repo list)' && ! echo "$out" | grep -q '^hit in docs/'; then ok "--public-repo: identical content allowed in docs/ still hits outside it"; else bad "public same blob: $rc $out"; fi
# a path that leaves docs/ through .. is not under docs/; ./docs/ is
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/good.txt" BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident" scan2 "$r2/docs/../core/x.md" "$r2/./docs/a.md" 2>&1); rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q '^hit in core/x.md:1 (repo list)$' && ! echo "$out" | grep -q 'docs/a.md'; then ok "allow-in: paths are normalised (./docs/ allowed, docs/../core/ hits)"; else bad "normalised paths: $rc $out"; fi
# a malformed directive is exit 2 naming list:line only
for bad_line in '(?allow-in:)zqid' '(?allow-in:docs)zqid' '(?allow-in:docs/)' '(?allow-in:docs/)(?-i)' '(?allow-in:../docs/)zqid' '(?allow-in:./docs/)zqid' '(?allow-in:/docs/)zqid' '(?allow-in:docs/zqid'; do
  printf 'fine\n%s\n' "$bad_line" > "$tmp/badallow.txt"
  out=$(BUENZLI_DENYLIST_LOCAL="$tmp/badallow.txt" scan2 --tree 2>&1); rc=$?
  if [ "$rc" = 2 ] && [ "$out" = "denylist-scan: local list:2: invalid allow-in directive" ]; then ok "allow-in: malformed directive exits 2 naming the line"; else bad "malformed allow-in: $rc $out"; fi
done

exit $fail

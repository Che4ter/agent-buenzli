#!/bin/sh
# Canary tests for scripts/denylist-scan (core/process/public-release.md).
# Builds a throwaway git repo with the scripts, a repo list and canary files;
# no real list is read (every run sets BUENZLI_DENYLIST_LOCAL or HOME, and
# BUENZLI_PUBLIC_IDENTITY points at a temp file).
# Usage: scripts/test/denylist-scan-test.sh   Exit 0 when every case passes.
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }

repo="$tmp/repo"
mkdir -p "$repo/scripts" "$repo/evidence/denylist" "$repo/evidence/projects" "$repo/stacks/x"
cp "$here/denylist-scan" "$repo/scripts/"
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
[ "$rc" = 1 ] && ok "--tree exits 1 on hits" || bad "--tree exit $rc"
echo "$out" | grep -q '^hit in stacks/x/rule.md:2 (repo list)$' && ok "canary under stacks/ hits with file:line" || bad "stacks canary: $out"
echo "$out" | grep -q 'evidence/' && bad "evidence/ was scanned in --tree" || ok "canary under evidence/ does not hit"
echo "$out" | grep -q '^hit in stacks/x/<masked>:0 (repo list, file name)$' && ok "file name hit, name masked" || bad "file name: $out"
echo "$out" | grep -q '^hit in stacks/x/blob.dat: non-text' && ok "non-text file reported" || bad "non-text: $out"
cat "$tmp/err" | grep -q 'canary-zq7x' || echo "$out" | grep -q 'canary-zq7x' && bad "matched term printed" || ok "matched term never printed"
grep -q 'WARNING' "$tmp/err" && ok "--tree --allow-missing-local warns when the local list is missing" || bad "no warning"

# a missing list blocks --tree unless --allow-missing-local
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'local list missing' && ok "--tree exits 2 when the local list is missing" || bad "tree missing local: $rc $out"
mv "$repo/evidence/denylist/repo-list.txt" "$tmp/repo-list.keep"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/repo-list.keep" scan --tree 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'repo list missing' && ok "--tree exits 2 when the repo list is missing" || bad "tree missing repo list: $rc $out"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/repo-list.keep" scan --tree --allow-missing-local 2>&1 >/dev/null)
echo "$out" | grep -q 'WARNING.*repo list missing' && ok "--allow-missing-local warns loudly for the repo list" || bad "repo list warning: $out"
mv "$tmp/repo-list.keep" "$repo/evidence/denylist/repo-list.txt"

# a folder named after a term, content hits inside it, an outside folder named after a term
mkdir -p "$repo/stacks/canary-zq7x-dir" "$tmp/out-canary-zq7x/sub"
echo 'canary-zq7x again' > "$repo/stacks/canary-zq7x-dir/f.md"
echo 'canary-zq7x outside' > "$tmp/out-canary-zq7x/sub/g.md"
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>&1; BUENZLI_DENYLIST_LOCAL="$nolocal" scan --allow-missing-local "$tmp/out-canary-zq7x" 2>&1)
echo "$out" | grep -q 'canary-zq7x' && bad "term printed through a path: $out" || ok "no term printed through folder paths"
echo "$out" | grep -q '^hit in stacks/<masked>/f.md:1 (repo list)$' && ok "content hit under a masked folder" || bad "masked content: $out"
echo "$out" | grep -q '^hit in <masked>/sub/g.md:1 (repo list)$' && ok "outside folder masked" || bad "outside masked: $out"
rm -r "$repo/stacks/canary-zq7x-dir"

rm "$repo/stacks/x/canary-zq7x-name.md" "$repo/stacks/x/blob.dat"
echo 'Test Author wrote this' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)' && ok "git user name hits" || bad "git config: $rc $out"
echo 'neutral' > "$repo/stacks/x/rule.md"
BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local >/dev/null 2>&1 && ok "clean tree exits 0" || bad "clean tree"
# only the exact name and e-mail of the public-identity file are public, never an
# origin owner; a missing identity file exempts nothing
ident="$tmp/public-identity"
printf 'PubHandle\npub@example.invalid\n' > "$ident"
git -C "$repo" config user.name "PubHandle"
echo 'see github.com/PubHandle/some-repo' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 0 ] && ok "public-identity name is exempt" || bad "public name: $rc $out"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)' && ok "missing identity file: no exemption" || bad "missing identity: $rc $out"
git -C "$repo" remote add origin "/srv/git/PubHandle/some-repo.git"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && ok "local-path origin owner is not exempt" || bad "local-path origin: $rc $out"
git -C "$repo" remote set-url origin "https://git.example.invalid/PubHandle/some-repo.git"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && ok "non-GitHub origin owner is not exempt" || bad "non-GitHub origin: $rc $out"
git -C "$repo" remote remove origin
git -C "$repo" config user.name "PubHandle Extra"
echo 'by PubHandle Extra' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && ok "a name that only contains the public name still hits" || bad "inexact name: $rc $out"
# case variants of the identity are not exempt (exact comparison, terms match case-insensitively)
git -C "$repo" config user.name "pubhandle"
echo 'by pubhandle' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)' && ok "case variant of the public name still hits" || bad "name case: $rc $out"
git -C "$repo" config user.name "PubHandle"
git -C "$repo" config user.email "PUB@example.invalid"
echo 'mail pub@example.invalid' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)' && ok "case variant of the public e-mail still hits" || bad "email case: $rc $out"
git -C "$repo" config user.email "test@example.invalid"
# a non-UTF-8 identity file is a setup error: exit 2, no term, no traceback
printf 'Pub\377Handle\npub@example.invalid\n' > "$tmp/bad-identity"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/bad-identity" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'public identity unreadable' && ! echo "$out" | grep -q 'Traceback\|Pub' \
  && ok "non-UTF-8 identity file exits 2, no traceback, no term" || bad "bad identity: $rc $out"
echo 'mail test@example.invalid' > "$repo/stacks/x/rule.md"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'rule.md:1 (git config)' && ok "e-mail still scanned when the name is exempt" || bad "email: $rc $out"
git -C "$repo" config user.email "pub@example.invalid"
out=$(BUENZLI_PUBLIC_IDENTITY="$ident" BUENZLI_DENYLIST_LOCAL="$nolocal" scan --tree --allow-missing-local 2>/dev/null); rc=$?
[ "$rc" = 0 ] && ok "public-identity e-mail is exempt" || bad "public email: $rc $out"
git -C "$repo" config user.email "test@example.invalid"
echo 'neutral' > "$repo/stacks/x/rule.md"
git -C "$repo" config user.name "Test Author"

# a malformed pattern or an unreadable list is a setup error without a traceback
printf 'fine\n(unclosed\n' > "$tmp/badrx.txt"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/badrx.txt" scan --tree 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q '^denylist-scan: local list:2: invalid pattern$' && ! echo "$out" | grep -q 'Traceback\|unclosed' \
  && ok "malformed pattern exits 2 with list:line, no traceback" || bad "bad regex: $rc $out"
mkdir "$tmp/dirlist"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/dirlist" scan --tree 2>&1); rc=$?
[ "$rc" = 2 ] && ! echo "$out" | grep -q 'Traceback' && ok "unreadable list exits 2, no traceback" || bad "dir list: $rc $out"

# setup messages show ~/..., not the expanded home
mkdir -p "$tmp/home"
out=$(env -u BUENZLI_DENYLIST_LOCAL HOME="$tmp/home" "$repo/scripts/denylist-scan" --tree 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q 'tried ~/.config/agent-buenzli/denylist.local.txt' && ! echo "$out" | grep -q "$tmp/home" \
  && ok "setup message prints ~/..., not the home path" || bad "home path: $rc $out"

out=$(BUENZLI_DENYLIST_LOCAL="$nolocal" scan --export 2>&1); rc=$?
[ "$rc" = 2 ] && echo "$out" | grep -q "tried $nolocal" && ok "--export fails closed without the local list, prints the path tried" || bad "export missing list: $rc $out"
printf 'name-one\nname-two\n' > "$tmp/nocanary.txt"
BUENZLI_DENYLIST_LOCAL="$tmp/nocanary.txt" scan --export >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export fails the canary self-test without a canary pattern" || bad "self-test: $rc"
printf 'name-one\n' > "$tmp/short.txt"; echo 'buenzli-denylist-canary' >> "$tmp/short.txt"
BUENZLI_DENYLIST_LOCAL="$tmp/short.txt" scan --export >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export fails below the minimum pattern count" || bad "minimum: $rc"
printf 'name-one\nname-two\nbuenzli-denylist-canary\n' > "$tmp/good.txt"
export BUENZLI_DENYLIST_LOCAL="$tmp/good.txt"
scan --export >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "--export passes with a full local list on a clean tree" || bad "export good: $rc"
echo 'name-two' > "$repo/stacks/x/leak.md"
out=$(scan --export 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'leak.md:1 (local list)' && ok "--export hits the local list" || bad "export local hit: $rc $out"
rm "$repo/stacks/x/leak.md"
ln -s rule.md "$repo/stacks/x/link.md"
scan --export >/dev/null 2>&1; rc=$?
[ "$rc" = 1 ] && ok "--export refuses symlinks" || bad "symlink: $rc"
rm "$repo/stacks/x/link.md"
scan --export "$repo/evidence/projects" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export refuses an evidence/ path" || bad "evidence guard: $rc"

# a nested evidence folder in a staging dir, outside and inside the checkout
mkdir -p "$tmp/stage/evidence" "$repo/stage2/evidence"
echo 'plain' > "$tmp/stage/evidence/e.md"; echo 'plain' > "$repo/stage2/evidence/e.md"
scan --export "$tmp/stage" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export refuses a nested evidence/ outside the checkout" || bad "nested outside: $rc"
scan --export "$repo/stage2" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export refuses a nested evidence/ inside the checkout" || bad "nested inside: $rc"
rm -r "$tmp/stage" "$repo/stage2"

# build and dependency folders are hits in an export, not skipped
mkdir -p "$tmp/stage3/deps/x" "$tmp/stage3/a/node_modules"
echo 'plain' > "$tmp/stage3/deps/x/d.ex"; echo 'plain' > "$tmp/stage3/ok.md"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage3/deps: build or dependency folder' && echo "$out" | grep -q 'stage3/a/node_modules: build' \
  && ok "--export reports deps/ and node_modules/ as hits" || bad "build dirs: $rc $out"

# fail closed: a missing PATH, an option in a path slot, a symlinked folder,
# an unreadable file or folder, a nested .git folder
scan --export "$tmp/no-such-stage" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export exits 2 on a PATH that does not exist" || bad "missing path: $rc"
scan --export --public-repo "$tmp/stage3" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export exits 2 on an option in the PATH slot" || bad "option as path: $rc"
mkdir -p "$tmp/linked-canary-zq7x"; echo 'canary-zq7x behind a link' > "$tmp/linked-canary-zq7x/l.md"
mkdir -p "$tmp/stage4"; echo 'plain' > "$tmp/stage4/ok.md"; ln -s "$tmp/linked-canary-zq7x" "$tmp/stage4/linkdir"
out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage4/linkdir: symlink' && ! echo "$out" | grep -q 'canary-zq7x' \
  && ok "--export reports a symlinked folder as a hit, naming no term" || bad "symlinked dir: $rc $out"
rm "$tmp/stage4/linkdir"
if [ "$(id -u)" != 0 ]; then
  echo 'plain' > "$tmp/stage4/locked.md"; chmod 000 "$tmp/stage4/locked.md"
  out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
  [ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage4/locked.md: file cannot be read' && ok "--export reports an unreadable file" || bad "unreadable file: $rc $out"
  rm -f "$tmp/stage4/locked.md"
  mkdir "$tmp/stage4/lockdir"; echo 'plain' > "$tmp/stage4/lockdir/x.md"; chmod 000 "$tmp/stage4/lockdir"
  out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
  [ "$rc" = 2 ] && echo "$out" | grep -q 'cannot be read' && ok "--export exits 2 on an unreadable folder" || bad "unreadable dir: $rc $out"
  chmod 755 "$tmp/stage4/lockdir"; rm -r "$tmp/stage4/lockdir"
else
  ok "unreadable file and folder cases skipped (running as root)"
fi
mkdir -p "$tmp/stage4/.git" "$tmp/stage4/sub/.git"; echo 'x' > "$tmp/stage4/sub/.git/config"
out=$(scan --export "$tmp/stage4" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q '^hit in stage4/sub/.git: nested .git folder' && ! echo "$out" | grep -q 'stage4/.git' \
  && ok "--export skips only the top-level .git, reports a nested one" || bad "nested git: $rc $out"
rm -r "$tmp/stage4" "$tmp/linked-canary-zq7x"

# export rules: the private repo name and links into evidence
printf 'see %s\n[x](../%s/a.md)\n' "$priv" "$ev" > "$tmp/stage3/ok.md"; rm -r "$tmp/stage3/deps" "$tmp/stage3/a"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'ok.md:1 (export rule, private repo name)' && echo "$out" | grep -q 'ok.md:2 (export rule, link into evidence)' \
  && ok "--export rules catch the private repo name and evidence links" || bad "export rules: $rc $out"
old_priv="sample-playbook""-private"
mkdir -p "$tmp/stage3/sub" "$tmp/stage3/core/templates"
printf 'was %s\n' "$old_priv" > "$tmp/stage3/ok.md"
printf '[up](../ok.md) [anchor](#x) [web](https://example.invalid/a.md) [dir](../sub/)\n[gone](../MOVED.md)\n[out](../../elsewhere.md)\n' > "$tmp/stage3/sub/s.md"
printf '[project file](../../docs/README.md)\n' > "$tmp/stage3/core/templates/t.md"
out=$(scan --export "$tmp/stage3" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'ok.md:1 (export rule, private-suffixed name)' && ok "--export rules catch any <name>-private name" || bad "old repo name: $rc $out"
[ "$(echo "$out" | grep -c 'link to a file not in the export')" = 2 ] && echo "$out" | grep -q 's.md:2 (export rule, link to a file not in the export)' \
  && echo "$out" | grep -q 's.md:3 (export rule, link' && ok "--export reports links to unstaged files, not live links or templates" || bad "dead links: $rc $out"
rm -r "$tmp/stage3/sub" "$tmp/stage3/core"

git -C "$repo" add -A

# --public-repo: fresh history and a public identity
git -C "$repo" commit -qm private
printf 'Public Bot\nbot@example.invalid\n' > "$tmp/pub-ident"
export BUENZLI_PUBLIC_IDENTITY="$tmp/pub-ident"
pub="$tmp/public"; git init -q "$pub"; echo 'x' > "$pub/x.md"; git -C "$pub" add x.md
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 1"
scan --public-repo "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "--public-repo passes a fresh history with a public identity" || bad "public clean: $rc"
echo 'y' > "$pub/y.md"; git -C "$pub" add y.md
git -C "$pub" -c user.name="Test Author" -c user.email="bot@example.invalid" commit -qm "export 2"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q '(git config, author name)' && ! echo "$out" | grep -q 'Test Author' \
  && ok "--public-repo hits a private identity without printing it" || bad "public identity: $rc $out"
git clone -q "$repo" "$tmp/carried"
out=$(scan --public-repo "$tmp/carried" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'also in this repo (history carried over)' && ok "--public-repo refuses carried-over history" || bad "carried: $rc $out"

# ---- generic export rules (P:I1): one case per shape, probes spelled in parts
# so this file scans clean
stg="$tmp/rules"; mkdir -p "$stg"
probe() { printf '%s\n' "$1" > "$stg/p.md"; scan --export "$stg" 2>&1; }
hit_rule() { # name, text, expected label
  out=$(probe "$2"); echo "$out" | grep -q "p.md:1 (export rule, $3)" && ok "rule: $1 hits" || bad "rule $1: $out"; }
clean_rule() { out=$(probe "$2"); [ -z "$out" ] && ok "rule: $1 is clean" || bad "rule $1 clean: $out"; }
at="@"
hit_rule "e-mail" "mail person${at}corp.test now" "e-mail address"
clean_rule "reserved e-mail domain" "mail person${at}example.invalid or a${at}b.example.org or c${at}host.example"
printf 'Pub Handle\npub%scorp.test\n' "$at" > "$tmp/ident2"
out=$(printf 'x pub%scorp.test\n' "$at" > "$stg/p.md"; BUENZLI_PUBLIC_IDENTITY="$tmp/ident2" scan --export "$stg" 2>&1)
[ -z "$out" ] && ok "rule: the public address from the identity file is exempt" || bad "public address: $out"
out=$(printf 'x other%scorp.test\n' "$at" > "$stg/p.md"; BUENZLI_PUBLIC_IDENTITY="$tmp/ident2" scan --export "$stg" 2>&1)
echo "$out" | grep -q 'e-mail address' && ok "rule: another address at the public domain hits" || bad "same domain: $out"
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
hit_rule "IPv4 after a host word" "server 10.20.30"".40 up" "IPv4 address"
clean_rule "dotted version strings" "version 1.2.3.4 and v1.2.3.4 and ~> 1.2.3.4 and release 5.6.7.8"
hit_rule "plain evidence path" "see ${ev}/runs/x.md for more" "path into evidence"
hit_rule "backticked evidence path" "see \`${ev}/runs/\` for more" "path into evidence"
clean_rule "the word evidence without a path" "good evidence for this; evidence, then more"
mkdir -p "$stg/scripts"; printf 'see %s/runs/\n' "$ev" > "$stg/scripts/export-stage"
out=$(scan --export "$stg/scripts" 2>&1)
printf 'ok\n' > "$stg/p.md"; out=$(scan --export "$stg" 2>&1)
echo "$out" | grep -q 'scripts/export-stage' && bad "evidence path in the export tooling should be exempt: $out" || ok "rule: export tooling is exempt from the evidence path rule"
rm -r "$stg/scripts"

# case-insensitive evidence guard (P:M3)
mkdir -p "$tmp/stg5/Evidence-notes"; echo plain > "$tmp/stg5/Evidence-notes/a.md"
scan --export "$tmp/stg5" >/dev/null 2>&1; rc=$?
[ "$rc" = 2 ] && ok "--export refuses Evidence-notes/ (case-insensitive prefix)" || bad "evidence case: $rc"
rm -r "$tmp/stg5"

# a term across a line break (P:M5)
printf 'alpha beta\nbuenzli-denylist-canary\nother-one\n' > "$tmp/wrap-list.txt"
printf 'about alpha\nbeta here\n' > "$stg/p.md"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/wrap-list.txt" scan --export "$stg" 2>&1)
echo "$out" | grep -q '^hit in rules/p.md:1 (local list)$' && ok "a term wrapped over a line break hits at the paragraph start" || bad "wrapped: $out"
printf 'alpha\n\nbeta\n' > "$stg/p.md"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/wrap-list.txt" scan --export "$stg" 2>&1); [ -z "$out" ] && ok "separate paragraphs are not joined" || bad "paragraphs: $out"

# NFC on both sides (C:M16): decomposed text meets a precomposed pattern
printf 'caf\303\251-term\n' > "$tmp/nfc-list.txt"; echo 'buenzli-denylist-canary' >> "$tmp/nfc-list.txt"; echo 'other-one' >> "$tmp/nfc-list.txt"
printf 'x cafe\314\201-term y\n' > "$stg/p.md"
out=$(BUENZLI_DENYLIST_LOCAL="$tmp/nfc-list.txt" scan --export "$stg" 2>&1)
echo "$out" | grep -q 'p.md:1 (local list)' && ok "decomposed text hits a precomposed pattern (NFC)" || bad "nfc: $out"

# an unexpected exception exits 2, no traceback, no message text (C:M16)
out=$(python3 -c "
import runpy, subprocess, sys
subprocess.run = lambda *a, **k: 1 / 0
sys.argv = ['denylist-scan', '--tree']
runpy.run_path('$repo/scripts/denylist-scan', run_name='__main__')
" 2>&1); rc=$?
[ "$rc" = 2 ] && ! echo "$out" | grep -q Traceback && echo "$out" | grep -q 'unexpected ZeroDivisionError' \
  && ok "an unexpected exception exits 2 without a traceback" || bad "exit 2: $rc $out"

# --public-repo: identity must match positively, tags and file contents are scanned (P:M1, C:M16)
mkpub() { rm -rf "$pub"; git init -q "$pub"; echo "$1" > "$pub/x.md"; git -C "$pub" add x.md
  git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 1"; }
mkpub 'fine'
scan --public-repo "$pub" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && ok "--public-repo passes author == committer == identity" || bad "public ok: $rc"
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -q --amend --no-edit --author="Other Person <other@example.invalid>"
out=$(GIT_COMMITTER_NAME="Public Bot" GIT_COMMITTER_EMAIL="bot@example.invalid" scan --public-repo "$pub" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'not the public identity, author name' && ! echo "$out" | grep -q 'Other Person' \
  && ok "--public-repo hits an author that is not the identity, without printing it" || bad "author: $rc $out"
mkpub 'fine'
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" tag -a v1 -m "release canary-zq7x"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'tag.*(repo list, tag message)' && ok "--public-repo scans tag messages" || bad "tag msg: $rc $out"
git -C "$pub" tag -d v1 >/dev/null
git -C "$pub" -c user.name="Someone Else" -c user.email="else@example.invalid" tag -a v2 -m "ok"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'tagger name' && ok "--public-repo checks the tagger against the identity" || bad "tagger: $rc $out"
git -C "$pub" tag -d v2 >/dev/null
echo 'canary-zq7x in a file' > "$pub/y.md"; git -C "$pub" add y.md
git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 2"
git -C "$pub" rm -q y.md; git -C "$pub" -c user.name="Public Bot" -c user.email="bot@example.invalid" commit -qm "export 3"
out=$(scan --public-repo "$pub" 2>&1); rc=$?
[ "$rc" = 1 ] && echo "$out" | grep -q 'y.md:1 (repo list)' && ! echo "$out" | grep -q 'canary-zq7x' \
  && ok "--public-repo scans file contents of every commit, also deleted files" || bad "public contents: $rc $out"
out=$(BUENZLI_PUBLIC_IDENTITY="$tmp/no-identity" scan --public-repo "$pub" 2>&1); rc=$?
[ "$rc" = 2 ] && ok "--public-repo exits 2 without an identity file" || bad "no identity: $rc"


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
  [ "$rc" = 2 ] && ! echo "$out" | grep -q Traceback && ok "--public-repo exits 2 when git $sub fails" || bad "public $sub fail: $rc $out"
done

exit $fail

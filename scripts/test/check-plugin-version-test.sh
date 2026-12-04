#!/bin/sh
# Tests for scripts/check-plugin-version: builds a throwaway repo with one plugin.
# Usage: scripts/test/check-plugin-version-test.sh   Exit 0 when every case passes.
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }
r="$tmp/repo"
mkdir -p "$r/.claude-plugin" "$r/p/.claude-plugin"
git -C "$r" init -q
git -C "$r" config user.name "Test Author"
git -C "$r" config user.email "test@example.invalid"
echo '{"plugins":[{"name":"pl","source":"./p"}]}' >"$r/.claude-plugin/marketplace.json"
manifest() { echo "{\"name\":\"pl\",\"version\":\"$1\"}" >"$r/p/.claude-plugin/plugin.json"; }
run() { python3 "$here/check-plugin-version" "$r" >"$tmp/out" 2>&1; }
run_first() { python3 "$here/check-plugin-version" --first-release "$r" >"$tmp/out" 2>&1; }
commit() { git -C "$r" add -A && git -C "$r" commit -qm "$1" >/dev/null; }

manifest 0.1.0; echo a >"$r/p/f.txt"; commit one
run_first && ok "no tag yet passes with --first-release" || bad "no tag yet passes with --first-release"
run; rc=$?
[ $rc -eq 2 ] && ok "tagless clone without --first-release exits 2" || bad "tagless clone without --first-release exits 2 (got $rc)"

git -C "$r" tag pl--v0.1.0
run && ok "unchanged since tag passes" || bad "unchanged since tag passes"

echo b >>"$r/p/f.txt"; commit two
run && bad "changed without bump fails" || ok "changed without bump fails"

manifest 0.1.1; commit bump
run && ok "changed with bump passes" || bad "changed with bump passes"

git -C "$r" tag pl--v0.1.1; echo c >"$r/other.txt"; commit outside
run && ok "change outside the plugin passes" || bad "change outside the plugin passes"

echo '{"name":"pl"}' >"$r/p/.claude-plugin/plugin.json"
run && bad "missing version fails" || ok "missing version fails"
manifest 0.1.1
run && ok "restored manifest passes" || bad "restored manifest passes"

# (c) a new untracked file is a change
echo n >"$r/p/new-hook.sh"
run && bad "untracked new file without bump fails" || ok "untracked new file without bump fails"
rm "$r/p/new-hook.sh"
echo u >>"$r/p/f.txt"
run && bad "unstaged edit without bump fails" || ok "unstaged edit without bump fails"
git -C "$r" add -A
run && bad "staged edit without bump fails" || ok "staged edit without bump fails"
git -C "$r" reset -q --hard
run && ok "clean tree passes again" || bad "clean tree passes again"

# (e) a companion package (sibling folder, same plugin name) shares the version
mkdir -p "$r/codex"
companion() { echo "{\"name\":\"pl\",\"version\":\"$1\"}" >"$r/codex/plugin.json"; }
companion 0.1.0
run && bad "companion with another version fails" || ok "companion with another version fails"
grep -q "codex/plugin.json has version 0.1.0" "$tmp/out" && ok "names the companion" || bad "names the companion"
companion 0.1.1; commit companion
run && bad "new companion without bump fails" || ok "new companion without bump fails"
manifest 0.1.2; companion 0.1.2; commit "bump both"
run && ok "companion and plugin bumped together pass" || bad "companion and plugin bumped together pass"
git -C "$r" tag pl--v0.1.2
echo hook >"$r/codex/hook.py"
run && bad "companion change without bump fails" || ok "companion change without bump fails"
rm "$r/codex/hook.py"
echo '{"name":"other","version":"9.9.9"}' >"$r/unrelated.json"
mkdir -p "$r/other" && echo '{"name":"other","version":"9.9.9"}' >"$r/other/plugin.json"
run && ok "a sibling manifest of another plugin is not a companion" || bad "a sibling manifest of another plugin is not a companion"
rm -r "$r/other" "$r/unrelated.json"
run && ok "clean tree with companion passes" || bad "clean tree with companion passes"

# (f) a companion's package-sources.txt adds its build inputs outside both folders
mkdir -p "$r/shared"
echo digest >"$r/shared/digest.md"
printf '# comment\ncodex/plugin.json .codex-plugin/plugin.json\nshared/digest.md hooks/digest.md\n' >"$r/codex/package-sources.txt"
manifest 0.1.3; companion 0.1.3; commit "sources list"; git -C "$r" tag pl--v0.1.3
run && ok "listed inputs unchanged pass" || bad "listed inputs unchanged pass"
echo changed >>"$r/shared/digest.md"
run && bad "listed input outside the plugin changed without bump fails" || ok "listed input outside the plugin changed without bump fails"
git -C "$r" checkout -q -- shared/digest.md
rm "$r/shared/digest.md"
run && bad "listed input deleted without bump fails" || ok "listed input deleted without bump fails"
git -C "$r" checkout -q -- shared/digest.md
echo other >"$r/shared/unlisted.md"
run && ok "unlisted file next to a listed input passes" || bad "unlisted file next to a listed input passes"
rm "$r/shared/unlisted.md"
printf '../outside x\n' >>"$r/codex/package-sources.txt"
run; rc=$?
[ $rc -eq 2 ] && ok "source outside the repo exits 2" || bad "source outside the repo exits 2 (got $rc)"
git -C "$r" checkout -q -- codex/package-sources.txt

# (d) git errors and usage are exit 2, never a pass
# the plugin folders exist, so git is what fails, not a missing manifest
mkdir -p "$tmp/plain"
cp -r "$r/.claude-plugin" "$r/p" "$tmp/plain/"
python3 "$here/check-plugin-version" "$tmp/plain" >"$tmp/out" 2>&1; rc=$?
[ $rc -eq 2 ] && ok "not a git repo exits 2" || bad "not a git repo exits 2 (got $rc)"
grep -q "GitError" "$tmp/out" && ok "not a git repo is a git error" || bad "not a git repo is a git error"
python3 "$here/check-plugin-version" >"$tmp/out" 2>&1; rc=$?
[ $rc -eq 2 ] && ok "missing argument exits 2" || bad "missing argument exits 2 (got $rc)"
python3 "$here/check-plugin-version" "$tmp/none" >"$tmp/out" 2>&1; rc=$?
[ $rc -eq 2 ] && ok "missing directory exits 2" || bad "missing directory exits 2 (got $rc)"

# (b) public clone after export-stage: tree emptied with git rm, same files written back
cp -r "$r" "$tmp/pub"
git -C "$tmp/pub" rm -rq .
git -C "$r" archive HEAD | tar -x -C "$tmp/pub"
python3 "$here/check-plugin-version" "$tmp/pub" >"$tmp/out" 2>&1 \
  && ok "fresh export, files unchanged, passes" || bad "fresh export, files unchanged, passes"
echo z >>"$tmp/pub/p/f.txt"
python3 "$here/check-plugin-version" "$tmp/pub" >"$tmp/out" 2>&1 \
  && bad "fresh export, changed file, no bump fails" || ok "fresh export, changed file, no bump fails"
rm "$tmp/pub/p/f.txt"
python3 "$here/check-plugin-version" "$tmp/pub" >"$tmp/out" 2>&1 \
  && bad "fresh export, deleted file, no bump fails" || ok "fresh export, deleted file, no bump fails"
[ $fail -eq 0 ]

#!/usr/bin/env bash
# Tests scripts/build-binary, scripts/build-binaries and scripts/verify-binaries (one set of
# release flags, six targets, SHA256SUMS). Needs go (GOTOOLCHAIN=local) and git. Run from anywhere:
#   bash scripts/test/build-binaries-test.sh
# FAIL lines name a case; exit 0 = all cases passed.
# Cases: two builds give one SHA256SUMS; build-binary refuses a missing go, a go that does not run and a wrong
# go version, also behind a shim that warns on stderr (exit 2);
# verify-binaries passes on a fresh build, on a copy with `*` markers and CRLF, and ignores a README; it
# fails (exit 1, naming file and check) on a changed byte, a changed sums line, a removed binary (an extra
# buenzli-* file that is not one of the six asset names, such as a .sig, is not compared);
# a malformed sums line (63 hex digits), an unknown name or a duplicate is an error naming the
# line (INPUT-02; the full table is test_sha256sums_cases.py), --parse-only checks only the format; the host
# binary's `buenzli version` prints exactly VERSION; usage errors exit 2; git ls-files lists no binary.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
root=$(cd "$(dirname "$0")/../.." && pwd -P)
cd "$root" || exit 2
fail=0
note() { echo "FAIL $*"; fail=1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/build-binaries-test.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
export GOTOOLCHAIN=local

# expect <name> <exit> <grep-pattern> -- <command...>: runs, checks the exit code and one output line.
expect() {
  local name=$1 want=$2 pat=$3; shift 4
  local out code
  out=$("$@" 2>&1); code=$?
  [ "$code" = "$want" ] || note "$name: expected exit $want, got $code: $out"
  [ -z "$pat" ] || echo "$out" | grep -Eq -- "$pat" || note "$name: output lacks /$pat/: $out"
}

# 1. two builds, one SHA256SUMS; six files; sizes.txt
"$root/scripts/build-binaries" "$tmp/a" >"$tmp/a.log" 2>&1 || { cat "$tmp/a.log"; echo "FAIL build-binaries a"; exit 1; }
"$root/scripts/build-binaries" "$tmp/b" >"$tmp/b.log" 2>&1 || { cat "$tmp/b.log"; echo "FAIL build-binaries b"; exit 1; }
cmp -s "$tmp/a/SHA256SUMS" "$tmp/b/SHA256SUMS" || note "two builds gave different SHA256SUMS"
want="buenzli-darwin-amd64 buenzli-darwin-arm64 buenzli-linux-amd64 buenzli-linux-arm64 buenzli-windows-amd64.exe buenzli-windows-arm64.exe"
got=$(awk '{sub(/^\*/, "", $2); print $2}' "$tmp/a/SHA256SUMS" | tr '\n' ' ' | sed 's/ $//')
[ "$got" = "$want" ] || note "SHA256SUMS names/order: $got"
[ "$(wc -l <"$tmp/a/sizes.txt")" -eq 6 ] || note "sizes.txt does not have six lines"
grep -Eq '^[0-9a-f]{64}  buenzli-' "$tmp/a/SHA256SUMS" || note "SHA256SUMS is not in sha256sum text format"

# 2. build-binary: host default, a missing go, a wrong go version
"$root/scripts/build-binary" "$tmp/host" || note "build-binary host build failed"
[ -s "$tmp/host" ] || note "build-binary wrote no file"
[ "$("$tmp/host" version)" = "$(cat "$root/VERSION")" ] || note "buenzli version is not exactly VERSION: $("$tmp/host" version)"
mkdir "$tmp/fakebin"
printf '#!/bin/sh\necho "go version go0.0.1 linux/amd64"\n' >"$tmp/fakebin/go"; chmod +x "$tmp/fakebin/go"
expect "build-binary wrong go" 2 'go0.0.1.*go[0-9]' -- env PATH="$tmp/fakebin:$PATH" "$root/scripts/build-binary" "$tmp/x"
printf '#!/bin/sh\necho "shim: warning" >&2\necho "go version go0.0.1 linux/amd64"\n' >"$tmp/fakebin/go"
expect "build-binary wrong go behind a warning shim" 2 'go version is go0\.0\.1, \.tool-versions pins' -- env PATH="$tmp/fakebin:$PATH" "$root/scripts/build-binary" "$tmp/x"
printf '#!/bin/sh\necho "no go version is set" >&2\nexit 126\n' >"$tmp/fakebin/go"
expect "build-binary go does not run" 2 'go did not run: no go version is set' -- env PATH="$tmp/fakebin:$PATH" "$root/scripts/build-binary" "$tmp/x"
mkdir "$tmp/nogo"; for t in bash env cat awk sed dirname; do ln -s "$(command -v $t)" "$tmp/nogo/$t"; done
expect "build-binary without go" 2 'go' -- env PATH="$tmp/nogo" "$tmp/nogo/bash" "$root/scripts/build-binary" "$tmp/x"

# 3. verify-binaries on a fresh build, the sums file given and default
V="$root/scripts/verify-binaries"
expect "verify fresh" 0 '^verify-binaries: 6 files match$' -- "$V" --sums "$tmp/a/SHA256SUMS" "$tmp/a"
expect "verify rebuild only" 0 '^verify-binaries: 6 files match$' -- "$V" --sums "$tmp/a/SHA256SUMS"
expect "verify usage" 2 '[Uu]sage' -- "$V" --bogus
expect "verify no sums file" 2 'sums file' -- "$V" --sums "$tmp/none"

# 4. a README in the folder is ignored; `*` markers and CRLF are accepted
cp -R "$tmp/a" "$tmp/c"; echo hello >"$tmp/c/README"
sed 's/  buenzli-/ *buenzli-/' "$tmp/a/SHA256SUMS" >"$tmp/c.sums"
expect "verify star markers + README" 0 'files match' -- "$V" --sums "$tmp/c.sums" "$tmp/c"
sed 's/$/\r/' "$tmp/a/SHA256SUMS" >"$tmp/crlf.sums"
expect "verify CRLF" 0 'files match' -- "$V" --sums "$tmp/crlf.sums" "$tmp/c"

# 5. one byte changed in the folder: folder differs, rebuild still passes
cp -R "$tmp/a" "$tmp/d"; printf 'x' >>"$tmp/d/buenzli-linux-amd64"
out=$("$V" --sums "$tmp/a/SHA256SUMS" "$tmp/d" 2>&1); code=$?
[ "$code" = 1 ] || note "changed byte: expected exit 1, got $code"
echo "$out" | grep -Eq 'folder.*differs.*buenzli-linux-amd64|differs.*folder.*buenzli-linux-amd64' || note "changed byte: $out"
echo "$out" | grep -q 'rebuild' && note "changed byte: rebuild must pass: $out"

# 6. one sums line changed: both checks name the file
cp "$tmp/a/SHA256SUMS" "$tmp/e.sums"
# the first hex digit becomes a different one (a fixed replacement left a hash starting with that digit unchanged)
sed -i '1s/^0/1/;t;1s/^./0/' "$tmp/e.sums"
first=$(awk 'NR==1{sub(/^\*/, "", $2); print $2}' "$tmp/e.sums")
out=$("$V" --sums "$tmp/e.sums" "$tmp/a" 2>&1); code=$?
[ "$code" = 1 ] || note "changed sums line: expected exit 1, got $code"
echo "$out" | grep -E "rebuild" | grep -q "$first" || note "changed sums line: no rebuild finding for $first: $out"
echo "$out" | grep -E "folder" | grep -q "$first" || note "changed sums line: no folder finding for $first: $out"

# 7. one binary removed from the folder: folder missing
cp -R "$tmp/a" "$tmp/f"; rm "$tmp/f/buenzli-darwin-arm64"
out=$("$V" --sums "$tmp/a/SHA256SUMS" "$tmp/f" 2>&1); code=$?
[ "$code" = 1 ] || note "removed binary: expected exit 1, got $code"
echo "$out" | grep -E 'folder' | grep -E 'missing' | grep -q 'buenzli-darwin-arm64' || note "removed binary: $out"

# 8. an extra buenzli-* file whose name is not one of the six assets (a .sig, another arch) is not compared
cp -R "$tmp/a" "$tmp/g"; cp "$tmp/a/buenzli-linux-amd64" "$tmp/g/buenzli-linux-amd64.sig"
cp "$tmp/a/buenzli-linux-amd64" "$tmp/g/buenzli-linux-riscv64"
out=$("$V" --sums "$tmp/a/SHA256SUMS" "$tmp/g" 2>&1); code=$?
[ "$code" = 0 ] || note "extra non-asset files: expected exit 0, got $code: $out"
echo "$out" | grep -Eq 'sig|riscv64' && note "extra non-asset files reported: $out"

# 9. INPUT-02: a line with 63 hex digits is an error naming the line number
cp "$tmp/a/SHA256SUMS" "$tmp/h.sums"; sed -i '3s/^.//' "$tmp/h.sums"
out=$("$V" --sums "$tmp/h.sums" "$tmp/a" 2>&1); code=$?
[ "$code" != 0 ] || note "63 hex digits: expected failure"
echo "$out" | grep -Eq '(line 3|:3:)' || note "63 hex digits: error does not name line 3: $out"

# 9b. INPUT-02: uppercase hex is malformed; an unknown name or a duplicate is an error, never skipped
cp "$tmp/a/SHA256SUMS" "$tmp/u.sums"; sed -i '2s/^\(.\)/\U\1/; 2s/^[0-9]/A/' "$tmp/u.sums"
out=$("$V" --sums "$tmp/u.sums" "$tmp/a" 2>&1); code=$?
if [ "$code" != 2 ] || ! echo "$out" | grep -Eq 'line 2'; then note "uppercase hex: expected exit 2 naming line 2, got $code: $out"; fi
cp "$tmp/a/SHA256SUMS" "$tmp/s.sums"; echo "$(printf '%064d' 0)  ../x" >>"$tmp/s.sums"
out=$("$V" --sums "$tmp/s.sums" "$tmp/a" 2>&1); code=$?
if [ "$code" != 2 ] || ! echo "$out" | grep -Fq 'line 7' || echo "$out" | grep -Fq 'skipped'; then note "unknown name: expected exit 2 naming line 7, got $code: $out"; fi
cp "$tmp/a/SHA256SUMS" "$tmp/dup.sums"; sed -n 1p "$tmp/a/SHA256SUMS" >>"$tmp/dup.sums"
out=$("$V" --sums "$tmp/dup.sums" "$tmp/a" 2>&1); code=$?
if [ "$code" != 2 ] || ! echo "$out" | grep -Fq 'line 7 repeats'; then note "duplicate name: expected exit 2 naming line 7, got $code: $out"; fi
expect "parse-only ok" 0 'well-formed' -- "$V" --parse-only --sums "$tmp/a/SHA256SUMS"
expect "parse-only bad" 2 'line 7' -- "$V" --parse-only --sums "$tmp/dup.sums"
expect "parse-only with folder" 2 '[Uu]sage' -- "$V" --parse-only --sums "$tmp/a/SHA256SUMS" "$tmp/a"

# 9c. build-binary: a relative out-file lands in the caller's directory, not the repo root
goroot=$(go env GOROOT) # a mise shim only resolves inside the repo
mkdir "$tmp/cwd"; (cd "$tmp/cwd" && PATH="$goroot/bin:$PATH" "$root/scripts/build-binary" rel-out) || note "build-binary relative out failed"
[ -s "$tmp/cwd/rel-out" ] || note "relative out-file not written in the caller's directory"
[ ! -e "$root/rel-out" ] || { note "relative out-file written into the repo root"; rm -f "$root/rel-out"; }

# 9d. a folder and a TMPDIR with a backslash in the name: each digest is read from stdin (sha256sum escapes such a
# file name and starts its line with a backslash)
cp -R "$tmp/a" "$tmp/back\\slash"; mkdir "$tmp/tmp\\dir"
expect "verify folder and TMPDIR with a backslash" 0 '^verify-binaries: 6 files match$' -- env TMPDIR="$tmp/tmp\\dir" "$V" --sums "$tmp/a/SHA256SUMS" "$tmp/back\\slash"

# 9e. the caller's Go environment does not reach the release build: GOAMD64, GOFLAGS and a go.work give the same bytes
printf 'go 1.0\nuse ./nothing-here\n' >"$tmp/go.work"
GOAMD64=v3 GOFLAGS=-mod=mod GOWORK="$tmp/go.work" GOEXPERIMENT=loopvar "$root/scripts/build-binary" "$tmp/env-amd64" linux amd64 \
  || note "build-binary with a caller GOAMD64, GOFLAGS, GOWORK and GOEXPERIMENT failed"
if ! cmp -s "$tmp/env-amd64" "$tmp/a/buenzli-linux-amd64"; then note "the caller's Go environment changed the linux/amd64 build"; fi

# 10. no binary is tracked
# one legit match: a golden fixture named buenzli-digest-override-wins.json (a hook payload, not a binary)
bad=$(git ls-files | grep -E '\.exe$|(^|/)buenzli-[^/]*-[^/]*$' | grep -v '^harnesses/test/fixtures/golden/digest/buenzli-digest-override-wins\.json$' || true)
[ -z "$bad" ] || note "tracked binary-like files: $bad"
bins=$(git ls-files -z | xargs -0 -r file -b 2>/dev/null | grep -Ec 'ELF|Mach-O|PE32' || true)
[ "${bins:-0}" = 0 ] || note "git ls-files lists $bins executable binaries"

[ "$fail" = 0 ] && echo "build-binaries-test: all cases passed"
exit "$fail"

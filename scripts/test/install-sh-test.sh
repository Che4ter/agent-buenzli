#!/bin/sh
# Tests for setup/install.sh. No network: a fake curl, gh and uname on an isolated PATH serve a
# fixture folder; every case runs the real script with that PATH only. shellcheck is not run here: the gate suite
# `shell: shellcheck` of scripts/check (and CI's shell-tests job) runs the pinned image on this script.
# Usage: scripts/test/install-sh-test.sh   Exit 0 when every case passes.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")/.." && pwd)
root=$(cd "$here/.." && pwd)
script=$root/setup/install.sh
cases_json=$here/test/fixtures/sha256sums/cases.json
tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT
: > "$tmp/failed"
case=setup
ok() { echo "ok   [$case] $1"; }
bad() { echo "FAIL [$case] $1"; echo x >> "$tmp/failed"; }

# --- an isolated PATH: the host tools the script needs, plus fakes -----------------------------------------------
tools=$tmp/tools; mkdir -p "$tools"
for t in sh mktemp grep mv cp chmod mkdir rm tr wc cat dirname basename sha256sum shasum head sed awk printf; do
  p=$(command -v "$t" 2>/dev/null) && [ -x "$p" ] && ln -s "$p" "$tools/$t"
done
# The runs also happen on macOS (no sha256sum, shasum instead) and in Git Bash on Windows (programs need the MSYS
# runtime DLL next to them, so /usr/bin stays on the PATH behind the fakes).
sha_of() { # sha_of <file>: the digest only, read from stdin (a file name with a backslash escapes the line)
  if command -v sha256sum >/dev/null 2>&1; then d=$(sha256sum <"$1") || return 1; else d=$(shasum -a 256 <"$1") || return 1; fi
  printf '%s\n' "${d%% *}"
}
case $(uname -s) in
  MINGW* | MSYS* | CYGWIN*) base_path="$tools:/usr/bin" ;;
  *) base_path=$tools ;;
esac
cat > "$tools/curl" <<'F'
#!/bin/sh
# fake curl: the URL maps into $FIX; a missing file is curl exit 22 (-f)
out= url= flags=
while [ $# -gt 0 ]; do
  case $1 in
    -o) out=$2; shift 2 ;;
    https://*) url=$1; shift ;;
    *) flags="$flags $1"; shift ;;
  esac
done
echo "$url" >> "$FIX/curl.log"
case $flags in *"--proto =https --tlsv1.2 --connect-timeout 30 --max-time 300 --max-filesize 104857600 -fsSL"*) ;; *) echo "fake curl: wrong flags:$flags" >&2; exit 3 ;; esac
case $url in
  https://raw.githubusercontent.com/*/SHA256SUMS) f=$FIX/SHA256SUMS ;;
  https://github.com/*/releases/download/*/buenzli-*) f=$FIX/${url##*/} ;;
  *) echo "fake curl: unexpected url $url" >&2; exit 3 ;;
esac
[ -f "$f" ] || exit 22
cp "$f" "$out"
F
cat > "$tools/uname" <<'F'
#!/bin/sh
case $1 in -s) echo "$FAKE_UNAME_S" ;; -m) echo "$FAKE_UNAME_M" ;; *) exit 1 ;; esac
F
cat > "$tools/gh.fake" <<'F'
#!/bin/sh
echo "gh $*" >> "$FIX/gh.log"
case $1 in
  auth) exit "${FAKE_GH_AUTH:-0}" ;;
  attestation)
    # FAKE_GH_OLD=1: a gh without the attestation command set; =flags: attestation verify without the two flags
    if [ "${FAKE_GH_OLD:-0}" = 1 ]; then echo "unknown command \"attestation\" for \"gh\"" >&2; exit 1; fi
    case $* in
      *--help*)
        echo "Usage: gh attestation verify [<file-path> | oci://<image-uri>] [--owner | --repo] [flags]"
        if [ "${FAKE_GH_OLD:-0}" != flags ]; then
          echo "      --signer-workflow string   Workflow that signed the attestation"
          echo "      --source-ref string        Git ref of the source repository"
        fi
        exit 0 ;;
    esac
    [ "${FAKE_GH_VERIFY:-0}" = 0 ] || echo "fake gh: verification failed: no matching attestation" >&2
    exit "${FAKE_GH_VERIFY:-0}" ;;
esac
exit 3
F
chmod +x "$tools/curl" "$tools/uname" "$tools/gh.fake"

# --- fixtures ---------------------------------------------------------------------------------------------------
assets="buenzli-linux-amd64 buenzli-linux-arm64 buenzli-darwin-amd64 buenzli-darwin-arm64 buenzli-windows-amd64.exe buenzli-windows-arm64.exe"
mkfix() { # mkfix <dir>: six fake binaries and their SHA256SUMS
  mkdir -p "$1"; : > "$1/SHA256SUMS"
  for a in $assets; do
    printf '#!/bin/sh\n# fake binary %s\n' "$a" > "$1/$a"
    printf '%s  %s\n' "$(sha_of "$1/$a")" "$a" >> "$1/SHA256SUMS"
  done
}
mkfix "$tmp/fix"

# run <name> <args...>: fresh FIX copy, DIR empty; sets rc, out (stdout), err (stderr). Env knobs: UNAME_S, UNAME_M,
# WITH_GH=1, GH_AUTH, GH_VERIFY, GH_OLD, EXTRA_ENV via variables exported by the caller.
run() {
  rm -rf "$tmp/work"; mkdir -p "$tmp/work"; cp -R "$tmp/fix" "$tmp/work/fix"; rm -f "$tmp/work/fix/curl.log"
  dest=$tmp/work/dest
  [ -z "${TMP_SUB:-}" ] || mkdir -p "$tmp/work/$TMP_SUB"
  rm -f "$tools/gh"
  [ "${WITH_GH:-0}" = 1 ] && ln -s gh.fake "$tools/gh"
  env -i PATH="$base_path" ${SYSTEMROOT:+SYSTEMROOT=$SYSTEMROOT} HOME="$tmp/work/hm" TMPDIR="$tmp/work${TMP_SUB:+/$TMP_SUB}" FIX="$tmp/work/fix" \
    FAKE_UNAME_S="${UNAME_S:-Linux}" FAKE_UNAME_M="${UNAME_M:-x86_64}" \
    FAKE_GH_AUTH="${GH_AUTH:-0}" FAKE_GH_VERIFY="${GH_VERIFY:-0}" FAKE_GH_OLD="${GH_OLD:-0}" \
    ${PROCESSOR_ARCHITECTURE:+PROCESSOR_ARCHITECTURE=$PROCESSOR_ARCHITECTURE} \
    ${PROCESSOR_ARCHITEW6432:+PROCESSOR_ARCHITEW6432=$PROCESSOR_ARCHITEW6432} \
    sh "$script" "$@" > "$tmp/work/out" 2> "$tmp/work/err"
  rc=$?
  out=$(cat "$tmp/work/out"); err=$(cat "$tmp/work/err")
}
expect_rc() { # expect_rc <rc> <label>
  if [ "$rc" = "$1" ]; then ok "$2"; else bad "$2 (rc $rc, want $1; out: $out; err: $err)"; fi
}
nothing_in_dest() { if [ ! -e "$dest" ] || [ -z "$(ls -A "$dest")" ]; then ok "$1: nothing in DIR"; else bad "$1: DIR not empty"; fi; }
unset PROCESSOR_ARCHITECTURE PROCESSOR_ARCHITEW6432 UNAME_S UNAME_M WITH_GH GH_AUTH GH_VERIFY GH_OLD

# --- the script exists, is executable and POSIX ------------------------------------------------------------------
case=static
if [ -x "$script" ]; then ok "setup/install.sh is executable"; else bad "setup/install.sh is not executable"; fi
if [ -f "$script" ]; then
  if [ "$(head -n 1 "$script")" = "#!/bin/sh" ]; then ok "shebang is /bin/sh"; else bad "shebang is not /bin/sh"; fi
  if grep -Eq '(^|[^A-Za-z_])eval([^A-Za-z_]|$)' "$script"; then bad "the script uses eval"; else ok "no eval"; fi
  # an expansion outside double quotes: allowed only as `case $x in` word, assignment right side and $(( ))
  unq=$(awk '
    /^[[:space:]]*#/ { next }
    {
      q = sprintf("%c", 39); line = $0; dq = 0; sq = 0; n = length(line)
      if (line ~ /^[[:space:]]*case \$/) next
      for (i = 1; i <= n; i++) {
        c = substr(line, i, 1)
        if (sq) { if (c == q) sq = 0; continue }
        if (c == "\\") { i++; continue }
        if (c == q && !dq) { sq = 1; continue }
        if (c == "\"") { dq = !dq; continue }
        if (c == "$" && !dq) {
          nx = substr(line, i + 1, 1)
          if (nx ~ /[A-Za-z_0-9@*#?{(!$-]/) {
            pre = substr(line, 1, i - 1)
            if (nx ~ /[#?$]/) continue                                       # $# $? $$ are never split
            w = pre; sub(/^.*[[:space:];(]/, "", w)
            if (w ~ /^[A-Za-z_][A-Za-z_0-9]*=/) continue                     # assignment right side
            if (pre ~ /\(\($/ || substr(line, i, 3) == "$((") continue        # arithmetic
            printf "%d: %s\n", NR, line; break
          }
        }
      }
    }' "$script")
  if [ -z "$unq" ]; then ok "no unquoted variable expansion"; else bad "unquoted expansion: $unq"; fi
fi

# --- usage -------------------------------------------------------------------------------------------------------
case=usage
run --dir "$tmp/work/dest"; expect_rc 2 "missing --version"
case $err in *--version*) ok "names --version" ;; *) bad "message does not name --version: $err" ;; esac
run --version 1.2.3 --bogus; expect_rc 2 "unknown option"
run --version 1.2.3 --require-attestation --no-attestation; expect_rc 2 "both attestation flags"
run --version '1.2.3/../x' --dir "$tmp/work/dest"; expect_rc 2 "version with a slash"
run --version 1.2.3 --repo 'bad repo' --dir "$tmp/work/dest"; expect_rc 2 "malformed --repo"
for r in ./b a/. ../b a/..; do
  run --version 1.2.3 --repo "$r" --dir "$tmp/work/dest"; expect_rc 2 "--repo $r (dot segment)"
done
# a value with a newline: one well-formed line must not pass the check of the whole value
run --version '1.2.3
x/../../evil' --dir "$tmp/work/dest"; expect_rc 2 "--version with a newline"
case $err in *"--version must look like X.Y.Z"*) ok "--version with a newline: usage message" ;; *) bad "--version newline message: $err" ;; esac
run --version 1.2.3 --repo 'owner/repo
evil' --dir "$tmp/work/dest"; expect_rc 2 "--repo with a newline"
case $err in *"--repo must be OWNER/REPO"*) ok "--repo with a newline: usage message" ;; *) bad "--repo newline message: $err" ;; esac
# a temp folder with a backslash in its name: the hash is taken from stdin, so no escaped digest line
TMP_SUB='a\\b' run --version 1.2.3 --dir "$tmp/work/dest"; expect_rc 0 "temp folder with a backslash"
run --version 1.2.3 --repo 'a/b' --dir "$tmp/work/dest" --sums "$tmp/work/nonexistent"; expect_rc 2 "--sums file missing"

# --- happy path ---------------------------------------------------------------------------------------------------
case=happy
run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 0 "linux/amd64 installs"
if [ -x "$tmp/work/dest/buenzli" ] && cmp -s "$tmp/work/dest/buenzli" "$tmp/fix/buenzli-linux-amd64"; then ok "DIR/buenzli is the amd64 asset, executable"; else bad "DIR/buenzli wrong"; fi
last=$(tail -n 1 "$tmp/work/out")
if [ "$last" = "buenzli 1.2.3: $tmp/work/dest/buenzli" ]; then ok "last stdout line"; else bad "last stdout line: $last"; fi
case $out in *"attestation not checked: gh not found"*) ok "no gh: not-checked line" ;; *) bad "no not-checked line: $out" ;; esac
if [ "$(ls -A "$tmp/work/dest")" = buenzli ]; then ok "no temp file left"; else bad "DIR holds more than buenzli"; fi
if grep -q '^https://raw.githubusercontent.com/Che4ter/agent-buenzli/v1.2.3/SHA256SUMS$' "$tmp/work/fix/curl.log"; then ok "default sums URL (tagged commit)"; else bad "sums URL: $(cat "$tmp/work/fix/curl.log")"; fi
if grep -q '^https://github.com/Che4ter/agent-buenzli/releases/download/v1.2.3/buenzli-linux-amd64$' "$tmp/work/fix/curl.log"; then ok "asset URL"; else bad "asset URL"; fi
# the whole line, the same in install-ps1-test.ps1
if printf '%s\n' "$out" | grep -Fqx "$tmp/work/dest is not on PATH; add it yourself (this script does not edit your shell profile)"; then
  ok "PATH hint"
else
  bad "PATH hint missing: $out"
fi
run --version 1.2.3 --repo o/r --dir "$tmp/work/dest"
if grep -q 'raw.githubusercontent.com/o/r/v1.2.3/SHA256SUMS' "$tmp/work/fix/curl.log"; then ok "--repo used"; else bad "--repo not used"; fi
# default dir
run --version 1.2.3 ; expect_rc 0 "default dir under HOME"
if [ -x "$tmp/work/hm/.local/bin/buenzli" ]; then ok "default dir is HOME/.local/bin"; else bad "default dir wrong"; fi
# arm64 mac
UNAME_S=Darwin UNAME_M=arm64 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 0 "darwin/arm64"
if cmp -s "$tmp/work/dest/buenzli" "$tmp/fix/buenzli-darwin-arm64"; then ok "darwin-arm64 asset"; else bad "darwin-arm64 asset wrong"; fi
UNAME_M=aarch64 run --version 1.2.3 --dir "$tmp/work/dest"
if cmp -s "$tmp/work/dest/buenzli" "$tmp/fix/buenzli-linux-arm64"; then ok "linux aarch64 -> arm64"; else bad "aarch64 mapping"; fi

# --- --sums ------------------------------------------------------------------------------------------------------
case=sums
run --version 1.2.3 --dir "$tmp/work/dest" --sums "$tmp/fix/SHA256SUMS"
expect_rc 0 "--sums file"
if grep -q SHA256SUMS "$tmp/work/fix/curl.log"; then bad "--sums still fetched SHA256SUMS"; else ok "--sums not fetched"; fi

# --- verification failures ---------------------------------------------------------------------------------------
case=verify
rm -rf "$tmp/fix2"; mkfix "$tmp/fix2"; printf 'tampered\n' > "$tmp/fix2/buenzli-linux-amd64"
mv "$tmp/fix" "$tmp/fix.orig"; mv "$tmp/fix2" "$tmp/fix"
run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 1 "asset not matching the sums"; nothing_in_dest "mismatch"
mv "$tmp/fix" "$tmp/fix2"; mv "$tmp/fix.orig" "$tmp/fix"
# asset missing (curl 22)
rm -rf "$tmp/fix3"; mkfix "$tmp/fix3"; rm "$tmp/fix3/buenzli-linux-amd64"
mv "$tmp/fix" "$tmp/fix.orig"; mv "$tmp/fix3" "$tmp/fix"
run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 2 "asset missing (curl 22)"; nothing_in_dest "missing asset"
case $err in *"not published"*|*"no asset"*) ok "names a missing release" ;; *) bad "message: $err" ;; esac
rm -rf "$tmp/fix"; mv "$tmp/fix.orig" "$tmp/fix"
# sums missing at the tag
mv "$tmp/fix/SHA256SUMS" "$tmp/SHA256SUMS.keep"
run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 2 "SHA256SUMS missing at the tag"; nothing_in_dest "missing sums"
mv "$tmp/SHA256SUMS.keep" "$tmp/fix/SHA256SUMS"
# host asset not listed
grep -v 'linux-amd64' "$tmp/fix/SHA256SUMS" > "$tmp/nolist"
run --version 1.2.3 --dir "$tmp/work/dest" --sums "$tmp/nolist"
expect_rc 2 "host asset not in the sums"; nothing_in_dest "unlisted asset"

# --- platforms ---------------------------------------------------------------------------------------------------
case=platform
UNAME_S=MINGW64_NT-10.0-22631 UNAME_M=x86_64 PROCESSOR_ARCHITECTURE=ARM64 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 0 "MINGW64 with PROCESSOR_ARCHITECTURE=ARM64"
if grep -q 'buenzli-windows-arm64.exe$' "$tmp/work/fix/curl.log"; then ok "asset buenzli-windows-arm64.exe"; else bad "wrong windows asset"; fi
if cmp -s "$tmp/work/dest/buenzli.exe" "$tmp/fix/buenzli-windows-arm64.exe"; then ok "installed as buenzli.exe"; else bad "buenzli.exe missing"; fi
if [ "$(tail -n 1 "$tmp/work/out")" = "buenzli 1.2.3: $tmp/work/dest/buenzli.exe" ]; then ok "last line names buenzli.exe"; else bad "last line: $(tail -n 1 "$tmp/work/out")"; fi
UNAME_S=MSYS_NT-10.0 PROCESSOR_ARCHITECTURE=ARM64 PROCESSOR_ARCHITEW6432=AMD64 run --version 1.2.3 --dir "$tmp/work/dest"
if grep -q 'buenzli-windows-amd64.exe$' "$tmp/work/fix/curl.log"; then ok "PROCESSOR_ARCHITEW6432 wins"; else bad "ARCHITEW6432 not preferred"; fi
UNAME_S=CYGWIN_NT-10.0 PROCESSOR_ARCHITECTURE=amd64 run --version 1.2.3 --dir "$tmp/work/dest"
if grep -q 'buenzli-windows-amd64.exe$' "$tmp/work/fix/curl.log"; then ok "lowercase amd64 on windows"; else bad "case-insensitive arch"; fi
UNAME_S=MINGW64_NT-10.0 PROCESSOR_ARCHITECTURE=x86 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 2 "windows x86 is unsupported"
UNAME_S=MINGW64_NT-10.0 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 2 "windows without PROCESSOR_ARCHITECTURE"
UNAME_S=FreeBSD run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 2 "unknown OS"; nothing_in_dest "unknown OS"
UNAME_S=Linux UNAME_M=riscv64 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 2 "unknown arch"

# --- attestation --------------------------------------------------------------------------------------------------
case=attestation
run --version 1.2.3 --dir "$tmp/work/dest" --require-attestation
expect_rc 2 "no gh with --require-attestation"; nothing_in_dest "require without gh"
WITH_GH=1 run --version 1.2.3 --repo o/r --dir "$tmp/work/dest"
expect_rc 0 "gh present and verifying"
glog=$(cat "$tmp/work/fix/gh.log")
case $glog in *"attestation verify "*"--repo o/r"*"--source-ref refs/tags/v1.2.3"*"--signer-workflow o/r/.github/workflows/release.yml"*) ok "verify flags" ;; *) bad "gh log: $glog" ;; esac
case $out in *"attestation not checked"*) bad "claims not checked: $out" ;; *) ok "no not-checked line" ;; esac
WITH_GH=1 GH_VERIFY=1 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 1 "gh attestation verify fails"; nothing_in_dest "failed attestation"
case $err in *"fake gh: verification failed: no matching attestation"*) ok "gh output is shown on failure" ;; *) bad "gh output hidden: $err" ;; esac
WITH_GH=1 GH_AUTH=1 run --version 1.2.3 --dir "$tmp/work/dest"
expect_rc 0 "gh without auth: installs"
case $out in *"attestation not checked: gh is not logged in"*) ok "not-checked line names auth" ;; *) bad "auth line: $out" ;; esac
WITH_GH=1 GH_AUTH=1 run --version 1.2.3 --dir "$tmp/work/dest" --require-attestation
expect_rc 2 "gh without auth and --require-attestation"; nothing_in_dest "require without auth"
WITH_GH=1 GH_VERIFY=1 run --version 1.2.3 --dir "$tmp/work/dest" --no-attestation
expect_rc 0 "--no-attestation skips gh"
if [ -f "$tmp/work/fix/gh.log" ]; then bad "gh ran under --no-attestation"; else ok "gh not called"; fi
# a logged-in gh that has no `attestation verify --source-ref --signer-workflow` (an older gh): not checked, not a
# failed verification; --require-attestation keeps it an error
for old in 1 flags; do
  WITH_GH=1 GH_OLD=$old run --version 1.2.3 --dir "$tmp/work/dest"
  expect_rc 0 "gh too old ($old): installs"
  case $out in *"attestation not checked: gh has no attestation verify with --source-ref and --signer-workflow (update gh)"*) ok "gh too old ($old): not-checked line" ;; *) bad "gh too old ($old): out: $out; err: $err" ;; esac
  WITH_GH=1 GH_OLD=$old run --version 1.2.3 --dir "$tmp/work/dest" --require-attestation
  expect_rc 2 "gh too old ($old) and --require-attestation"; nothing_in_dest "require with an old gh ($old)"
done

# --- the shared SHA256SUMS case table ---------------------------------------------------------------------------
case=cases
py=
for cand in python3 python; do
  if command -v "$cand" >/dev/null 2>&1 && "$cand" -c 'import json' >/dev/null 2>&1; then py=$cand; break; fi
done
if [ -n "$py" ]; then
  "$py" -I - "$cases_json" "$tmp/cases" <<'PY'
import json, sys, os
cases = json.load(open(sys.argv[1], encoding="utf-8"))
out = sys.argv[2]
os.makedirs(out)
with open(os.path.join(out, "index"), "w", encoding="utf-8", newline="\n") as idx:
    for i, c in enumerate(cases):
        with open(os.path.join(out, "%d.txt" % i), "w", encoding="utf-8", newline="") as f:
            f.write(c["text"])
        e = c["expect"]
        want = "ok" if e == "ok" else (e["error_line"] if "error_line" in e else "E:" + e["error"])
        idx.write("%d\t%s\t%s\n" % (i, want, c["name"]))
PY
  while IFS='	' read -r i want name; do
    run --version 1.2.3 --dir "$tmp/work/dest" --sums "$tmp/cases/$i.txt"
    if [ "$want" = ok ]; then
      # parsed: only the fixture digest (exit 1, "does not match") or the host asset (exit 2, "does not list") differs
      case $rc:$err in
        1:*"does not match"* | 2:*"does not list"*) ok "table case '$name': accepted" ;;
        *) bad "table case '$name': well-formed text refused: rc $rc: $err" ;;
      esac
    elif [ "${want#E:}" != "$want" ]; then
      reason=${want#E:}
      if [ "$rc" = 2 ]; then
        case $err in *"$reason"*) ok "table case '$name': exit 2 $reason" ;; *) bad "table case '$name': message lacks '$reason': $err" ;; esac
      else
        bad "table case '$name': rc $rc, want 2"
      fi
      nothing_in_dest "table case '$name'"
    else
      if [ "$rc" = 2 ]; then
        case $err in *"line $want"[!0-9]*|*"line $want") ok "table case '$name': exit 2 line $want" ;; *) bad "table case '$name': message lacks 'line $want': $err" ;; esac
      else
        bad "table case '$name': rc $rc, want 2"
      fi
      nothing_in_dest "table case '$name'"
    fi
  done < "$tmp/cases/index"
else
  bad "no working python3 or python: the case table cannot be read"
fi

# a --dir with \c and \n is printed verbatim in the error (printf '%s', not echo)
case=verbatim
run --version 1.2.3 --no-attestation --dir "$tmp/work/fix/SHA256SUMS/a\\cb\\nc"
expect_rc 2 "an uncreatable --dir with backslash sequences"
case $err in *'a\cb\nc'*) ok "the --dir is printed verbatim" ;; *) bad "the --dir is not printed verbatim: $err" ;; esac

if [ -s "$tmp/failed" ]; then echo "install-sh-test: FAILED"; exit 1; fi
echo "install-sh-test: all passed"

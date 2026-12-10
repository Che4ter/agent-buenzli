#!/bin/sh
# Installs the buenzli release binary for this host, checked against the SHA256SUMS of the tagged commit.
#   install.sh --version X.Y.Z [--repo OWNER/REPO] [--dir DIR] [--sums FILE]
#              [--require-attestation | --no-attestation]
# Trust anchor: SHA256SUMS of the tag v<version> (fetched from raw.githubusercontent.com, or --sums FILE). The
# asset is downloaded from the release v<version> and must match its line there; the file is untrusted input
# and read strictly (core/process/public-release.md "Release assets and SHA256SUMS"; the --check input of GNU
# coreutils sha256sum(1)): 64 lowercase hex digits, two spaces or " *", an asset name; one trailing CR is
# stripped; the final newline is optional; an empty line, a duplicate name, a name outside the asset grammar or
# any other line stops with exit 2 naming the line number (INPUT-02). A NUL byte anywhere in the file stops with
# exit 2 "contains a NUL byte" (a shell read would drop it).
# Attestation: when gh is on PATH, logged in and its `gh attestation verify` has --source-ref and --signer-workflow,
# that command also checks the asset (repo, tag ref, release workflow); otherwise one line "attestation not
# checked: <why>". --require-attestation makes that an
# error (exit 2), --no-attestation skips it. A failed verify is exit 1.
# Result: DIR/buenzli (buenzli.exe on Windows), written through a temp name and mv after all checks; the last
# stdout line is "buenzli <version>: <path>". This script never edits a shell profile or PATH.
# Size cap: a download (SHA256SUMS or the asset) over 104857600 bytes (a byte count, INPUT-03) is refused (curl
# --max-filesize), and each takes at most 300 seconds (--max-time), 30 to connect.
# Exit: 0 installed; 1 verification failed (sum or attestation); 2 usage, platform, missing tool, download.
set -u
export LC_ALL=C

default_repo=Che4ter/agent-buenzli

die() { # die <exit code> <message>
  printf '%s\n' "install.sh: $2" >&2
  exit "$1"
}

version=
repo=$default_repo
dir=
sums=
att=default
while [ $# -gt 0 ]; do
  case $1 in
    --version) [ $# -ge 2 ] || die 2 "--version needs a value"; version=$2; shift 2 ;;
    --repo) [ $# -ge 2 ] || die 2 "--repo needs a value"; repo=$2; shift 2 ;;
    --dir) [ $# -ge 2 ] || die 2 "--dir needs a value"; dir=$2; shift 2 ;;
    --sums) [ $# -ge 2 ] || die 2 "--sums needs a value"; sums=$2; shift 2 ;;
    --require-attestation)
      [ "$att" != skip ] || die 2 "--require-attestation and --no-attestation exclude each other"
      att=require; shift ;;
    --no-attestation)
      [ "$att" != require ] || die 2 "--require-attestation and --no-attestation exclude each other"
      att=skip; shift ;;
    *) die 2 "unknown argument: $1 (usage: install.sh --version X.Y.Z [--repo OWNER/REPO] [--dir DIR] [--sums FILE] [--require-attestation | --no-attestation])" ;;
  esac
done

[ -n "$version" ] || die 2 "--version X.Y.Z is required"
# grep matches line by line: a value with a newline is refused first, so one well-formed line cannot pass for it
lf='
'
case $version in *"$lf"*) die 2 "--version must look like X.Y.Z, got: $version" ;; esac
case $repo in *"$lf"*) die 2 "--repo must be OWNER/REPO, got: $repo" ;; esac
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || die 2 "--version must look like X.Y.Z, got: $version"
printf '%s\n' "$repo" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$' || die 2 "--repo must be OWNER/REPO, got: $repo"
case ${repo%%/*} in . | ..) die 2 "--repo must be OWNER/REPO, got: $repo" ;; esac
case ${repo#*/} in . | ..) die 2 "--repo must be OWNER/REPO, got: $repo" ;; esac
if [ -z "$dir" ]; then
  if [ -n "${XDG_BIN_HOME:-}" ]; then dir=$XDG_BIN_HOME
  elif [ -n "${HOME:-}" ]; then dir=$HOME/.local/bin
  else die 2 "no --dir given and neither XDG_BIN_HOME nor HOME is set"
  fi
fi

# --- the platform (the mapping of Buenzli.Binary.Platform) -------------------------------------------------------
lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
uname_s=$(uname -s) || die 2 "uname -s failed"
case $uname_s in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  MINGW* | MSYS* | CYGWIN*) os=windows ;;
  *) die 2 "no buenzli binary for $uname_s" ;;
esac
if [ "$os" = windows ]; then
  raw=${PROCESSOR_ARCHITEW6432:-}
  [ -n "$raw" ] || raw=${PROCESSOR_ARCHITECTURE:-}
  [ -n "$raw" ] || die 2 "no buenzli binary for windows/unknown (PROCESSOR_ARCHITECTURE is not set)"
else
  raw=$(uname -m) || die 2 "cannot read the processor architecture: uname -m failed"
fi
case $(lower "$raw") in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die 2 "no buenzli binary for $os/$raw" ;;
esac
asset=buenzli-$os-$arch
dest_name=buenzli
if [ "$os" = windows ]; then asset=$asset.exe; dest_name=buenzli.exe; fi

# --- tools --------------------------------------------------------------------------------------------------------
command -v curl >/dev/null 2>&1 || die 2 "curl is required"
if command -v sha256sum >/dev/null 2>&1; then sha_tool=sha256sum
elif command -v shasum >/dev/null 2>&1; then sha_tool=shasum
else die 2 "sha256sum or shasum is required"
fi
sha() { # sha <file>: the digest only
  # from stdin: given a path, sha256sum escapes a backslash in it (a leading "\") and the digest would be misread
  if [ "$sha_tool" = sha256sum ]; then out=$(sha256sum < "$1"); else out=$(shasum -a 256 < "$1"); fi || return 1
  printf '%s\n' "${out%% *}"
}

work=$(mktemp -d "${TMPDIR:-/tmp}/buenzli-install.XXXXXX") || die 2 "cannot create a temp folder"
tmpfile=
cleanup() {
  rm -rf "$work"
  [ -z "$tmpfile" ] || rm -f "$tmpfile"
}
trap cleanup EXIT
trap 'exit 2' HUP INT TERM

fetch() { # fetch <url> <out>
  curl --proto =https --tlsv1.2 --connect-timeout 30 --max-time 300 --max-filesize 104857600 -fsSL -o "$2" "$1"
}

# --- SHA256SUMS ---------------------------------------------------------------------------------------------------
sums_label=$sums
if [ -z "$sums" ]; then
  sums_url=https://raw.githubusercontent.com/$repo/v$version/SHA256SUMS
  sums=$work/SHA256SUMS
  sums_label=$sums_url
  fetch "$sums_url" "$sums" || die 2 "cannot fetch $sums_url (tag v$version missing, or no network); pass --sums FILE to use a local copy"
fi
[ -f "$sums" ] || die 2 "sums file not found: $sums"
# a NUL byte: the shell read below would drop it silently
nuls=$(tr -cd '\000' < "$sums" | wc -c)
[ -n "$nuls" ] || die 2 "cannot check $sums_label for NUL bytes"
[ "$((nuls))" = 0 ] || die 2 "$sums_label: contains a NUL byte"

# Strict parse, line by line; the first bad line stops (INPUT-02). expected = the digest of our asset.
name_re='^buenzli-((linux|darwin)-(amd64|arm64)|windows-(amd64|arm64)\.exe)$'
cr=$(printf '\r')
nl='
'
seen=$nl
expected=
n=0
while IFS= read -r line || [ -n "$line" ]; do
  n=$((n + 1))
  line=${line%"$cr"}
  bad=1
  # A second CR is an error. The check is a shell case: grep of Git for Windows (MSYS text mode) drops a CR before
  # the newline, so the regex alone would accept 'name<CR>' there.
  case $line in *"$cr"*) line= ;; esac
  if printf '%s\n' "$line" | grep -Eq '^[0-9a-f]{64}(  | \*).+$'; then
    digest=${line%%[ ]*}
    rest=${line#"$digest"}
    case $rest in
      "  "*) name=${rest#"  "} ;;
      *) name=${rest#" *"} ;;
    esac
    if printf '%s\n' "$name" | grep -Eq "$name_re"; then bad=0; fi
  fi
  [ "$bad" = 0 ] || die 2 "$sums_label: line $n is not '<64 lowercase hex digits>  <release asset name>'"
  case $seen in
    *"$nl$name$nl"*) die 2 "$sums_label: line $n repeats $name" ;;
  esac
  seen=$seen$name$nl
  if [ "$name" = "$asset" ]; then expected=$digest; fi
done < "$sums"
[ -n "$expected" ] || die 2 "$sums_label does not list $asset"

# --- download and check -------------------------------------------------------------------------------------------
url=https://github.com/$repo/releases/download/v$version/$asset
file=$work/$asset
fetch "$url" "$file" || die 2 "cannot download $url (release v$version not published, no asset for $asset, or no network)"
actual=$(sha "$file") || die 2 "cannot hash the download"
if [ "$actual" != "$expected" ]; then
  die 1 "$asset does not match $sums_label (expected $expected, got $actual); nothing installed"
fi

# --- attestation --------------------------------------------------------------------------------------------------
not_checked() { # not_checked <why>
  if [ "$att" = require ]; then die 2 "attestation required but not checked: $1"; fi
  printf '%s\n' "attestation not checked: $1"
}
case $att in
  skip) printf '%s\n' "attestation not checked: --no-attestation" ;;
  *)
    if ! command -v gh >/dev/null 2>&1; then
      not_checked "gh not found"
    elif ! gh auth status >/dev/null 2>&1; then
      not_checked "gh is not logged in"
    elif ! gh attestation verify --help 2>/dev/null | grep -q -e '--source-ref' \
      || ! gh attestation verify --help 2>/dev/null | grep -q -e '--signer-workflow'; then
      # an older gh (no attestation command set, or a verify without these flags) is no failed verification
      not_checked "gh has no attestation verify with --source-ref and --signer-workflow (update gh)"
    else
      if ! gh attestation verify "$file" --repo "$repo" --source-ref "refs/tags/v$version" \
        --signer-workflow "$repo/.github/workflows/release.yml" > "$work/attestation.log" 2>&1; then
        cat "$work/attestation.log" >&2
        die 1 "attestation of $asset failed (gh attestation verify, output above); nothing installed"
      fi
      printf '%s\n' "attestation verified: $asset"
    fi
    ;;
esac

# --- install: temp name next to the target, then mv ----------------------------------------------------------------
mkdir -p -- "$dir" || die 2 "cannot create $dir"
target=$dir/$dest_name
# an unpredictable name: cp would follow a symlink planted at a guessable one
tmpfile=$(mktemp "$dir/.$dest_name.XXXXXX") || die 2 "cannot create a temp file in $dir"
cp "$file" "$tmpfile" || die 2 "cannot write $tmpfile"
chmod 755 "$tmpfile" || die 2 "cannot chmod $tmpfile"
mv -f "$tmpfile" "$target" || die 2 "cannot move the binary to $target"
tmpfile=

case ":${PATH:-}:" in
  *":$dir:"*) ;;
  *) printf '%s\n' "$dir is not on PATH; add it yourself (this script does not edit your shell profile)" ;;
esac
printf '%s\n' "buenzli $version: $target"

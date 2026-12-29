#!/bin/sh
# Tests for scripts/lint-files: a throwaway git repo with files of every language and the excluded kinds.
# Usage: scripts/test/lint-files-test.sh   Exit 0 when every case passes.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }

r="$tmp/repo"
mkdir -p "$r/scripts" "$r/private" "$r/pkg/fixtures" "$r/pkg/testdata" "$r/.superpowers" "$r/sub/fixtures/deep"
cd "$r" || exit 1
git init -q .
mk() { # mk <path> <first line>
  printf '%s\nbody\n' "$2" >"$1"
}
mk scripts/tool-py '#!/usr/bin/env python3'
mk scripts/tool-sh '#!/bin/sh'
mk scripts/tool-env-sh '#!/usr/bin/env sh'
mk scripts/tool-bash '#!/usr/bin/env bash'
mk scripts/tool-bash2 '#!/bin/bash'
mk scripts/plain.sh '#!/bin/sh'
mk scripts/b.sh '#!/usr/bin/env bash'
mk scripts/noshebang.sh '# no shebang'
mk scripts/m.py 'import os'
mk scripts/notes 'just text'
mk scripts/x.ps1 '# ps'
mk scripts/x.psm1 '# ps'
mk scripts/x.psd1 '@{}'
mk scripts/x.go 'package x'
mk pkg/fixtures/bad.py 'import os'
mk pkg/fixtures/bad-sh '#!/bin/sh'
mk pkg/testdata/bad.go 'package x'
mk sub/fixtures/deep/bad.sh '#!/bin/sh'
mk private/e.py 'import os'
printf '# private prefixes\n\nprivate/\n' >.lint-files-exclude
mk 'scripts/with space.py' 'import os'
mk 'scripts/ünï.py' 'import os'
mk .superpowers/s.py 'import os'
mk scripts/untracked.py 'import os'
printf '#!/bin/sh\r\nbody\r\n' >scripts/crlf-sh
mk scripts/gone.py 'import os'
git add -A . && git reset -q scripts/untracked.py
rm scripts/gone.py

want() { # want <lang> <expected lines...>
  lang=$1
  shift
  exp=$(printf '%s\n' "$@")
  got=$("$here/lint-files" "$lang")
  if [ "$got" = "$exp" ]; then ok "$lang"; else
    bad "$lang"
    echo "  expected: $exp" | tr '\n' ' '
    echo
    echo "  got:      $got" | tr '\n' ' '
    echo
  fi
}

want python scripts/m.py scripts/tool-py 'scripts/with space.py' 'scripts/ünï.py'
want sh scripts/crlf-sh scripts/noshebang.sh scripts/plain.sh scripts/tool-env-sh scripts/tool-sh
want bash scripts/b.sh scripts/tool-bash scripts/tool-bash2
want powershell scripts/x.ps1 scripts/x.psd1 scripts/x.psm1
want go scripts/x.go

"$here/lint-files" ruby >/dev/null 2>&1
if [ $? -eq 2 ]; then ok "unknown language exits 2"; else bad "unknown language exits 2"; fi

# an exclude file with CRLF line endings and trailing blanks still excludes its prefix
printf '# private prefixes\r\n\r\nprivate/ \t\r\n' >.lint-files-exclude
want python scripts/m.py scripts/tool-py 'scripts/with space.py' 'scripts/ünï.py'

# no exclude file: nothing extra is excluded
rm .lint-files-exclude
want python private/e.py scripts/m.py scripts/tool-py 'scripts/with space.py' 'scripts/ünï.py'

# run from a subfolder: the list is the whole repo's, with root-relative paths
got=$(cd scripts && "$here/lint-files" go)
if [ "$got" = "scripts/x.go" ]; then ok "subfolder lists root-relative paths"; else bad "subfolder paths: $got"; fi

# a failing `git ls-files` (a corrupt index) fails closed: exit 2 and no list, never an empty list with exit 0
cp .git/index "$tmp/index.keep"
printf 'DIRC' >.git/index
got=$("$here/lint-files" python 2>/dev/null)
rc=$?
if [ "$rc" -eq 2 ] && [ -z "$got" ]; then ok "a failing git ls-files exits 2 with no list"; else bad "corrupt index: rc $rc, list: $got"; fi
cp "$tmp/index.keep" .git/index

# the kept old plugin folders (placeholder pin, catalogue without agent-buenzli; scripts/held_back.py) are not
# linted: they are byte copies of an older public tree; with a real pin they are listed again
mkdir -p .claude-plugin harnesses old-plugin/hooks
printf '{ "name": "m", "plugins": [ { "name": "old", "source": "./old-plugin" } ] }\n' >.claude-plugin/marketplace.json
printf '{ "sha": "%s" }\n' 0000000000000000000000000000000000000000 >harnesses/install-source.json
mk old-plugin/hooks/run.sh '#!/bin/sh'
mk old-plugin-sibling.sh '#!/bin/sh'
git add -A
got=$("$here/lint-files" sh)
if ! printf '%s\n' "$got" | grep -q '^old-plugin/' && printf '%s\n' "$got" | grep -q '^old-plugin-sibling.sh$'; then ok "kept old plugin folders are left out, a sibling name is not"; else bad "held-back sh list: $got"; fi
printf '{ "sha": "%s" }\n' 1111111111111111111111111111111111111111 >harnesses/install-source.json
got=$("$here/lint-files" sh)
if printf '%s\n' "$got" | grep -q '^old-plugin/hooks/run.sh$'; then ok "with a real pin the old folder is listed"; else bad "real pin sh list: $got"; fi

exit $fail

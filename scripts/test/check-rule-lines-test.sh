#!/bin/sh
# Tests for scripts/check-rule-lines: a throwaway tree, one broken rule file per case.
# Usage: scripts/test/check-rule-lines-test.sh   Exit 0 when every case passes.
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }
r="$tmp/repo"
mkdir -p "$r/core/rules" "$r/stacks/s/rules"
cat >"$r/core/id-prefixes.txt" <<'EOT'
LV       s
OTHER    t
INPUT    core
EOT
good() {
  cat >"$r/stacks/s/rules/f.md" <<'EOT'
---
paths:
  - "x/**"
---
# Layer

- **LV-01** A rule. *prevents* a defect. *(check: SomeCheck)*
- **LV-02** `(policy)` Planned. *(planned check: Later)*
- **LV-03** Tested. *(test: asserts x)*
- **LV-04** Reviewed. *(review: is it x?)*
- **LV-05** No annotation at all.
- **LV-06** Retired: merged into LV-05; see LV-05.
- **LV-07** Free-form note. *(compiler warns)*
  - **zz-9** indented lines are not rule lines
EOT
  printf -- '- **Given:** a README line is not scanned\n' >"$r/stacks/s/rules/README.md"
  printf -- '- **INPUT-01** core rule. *(review: q)*\n' >"$r/core/rules/core-input.md"
}
run() { python3 "$here/check-rule-lines" --root "$r" >"$tmp/out" 2>&1; }
expect_fail() { # name, pattern in output
  if run; then bad "$1 passes"; elif grep -q "$2" "$tmp/out"; then ok "$1"; else bad "$1: $(cat "$tmp/out")"; fi
}

good; run && ok "a clean tree passes" || bad "clean tree: $(cat "$tmp/out")"

good; echo '- **lv-08** lowercase prefix' >>"$r/stacks/s/rules/f.md"; expect_fail "lowercase id fails" 'f.md:.*lv-08'
good; echo '- **LV-8** one digit' >>"$r/stacks/s/rules/f.md"; expect_fail "one-digit number fails" 'LV-8'
good; echo '- **LV-1234** four digits' >>"$r/stacks/s/rules/f.md"; expect_fail "four-digit number fails" 'LV-1234'
good; echo '- **ZZ-01** unregistered prefix' >>"$r/stacks/s/rules/f.md"; expect_fail "unregistered prefix fails" 'ZZ-01'
good; echo '- **OTHER-01** prefix of another stack' >>"$r/stacks/s/rules/f.md"; expect_fail "prefix of another stack fails" 'OTHER-01'
good; echo '- **LV-03** duplicate in the same file' >>"$r/stacks/s/rules/f.md"; expect_fail "duplicate id fails" 'duplicate.*LV-03'
good; printf -- '- **LV-02** duplicate in another file\n' >"$r/stacks/s/rules/g.md"; expect_fail "duplicate across files fails" 'duplicate.*LV-02'
good; echo '- **LV-08** Wrong keyword. *(Check: X)*' >>"$r/stacks/s/rules/f.md"; expect_fail "capitalised keyword fails" 'LV-08'
good; echo '- **LV-08** Planned spelled wrong. *(plannedcheck: X)*' >>"$r/stacks/s/rules/f.md"; expect_fail "misspelled keyword fails" 'LV-08'
good; echo '- **LV-08** Empty. *(check: )*' >>"$r/stacks/s/rules/f.md"; expect_fail "empty annotation fails" 'LV-08'
good; echo '- **LV-08** Unclosed. *(check: X' >>"$r/stacks/s/rules/f.md"; expect_fail "unclosed annotation fails" 'LV-08'
good; echo '- **LV-08**no space after the id' >>"$r/stacks/s/rules/f.md"; expect_fail "no space after id fails" 'LV-08'
exit $fail

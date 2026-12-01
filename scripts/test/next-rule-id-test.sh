#!/bin/sh
# Tests for scripts/next-rule-id: a throwaway tree with two stacks and a prefix list.
# Usage: scripts/test/next-rule-id-test.sh   Exit 0 when every case passes.
set -u
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }
r="$tmp/repo"
mkdir -p "$r/core/rules" "$r/stacks/s/rules" "$r/stacks/s/modules" "$r/stacks/s/plugin"
cat >"$r/core/id-prefixes.txt" <<'EOT'
# prefixes
AND      s
ANDUI    s
LV       s
NEW      s
EOT
cat >"$r/stacks/s/rules/a.md" <<'EOT'
- **AND-03** Plain. *(review: q)*
- **ANDUI-17** Other prefix.
  - **AND-90** indented, not a rule line.
text mentions **AND-77** inline.
- **LV-09** x
- **LV-41** Retired: merged; see LV-09.
EOT
cat >"$r/stacks/s/modules/m.md" <<'EOT'
- **LV-12** in a module
EOT
printf -- '- **LV-99** outside the scanned folders\n' >"$r/stacks/s/plugin/x.md"
printf -- '- **LV-98** in a README\n' >"$r/stacks/s/rules/README.md"
run() { python3 "$here/next-rule-id" --root "$r" "$@" >"$tmp/out" 2>"$tmp/err"; }

run LV; [ "$(cat "$tmp/out")" = "LV-42" ] && ok "next after the highest id, retired ids count" || bad "LV: $(cat "$tmp/out")"
run AND; [ "$(cat "$tmp/out")" = "AND-04" ] && ok "AND is not ANDUI, indented and inline ids ignored" || bad "AND: $(cat "$tmp/out")"
run ANDUI; [ "$(cat "$tmp/out")" = "ANDUI-18" ] && ok "ANDUI counted on its own" || bad "ANDUI: $(cat "$tmp/out")"
run NEW; [ "$(cat "$tmp/out")" = "NEW-01" ] && ok "a registered prefix without rules starts at 01" || bad "NEW: $(cat "$tmp/out")"
run NOPE; rc=$?; [ "$rc" = 2 ] && [ ! -s "$tmp/out" ] && ok "unregistered prefix exits 2" || bad "NOPE: $rc"
run; rc=$?; [ "$rc" = 2 ] && ok "no prefix exits 2" || bad "usage: $rc"
run lv; rc=$?; [ "$rc" = 2 ] && ok "lowercase prefix exits 2" || bad "lower: $rc"
exit $fail

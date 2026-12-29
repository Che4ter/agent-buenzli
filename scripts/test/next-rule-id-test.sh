#!/bin/sh
# Tests for scripts/next-rule-id: a throwaway tree with two stacks and a prefix list.
# Usage: scripts/test/next-rule-id-test.sh   Exit 0 when every case passes.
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

run LV; if [ "$(cat "$tmp/out")" = "LV-42" ]; then ok "next after the highest id, retired ids count"; else bad "LV: $(cat "$tmp/out")"; fi
run AND; if [ "$(cat "$tmp/out")" = "AND-04" ]; then ok "AND is not ANDUI, indented and inline ids ignored"; else bad "AND: $(cat "$tmp/out")"; fi
run ANDUI; if [ "$(cat "$tmp/out")" = "ANDUI-18" ]; then ok "ANDUI counted on its own"; else bad "ANDUI: $(cat "$tmp/out")"; fi
run NEW; if [ "$(cat "$tmp/out")" = "NEW-01" ]; then ok "a registered prefix without rules starts at 01"; else bad "NEW: $(cat "$tmp/out")"; fi
run NOPE; rc=$?; if [ "$rc" = 2 ] && [ ! -s "$tmp/out" ]; then ok "unregistered prefix exits 2"; else bad "NOPE: $rc"; fi
run; rc=$?; if [ "$rc" = 2 ]; then ok "no prefix exits 2"; else bad "usage: $rc"; fi
run lv; rc=$?; if [ "$rc" = 2 ]; then ok "lowercase prefix exits 2"; else bad "lower: $rc"; fi
# the registry is read the way check-rule-lines reads it: a line needs a prefix and a stack
printf 'LONE\n' >>"$r/core/id-prefixes.txt"
run LONE; rc=$?; if [ "$rc" = 2 ]; then ok "a registry line without a stack registers nothing"; else bad "LONE: $rc $(cat "$tmp/out")"; fi
printf -- '- **LV-50** \377 not UTF-8\n' >"$r/stacks/s/rules/bad.md"
run LV; rc=$?; if [ "$rc" = 2 ] && grep -q 'bad.md: cannot be read' "$tmp/err" && ! grep -q Traceback "$tmp/err"; then ok "a rule file that is not UTF-8 exits 2 naming the file"; else bad "unreadable: $rc $(cat "$tmp/err")"; fi
rm -f "$r/stacks/s/rules/bad.md"
# the real registry: every Go and Rust prefix answers (the highest id in use plus one, at least 01)
for p in GO GOERR GOCONC GOTEST GODEP GOSEC GODESIGN RS RSERR RSASYNC RSTEST RSDEP RSSEC RSDESIGN; do
  out=$(python3 "$here/next-rule-id" "$p" 2>"$tmp/err"); rc=$?
  if [ "$rc" = 0 ] && printf '%s\n' "$out" | grep -qE "^$p-[0-9]{2,3}\$"; then ok "repo: $p answers $out"; else bad "repo: $p: $rc $out $(cat "$tmp/err")"; fi
done
exit $fail

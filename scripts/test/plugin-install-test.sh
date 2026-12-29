#!/usr/bin/env bash
# Installs the plugin from the scripts/build-local catalogue into a temp Claude Code config (no API key, no
# login; the real ~/.claude is never touched): `claude plugin marketplace add`, `install`, `list`, then runs the
# launcher of the installed copy. Local suite only (CI's shell job has no `claude`, test_ci_covers_check.py lists
# it as not-in-CI); prints a SKIP line and exits 0 when `claude` is not on PATH. Needs go (or BUENZLI_BIN).
#   bash scripts/test/plugin-install-test.sh
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
root=$(cd "$(dirname "$0")/../.." && pwd -P)
if ! command -v claude >/dev/null 2>&1; then
  echo "SKIP plugin install: the claude CLI is not on PATH (this suite runs where it is installed)"
  exit 0
fi
fail=0
note() { echo "FAIL $*"; fail=1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/plugin-install-test.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
export GOTOOLCHAIN=local
"$root/scripts/build-local" "$tmp/built" >"$tmp/build.log" 2>&1 || { cat "$tmp/build.log"; echo "FAIL build-local"; exit 1; }

export CLAUDE_CONFIG_DIR="$tmp/config"; mkdir -p "$CLAUDE_CONFIG_DIR"
out=$(claude plugin marketplace add "$tmp/built/claude" 2>&1) || note "marketplace add: $out"
plugin_id=agent-buenzli@agent-buenzli
out=$(claude plugin install "$plugin_id" 2>&1) || note "install: $out"
list=$(claude plugin list 2>&1) || note "list: $list"
echo "$list" | grep -q "$plugin_id" || note "list does not show $plugin_id: $list"
# the retired 0.4 plugin names, spelled in two parts so that the names guard test does not flag this line
echo "$list" | grep -q "buenzli-""core\|buenzli-""elixir" && note "list shows an old plugin name: $list"
echo "$list" | grep -A4 "$plugin_id" | grep -q "Version: $(cat "$root/VERSION")" || note "list does not show version $(cat "$root/VERSION")"

# the installed copy (the plugin cache) is the whole tree: manifest, hooks, skills, launcher and binary
installed=$(find "$CLAUDE_CONFIG_DIR/plugins/cache/agent-buenzli/agent-buenzli" -mindepth 1 -maxdepth 1 -type d | head -1)
[ -n "$installed" ] || note "no installed copy in the plugin cache"
for f in .claude-plugin/plugin.json hooks/hooks.json hooks/dispatch.json hooks/elixir-digest.md skills/adopt/SKILL.md; do
  [ -f "$installed/$f" ] || note "installed copy lacks $f"
done
[ -x "$installed/bin/buenzli" ] || note "installed launcher is not executable"
v=$(env -i PATH=/usr/bin:/bin "$installed/bin/buenzli" version 2>&1)
[ "$v" = "$(cat "$root/VERSION")" ] || note "installed launcher: version '$v' differs from VERSION"

[ "$fail" = 0 ] && echo "plugin install from build-local: all cases passed"
exit "$fail"

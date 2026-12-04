#!/bin/sh
# Fixture test of ../../plugin/hooks/credo-changed.sh, runnable from anywhere in this repo:
#   sh stacks/elixir/test/plugin/credo_changed_test.sh
# It builds a throwaway mix project in a temp dir that depends on this repo's
# checks package (stacks/elixir/checks, path dep) and enables one blocking check
# (NoSystemClock). Then: a bad edit (a wall-clock read) exits 2 naming the check;
# a good edit exits 0 silently; a non-Elixir file and a broken payload exit 0.
# Needs elixir/mix, jq and python3; the first run fetches Credo from Hex.
# CREDO_HOOK_TEST_KEEP=1 keeps the temp project and prints its path.
set -u
here=$(cd "$(dirname "$0")" && pwd)
hook="$here/../../plugin/hooks/credo-changed.sh"
fixtures="$here/fixtures"
checks=$(cd "$here/../../checks" && pwd)
proj=$(mktemp -d "${TMPDIR:-/tmp}/credo-hook-test.XXXXXX")
if [ "${CREDO_HOOK_TEST_KEEP:-}" = 1 ]; then echo "fixture project: $proj"; else trap 'rm -rf "$proj"' EXIT; fi
fail=0

mkdir -p "$proj/lib"
cat > "$proj/mix.exs" <<MIX
defmodule HookFixture.MixProject do
  use Mix.Project

  def project do
    [app: :hook_fixture, version: "0.1.0", elixir: "~> 1.18",
     deps: [{:phoenix_guardrails, path: "$checks"}]]
  end
end
MIX
cat > "$proj/.credo.exs" <<'CREDO'
%{
  configs: [
    %{
      name: "default",
      files: %{included: ["lib/"], excluded: []},
      checks: %{enabled: [{PhoenixGuardrails.Credo.NoSystemClock, []}]}
    }
  ]
}
CREDO
target="$proj/lib/hook_fixture.ex"
cp "$fixtures/good.ex.fixture" "$target"

# The hook runs Mix through Mise when Mise is installed and skips when Mise cannot
# resolve Mix. A temp project has no Mise config: then setup and hook both use the
# Mix of the path without Mise (as on a machine without Mise).
if command -v mise >/dev/null 2>&1 && ! (cd "$proj" && mise which mix >/dev/null 2>&1); then
  plain=
  old_ifs=$IFS; IFS=:
  for dir in $PATH; do
    [ -x "$dir/mise" ] && continue
    case "$dir" in */mise/shims) continue ;; esac
    plain=${plain:+$plain:}$dir
  done
  IFS=$old_ifs
  PATH=$plain
  export PATH
  command -v mix >/dev/null 2>&1 || { echo "FAIL setup: Mise cannot resolve mix in the fixture and no plain mix is on the path"; exit 1; }
fi

# Fetch and compile once up front, so the hook's own budget is spent on Credo only.
if ! (cd "$proj" && mix deps.get >/dev/null 2>&1 && mix compile >/dev/null 2>&1); then
  echo "FAIL setup: mix deps.get/compile in the fixture project failed"
  exit 1
fi
export CREDO_HOOK_BUDGET=300

edit_json() {
  new=$(sed -n 3p "$1")
  jq -n --arg f "$target" --arg n "$new" '{tool_name: "Edit", tool_input: {file_path: $f, old_string: "x", new_string: $n}}'
}

cp "$fixtures/bad.ex.fixture" "$target"
out=$(edit_json "$fixtures/bad.ex.fixture" | "$hook" 2>&1); code=$?
[ "$code" = 2 ] && echo "$out" | grep -q NoSystemClock || { echo "FAIL bad edit: exit $code: $out"; fail=1; }

cp "$fixtures/good.ex.fixture" "$target"
out=$(edit_json "$fixtures/good.ex.fixture" | "$hook" 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL good edit: exit $code: $out"; fail=1; }

out=$(jq -n --arg f "$proj/assets/x.js" '{tool_name: "Edit", tool_input: {file_path: $f, new_string: "a"}}' | "$hook" 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL non-Elixir: exit $code: $out"; fail=1; }

out=$(echo 'not json' | "$hook" 2>&1); code=$?
[ "$code" = 0 ] || { echo "FAIL broken payload: exit $code: $out"; fail=1; }

[ "$fail" = 0 ] && echo "credo-changed hook: 4 cases passed"
exit "$fail"

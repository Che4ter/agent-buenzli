#!/bin/sh
# Fixture test of the built plugin folders' launcher bin/buenzli (scripts/build-local: the Claude Code
# tree and the Codex package of agent-buenzli with the host binary) on post_edit, as the harnesses run
# it: `bin/buenzli hook claude post_edit` on an Edit payload and `bin/buenzli hook codex post_edit` on an
# apply_patch payload; both reach the one Credo checker (handler elixir.credo_changed). The CLI-level
# proof that both harnesses reach the one checker. Runnable from anywhere in this repo:
#   sh stacks/elixir/test/hooks/credo_changed_test.sh
# BUENZLI_BIN (the binary scripts/check and CI build once) is used when set, else scripts/build-local
# builds it (needs go).
# It builds a throwaway mix project in a temp dir that depends on this repo's
# checks package (stacks/elixir/checks, path dep) and enables one blocking check
# (NoSystemClock). Then: a bad edit (a wall-clock read) exits 2 naming the check;
# a good edit exits 0 silently; a non-Elixir file and a broken payload exit 0; the same bad and
# good file named by an apply_patch payload exit 2 with the check on stderr and 0 silently; a file
# Credo could not parse, or not in time, and a project without fetched dependencies, are told as
# "Not checked"; a file outside the config's `included` is silent; a template is checked.
# Needs elixir/mix and python3; the first run fetches Credo from Hex.
# BUENZLI_CREDO_TEST_KEEP=1 keeps the temp project and prints its path.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/../../../../scripts/test/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../../.." && pwd)
fixtures="$here/fixtures"
checks=$(cd "$here/../../checks" && pwd)
proj=$(mktemp -d "${TMPDIR:-/tmp}/credo-hook-test.XXXXXX")
codex=$(mktemp -d "${TMPDIR:-/tmp}/credo-hook-codex.XXXXXX")
trap 'rm -rf "$codex"' EXIT
if [ "${BUENZLI_CREDO_TEST_KEEP:-}" = 1 ]; then echo "fixture project: $proj"; else trap 'rm -rf "$proj" "$codex"' EXIT; fi
"$repo/scripts/build-local" "$codex/out" >"$codex/build.log" 2>&1 || { cat "$codex/build.log"; echo "FAIL build-local"; exit 1; }
entry="$codex/out/claude/agent-buenzli/bin/buenzli"
codex_bin="$codex/out/codex/agent-buenzli/bin/buenzli"
fail=0

mkdir -p "$proj/lib"
cat > "$proj/mix.exs" <<MIX
defmodule HookFixture.MixProject do
  use Mix.Project

  def project do
    [app: :hook_fixture, version: "0.1.0", elixir: "~> 1.18",
     deps: [{:buenzli_elixir, path: "$checks"}]]
  end
end
MIX
cat > "$proj/.credo.exs" <<'CREDO'
%{
  configs: [
    %{
      name: "default",
      files: %{included: ["lib/"], excluded: []},
      checks: %{enabled: [{Buenzli.Credo.NoSystemClock, []}]}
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
  # shellcheck source=stacks/elixir/test/hide_mise.sh
  . "$repo/stacks/elixir/test/hide_mise.sh"
  hide_mise "$codex/path" || { echo "FAIL setup: the links that take mise off the PATH"; exit 1; }
  command -v mix >/dev/null 2>&1 || { echo "FAIL setup: Mise cannot resolve mix in the fixture and no plain mix is on the path"; exit 1; }
fi

# Fetch and compile once up front, so the hook's own budget is spent on Credo only.
if ! (cd "$proj" && mix deps.get >/dev/null 2>&1 && mix compile >/dev/null 2>&1); then
  echo "FAIL setup: mix deps.get/compile in the fixture project failed"
  exit 1
fi
export BUENZLI_CREDO_BUDGET=300

# A Claude Code PostToolUse Edit payload: edit_json <file> <new_string>
edit_json() {
  python3 -c 'import json, sys
print(json.dumps({"session_id": "s1", "transcript_path": "/tmp/t.jsonl", "cwd": sys.argv[3],
                  "hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_use_id": "t1",
                  "tool_input": {"file_path": sys.argv[1], "old_string": "x",
                                 "new_string": sys.argv[2]}}))' "$1" "$2" "$proj"
}
hook() { "$entry" hook claude post_edit; }

cp "$fixtures/bad.ex.fixture" "$target"
out=$(edit_json "$target" "$(sed -n 3p "$fixtures/bad.ex.fixture")" | hook 2>&1); code=$?
if [ "$code" != 2 ] || ! echo "$out" | grep -q NoSystemClock; then echo "FAIL bad edit: exit $code: $out"; fail=1; fi

cp "$fixtures/good.ex.fixture" "$target"
out=$(edit_json "$target" "$(sed -n 3p "$fixtures/good.ex.fixture")" | hook 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL good edit: exit $code: $out"; fail=1; }

out=$(edit_json "$proj/assets/x.js" a | hook 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL non-Elixir: exit $code: $out"; fail=1; }

out=$(echo 'not json' | hook 2>&1); code=$?
[ "$code" = 0 ] || { echo "FAIL broken payload: exit $code: $out"; fail=1; }

# The Codex entry: an apply_patch payload naming the file. The fixture is no Git repository, so the
# checker takes the whole file and the project root comes from BUENZLI_PROJECT_ROOT.
patch_json() {
  python3 -c 'import json, sys
print(json.dumps({"session_id": "s2", "transcript_path": "/tmp/t.jsonl", "cwd": sys.argv[2],
                  "hook_event_name": "PostToolUse", "tool_name": "apply_patch",
                  "tool_use_id": "t2", "tool_input": {"command":
                  "*** Begin Patch\n*** Update File: " + sys.argv[1] + "\n@@\n-x\n+y\n*** End Patch\n"}}))' "$1" "$proj"
}
codex_hook() { BUENZLI_PROJECT_ROOT="$proj" PLUGIN_DATA="$codex/data" "$codex_bin" hook codex post_edit; }

cp "$fixtures/bad.ex.fixture" "$target"
out=$(patch_json lib/hook_fixture.ex | codex_hook 2>&1); code=$?
if [ "$code" != 2 ] || ! echo "$out" | grep -q NoSystemClock; then echo "FAIL codex bad patch: exit $code: $out"; fail=1; fi

cp "$fixtures/good.ex.fixture" "$target"
out=$(patch_json lib/hook_fixture.ex | codex_hook 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL codex good patch: exit $code: $out"; fail=1; }

# A file Credo leaves out is told as not checked, with and without the package's check. This pins the
# warnings the hook reads (runner.go, unreadWarnings) against the locked Credo. parse_timeout 0 and a
# file of 2000 functions: never parsed in time.
credo_config() {
  cat > "$proj/.credo.exs" <<CREDO
%{
  configs: [
    %{
      name: "default",
      parse_timeout: $1,
      files: %{included: ["lib/"], excluded: []},
      checks: %{enabled: [{Buenzli.Credo.NoSystemClock, []}$2]}
    }
  ]
}
CREDO
}
unread() { # unread <case> <reason>
  out=$(edit_json "$target" "$(sed -n 2p "$target")" | hook 2>&1); code=$?
  if [ "$code" != 0 ] || ! echo "$out" | grep -qF "Not checked by Credo ($2): lib/hook_fixture.ex"; then
    echo "FAIL $1: exit $code: $out"; fail=1
  fi
}
for check in '' ', {Buenzli.Credo.UnreadSourceFile, []}'; do
  python3 -c 'print("defmodule HookFixture do")
for n in range(2000): print(f"  def f{n}, do: DateTime.utc_now()")
print("end")' > "$target"
  credo_config 0 "$check"
  unread "timed-out file (config: NoSystemClock$check)" "parse timeout"
  printf 'defmodule HookFixture do\n  def a, do: DateTime.utc_now()\n' > "$target"
  credo_config 60000 "$check"
  unread "unparsable file (config: NoSystemClock$check)" "it does not parse"
done

# A file outside the config's `included` is none that `mix credo` reads: its issue is not told. This
# pins the answer of `credo info` that the hook reads (report.go, parseFiles) against the locked Credo.
credo_config 60000 ''
cp "$fixtures/good.ex.fixture" "$target"
mkdir -p "$proj/priv/repo"
cp "$fixtures/bad.ex.fixture" "$proj/priv/repo/seeds.exs"
out=$(edit_json "$proj/priv/repo/seeds.exs" "$(sed -n 3p "$fixtures/bad.ex.fixture")" | hook 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL file outside included: exit $code: $out"; fail=1; }
sed -i.bak 's|"lib/"|"lib/", "priv/repo/"|' "$proj/.credo.exs"
out=$(edit_json "$proj/priv/repo/seeds.exs" "$(sed -n 3p "$fixtures/bad.ex.fixture")" | hook 2>&1); code=$?
if [ "$code" != 2 ] || ! echo "$out" | grep -q NoSystemClock; then echo "FAIL the same file, included: exit $code: $out"; fail=1; fi

# A template: Credo itself warns that it cannot parse it, the package's check reads it. A hit on the
# edited line is told, an edit without one is silent (no "Not checked").
credo_config 60000 ', {Buenzli.Credo.NoInlineStyle, []}'
cp "$fixtures/good.ex.fixture" "$target"
template="$proj/lib/page.html.heex"
printf '<p>\n  <b style="color: red">x</b>\n</p>\n<i>y</i>\n' > "$template"
out=$(edit_json "$template" '  <b style="color: red">x</b>' | hook 2>&1); code=$?
if ! echo "$out" | grep -q 'page.html.heex:2: .*NoInlineStyle' || echo "$out" | grep -q "Not checked"; then
  echo "FAIL template with a hit: exit $code: $out"; fail=1
fi
out=$(edit_json "$template" '<i>y</i>' | hook 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || { echo "FAIL template without a hit on the edited line: exit $code: $out"; fail=1; }

# A project without its fetched dependencies, as a fresh worktree is: Mix stops before Credo. This
# pins the text the hook reads (runner.go, depsMissing) against the Elixir of .tool-versions.
rm -rf "$proj/deps"
unread "no fetched dependencies" "dependencies missing, run mix deps.get"

[ "$fail" = 0 ] && echo "credo_changed hook (bin/buenzli hook claude post_edit and hook codex post_edit): 15 cases passed"
exit "$fail"

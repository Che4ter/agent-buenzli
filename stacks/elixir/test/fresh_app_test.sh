#!/bin/sh
# The documented way, walked in a project that nobody prepared: a new Phoenix app and a new umbrella.
# Runnable from anywhere in this repo:
#   sh stacks/elixir/test/fresh_app_test.sh
# The app: `mix phx.new`, `phx.gen.auth` and `phx.gen.live`, then the steps of the adopt skill, every
# generator with what it prints to be done, the generated tests with their placeholders filled in, the
# project tests of TEST_SUPPORT.md and the gate of adopt step 8. Credo may find what it found before the
# adoption and nothing else. The umbrella: the adopt steps in its root, and each
# rule file reaches the files it is for (fresh_umbrella_rules.exs). In both a bad edit must reach the
# plugin's Credo hook. The texts come from the documents (fresh_app.py), so a wrong one fails here. The
# package's other suites run on fixtures written for them, which can hold what a user does not have.
# Needs elixir/mix, git, python3, and the network: Hex.
# BUENZLI_BIN is used when set, else the binary is built (needs go). It writes below its temp folder
# only (the Hex cache is copied into it). BUENZLI_FRESH_TEST_KEEP=1 keeps the folder and prints its path.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/../../../scripts/test/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")" && pwd -P)
repo=$(cd "$here/../../.." && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/fresh-app-test.XXXXXX") || exit 1
tmp=$(cd "$tmp" && pwd -P)
if [ "${BUENZLI_FRESH_TEST_KEEP:-}" = 1 ]; then echo "temp folder: $tmp"; else trap 'rm -rf "$tmp"' EXIT; fi
die() { echo "FAIL $*" >&2; exit 1; }

if [ -z "${BUENZLI_BIN:-}" ]; then
  BUENZLI_BIN="$tmp/buenzli"
  "$repo/scripts/build-binary" "$BUENZLI_BIN" || die "setup: build the binary"
fi
export BUENZLI_BIN BUENZLI_BIN_UNVERIFIED=1
"$repo/scripts/build-local" "$tmp/plugin" >"$tmp/plugin.log" 2>&1 || { cat "$tmp/plugin.log" >&2; die "setup: build the plugin"; }
hook="$tmp/plugin/claude/agent-buenzli/bin/buenzli"

# The hook runs Mix through Mise where Mise manages Elixir; the tools go on the PATH themselves.
if command -v mise >/dev/null 2>&1; then
  tools=
  for tool in erl elixir mix; do
    found=$(cd "$repo" && mise which "$tool" 2>/dev/null) && tools=$tools$(dirname "$found"):
  done
  # shellcheck source=stacks/elixir/test/hide_mise.sh
  . "$here/hide_mise.sh"
  hide_mise "$tmp/path" || die "setup: the links that take mise off the PATH"
  PATH=$tools$PATH
fi
command -v mix >/dev/null 2>&1 || die "setup: no mix on the PATH"

hex_home=${HEX_HOME:-$HOME/.hex}
mkdir -p "$tmp/home" "$tmp/mix" "$tmp/hex" "$tmp/tmp" "$tmp/state" || die "setup: temp folders"
if [ -d "$hex_home/packages" ]; then cp -R "$hex_home/packages" "$tmp/hex" || die "setup: copy the Hex cache"; fi
# Mise sets MIX_ARCHIVES, which wins over MIX_HOME: Hex would be replaced for every Mix on the machine.
unset MIX_ENV MIX_TARGET MIX_EXS MIX_DEPS_PATH MIX_BUILD_PATH MIX_BUILD_ROOT MIX_LOCKFILE MIX_XDG MIX_ARCHIVES \
  XDG_CACHE_HOME XDG_CONFIG_HOME XDG_DATA_HOME
export HOME="$tmp/home" MIX_HOME="$tmp/mix" HEX_HOME="$tmp/hex" TMPDIR="$tmp/tmp" XDG_STATE_HOME="$tmp/state" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid \
  GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.invalid
# Mix compiles that many dependencies at a time (Elixir 1.19).
export MIX_OS_DEPS_COMPILE_PARTITION_COUNT=4
# No version: a new project is made with the newest phx_new and the newest packages it asks for.
{ mix local.hex --force && mix archive.install hex phx_new --force; } >"$tmp/archives.log" 2>&1 ||
  { cat "$tmp/archives.log" >&2; die "setup: install Hex and phx_new"; }

# The playbook as it stands in this tree, with a release tag.
play="$tmp/play"
tag=v$(tr -d '[:space:]' <"$repo/VERSION") || die "setup: read VERSION"
{ mkdir "$play" && git -C "$repo" ls-files -z --cached --others --exclude-standard -- core stacks VERSION CHANGELOG.md |
  (cd "$repo" && tar --null -T - -cf -) | tar -xf - -C "$play" && git -C "$play" init -q &&
  git -C "$play" add -A && git -C "$play" commit -qm playbook && git -C "$play" tag "$tag"; } || die "setup: the playbook"

# Each project runs in a shell of its own; its steps write into one log.
step() { # step <what> <command>...: runs it, and shows its output when it fails
  step_what=$1; shift
  echo "== $step_what" >>"$log"
  "$@" >"$log.step" 2>&1 </dev/null; step_code=$?
  cat "$log.step" >>"$log"
  [ "$step_code" = 0 ] || { tail -n 60 "$log.step" >&2; die "$name: $step_what (exit $step_code)"; }
}
by_hand() { step "by hand: $*" python3 "$here/fresh_app.py" "$@"; }
commit() { { git add -A && git commit -qm "$1"; } || die "$name: commit $1"; }
credo_findings() { # credo_findings <file>: what `mix credo --strict` names, without its exit code
  mix credo --strict --format json --mute-exit-status >"$log.json" 2>>"$log" </dev/null || die "$name: mix credo"
  python3 "$here/fresh_app.py" findings "$log.json" >"$1" || die "$name: read the Credo report"
}
checks="deps/buenzli_elixir/stacks/elixir/checks"

adopt_config() { # adopt, steps 1 and 2
  by_hand dependency "$repo/stacks/elixir/checks/README.md" "file://$play" "$tag"
  step "adopt 1: mix deps.get" mix deps.get
  sed 's/MyApp/Shop/g; s/my_app/shop/g' "$checks/config.credo.exs.example" >config/.credo.exs || die "$name: copy the config"
}
# hook_reports <file>: a wall-clock read written into file must come back from the plugin's hook
hook_reports() {
  printf 'defmodule %s do\n  @moduledoc false\n  def now, do: DateTime.utc_now()\nend\n' "$2" >"$1"
  out=$(python3 -c 'import json, os, sys
path = os.path.abspath(sys.argv[1])
print(json.dumps({"session_id": "s", "cwd": os.getcwd(), "hook_event_name": "PostToolUse", "tool_name": "Write",
                  "tool_input": {"file_path": path, "content": open(path).read()}}))' "$1" |
    "$hook" hook claude post_edit 2>&1); code=$?
  { [ "$code" = 2 ] && echo "$out" | grep -q NoSystemClock; } || die "$name: the hook on $1: exit $code: $out"
}

app() {
  name=app log="$tmp/app.log"
  cd "$tmp" || exit 1
  step "phx.new" mix phx.new shop --database sqlite3 --install
  cd shop || die "$name: no project"
  git init -q . || die "$name: git init"
  step "phx.gen.auth" mix phx.gen.auth Accounts User users --live
  step "deps.get" mix deps.get
  step "phx.gen.live" mix phx.gen.live Notes Note notes title:string
  # ecto_sql 3.15.0 refuses the option that phx.gen.auth 1.8.19 writes for SQLite
  sed -i 's/, collate: :nocase//' priv/repo/migrations/*_create_users_auth_tables.exs || die "$name: the migration"
  commit "new project"

  adopt_config
  step "adopt 2: mix credo.gen.config" mix credo.gen.config
  sed -i '0,/"lib\/",/s//"lib\/",\n          "priv\/repo\/",/' .credo.exs || die "$name: add priv/repo/"
  mv config/.credo.exs "$tmp/app.credo.exs" || exit 1
  credo_findings "$tmp/before"
  mv "$tmp/app.credo.exs" config/.credo.exs || exit 1
  step "adopt 2: mix format" mix format
  step "adopt 3: baseline" mix buenzli.credo_baseline --write
  step "adopt 4: buenzli.toml" "$BUENZLI_BIN" fetch-rules --init --root .
  step "adopt 5: rules_sync" mix buenzli.rules_sync
  commit adopted

  { step "gen.live_list" mix buenzli.gen.live_list ShopWeb.NoteLive.Board Shop.Notes notes; cat "$log.step"; } >"$tmp/printed" &&
    { step "gen.live_list --edit" mix buenzli.gen.live_list ShopWeb.NoteLive.Desk Shop.Notes notes --edit /desk; cat "$log.step"; } >>"$tmp/printed" &&
    { step "gen.form" mix buenzli.gen.form ShopWeb.NoteLive.Change Shop.Notes note; cat "$log.step"; } >>"$tmp/printed" &&
    { step "gen.context_write" mix buenzli.gen.context_write Shop.Notes.Archive archive_note; cat "$log.step"; } >>"$tmp/printed" &&
    { step "gen.local_time" mix buenzli.gen.local_time Shop.LocalTime; cat "$log.step"; } >>"$tmp/printed" || exit 1
  by_hand routes
  by_hand printed "$tmp/printed"
  by_hand documented_tests "$repo/stacks/elixir/checks/TEST_SUPPORT.md"
  step "deps.get" mix deps.get

  # adopt 8, with what the generators wrote
  step "gate: format" mix format --check-formatted
  step "gate: compile" mix compile --warnings-as-errors
  step "gate: rules_sync --check" mix buenzli.rules_sync --check
  step "ratchets" mix buenzli.ratchets --write
  credo_findings "$tmp/after"
  new=$(grep -vxFf "$tmp/before" "$tmp/after")
  [ -z "$new" ] || die "$name: findings that the new project did not have: $new"
  by_hand generated_tests
  # SQLite takes one writer at a time; Phoenix's own tests are not the subject
  step "gate: test" mix test --warnings-as-errors --max-cases 1 \
    test/quality test/shop_web/live/note_live test/shop/notes test/shop/local_time_test.exs
  hook_reports lib/shop/late.ex Shop.Late
}

umbrella() {
  name=umbrella log="$tmp/umbrella.log"
  mkdir "$tmp/um" && cd "$tmp/um" || exit 1
  step "phx.new --umbrella" mix phx.new shop --umbrella --database sqlite3 --install
  cd shop_umbrella || die "$name: no project"
  git init -q . || die "$name: git init"
  commit "new project"
  adopt_config
  by_hand umbrella_paths
  step "adopt 2: mix format" mix format
  step "adopt 3: baseline" mix buenzli.credo_baseline --write
  step "adopt 4: buenzli.toml" "$BUENZLI_BIN" fetch-rules --init --root .
  step "adopt 5: rules_sync" mix buenzli.rules_sync
  step "each rule file reaches its files" elixir "$here/fresh_umbrella_rules.exs"
  commit adopted
  step "gate: format" mix format --check-formatted
  step "gate: compile" mix compile --warnings-as-errors
  step "gate: rules_sync --check" mix buenzli.rules_sync --check
  hook_reports apps/shop_web/lib/shop_web/late.ex ShopWeb.Late
  hook_reports apps/shop/lib/shop/late.ex Shop.Late
}

(app) & app=$!
(umbrella) & umbrella=$!
fail=0
wait "$app" || fail=1
wait "$umbrella" || fail=1
[ "$fail" = 0 ] || exit 1
echo "fresh_app_test: ok"

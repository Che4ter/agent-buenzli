#!/usr/bin/env bash
# Tests scripts/build-local and the launcher bin/buenzli of the built plugin folders (the proof the
# generated trees and packages run end to end, replacing the 0.4.0 tests that ran the trees'
# Python entries). Needs go (GOTOOLCHAIN=local), python3 and git. Run from anywhere:
#   bash scripts/test/build-local-test.sh
#   FAIL lines name a case; exit 0 = all cases passed.
# Cases: the build (one plugin agent-buenzli per harness, each with its local catalogue); the built Claude
# tree answers `bin/buenzli hook claude subagent_start` exactly as the golden case
# digest/claude-project-digest (through the launcher and through the registered command at a folder name
# with a space and a non-ASCII letter); the one Claude tree and the one Codex package give one digest on a
# Mix project without a project digest, the bundled Elixir one (golden digest/one-digest-two-packages); a tree
# without its binary exits 0 silently; the launcher's other failures; version and exit code pass through.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
root=$(cd "$(dirname "$0")/../.." && pwd -P)
fail=0
note() { echo "FAIL $*"; fail=1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/build-local-test.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
tmp=$(cd "$tmp" && pwd -P)
export GOTOOLCHAIN=local

# 1. the build; a missing go exits 2 with a message (checked where /usr/bin:/bin holds no go)
if ! PATH=/usr/bin:/bin command -v go >/dev/null 2>&1; then
  out=$(env -u BUENZLI_BIN PATH=/usr/bin:/bin /bin/bash "$root/scripts/build-local" "$tmp/nogo" 2>&1); code=$?
  if [ "$code" != 2 ] || ! echo "$out" | grep -q "go not found"; then note "build-local without go: expected exit 2 and a message, got $code: $out"; fi
fi
built="$tmp/built"
"$root/scripts/build-local" "$built" >"$tmp/build.log" 2>&1 || { cat "$tmp/build.log"; echo "FAIL build-local"; exit 1; }
goos=$(go env GOOS); goarch=$(go env GOARCH); ext=; [ "$goos" = windows ] && ext=.exe
binary="buenzli-$goos-$goarch$ext"
for harness in claude codex; do
  for e in "$built/$harness"/*; do [ "$e" = "$built/$harness/agent-buenzli" ] || note "$harness: unexpected entry $e in the build"; done
  [ -d "$built/$harness/agent-buenzli" ] || note "$harness: expected exactly the plugin folder agent-buenzli in the build"
  d="$built/$harness/agent-buenzli"
  [ -x "$d/bin/buenzli" ] && [ -x "$d/bin/$binary" ] || note "$harness: launcher or $binary missing"
  for e in "$d"/bin/*; do
    [ -e "$e" ] || continue
    case ${e##*/} in buenzli | "$binary") ;; *) note "$harness: unexpected file in bin/: ${e##*/}" ;; esac
  done
  [ -z "$(find "$d" -name '*.py')" ] || note "$harness holds Python"
done
[ -f "$built/claude/.claude-plugin/marketplace.json" ] || note "claude: no local catalogue"
[ -f "$built/codex/.agents/plugins/marketplace.json" ] || note "codex: no local catalogue"

# the fixture environment: nothing from the host but PATH, an isolated git
export HOME="$tmp/home"; mkdir -p "$HOME"
run_env() { env -i PATH="${HOOK_PATH:-/usr/bin:/bin}" HOME="$HOME" XDG_STATE_HOME="$tmp/state" LC_ALL=C.UTF-8 \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_CEILING_DIRECTORIES="$tmp" \
  CLAUDE_PLUGIN_DATA="$tmp/data-claude" PLUGIN_DATA="$tmp/data-codex" "$@"; }
fixture_project() { # <name> <dest>: a committed copy of harnesses/test/fixtures/projects/<name> (dot-x -> .x)
  local src="$root/harnesses/test/fixtures/projects/$1" dest="$2" f rel
  mkdir -p "$dest"
  while IFS= read -r f; do
    rel=${f#"$src"/}
    # shellcheck disable=SC2001 # reason: a prefix at the start or after any slash; ${var//} has no anchor for that
    rel=$(echo "$rel" | sed 's#\(^\|/\)dot-#\1.#g')
    mkdir -p "$dest/$(dirname "$rel")" && cp "$f" "$dest/$rel"
  done < <(find "$src" -type f | sort)
  run_env git -C "$dest" init -q && run_env git -C "$dest" add -A &&
    run_env git -C "$dest" -c user.name=t -c user.email=t@example.invalid commit -q -m fixture
}
payload() { # <harness> <name> <project>: the fixture payload with the project path
  sed "s#/tmp/demo_app#$3#g" "$root/harnesses/test/fixtures/$1/$2.json"
}
context() { # reads a hook response on stdin: prints "<event>|<additionalContext>"
  python3 -c 'import json,sys
o = json.load(sys.stdin)["hookSpecificOutput"]
sys.stdout.write(o["hookEventName"] + "|" + o["additionalContext"])'
}

# 2. the built Claude tree answers exactly as the golden case digest/claude-project-digest
proj="$tmp/digest"; fixture_project digest "$proj" || note "digest fixture setup"
golden="$root/harnesses/test/fixtures/golden/digest/claude-project-digest.json"
want=$(python3 -c 'import json,sys
c = json.load(open(sys.argv[1]))["calls"][0]["expect"]["context"]
sys.stdout.write(c["event"] + "|" + c["equals"].replace("@PROJECT@", sys.argv[2]))' "$golden" "$proj")
core="$built/claude/agent-buenzli"
got=$(payload claude subagent_start "$proj" | (cd "$proj" && run_env "$core/bin/buenzli" hook claude subagent_start) | context)
[ "$got" = "$want" ] || note "claude subagent_start through bin/buenzli differs from golden claude-project-digest: $got"

# the registered command (hooks.json) at a folder name with a space and a non-ASCII letter
spaced="$tmp/with space ä"; mkdir -p "$spaced" && cp -R "$core" "$spaced/core"
cmd=$(python3 -c 'import json,sys
print(json.load(open(sys.argv[1]))["hooks"]["SubagentStart"][0]["hooks"][0]["command"])' "$core/hooks/hooks.json")
got=$(payload claude subagent_start "$proj" | (cd "$proj" && run_env CLAUDE_PLUGIN_ROOT="$spaced/core" sh -c "$cmd") | context)
[ "$got" = "$want" ] || note "the registered command at a folder with a space differs from the golden answer: $got"

# 3. the Claude tree and the Codex package: one bundled digest, one preamble
mixp="$tmp/mix_no_digest"; fixture_project mix_no_digest "$mixp" || note "mix fixture setup"
for harness in claude codex; do
  d="$built/$harness/agent-buenzli"
  out=$(payload "$harness" subagent_start "$mixp" | (cd "$mixp" && run_env "$d/bin/buenzli" hook "$harness" subagent_start)) || note "$harness subagent_start exited $?"
  all=$(printf %s "$out" | context)
  n=$(printf %s "$all" | grep -c "^Project rule digest (")
  [ "$n" = 1 ] || note "$harness: expected one digest block, got $n"
  printf %s "$all" | grep -q "^Project rule digest ($d/hooks/elixir-digest.md), binding:" \
    || note "$harness: the digest block does not name the plugin's bundled Elixir digest"
  printf %s "$all" | grep -q "did not load" && note "$harness: a 'did not load' line"
done

# 4. a tree without its binary: the launcher exits 0 silently for a hook, 127 with one line otherwise
bare="$tmp/bare"; cp -R "$core" "$bare"; rm -f "$bare/bin/$binary"
out=$(payload claude subagent_start "$proj" | run_env "$bare/bin/buenzli" hook claude subagent_start 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || note "no binary, hook: exit $code, output '$out'"
out=$(run_env "$bare/bin/buenzli" version 2>&1); code=$?
[ "$code" = 127 ] && [ "$(echo "$out" | wc -l)" = 1 ] || note "no binary, version: exit $code, output '$out'"
# a missing launcher: the registered command exits 0 (the guard)
out=$(run_env CLAUDE_PLUGIN_ROOT="$tmp/nothing-here" sh -c "$cmd" 2>&1 </dev/null); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || note "no launcher: exit $code, output '$out'"
# a launcher without its executable bit (a zip install that drops modes): the registered command skips it silently
nox="$tmp/noexec"; cp -R "$core" "$nox"; chmod 644 "$nox/bin/buenzli"
out=$(run_env CLAUDE_PLUGIN_ROOT="$nox" sh -c "$cmd" 2>&1 </dev/null); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || note "launcher not executable: exit $code, output '$out'"
# a binary that is not executable
cp "$core/bin/$binary" "$bare/bin/$binary"; chmod 644 "$bare/bin/$binary"
out=$(run_env "$bare/bin/buenzli" hook claude subagent_start </dev/null 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || note "binary not executable, hook: exit $code, output '$out'"
# the launcher execs the binary (no parent shell left): a TERM from the harness (hook timeout or cancel) reaches the
# binary itself, run through the launcher's shebang. The stub records its pid, then becomes a sleep.
# shellcheck disable=SC2016 # reason: writes a script; its $$ and $STUB_PID must stay literal
printf '#!/bin/sh\necho $$ >"$STUB_PID"\nexec sleep 30\n' >"$bare/bin/$binary"; chmod 755 "$bare/bin/$binary"
rm -f "$tmp/stub.pid"
env -i PATH=/usr/bin:/bin HOME="$HOME" STUB_PID="$tmp/stub.pid" "$bare/bin/buenzli" hook claude subagent_start </dev/null >/dev/null 2>&1 &
lpid=$!
for _ in $(seq 50); do [ -s "$tmp/stub.pid" ] && break; sleep 0.1; done
spid=$(cat "$tmp/stub.pid" 2>/dev/null)
if [ "$spid" != "$lpid" ]; then note "exec: the binary runs as pid '$spid', not as the launcher's pid $lpid"; fi
kill -TERM "$lpid" 2>/dev/null; wait "$lpid" 2>/dev/null
if [ -n "$spid" ] && kill -0 "$spid" 2>/dev/null; then note "exec: the binary (pid $spid) outlived a TERM to the launcher"; kill -KILL "$spid"; fi
# an unsupported OS or architecture, and a PATH without uname
shim="$tmp/shim"; mkdir -p "$shim"
for answer in "Plan9 x86_64" "Linux riscv64"; do
  # shellcheck disable=SC2086 # reason: "<os> <arch>" is split on purpose into $1 and $2
  set -- $answer
  # shellcheck disable=SC2016 # reason: writes a script; its $1 must stay literal
  printf '#!/bin/sh\nif [ "$1" = -s ]; then echo %s; else echo %s; fi\n' "$1" "$2" >"$shim/uname"
  chmod 755 "$shim/uname"
  out=$(HOOK_PATH="$shim" run_env "$core/bin/buenzli" hook claude subagent_start </dev/null 2>&1); code=$?
  [ "$code" = 0 ] && [ -z "$out" ] || note "uname '$answer', hook: exit $code, output '$out'"
  out=$(HOOK_PATH="$shim" run_env "$core/bin/buenzli" version 2>&1); code=$?
  [ "$code" = 127 ] && [ "$(echo "$out" | wc -l)" = 1 ] || note "uname '$answer', version: exit $code, output '$out'"
done
empty="$tmp/empty"; mkdir -p "$empty"
out=$(HOOK_PATH="$empty" run_env "$core/bin/buenzli" hook claude subagent_start </dev/null 2>&1); code=$?
[ "$code" = 0 ] && [ -z "$out" ] || note "no uname, hook: exit $code, output '$out'"

# 5. argv, the exit code and the version pass through; the version is the VERSION file
[ "$(run_env "$core/bin/buenzli" version)" = "$(cat "$root/VERSION")" ] || note "version differs from VERSION"
run_env "$core/bin/buenzli" nonsense >/dev/null 2>&1; [ "$?" = 2 ] || note "exit code 2 of the binary did not pass through the launcher"

[ "$fail" = 0 ] && echo "build-local and the launcher: all cases passed"
exit "$fail"

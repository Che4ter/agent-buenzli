#!/bin/sh
# Tests of the SessionStart hook ../../plugin/hooks/setup-check.sh, runnable from anywhere:
#   sh stacks/elixir/test/plugin/setup_check_test.sh
# Every case runs in a temp project with a clean environment. Needs sh, jq, git.
set -u
here=$(cd "$(dirname "$0")" && pwd)
hook="$here/../../plugin/hooks/setup-check.sh"
work=$(mktemp -d "${TMPDIR:-/tmp}/setup-check-test.XXXXXX")
trap 'rm -rf "$work"' EXIT
fail=0
cases=0
ok() { cases=$((cases + 1)); }
bad() { cases=$((cases + 1)); echo "FAIL $1"; fail=1; }

# run <cwd> <stdin> [VAR=value ...]: sets $out and $rc
run() {
  cwd=$1; input=$2; shift 2
  out=$(cd "$cwd" && printf '%s' "$input" | env -i PATH="$PATH" HOME="$work" "$@" sh "$hook" 2>/dev/null)
  rc=$?
}
# run_in <process cwd> <payload cwd> [VAR=value ...]: the process cwd differs from the payload cwd
run_in() {
  pcwd=$1; pl=$2; shift 2
  out=$(cd "$pcwd" && printf '%s' "$(payload "$pl")" | env -i PATH="$PATH" HOME="$work" "$@" sh "$hook" 2>/dev/null)
  rc=$?
}
# json_ok: $out is valid JSON with the SessionStart shape; sets $ctx
json_ok() {
  ctx=$(printf '%s' "$out" | jq -er '.hookSpecificOutput | select(.hookEventName == "SessionStart") | .additionalContext' 2>/dev/null)
}
SAFE='change nothing and run nothing'
payload() { printf '{"hook_event_name":"SessionStart","cwd":"%s"}' "$1"; }
new() { rm -rf "$work/p"; mkdir -p "$work/p"; }

# no mix.exs: silent
new; run "$work/p" "$(payload "$work/p")"
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "no mix.exs: silent"

# mix.exs without the dependency: message naming the skill, valid JSON
new; printf 'defmodule MyApp.MixProject do\nend\n' >"$work/p/mix.exs"
run "$work/p" "$(payload "$work/p")"
ctx=$(printf '%s' "$out" | jq -r '.hookSpecificOutput.additionalContext' 2>/dev/null)
ev=$(printf '%s' "$out" | jq -r '.hookSpecificOutput.hookEventName' 2>/dev/null)
[ "$rc" = 0 ] && [ "$ev" = SessionStart ] && ok || bad "no dep: event name"
case $ctx in *buenzli-elixir:adopt*phoenix_guardrails* | *phoenix_guardrails*buenzli-elixir:adopt*) ok ;; *) bad "no dep: names skill and dep" ;; esac
case $ctx in *"$SAFE"*"unless the user asks"*) ok ;; *) bad "no dep: change nothing unless the user asks" ;; esac

# same, cwd taken from $PWD when the payload has none
run "$work/p" '{}'
case $out in *buenzli-elixir:adopt*) ok ;; *) bad "no cwd in payload: falls back to PWD" ;; esac

# started in a subfolder of a git repo: toplevel is used
git init -q "$work/p" 2>/dev/null; mkdir -p "$work/p/sub"
run "$work/p/sub" "$(payload "$work/p/sub")"
case $out in *buenzli-elixir:adopt*) ok ;; *) bad "subfolder: git toplevel" ;; esac

# dependency present, no glob-table: rules_sync message
printf '  {:phoenix_guardrails, git: "x", only: [:dev, :test], runtime: false}\n' >>"$work/p/mix.exs"
run "$work/p" "$(payload "$work/p")"
json_ok && ok || bad "dep without glob-table: valid JSON"
case $ctx in *guardrails.rules_sync*) ok ;; *) bad "dep without glob-table: rules_sync" ;; esac
case $ctx in *buenzli-elixir:adopt*) ok ;; *) bad "dep without glob-table: names the skill" ;; esac
case $ctx in *"$SAFE"*"unless the user asks"*) ok ;; *) bad "dep without glob-table: change nothing unless the user asks" ;; esac
case $ctx in *"Run mix"* | *"comes first"*) bad "dep without glob-table: no imperative" ;; *) ok ;; esac

# full setup: silent
mkdir -p "$work/p/.claude/rules"; echo '{}' >"$work/p/.claude/rules/glob-table.json"
run "$work/p" "$(payload "$work/p")"
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "full setup: silent"

# opt-outs
rm "$work/p/.claude/rules/glob-table.json"
run "$work/p" "$(payload "$work/p")" BUENZLI_SETUP_CHECK=off
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "env opt-out (half-done): silent"
printf 'defmodule MyApp.MixProject do\nend\n' >"$work/p/mix.exs"
run "$work/p" "$(payload "$work/p")" BUENZLI_SETUP_CHECK=off
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "env opt-out: silent"
run "$work/p" "$(payload "$work/p")" BUENZLI_SETUP_CHECK=on
case $out in *buenzli-elixir:adopt*) ok ;; *) bad "env value other than off does not opt out" ;; esac
touch "$work/p/.claude/buenzli-setup-check-off"
run "$work/p" "$(payload "$work/p")"
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "file opt-out: silent"

# umbrella: dependency only in an app's mix.exs, root without it
new; git init -q "$work/p"
mkdir -p "$work/p/apps/web" "$work/p/apps/core"
printf 'defmodule U.MixProject do\n  def project, do: [apps_path: "apps"]\nend\n' >"$work/p/mix.exs"
printf 'defmodule Web.MixProject do\nend\n' >"$work/p/apps/core/mix.exs"
printf 'defmodule Web.MixProject do\n  defp deps, do: [{:phoenix_guardrails, git: "x"}]\nend\n' >"$work/p/apps/web/mix.exs"
run "$work/p" "$(payload "$work/p")"
json_ok && case $ctx in *glob-table*) ok ;; *) bad "umbrella apps/*/mix.exs dep: rules_sync message" ;; esac || bad "umbrella apps/*/mix.exs dep: valid JSON"
mkdir -p "$work/p/.claude/rules"; echo '{}' >"$work/p/.claude/rules/glob-table.json"
run "$work/p" "$(payload "$work/p")"
[ -z "$out" ] && ok || bad "umbrella apps/*/mix.exs dep + glob-table: silent"
# session in an app of the umbrella: the root decides
run "$work/p/apps/core" "$(payload "$work/p/apps/core")"
[ -z "$out" ] && ok || bad "umbrella app cwd: reads the root (apps/web dep, glob-table at root)"
# same, process cwd elsewhere in the repo (not an app dir with mix.exs)
mkdir -p "$work/p/docs"
run "$work/p/docs" "$(payload "$work/p/docs")"
[ -z "$out" ] && ok || bad "umbrella subfolder cwd: silent when set up"

# umbrella, dependency in the root mix.exs, session in an app
new; git init -q "$work/p"; mkdir -p "$work/p/apps/web/.claude"
printf 'defmodule U.MixProject do\n  def project, do: [apps_path: "apps", deps: [{:phoenix_guardrails, git: "x"}]]\nend\n' >"$work/p/mix.exs"
printf 'defmodule Web.MixProject do\nend\n' >"$work/p/apps/web/mix.exs"
mkdir -p "$work/p/.claude/rules"; echo '{}' >"$work/p/.claude/rules/glob-table.json"
run "$work/p/apps/web" "$(payload "$work/p/apps/web")"
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "umbrella app cwd, root dep + root glob-table: silent"
rm "$work/p/.claude/rules/glob-table.json"
run "$work/p/apps/web" "$(payload "$work/p/apps/web")"
json_ok && case $ctx in *glob-table*) ok ;; *) bad "umbrella app cwd: root dep, no glob-table: second message" ;; esac || bad "umbrella app cwd: valid JSON"
touch "$work/p/.claude/buenzli-setup-check-off"
run "$work/p/apps/web" "$(payload "$work/p/apps/web")"
[ -z "$out" ] && ok || bad "file opt-out at the root, session in an app: silent"
# a stray opt-out file in the app is not the root's
rm -f "$work/p/.claude/buenzli-setup-check-off"
touch "$work/p/apps/web/.claude/buenzli-setup-check-off"
run "$work/p/apps/web" "$(payload "$work/p/apps/web")"
[ -n "$out" ] && ok || bad "opt-out file read at the root only, not at the cwd"
rm "$work/p/apps/web/.claude/buenzli-setup-check-off"

# plain project, opt-out file at the root, session in a subfolder
new; git init -q "$work/p"; mkdir -p "$work/p/sub" "$work/p/.claude"
printf 'defmodule MyApp.MixProject do\nend\n' >"$work/p/mix.exs"
touch "$work/p/.claude/buenzli-setup-check-off"
run "$work/p/sub" "$(payload "$work/p/sub")"
[ -z "$out" ] && ok || bad "file opt-out from a subfolder: silent"

# the payload cwd decides, not the process cwd
new; git init -q "$work/p"; mkdir -p "$work/elsewhere"
printf 'defmodule MyApp.MixProject do\nend\n' >"$work/p/mix.exs"
run_in "$work/elsewhere" "$work/p"
json_ok && ok || bad "payload cwd differs from process cwd: uses the payload cwd"

# the dependency text match: exact atom, not commented out
new
printf 'defmodule MyApp.MixProject do\n  # {:phoenix_guardrails, git: "x"},\n  defp deps, do: [{:phoenix_guardrails_extra, "~> 1"}, {:other, "~> 1"}]\n  @x "see :phoenix_guardrails_docs"\nend\n' >"$work/p/mix.exs"
run "$work/p" "$(payload "$work/p")"
json_ok && case $ctx in *"has not adopted"*) ok ;; *) bad "commented-out or longer atom: not adopted" ;; esac || bad "commented-out or longer atom: valid JSON"
printf 'defmodule MyApp.MixProject do\n  defp deps, do: [{:phoenix_guardrails, git: "x"}]\nend\n' >"$work/p/mix.exs"
run "$work/p" "$(payload "$work/p")"
json_ok && case $ctx in *"lists :phoenix_guardrails"*) ok ;; *) bad "exact atom: counts as the dependency" ;; esac || bad "exact atom: valid JSON"
printf 'defmodule MyApp.MixProject do\n  defp deps, do: [:phoenix_guardrails]\nend\n' >"$work/p/mix.exs"
run "$work/p" "$(payload "$work/p")"
json_ok && case $ctx in *"lists :phoenix_guardrails"*) ok ;; *) bad "atom at end of line: counts" ;; esac || bad "atom at end of line: valid JSON"

# hand-copied rules (no glob-table.json): silent
mkdir -p "$work/p/.claude/rules"; echo '# digest' >"$work/p/.claude/rules/digest.md"
run "$work/p" "$(payload "$work/p")"
[ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "hand-copied rules without glob-table: silent"
rm -r "$work/p/.claude"

# broken input: exit 0, no crash
rm -f "$work/p/.claude/buenzli-setup-check-off"
for input in '' 'not json' '{"cwd":' '{"cwd":"/nonexistent/dir/x"}' '{"cwd":42}'; do
  run "$work/p" "$input"
  [ "$rc" = 0 ] && ok || bad "broken input ($input): exit 0"
done
run "$work/p" '{"cwd":"/nonexistent/dir/x"}'
[ -z "$out" ] && ok || bad "unreadable cwd: silent"

# unreadable mix.exs: exit 0 and silent (a root user reads it anyway: skipped there)
new; printf 'defmodule MyApp.MixProject do\nend\n' >"$work/p/mix.exs"
chmod 000 "$work/p/mix.exs"
if [ -r "$work/p/mix.exs" ]; then ok; else
  run "$work/p" "$(payload "$work/p")"
  [ "$rc" = 0 ] && [ -z "$out" ] && ok || bad "unreadable mix.exs: exit 0, silent"
fi
chmod 644 "$work/p/mix.exs"

# the hooks.json matcher keeps the check off after compaction and resume
m=$(jq -r '.hooks.SessionStart[0].matcher' "$here/../../plugin/hooks/hooks.json" 2>/dev/null)
[ "$m" = 'startup|clear' ] && ok || bad "hooks.json: SessionStart matcher startup|clear"
m=$(jq -r '.hooks.SessionStart[0].matcher' "$here/../../plugin/hooks/settings.snippet.json" 2>/dev/null)
[ "$m" = 'startup|clear' ] && ok || bad "settings.snippet.json: SessionStart entry with matcher"

# the adopt skill: every deps/phoenix_guardrails/<path> exists in this repo under <path> (a sparse
# git dependency keeps the repo layout), and the skill holds no second copy of the pin
skill="$here/../../plugin/skills/adopt/SKILL.md"
repo=$(cd "$here/../../../.." && pwd)
paths=$(grep -o 'deps/phoenix_guardrails/[A-Za-z0-9_./-]*[A-Za-z0-9_]' "$skill")
[ -n "$paths" ] && ok || bad "skill: names example files under deps/phoenix_guardrails"
for rel in $paths; do
  [ -f "$repo/${rel#deps/phoenix_guardrails/}" ] && ok || bad "skill path exists in the repo layout: $rel"
done
grep -q 'sparse: "' "$skill" && bad "skill: no second copy of the dependency spec" || ok
grep -q 'Install .buenzli-core. and' "$skill" && ok || bad "skill: install buenzli-core step"

[ "$fail" = 0 ] && echo "setup check: $cases cases ok"
exit "$fail"

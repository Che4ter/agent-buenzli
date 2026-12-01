#!/bin/sh
# SessionStart hook (matcher startup|clear): tells the agent when the project looks like an
# Elixir project that has not adopted the Mix dependency :phoenix_guardrails (or only half of
# it). The project root is found from the hook cwd (payload "cwd", else $PWD): the outermost
# umbrella root (a mix.exs with apps_path) between the cwd and the git toplevel, else the cwd
# when it holds a mix.exs, else the git toplevel. The dependency, .claude/rules and the
# opt-out file are read at that root. Text checks only (no mix, no network): a commented-out
# line does not count, and the atom must match exactly. Silent when there is no (readable)
# mix.exs, when everything is set up, when .claude/rules holds hand-copied rule files (the
# documented fallback has no glob-table.json), or when opted out: BUENZLI_SETUP_CHECK=off or
# the file <root>/.claude/buenzli-setup-check-off. Never fails the session: every error exits 0.
[ "${BUENZLI_SETUP_CHECK:-}" = off ] && exit 0
input=$(cat 2>/dev/null)
cwd=$(printf '%s' "$input" | jq -r '.cwd // empty | strings' 2>/dev/null)
cwd=${cwd:-$PWD}

top=$(git -C "$cwd" rev-parse --show-toplevel 2>/dev/null)
root=""
if [ -n "$top" ]; then
  dir=$(cd "$cwd" 2>/dev/null && pwd -P) || exit 0
  top=$(cd "$top" 2>/dev/null && pwd -P) || exit 0
  while :; do
    [ -f "$dir/mix.exs" ] && grep -q 'apps_path' "$dir/mix.exs" 2>/dev/null && root=$dir
    [ "$dir" = "$top" ] && break
    parent=$(dirname "$dir")
    [ "$parent" = "$dir" ] && break
    dir=$parent
  done
fi
if [ -z "$root" ]; then
  if [ -f "$cwd/mix.exs" ]; then
    root=$cwd
  elif [ -n "$top" ] && [ -f "$top/mix.exs" ]; then
    root=$top
  else
    exit 0
  fi
fi
[ -r "$root/mix.exs" ] || exit 0
[ -f "$root/.claude/buenzli-setup-check-off" ] && exit 0

# the dependency: the root mix.exs, or (umbrella) the mix.exs of an app under apps/
has_dep=""
for f in "$root/mix.exs" "$root"/apps/*/mix.exs; do
  [ -r "$f" ] && grep -Eq '^[^#]*:phoenix_guardrails([^[:alnum:]_?!]|$)' "$f" 2>/dev/null && { has_dep=1; break; }
done

tail_msg="Inform the user; change nothing and run nothing (no mix.exs edit, no mix guardrails.rules_sync) unless the user asks. The buenzli-elixir:adopt skill has the steps. To silence this check, set BUENZLI_SETUP_CHECK=off or create .claude/buenzli-setup-check-off."
if [ -z "$has_dep" ]; then
  msg="This project uses the buenzli-elixir plugin but has not adopted :phoenix_guardrails (the Mix dependency that delivers the Credo checks and the generated .claude/rules). $tail_msg"
elif [ ! -f "$root/.claude/rules/glob-table.json" ]; then
  # hand-copied rule files (the documented fallback) have no glob-table.json: nothing to say
  for f in "$root"/.claude/rules/*.md; do [ -f "$f" ] && exit 0; done
  msg="This project lists :phoenix_guardrails in mix.exs but has no generated .claude/rules/glob-table.json (mix guardrails.rules_sync has not run), so the rules are not delivered. $tail_msg"
else
  exit 0
fi
if command -v jq >/dev/null 2>&1; then
  jq -n --arg m "$msg" '{hookSpecificOutput:{hookEventName:"SessionStart",additionalContext:$m}}' 2>/dev/null
else
  # without jq: the message is fixed ASCII text without quotes or backslashes
  printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"%s"}}\n' "$msg" 2>/dev/null
fi
exit 0

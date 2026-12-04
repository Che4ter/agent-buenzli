#!/bin/sh
# SessionStart hook (matcher startup|clear): tells the agent when the project looks like an
# Elixir project that has not adopted the Mix dependency :phoenix_guardrails (or only half of
# it). It only adds context: the agent informs the user and changes nothing.
#
# Fires for any Elixir project with a mix.exs, whoever installed the plugin (user, project or
# local scope): the rules cover Elixir generally, so the message says the plugin is enabled in
# this session and does not claim the project chose it.
#
# Project root: from the hook cwd (payload "cwd", else $PWD) walk up to the nearest mix.exs,
# then on to the outermost enclosing umbrella root (a mix.exs with apps_path whose apps
# directory contains the nearest one). No git needed. The walk stops at the git toplevel when
# the cwd is inside git, else at $HOME (or / when the cwd is outside $HOME). A session below
# the Mix root (backend/lib) therefore reads that root. No mix.exs on the way up, for example
# a git toplevel without mix.exs where the session starts at the toplevel (an Elixir project
# in a subfolder, an unrelated repo): silent, nothing is guessed. The dependency, .claude/rules
# and the opt-out file are read at the root.
#
# Text checks only (no mix, no network). The dependency counts when a line that does not start
# with # holds the tuple {:phoenix_guardrails (the atom must end there); prose mentions and a
# bare atom do not count. Limits: a dependency added through a variable or a function is not
# seen, and a tuple inside a heredoc or a string counts.
#
# Limits: an umbrella app directory that is a symlink to a place outside the umbrella resolves
# away from its root (pwd -P), so that session reads the app as its own project. Without git the
# walk stops below $HOME: $HOME itself is never a Mix root, so a stray ~/mix.exs is ignored and
# a session started in $HOME is silent. A multi-line dependency tuple ({ and :phoenix_guardrails
# on separate lines) counts.
#
# Silent when no mix.exs is readable or when set up (dependency, generated
# Elixir rules and glob-table.json),
# when .claude/rules holds hand-copied playbook rule files, with or without the dependency (at
# least one file named like a playbook Elixir rule or module, e.g. digest.md or liveview.md, that
# also holds a playbook rule id; the documented fallback has no glob-table.json; other .md files
# there, and a project's own testing.md without rule ids, are the project's own), when
# opted out (BUENZLI_SETUP_CHECK=off or the file <root>/.claude/buenzli-setup-check-off), and on
# any error: the hook never fails the session and always exits 0.
[ "${BUENZLI_SETUP_CHECK:-}" = off ] && exit 0
input=$(cat 2>/dev/null)
cwd=$(printf '%s' "$input" | jq -r '.cwd // empty | strings' 2>/dev/null)
cwd=${cwd:-$PWD}

start=$(cd "$cwd" 2>/dev/null && pwd -P) || exit 0
top=$(git -C "$start" rev-parse --show-toplevel 2>/dev/null)
nogit=""
if [ -n "$top" ]; then
  bound=$(cd "$top" 2>/dev/null && pwd -P) || exit 0
else
  nogit=1
  bound=$(cd "${HOME:-/}" 2>/dev/null && pwd -P) || bound=/
  case $start/ in "$bound"/*) ;; *) bound=/ ;; esac
fi

# live lines of a mix.exs: no line whose first non-space character is #
live() { grep -v '^[[:space:]]*#' "$1" 2>/dev/null; }

# nearest mix.exs
near=""
dir=$start
while :; do
  # without git the walk stops below $HOME: $HOME itself is never a Mix root
  [ -n "$nogit" ] && [ "$dir" = "$bound" ] && break
  [ -f "$dir/mix.exs" ] && { near=$dir; break; }
  [ "$dir" = "$bound" ] && break
  parent=$(dirname "$dir")
  [ "$parent" = "$dir" ] && break
  dir=$parent
done
[ -n "$near" ] || exit 0

# outermost enclosing umbrella root
root=$near
dir=$near
while [ "$dir" != "$bound" ]; do
  parent=$(dirname "$dir")
  [ "$parent" = "$dir" ] && break
  dir=$parent
  [ -n "$nogit" ] && [ "$dir" = "$bound" ] && break
  if [ -f "$dir/mix.exs" ] && live "$dir/mix.exs" | grep -q 'apps_path:'; then
    apps=$(live "$dir/mix.exs" | sed -n 's/.*apps_path:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1)
    case $near/ in "$dir/${apps:-apps}"/*) root=$dir ;; esac
  fi
done
[ -r "$root/mix.exs" ] || exit 0
[ -f "$root/.claude/buenzli-setup-check-off" ] && exit 0

# the dependency: the root mix.exs, or (umbrella) the mix.exs of an app under its apps_path
appsdir=$(live "$root/mix.exs" | sed -n 's/.*apps_path:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1)
has_dep=""
for f in "$root/mix.exs" "$root/${appsdir:-apps}"/*/mix.exs; do
  # newlines become spaces so that "{" and ":phoenix_guardrails," on two lines match
  [ -r "$f" ] && live "$f" | tr '\n' ' ' | grep -Eq '\{[[:space:]]*:phoenix_guardrails([^[:alnum:]_?!]|$)' && { has_dep=1; break; }
done

# Recognize provenance only at the start or immediately after frontmatter.
rule_header() {
  awk '
    NR == 1 && $0 == "---" { frontmatter = 1; next }
    frontmatter && $0 == "---" { frontmatter = 0; next }
    frontmatter { next }
    /^<!-- GENERATED v[0-9]+ by / { print }
    { exit }
  ' "$1" 2>/dev/null
}

generated=""
for file in "$root/.claude/rules/"*.md; do
  [ -f "$file" ] || continue
  case $(rule_header "$file") in
    '<!-- GENERATED v1 by mix guardrails.rules_sync;'*) generated=1; break ;;
  esac
done

# Only canonical names count for the hand-copy fallback. Generated files
# can use project-selected names and need their glob table.
if [ -z "$generated" ]; then
  for n in accessibility.md assets-js.md choosing-the-tool.md digest.md ecto.md elixir.md failure-paths.md gen-auth-exceptions.md i18n.md liveview.md migrations.md oban.md otp.md pubsub.md pubsub-payload.md pubsub-ping-reread.md security-config.md security.md security-web.md testing.md unsafe-apis.md writing-better-phoenix-code.md ; do
    file="$root/.claude/rules/$n"
    [ -f "$file" ] && [ -z "$(rule_header "$file")" ] &&
      grep -Eq '\*\*[A-Z][A-Z0-9]*-[0-9]{2,3}\*\*|\([A-Z][A-Z0-9]*-[0-9]{2,3}[,) ]' "$file" 2>/dev/null &&
      exit 0
  done
fi

tail_msg="Inform the user; change nothing and run nothing (no mix.exs edit, no mix guardrails.rules_sync) unless the user asks. The buenzli-elixir:adopt skill has the steps. To silence this check, set BUENZLI_SETUP_CHECK=off or create .claude/buenzli-setup-check-off."
if [ -z "$has_dep" ]; then
  msg="The buenzli-elixir plugin is enabled in this session and this Elixir project has not adopted :phoenix_guardrails (the Mix dependency that delivers the Credo checks and the generated .claude/rules). $tail_msg"
elif [ -z "$generated" ] || [ ! -f "$root/.claude/rules/glob-table.json" ]; then
  msg="The buenzli-elixir plugin is enabled in this session. This project lists :phoenix_guardrails in mix.exs, but the generated Elixir rules or .claude/rules/glob-table.json are missing. The glob table can also come from the core rules generator. The adoption checklist covers mix guardrails.rules_sync. $tail_msg"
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

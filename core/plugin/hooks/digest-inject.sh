#!/bin/sh
# SubagentStart hook: injects the rule digests as additionalContext, so a subagent
# has them even when .claude/rules files of a worktree do not load. The rules folder
# is, in order: $GUARDRAILS_DIGEST (that file only), the nearest .claude/rules
# from the hook cwd up to its Git worktree root, and last, only when none has a
# digest, the folder of the newest .worktrees/*/.claude/rules (or the older
# .claude/worktrees/*/.claude/rules) under the cwd. The digests of the chosen folder
# are digest.md and every *-digest.md (stack digests; no hidden files), sorted by name
# bytewise (LC_ALL=C, the same order in every locale; newest-worktree ties too). The cwd
# falls back to $PWD when the payload has none. Never fails.
input=$(cat)
cwd=$(printf '%s' "$input" | jq -r '.cwd // empty' 2>/dev/null)
cwd=${cwd:-$PWD}

has_digest() { # <folder>: true when it holds digest.md or a *-digest.md
  for f in "$1"/digest.md "$1"/*-digest.md; do [ -f "$f" ] && return 0; done
  return 1
}

files=""
if [ -n "${GUARDRAILS_DIGEST:-}" ]; then
  [ -f "$GUARDRAILS_DIGEST" ] && files=$GUARDRAILS_DIGEST
else
  cwd=$(cd "$cwd" 2>/dev/null && pwd -P) || exit 0
  dir=""
  top=$(git -C "$cwd" rev-parse --show-toplevel 2>/dev/null)
  candidate=$cwd
  while :; do
    if has_digest "$candidate/.claude/rules"; then
      dir="$candidate/.claude/rules"
      break
    fi
    [ -z "$top" ] && break
    [ "$candidate" = "$top" ] && break
    parent=$(dirname "$candidate")
    [ "$parent" = "$candidate" ] && break
    candidate=$parent
  done
  if [ -z "$dir" ]; then
    newest=$(LC_ALL=C ls -td "$cwd"/.worktrees/*/.claude/rules "$cwd"/.claude/worktrees/*/.claude/rules 2>/dev/null |
      while IFS= read -r d; do has_digest "$d" && { echo "$d"; break; }; done)
    [ -n "$newest" ] && dir=$newest
  fi
  if [ -n "$dir" ]; then
    for f in "$dir"/digest.md "$dir"/*-digest.md; do
      [ -f "$f" ] && files="$files$f
"
    done
    files=$(printf '%s' "$files" | LC_ALL=C sort -u)
  fi
fi
[ -n "$files" ] || exit 0

text=""
while IFS= read -r f; do
  [ -f "$f" ] || continue
  text="${text}Project rule digest ($f), binding:
$(cat "$f")
"
done <<EOT
$files
EOT
[ -n "$text" ] || exit 0
# the text goes through stdin: an argument is capped near 128 KiB
printf '%s' "$text" | jq -Rs \
  '{hookSpecificOutput: {hookEventName: "SubagentStart", additionalContext: .}}' 2>/dev/null
exit 0

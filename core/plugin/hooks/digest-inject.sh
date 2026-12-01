#!/bin/sh
# SubagentStart hook: injects the rule digests as additionalContext, so a subagent
# has them even when .claude/rules files of a worktree do not load. The rules folder
# is, in order: the folder of $GUARDRAILS_DIGEST (that file only), <hook cwd>/.claude/rules,
# <git toplevel of the cwd>/.claude/rules, and last, only when none of these has a
# digest, the folder of the newest .worktrees/*/.claude/rules (or the older
# .claude/worktrees/*/.claude/rules) under the cwd. The digests of the chosen folder
# are digest.md and every *-digest.md (stack digests), sorted by name. The cwd falls
# back to $PWD when the payload has none. Never fails.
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
  dir=""
  if has_digest "$cwd/.claude/rules"; then
    dir="$cwd/.claude/rules"
  else
    top=$(git -C "$cwd" rev-parse --show-toplevel 2>/dev/null)
    if [ -n "$top" ] && has_digest "$top/.claude/rules"; then
      dir="$top/.claude/rules"
    else
      newest=$(ls -td "$cwd"/.worktrees/*/.claude/rules "$cwd"/.claude/worktrees/*/.claude/rules 2>/dev/null |
        while read -r d; do has_digest "$d" && { echo "$d"; break; }; done)
      [ -n "$newest" ] && dir=$newest
    fi
  fi
  if [ -n "$dir" ]; then
    for f in "$dir"/digest.md "$dir"/*-digest.md; do
      [ -f "$f" ] && files="$files$f
"
    done
    files=$(printf '%s' "$files" | sort -u)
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

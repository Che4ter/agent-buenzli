#!/bin/sh
# InstructionsLoaded hook: appends the hook input (one JSON line per loaded
# instruction file: path, load reason, session, agent) to
# ${GUARDRAILS_INSTRUCTIONS_LOG:-${XDG_STATE_HOME:-$HOME/.local/state}/agent-buenzli/instructions.log}.
# Proves which CLAUDE.md and .claude/rules files reach which (sub)agent. The directory
# and file are private to the user (umask 077); above 5 MB the log is rotated once to
# <log>.1. Never fails.
umask 077
log="${GUARDRAILS_INSTRUCTIONS_LOG:-${XDG_STATE_HOME:-$HOME/.local/state}/agent-buenzli/instructions.log}"
mkdir -p "$(dirname "$log")" 2>/dev/null
if [ -f "$log" ]; then
  size=$(wc -c < "$log" 2>/dev/null | tr -d ' ')
  [ "${size:-0}" -gt 5242880 ] 2>/dev/null && mv -f "$log" "$log.1" 2>/dev/null
fi
{ tr -d '\n'; echo; } 2>/dev/null >> "$log"
exit 0

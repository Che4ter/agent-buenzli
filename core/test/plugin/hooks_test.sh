#!/bin/sh
# Tests of the two core hooks (core/plugin/hooks), runnable from anywhere in this repo:
#   sh core/test/plugin/hooks_test.sh
# Every case runs in a temp dir with HOME, XDG_STATE_HOME, TMPDIR and the GUARDRAILS_*
# variables controlled. Needs sh, jq.
set -u
here=$(cd "$(dirname "$0")" && pwd)
hooks="$here/../../plugin/hooks"
work=$(mktemp -d "${TMPDIR:-/tmp}/core-hooks-test.XXXXXX")
trap 'rm -rf "$work"' EXIT
fail=0
cases=0

ok() { cases=$((cases + 1)); }
bad() { cases=$((cases + 1)); echo "FAIL $1"; fail=1; }

# Run a hook with a clean environment. Usage: run_hook <script> <stdin-text> [VAR=value ...]
run_hook() {
  script=$1; input=$2; shift 2
  printf '%s' "$input" | env -i PATH="$PATH" HOME="$work/home" TMPDIR="$work/tmp" "$@" sh "$hooks/$script"
}
mkdir -p "$work/home" "$work/tmp"

mode() { if stat -c %a "$1" >/dev/null 2>&1; then stat -c %a "$1"; else stat -f %Lp "$1"; fi; }

# ---- instructions-log.sh (row 08) ----
state="$work/state"
run_hook instructions-log.sh '{"file":"a"}' XDG_STATE_HOME="$state"
log="$state/agent-buenzli/instructions.log"
[ -f "$log" ] && grep -q '"file":"a"' "$log" && ok || bad "log: default path under XDG_STATE_HOME"
[ "$(mode "$state/agent-buenzli")" = 700 ] && ok || bad "log: dir mode is $(mode "$state/agent-buenzli"), want 700"
[ "$(mode "$log")" = 600 ] && ok || bad "log: file mode is $(mode "$log"), want 600"
[ ! -e "$work/tmp/guardrails-instructions.log" ] && ok || bad "log: wrote to TMPDIR"

run_hook instructions-log.sh '{"file":"b"}' HOME="$work/home2" 
[ -f "$work/home2/.local/state/agent-buenzli/instructions.log" ] && ok || bad "log: HOME fallback ~/.local/state"

override="$work/override.log"
run_hook instructions-log.sh '{"file":"c"}' XDG_STATE_HOME="$state" GUARDRAILS_INSTRUCTIONS_LOG="$override"
grep -q '"file":"c"' "$override" 2>/dev/null && ok || bad "log: GUARDRAILS_INSTRUCTIONS_LOG override"

# rotation above 5 MB: keep one old file
big="$work/big/instructions.log"
mkdir -p "$work/big"
dd if=/dev/zero of="$big" bs=1024 count=5200 2>/dev/null
run_hook instructions-log.sh '{"file":"d"}' GUARDRAILS_INSTRUCTIONS_LOG="$big"
[ -f "$big.1" ] && [ "$(wc -c < "$big")" -lt 1000 ] && grep -q '"file":"d"' "$big" && ok || bad "log: rotation at 5 MB"
run_hook instructions-log.sh '{"file":"e"}' GUARDRAILS_INSTRUCTIONS_LOG="$big"
[ -f "$big.1" ] && grep -q '"file":"d"' "$big" && grep -q '"file":"e"' "$big" && ok || bad "log: small log is appended, not rotated"

run_hook instructions-log.sh '{"file":"f"}' XDG_STATE_HOME="/proc/none/x"; [ "$?" = 0 ] && ok || bad "log: fails open"

# ---- digest-inject.sh (rows 09, 35) ----
payload() { jq -n --arg c "$1" '{cwd: $c}'; }
ctx() { printf '%s' "$1" | jq -r '.hookSpecificOutput.additionalContext // empty'; }

proj="$work/proj"
mkdir -p "$proj/.claude/rules"
printf 'CORE DIGEST\n' > "$proj/.claude/rules/digest.md"
printf 'ANDROID DIGEST\n' > "$proj/.claude/rules/android-digest.md"
printf 'ZZ DIGEST\n' > "$proj/.claude/rules/zz-digest.md"
printf 'NOT A DIGEST\n' > "$proj/.claude/rules/testing.md"
out=$(run_hook digest-inject.sh "$(payload "$proj")")
c=$(ctx "$out")
for want in "CORE DIGEST" "ANDROID DIGEST" "ZZ DIGEST" "android-digest.md"; do
  printf '%s' "$c" | grep -q "$want" && ok || bad "digest: missing '$want'"
done
printf '%s' "$c" | grep -q "NOT A DIGEST" && bad "digest: injected a non-digest file" || ok
a=$(printf '%s' "$c" | grep -n "ANDROID DIGEST" | cut -d: -f1)
z=$(printf '%s' "$c" | grep -n "ZZ DIGEST" | cut -d: -f1)
[ -n "$a" ] && [ -n "$z" ] && [ "$a" -lt "$z" ] && ok || bad "digest: stack digests not sorted"

# bytewise order in any locale (C: `B-` before `a-`); a hidden file is no digest
mixed="$work/mixed"; mkdir -p "$mixed/.claude/rules"
printf 'LOWER\n' > "$mixed/.claude/rules/a-digest.md"
printf 'UPPER\n' > "$mixed/.claude/rules/B-digest.md"
printf 'HIDDEN\n' > "$mixed/.claude/rules/.old-digest.md"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$mixed")" LC_ALL=en_US.UTF-8)")
u=$(printf '%s' "$c" | grep -n "UPPER" | cut -d: -f1)
l=$(printf '%s' "$c" | grep -n "LOWER" | cut -d: -f1)
[ -n "$u" ] && [ -n "$l" ] && [ "$u" -lt "$l" ] && ok || bad "digest: order is not bytewise under a UTF-8 locale"
printf '%s' "$c" | grep -q "HIDDEN" && bad "digest: injected a hidden file" || ok

# only a stack digest, no digest.md
only="$work/only"; mkdir -p "$only/.claude/rules"; printf 'ONLY ANDROID\n' > "$only/.claude/rules/android-digest.md"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$only")")")
printf '%s' "$c" | grep -q "ONLY ANDROID" && ok || bad "digest: stack-only digest"

# GUARDRAILS_DIGEST override wins
printf 'EXPLICIT\n' > "$work/explicit.md"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$proj")" GUARDRAILS_DIGEST="$work/explicit.md")")
printf '%s' "$c" | grep -q "EXPLICIT" && ok || bad "digest: GUARDRAILS_DIGEST override"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$work/deleted-worktree")" GUARDRAILS_DIGEST="$work/explicit.md")")
printf '%s' "$c" | grep -q "EXPLICIT" && ok || bad "digest: explicit override works with a missing cwd"

# worktree fallback (row 35): used only when the cwd and its git toplevel have no digest;
# the newest worktree's folder wins, and its stack digests come with it
other="$work/main"
mkdir -p "$other/.worktrees/branch-a/.claude/rules"
printf 'FROM WORKTREE\n' > "$other/.worktrees/branch-a/.claude/rules/digest.md"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$other")")")
printf '%s' "$c" | grep -q "FROM WORKTREE" && ok || bad "digest: worktree fallback"
# the newest worktree has a rules folder but no digest: the loop goes on to an older one
wt="$work/wt"
mkdir -p "$wt/.worktrees/older/.claude/rules" "$wt/.worktrees/newest/.claude/rules"
printf 'OLDER DIGEST\n' > "$wt/.worktrees/older/.claude/rules/digest.md"
printf 'not a digest\n' > "$wt/.worktrees/newest/.claude/rules/other.md"
touch -d '2001-01-01 00:00:00' "$wt/.worktrees/older/.claude/rules"
touch -d '2002-01-01 00:00:00' "$wt/.worktrees/newest/.claude/rules"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$wt")")")
printf '%s' "$c" | grep -q "OLDER DIGEST" && ok || bad "digest: worktree loop must skip a newer folder without a digest"

# a digest over 128 KiB (the single-argument cap) still goes through
big="$work/big"; mkdir -p "$big/.claude/rules"
awk 'BEGIN { for (i = 0; i < 4000; i++) print "line " i " of a long digest, padded to make it large enough" }' > "$big/.claude/rules/digest.md"
printf 'END MARKER\n' >> "$big/.claude/rules/digest.md"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$big")")")
printf '%s' "$c" | grep -q "END MARKER" && ok || bad "digest: a large digest is injected whole"

mkdir -p "$other/.claude/rules"
printf 'OWN CWD\n' > "$other/.claude/rules/digest.md"
c=$(ctx "$(run_hook digest-inject.sh "$(payload "$other")")")
printf '%s' "$c" | grep -q "OWN CWD" && ! printf '%s' "$c" | grep -q "FROM WORKTREE" && ok || bad "digest: own cwd must win over a worktree"

# a subdirectory cwd inside a git work tree uses the toplevel's digest
if command -v git >/dev/null 2>&1; then
  repo="$work/repo"; mkdir -p "$repo/sub/dir" "$repo/.claude/rules"
  git init -q "$repo" 2>/dev/null
  printf 'TOPLEVEL\n' > "$repo/.claude/rules/digest.md"
  c=$(ctx "$(run_hook digest-inject.sh "$(payload "$repo/sub/dir")" GIT_CEILING_DIRECTORIES="$work")")
  printf '%s' "$c" | grep -q "TOPLEVEL" && ok || bad "digest: git toplevel lookup from a subdirectory"
  mkdir -p "$repo/sub/.claude/rules"
  printf 'NESTED DIGEST\n' > "$repo/sub/.claude/rules/digest.md"
  c=$(ctx "$(run_hook digest-inject.sh "$(payload "$repo/sub/dir")" GIT_CEILING_DIRECTORIES="$work")")
  printf '%s' "$c" | grep -q "NESTED DIGEST" && ! printf '%s' "$c" | grep -q "TOPLEVEL" &&
    ok || bad "digest: nearest ancestor wins over git toplevel"
fi

# nothing found: silent, exit 0
out=$(run_hook digest-inject.sh "$(payload "$work/tmp")"); [ "$?" = 0 ] && [ -z "$out" ] && ok || bad "digest: no digest is silent"
out=$(run_hook digest-inject.sh 'not json'); [ "$?" = 0 ] && ok || bad "digest: broken payload fails open"

[ "$fail" = 0 ] && echo "core hooks: $cases checks passed"
exit "$fail"

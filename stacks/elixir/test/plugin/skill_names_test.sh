#!/bin/sh
# Keeps the shipped skills generic: every dotted module name is MyApp*, PhoenixGuardrails*
# or a library module on the allow-list; every mix task is guardrails.*, credo, compile, test or deps.get;
# no review-finding ids (I1, A2, X3, ...); each skill's `name:` is its folder name. Covers
# the Claude Code plugin's skills and the Codex package's, as `codex/build` assembles them
# (codex/buenzli-phoenix.md becomes skills/buenzli-phoenix/SKILL.md). Run from anywhere:
#   sh stacks/elixir/test/plugin/skill_names_test.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
fail=0
codex=$(mktemp -d)
trap 'rm -rf "$codex"' EXIT
"$here/../../codex/build" "$codex/package" || { echo "FAIL codex build"; exit 1; }
[ -f "$codex/package/skills/buenzli-phoenix/SKILL.md" ] \
  || { echo "FAIL codex build has no skills/buenzli-phoenix/SKILL.md"; fail=1; }
for f in "$here"/../../plugin/skills/*/SKILL.md "$codex"/package/skills/*/SKILL.md; do
  folder=$(basename "$(dirname "$f")")
  name=$(sed -n 's/^name: //p' "$f" | head -1)
  [ "$name" = "$folder" ] || { echo "FAIL $f: name '$name' is not the folder name '$folder'"; fail=1; }
  # A colon followed by space cannot occur unquoted in a YAML plain scalar.
  description=$(sed -n 's/^description: //p' "$f" | head -1)
  case "$description" in
    \"*|\'*|'>-'|'>'|'|-'|'|') ;;
    *': '*) echo "FAIL $f: quote or fold the YAML description"; fail=1 ;;
  esac
  bad=$(grep -oE '\b[A-Z][A-Za-z0-9]*(\.[A-Z][A-Za-z0-9]*)+' "$f" | sort -u |
    grep -vE '^(MyApp|MyAppWeb|PhoenixGuardrails|Phoenix|Ecto|Exception|Process|Repo|Task|GenServer|Logger)(\.|$)')
  [ -z "$bad" ] || { echo "FAIL $f: module names outside the allow-list: $bad"; fail=1; }
  bad=$(grep -oE 'mix [a-z_.]+' "$f" | sort -u | grep -vE '^mix (guardrails\.[a-z_.]+|credo|compile|test|deps\.get)$')
  [ -z "$bad" ] || { echo "FAIL $f: mix tasks outside guardrails.*: $bad"; fail=1; }
  bad=$(grep -oE '\b[a-z_]+\.gen\.[a-z_]+' "$f" | sort -u | grep -v '^guardrails\.')
  [ -z "$bad" ] || { echo "FAIL $f: generator tasks outside guardrails.*: $bad"; fail=1; }
  bad=$(grep -oE '\bMyApp(Web)?(\.[A-Z][A-Za-z0-9]*){2,}' "$f" | sort -u)
  [ -z "$bad" ] || { echo "FAIL $f: project-shaped module names (name the pattern, not a module): $bad"; fail=1; }
  bad=$(grep -noE '\b[IAX][0-9]{1,2}\b' "$f")
  [ -z "$bad" ] || { echo "FAIL $f: review-finding ids: $bad"; fail=1; }
done
[ "$fail" = 0 ] && echo "skill names: ok"
exit "$fail"

#!/bin/sh
# Keeps the shipped skills generic: every dotted module name is MyApp*, Buenzli*
# or a library module on the allow-list; every mix task is buenzli.*, credo, compile, test or deps.get;
# no review-finding ids (I1, A2, X3, ...); each skill's `name:` is its folder name. Covers
# the Claude Code plugin's skills and the Codex package's, as `harnesses/codex/build` assembles them
# (the Codex-only skill harnesses/codex/manifests/agent-buenzli/skills/agent-buenzli-elixir/ joins the
# stack's skills in OUT/agent-buenzli/skills/). Also: the adopt skill keeps its step on the `AGENTS.md`
# Phoenix generates, with the three rule ids and the yes before any change. Run from anywhere:
#   sh stacks/elixir/test/skills/skill_names_test.sh
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/../../../../scripts/test/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")" && pwd)
fail=0
codex=$(mktemp -d)
trap 'rm -rf "$codex"' EXIT
"$here/../../../../harnesses/codex/build" "$codex/package" || { echo "FAIL codex build"; exit 1; }
[ -f "$codex/package/agent-buenzli/skills/agent-buenzli-elixir/SKILL.md" ] \
  || { echo "FAIL codex build has no agent-buenzli/skills/agent-buenzli-elixir/SKILL.md"; fail=1; }
for f in "$here"/../../skills/*/SKILL.md "$codex"/package/agent-buenzli/skills/*/SKILL.md; do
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
    grep -vE '^(MyApp|MyAppWeb|Buenzli|Phoenix|Ecto|Exception|Process|Repo|Task|GenServer|Logger)(\.|$)')
  [ -z "$bad" ] || { echo "FAIL $f: module names outside the allow-list: $bad"; fail=1; }
  bad=$(grep -oE 'mix [a-z_.]+' "$f" | sort -u | grep -vE '^mix (buenzli\.[a-z_.]+|credo|compile|format|test|deps\.get)$')
  [ -z "$bad" ] || { echo "FAIL $f: mix tasks outside buenzli.*: $bad"; fail=1; }
  bad=$(grep -oE '\b[a-z_]+\.gen\.[a-z_]+' "$f" | sort -u | grep -v '^buenzli\.')
  [ -z "$bad" ] || { echo "FAIL $f: generator tasks outside buenzli.*: $bad"; fail=1; }
  bad=$(grep -oE '\bMyApp(Web)?(\.[A-Z][A-Za-z0-9]*){2,}' "$f" | sort -u)
  [ -z "$bad" ] || { echo "FAIL $f: project-shaped module names (name the pattern, not a module): $bad"; fail=1; }
  bad=$(grep -noE '\b[IAX][0-9]{1,2}\b' "$f")
  [ -z "$bad" ] || { echo "FAIL $f: review-finding ids: $bad"; fail=1; }
done
for f in "$here/../../skills/adopt/SKILL.md" "$codex/package/agent-buenzli/skills/adopt/SKILL.md"; do
  step=$(awk '/^## / { on = /AGENTS\.md/ } on' "$f")
  for words in LV-16 LV-20 JS-03 'by meaning' \
    'Show the user each line' 'with the rule it contradicts' 'offer to correct or remove' \
    'Change nothing without a yes' 'say nothing'; do
    case "$step" in
      *"$words"*) ;;
      *) echo "FAIL $f: the AGENTS.md step does not say '$words'"; fail=1 ;;
    esac
  done
  # A run that follows the setup items ends before step 9: steps 0 and 5 point to it.
  for n in 0 5; do
    case "$(awk -v n="$n" '/^## / { on = index($0, "## " n ". ") == 1 } on' "$f")" in
      *'step 9'*) ;;
      *) echo "FAIL $f: step $n does not point to step 9"; fail=1 ;;
    esac
  done
done
[ "$fail" = 0 ] && echo "skill names: ok"
exit "$fail"

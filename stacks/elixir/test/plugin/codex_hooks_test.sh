#!/bin/sh
set -eu
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/../../../.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
git init -q "$fixture/primary"
git -C "$fixture/primary" -c user.name=Fixture -c user.email=fixture@example.invalid commit -q --allow-empty -m fixture
git -C "$fixture/primary" worktree add -q --detach "$fixture/linked"
mkdir -p "$fixture/linked/.claude/rules" "$fixture/linked/lib"
printf 'linked-worktree-sentinel\n' > "$fixture/linked/.claude/rules/digest.md"
touch "$fixture/linked/mix.exs"
export PLUGIN_DATA="$fixture/data"
export GUARDRAILS_INSTRUCTIONS_LOG="$fixture/instructions.log"
build="$repo/stacks/elixir/codex/build"
# A rebuild drops files that are no longer part of the package.
"$build" "$fixture/plugin"
mkdir -p "$fixture/plugin/skills/retired"
touch "$fixture/plugin/hooks/stale.py" "$fixture/plugin/skills/retired/SKILL.md"
"$build" "$fixture/plugin"
[ ! -e "$fixture/plugin/hooks/stale.py" ] && [ ! -e "$fixture/plugin/skills/retired" ] \
  || { echo "FAIL rebuild kept stale files"; exit 1; }
[ -f "$fixture/plugin/hooks/codex_hook.py" ] || { echo "FAIL rebuild lost the hook"; exit 1; }
# A directory with other content is refused and left alone.
mkdir -p "$fixture/foreign/hooks"
touch "$fixture/foreign/notes.txt" "$fixture/foreign/hooks/keep"
if "$build" "$fixture/foreign" 2>/dev/null; then echo "FAIL build into a foreign directory"; exit 1; fi
[ -f "$fixture/foreign/notes.txt" ] && [ -f "$fixture/foreign/hooks/keep" ] \
  || { echo "FAIL build touched a foreign directory"; exit 1; }
python3 - "$fixture" <<'PY'
import json
import os
from pathlib import Path
import subprocess
import sys
from unittest.mock import patch

fixture = Path(sys.argv[1])
hooks = fixture / "plugin/hooks"
linked = fixture / "linked"

def invoke(event, **extra):
    payload = {"hook_event_name": event, "cwd": str(fixture), "session_id": "test", **extra}
    return subprocess.run([sys.executable, hooks / "codex_hook.py"],
                          input=json.dumps(payload), text=True, capture_output=True, check=True)

missing = json.loads(invoke("SubagentStart").stdout)["hookSpecificOutput"]
assert missing["hookEventName"] == "SubagentStart"
assert "GUARDRAILS_PROJECT_ROOT" in missing["additionalContext"]
assert "linked-worktree-sentinel" not in missing["additionalContext"]
os.environ["GUARDRAILS_PROJECT_ROOT"] = str(linked)
output = json.loads(invoke("SubagentStart", agent_id="child").stdout)
assert "linked-worktree-sentinel" in output["hookSpecificOutput"]["additionalContext"]
entries = [json.loads(line) for line in (fixture / "instructions.log").read_text().splitlines()]
assert entries[0]["outcome"] == "no_digest"
assert entries[1]["project_root"] == str(linked)
assert entries[1]["outcome"] == "delivered"

# SessionStart delivers the same pinned rules alongside the adoption advisory.
session = json.loads(invoke("SessionStart").stdout)["hookSpecificOutput"]
assert session["hookEventName"] == "SessionStart"
assert "linked-worktree-sentinel" in session["additionalContext"]
assert "adopt" in session["additionalContext"]

# A broken setup checker cannot suppress a valid project digest.
setup_hook = hooks / "setup-check.sh"
original_setup = setup_hook.read_text()
setup_hook.write_text("printf 'invalid setup response'")
context = json.loads(invoke("SessionStart").stdout)["hookSpecificOutput"]["additionalContext"]
assert "linked-worktree-sentinel" in context
setup_hook.write_text(original_setup)

# An actual worktree in the lifecycle payload wins over the configured fallback.
primary = fixture / "primary"
(primary / ".claude/rules").mkdir(parents=True)
(primary / ".claude/rules/digest.md").write_text("primary-worktree-sentinel")
for event in ("SessionStart", "SubagentStart"):
    context = json.loads(invoke(event, cwd=str(primary)).stdout)
    context = context["hookSpecificOutput"]["additionalContext"]
    assert "primary-worktree-sentinel" in context
    assert "linked-worktree-sentinel" not in context
(primary / ".claude/rules/digest.md").unlink()

# A Mix app can live below the Git root, with no project digest.
nested = fixture / "primary/apps/example"
(nested / "lib").mkdir(parents=True)
(nested / "mix.exs").touch()
del os.environ["GUARDRAILS_PROJECT_ROOT"]
bundled = json.loads(invoke("SubagentStart", cwd=str(nested / "lib")).stdout)
assert "elixir-digest.md" in bundled["hookSpecificOutput"]["additionalContext"]
# The limit counts approximate tokens; bytes are an upper bound, so the bundled digest
# with its preamble stays inline (above the limit Codex writes the context to disk).
hooks_config = json.loads((hooks / "hooks.json").read_text())
limit = hooks_config["hooks"]["SubagentStart"][0]["hooks"][0]["additionalContextLimit"]
size = len(bundled["hookSpecificOutput"]["additionalContext"].encode())
assert size < limit, (size, limit)
assert size * 2 < limit, "leave room for a larger project digest"
os.environ["GUARDRAILS_PROJECT_ROOT"] = str(linked)

# An explicit digest is readable even if root lookup or the audit logger fails.
with patch.dict(os.environ, {"PATH": str(fixture / "empty-bin"),
                             "GUARDRAILS_DIGEST": str(linked / ".claude/rules/digest.md")}):
    explicit = json.loads(invoke("SubagentStart").stdout)
assert "linked-worktree-sentinel" in explicit["hookSpecificOutput"]["additionalContext"]
with patch.dict(os.environ, {"GUARDRAILS_DIGEST": str(fixture / "missing.md")}):
    invalid = json.loads(invoke("SubagentStart").stdout)
assert "GUARDRAILS_DIGEST" in invalid["hookSpecificOutput"]["additionalContext"]

# Capture the adapter boundary without requiring a full Mix build.
(hooks / "credo_changed.py").write_text("""import json, sys
path = json.load(sys.stdin)["tool_input"]["file_path"]
if "blocking" in path:
    sys.stderr.write("BLOCKER " + path)
    sys.exit(2)
if "garbage" in path:
    print("not json")
    sys.exit(0)
print(json.dumps({"hookSpecificOutput": {"additionalContext": path}}))
""")
old = linked / "lib/old.ex"
old.write_text("old\n")
tool = {"tool_name": "Bash", "tool_use_id": "shell-edit"}
invoke("PreToolUse", **tool)
new = linked / "lib/new file.ex"
new.write_text("new\n")
output = invoke("PostToolUse", **tool).stdout
assert str(new) in output and str(old) not in output
assert not invoke("PostToolUse", **tool).stdout
invoke("PreToolUse", **tool)
old.write_text("modified\n")
assert str(old) in invoke("PostToolUse", **tool).stdout
invoke("PreToolUse", **tool)
assert not invoke("PostToolUse", **tool).stdout
patch = f"*** Begin Patch\n*** Update File: {new}\n*** End Patch"
result = invoke("PostToolUse", tool_name="apply_patch", tool_input={"patch": patch},
                cwd=str(fixture / "primary"))
assert str(new) in result.stdout
moved = old.rename(linked / "lib/moved.ex")
move_patch = f"*** Begin Patch\n*** Update File: {old}\n*** Move to: {moved}\n*** End Patch"
output = invoke("PostToolUse", tool_name="apply_patch", tool_input={"patch": move_patch}).stdout
assert str(moved) in output and str(old) not in output

def run_raw(text, env=None):
    return subprocess.run([sys.executable, hooks / "codex_hook.py"], input=text, text=True,
                          capture_output=True, check=False, env=env)

primary = fixture / "primary"
log = fixture / "hook.log"
os.environ["CREDO_HOOK_LOG"] = str(log)

def log_entries():
    return [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []

# Shell without workdir: GUARDRAILS_PROJECT_ROOT beats a cwd in another Git worktree.
tool = {"tool_name": "Bash", "tool_use_id": "primary-cwd", "cwd": str(primary)}
invoke("PreToolUse", **tool)
configured = linked / "lib/configured.ex"
configured.write_text("configured\n")
assert str(configured) in invoke("PostToolUse", **tool).stdout
# The tool's workdir beats GUARDRAILS_PROJECT_ROOT.
tool = {"tool_name": "Bash", "tool_use_id": "workdir", "cwd": str(fixture),
        "tool_input": {"workdir": str(primary)}}
invoke("PreToolUse", **tool)
elsewhere = linked / "lib/elsewhere.ex"
elsewhere.write_text("elsewhere\n")
assert str(elsewhere) not in invoke("PostToolUse", **tool).stdout

# Shell: blocking issues are advisory context (exit 0) so the command output stays;
# unreadable checker output for one file keeps the issues of the others.
tool = {"tool_name": "Bash", "tool_use_id": "blocking"}
invoke("PreToolUse", **tool)
blocking = linked / "lib/blocking.ex"
garbage = linked / "lib/garbage.ex"
blocking.write_text("blocking\n")
garbage.write_text("garbage\n")
shell = invoke("PostToolUse", **tool)
context = json.loads(shell.stdout)["hookSpecificOutput"]
assert context["hookEventName"] == "PostToolUse"
assert "BLOCKER " + str(blocking) in context["additionalContext"]
assert "decision" not in json.loads(shell.stdout) and not shell.stderr
assert any(e.get("outcome") == "error" and "unreadable checker output" in e.get("error", "")
           and e.get("file") == str(garbage) for e in log_entries())
# apply_patch keeps the blocking exit 2, also next to unreadable output.
both = (f"*** Begin Patch\n*** Update File: {garbage}\n*** End Patch\n"
        f"*** Begin Patch\n*** Update File: {blocking}\n*** End Patch")
payload = {"hook_event_name": "PostToolUse", "cwd": str(fixture), "session_id": "test",
           "tool_name": "apply_patch", "tool_input": {"patch": both}}
blocked = run_raw(json.dumps(payload))
assert blocked.returncode == 2 and "BLOCKER " + str(blocking) in blocked.stderr, blocked

# Malformed payloads fail open (exit 0, no traceback) and leave a trace.
for text in ("[1, 2]", "not json",
             json.dumps({"hook_event_name": "PostToolUse", "tool_name": "Bash",
                         "tool_input": "echo", "session_id": "test", "tool_use_id": "odd"}),
             json.dumps({"hook_event_name": "PostToolUse", "tool_name": "apply_patch",
                         "tool_input": ["patch"], "cwd": str(fixture)})):
    odd = run_raw(text)
    assert odd.returncode == 0 and "Traceback" not in odd.stderr, (text, odd)
reasons = [e.get("reason") or e.get("error") for e in log_entries()]
assert "payload is not a JSON object" in reasons and "JSONDecodeError" in reasons, reasons

# Skips are logged: no tool_use_id, no PLUGIN_DATA, no snapshot, git status timeout.
log.unlink()
invoke("PostToolUse", tool_name="Bash")
env = {k: v for k, v in os.environ.items() if k != "PLUGIN_DATA"}
run_raw(json.dumps({"hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": str(fixture),
                    "session_id": "test", "tool_use_id": "no-data"}), env=env)
invoke("PostToolUse", tool_name="Bash", tool_use_id="never-started")
bin_dir = fixture / "slow-git"
bin_dir.mkdir()
real_git = subprocess.run(["sh", "-c", "command -v git"], capture_output=True, text=True,
                          check=True).stdout.strip()
(bin_dir / "git").write_text(f'#!/bin/sh\ncase " $* " in *" status "*) sleep 6;; esac\nexec "{real_git}" "$@"\n')
(bin_dir / "git").chmod(0o755)
slow = dict(os.environ, PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}")
timed = run_raw(json.dumps({"hook_event_name": "PreToolUse", "tool_name": "Bash",
                            "cwd": str(fixture), "session_id": "test", "tool_use_id": "slow"}),
                env=slow)
assert timed.returncode == 0 and not timed.stdout, timed
reasons = [e["reason"] for e in log_entries() if e.get("outcome") == "skipped"]
assert any("tool_use_id" in r for r in reasons), reasons
assert any("PLUGIN_DATA" in r for r in reasons), reasons
assert "no shell snapshot for this tool call" in reasons, reasons
assert "git status timed out" in reasons, reasons
assert all(e.get("hook") == "codex" for e in log_entries())

print("Codex linked-worktree and shell-edit hooks passed")
PY

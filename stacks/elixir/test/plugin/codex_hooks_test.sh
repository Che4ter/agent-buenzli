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
# A package-sources.txt whose last line has no newline still builds that line: build a
# copy of the listed inputs with the newline stripped.
copy="$fixture/source-copy"
mkdir -p "$copy/stacks/elixir/codex"
cp "$repo/stacks/elixir/codex/build" "$copy/stacks/elixir/codex/"
grep -v '^#' "$repo/stacks/elixir/codex/package-sources.txt" | while read -r src _dest; do
  [ -n "$src" ] || continue
  mkdir -p "$copy/$(dirname "$src")"
  cp -R "$repo/$src" "$copy/$src"
done
printf '%s' "$(cat "$repo/stacks/elixir/codex/package-sources.txt")" > "$copy/stacks/elixir/codex/package-sources.txt"
[ "$(tail -c 1 "$copy/stacks/elixir/codex/package-sources.txt" | od -An -c | tr -d ' ')" != '\n' ] \
  || { echo "FAIL fixture still ends in a newline"; exit 1; }
"$copy/stacks/elixir/codex/build" "$fixture/no-newline-build"
last=$(tail -n 1 "$copy/stacks/elixir/codex/package-sources.txt" | cut -d' ' -f2)
[ -e "$fixture/no-newline-build/$last" ] || { echo "FAIL last line without newline was dropped ($last)"; exit 1; }
python3 - "$fixture" "$repo" <<'PY'
import json
import os
from pathlib import Path
import subprocess
import sys
from unittest import mock
from unittest.mock import patch

fixture = Path(sys.argv[1])
repo = Path(sys.argv[2])
hooks = fixture / "plugin/hooks"
linked = fixture / "linked"

def invoke(event, **extra):
    payload = {"hook_event_name": event, "cwd": str(fixture), "session_id": "test", **extra}
    return subprocess.run([sys.executable, hooks / "codex_hook.py"],
                          input=json.dumps(payload), text=True, capture_output=True, check=True)

# No Mix project, no digest and no setting: nothing to say, outside Git and in a Git
# repository alike (the delivery is still logged).
for where in (fixture, fixture / "primary"):
    assert not invoke("SubagentStart", cwd=str(where)).stdout, where
(fixture / "empty").mkdir()
with patch.dict(os.environ, {"GUARDRAILS_PROJECT_ROOT": str(fixture / "empty")}):
    missing = json.loads(invoke("SubagentStart").stdout)["hookSpecificOutput"]
assert missing["hookEventName"] == "SubagentStart"
assert "GUARDRAILS_PROJECT_ROOT applies only outside" in missing["additionalContext"]
assert "GUARDRAILS_DIGEST" in missing["additionalContext"]
assert "linked-worktree-sentinel" not in missing["additionalContext"]
os.environ["GUARDRAILS_PROJECT_ROOT"] = str(linked)
output = json.loads(invoke("SubagentStart", agent_id="child").stdout)
assert "linked-worktree-sentinel" in output["hookSpecificOutput"]["additionalContext"]
entries = [json.loads(line) for line in (fixture / "instructions.log").read_text().splitlines()]
assert [e["outcome"] for e in entries] == ["no_digest"] * 3 + ["delivered"], entries
assert entries[-1]["project_root"] == str(linked)

# The delivery logger's stdout never reaches the hook's JSON.
logger = hooks / "instructions-log.sh"
original_logger = logger.read_text()
logger.write_text("cat >/dev/null; echo logger-noise")
noisy = invoke("SubagentStart")
assert "logger-noise" not in noisy.stdout
assert "linked-worktree-sentinel" in json.loads(noisy.stdout)["hookSpecificOutput"]["additionalContext"]
logger.write_text(original_logger)

# A SubagentStart looks up the Git root once.
counting = fixture / "counting-git"
counting.mkdir()
git_path = subprocess.run(["sh", "-c", "command -v git"], capture_output=True, text=True,
                          check=True).stdout.strip()
(counting / "git").write_text(
    f'#!/bin/sh\necho "$*" >> "{counting}/calls"\nexec "{git_path}" "$@"\n')
(counting / "git").chmod(0o755)
with patch.dict(os.environ, {"PATH": f"{counting}{os.pathsep}{os.environ['PATH']}"}):
    invoke("SubagentStart", cwd=str(linked))
assert (counting / "calls").read_text().count("rev-parse --show-toplevel") == 1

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
                cwd=str(linked))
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

# One resolver: the Git worktree of the cwd beats an inherited GUARDRAILS_PROJECT_ROOT
# for shell checks and patch checks alike.
(primary / "lib").mkdir(exist_ok=True)
tool = {"tool_name": "Bash", "tool_use_id": "primary-cwd", "cwd": str(primary)}
invoke("PreToolUse", **tool)
configured = linked / "lib/configured.ex"
configured.write_text("configured\n")
own = primary / "lib/own.ex"
own.write_text("own\n")
shell_output = invoke("PostToolUse", **tool).stdout
assert str(own) in shell_output and str(configured) not in shell_output, shell_output
relative = "*** Begin Patch\n*** Update File: lib/own.ex\n*** End Patch"
assert str(own) in invoke("PostToolUse", tool_name="apply_patch",
                          tool_input={"patch": relative}, cwd=str(primary)).stdout
# A patched path outside the worktree is skipped, and the skip is logged.
other = f"*** Begin Patch\n*** Update File: {configured}\n*** End Patch"
assert not invoke("PostToolUse", tool_name="apply_patch", tool_input={"patch": other},
                  cwd=str(primary)).stdout
assert any(e.get("reason") == "outside the project root" and e.get("file") == str(configured)
           and e.get("root") == str(primary) for e in log_entries()), log_entries()
# An apply_patch payload without patch text is a logged skip, not a silent pass.
for tool_input in ({}, {"patch": "no file headers"}):
    assert not invoke("PostToolUse", tool_name="apply_patch", tool_input=tool_input,
                      cwd=str(primary)).stdout
reasons = [e.get("reason") for e in log_entries()]
assert "no patch text" in reasons and "no file in patch text" in reasons, reasons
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

# hooks.json: a missing hook script or a missing python3 fails open (exit 0), so a broken
# install never blocks a shell call (a PreToolUse exit 2 would).
hooks_config = json.loads((hooks / "hooks.json").read_text())
commands = [hook["command"] for groups in hooks_config["hooks"].values()
            for group in groups for hook in group["hooks"]]
assert len(commands) == 4, commands
pre_tool = json.dumps({"hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": str(fixture),
                       "session_id": "test", "tool_use_id": "fail-open"})
(fixture / "no-python").mkdir()
for command in commands:
    for env in ({"PLUGIN_ROOT": str(fixture / "no-plugin")},
                {"PLUGIN_ROOT": str(fixture / "plugin"), "PATH": str(fixture / "no-python")}):
        run = subprocess.run(["/bin/sh", "-c", command], input=pre_tool, text=True,
                             capture_output=True, check=False, env=dict(os.environ, **env))
        assert run.returncode == 0 and not run.stdout, (command, env, run)
# ... and an installed script runs.
started = subprocess.run(["/bin/sh", "-c", hooks_config["hooks"]["SubagentStart"][0]["hooks"][0]["command"]],
                         input=json.dumps({"hook_event_name": "SubagentStart", "cwd": str(linked)}),
                         text=True, capture_output=True, check=True,
                         env=dict(os.environ, PLUGIN_ROOT=str(fixture / "plugin")))
assert "linked-worktree-sentinel" in started.stdout, started

# Digest selection: the Codex adapter and core digest-inject.sh (the written spec in
# core/plugin/README.md) pick the same files for the same layout.
import importlib.util
spec = importlib.util.spec_from_file_location("codex_hook", hooks / "codex_hook.py")
codex_hook = importlib.util.module_from_spec(spec)
spec.loader.exec_module(codex_hook)
layout = fixture / "layout"
def make(path, text="x"):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)
for repo_dir in ("nested", "worktrees"):
    subprocess.run(["git", "init", "-q", str(layout / repo_dir)], check=True)
nested_root = layout / "nested"
for name in ("digest.md", "a-digest.md", "B-digest.md", "zz-digest.md", "testing.md",
             ".old-digest.md"):
    make(nested_root / ".claude/rules" / name)
make(nested_root / "sub/.claude/rules/android-digest.md")
(nested_root / "sub/deeper").mkdir(parents=True)
(nested_root / "plain/deeper").mkdir(parents=True)
wt = layout / "worktrees"
make(wt / ".worktrees/older/.claude/rules/digest.md")
make(wt / ".worktrees/newer/.claude/rules/digest.md")
make(wt / ".worktrees/.hidden/.claude/rules/digest.md")
make(wt / ".worktrees/empty/.claude/rules/testing.md")
for rules, stamp in (("older", 1_000_000), ("newer", 2_000_000), (".hidden", 3_000_000),
                     ("empty", 4_000_000)):
    os.utime(wt / ".worktrees" / rules / ".claude/rules", (stamp, stamp))
# A dangling rules link, newest of all, is skipped (not a failed start).
(wt / ".worktrees/dangling/.claude").mkdir(parents=True)
(wt / ".worktrees/dangling/.claude/rules").symlink_to(layout / "gone")
os.utime(wt / ".worktrees/dangling/.claude/rules", (5_000_000, 5_000_000), follow_symlinks=False)
make(layout / "outside/.claude/rules/digest.md")
(layout / "outside/below").mkdir()
clean = {k: v for k, v in os.environ.items()
         if k not in ("GUARDRAILS_PROJECT_ROOT", "GUARDRAILS_DIGEST")}
inject = repo / "core/plugin/hooks/digest-inject.sh"
# The order must not depend on the locale (en_US sorts `a-` before `B-`, C the reverse).
clean["LC_ALL"] = "en_US.UTF-8"
for start in (nested_root / "plain/deeper", nested_root / "sub/deeper", nested_root,
              wt, layout / "outside", layout / "outside/below"):
    shell = subprocess.run(["sh", str(inject)], input=json.dumps({"cwd": str(start)}), text=True,
                           capture_output=True, check=True, env=clean).stdout
    shell_paths = []
    if shell:
        text = json.loads(shell)["hookSpecificOutput"]["additionalContext"]
        shell_paths = [line[len("Project rule digest ("):-len("), binding:")]
                       for line in text.splitlines() if line.startswith("Project rule digest (")]
    with mock.patch.dict(os.environ, clean, clear=True):
        codex_paths, _mix = codex_hook.digest_paths(*codex_hook.resolve_root(start.resolve()))
    assert shell_paths == [str(path) for path in codex_paths], (start, shell_paths, codex_paths)
    assert shell_paths or start == layout / "outside/below", start
    assert not any("/." in path.rsplit("/rules/", 1)[-1] or path.endswith("/.old-digest.md")
                   for path in shell_paths), shell_paths
nested_digests = [Path(path).name for path in codex_hook.digest_paths(nested_root, nested_root)[0]]
assert nested_digests == ["B-digest.md", "a-digest.md", "digest.md", "zz-digest.md"], nested_digests

print("Codex linked-worktree and shell-edit hooks passed")
PY

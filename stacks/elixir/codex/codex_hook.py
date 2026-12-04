"""Adapt Codex lifecycle payloads to the Bünzli checks."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

HOOKS = Path(__file__).resolve().parent


def emit(event, context):
    print(json.dumps({"hookSpecificOutput": {
        "hookEventName": event, "additionalContext": context,
    }}))


def log_event(event):
    """Append one JSON line to CREDO_HOOK_LOG, the log credo_changed.py also writes."""
    log = os.environ.get("CREDO_HOOK_LOG")
    if not log:
        return
    try:
        with open(log, "a", encoding="utf-8") as handle:
            handle.write(json.dumps({"hook": "codex", **event}) + "\n")
    except OSError:
        pass


def tool_args(payload):
    args = payload.get("tool_input")
    return args if isinstance(args, dict) else {}


def git_root(cwd):
    try:
        git = subprocess.run(["git", "rev-parse", "--show-toplevel"], cwd=cwd,
                             capture_output=True, text=True, timeout=3, check=False)
    except (OSError, subprocess.SubprocessError):
        return None
    return Path(git.stdout.strip()).resolve() if git.returncode == 0 else None


def resolve_root(cwd):
    """(start, root) for every event: the Git worktree of cwd when there is one, else
    GUARDRAILS_PROJECT_ROOT (a directory; root is its Git worktree, if any), else cwd
    with no root. Digest discovery starts at `start`; checks are bounded by `root`."""
    root = git_root(cwd)
    if root:
        return cwd, root
    configured = os.environ.get("GUARDRAILS_PROJECT_ROOT")
    if configured:
        project = Path(configured).expanduser().resolve()
        if project.is_dir():
            return project, git_root(project)
    return cwd, None


def digests_in(rules):
    """digest.md and every *-digest.md of a rules folder (no hidden files, as the shell
    glob), sorted by name bytewise (as `LC_ALL=C sort`)."""
    return sorted((path for path in rules.glob("*digest.md")
                   if path.is_file() and not path.name.startswith(".")
                   and (path.name == "digest.md" or path.name.endswith("-digest.md"))),
                  key=lambda path: os.fsencode(path))


def newest_first(folders):
    """Rules folders newest first by their own mtime (lstat), ties by path bytewise, as
    `LC_ALL=C ls -td`; a dangling link or an unreadable entry is skipped."""
    stamped = []
    for folder in folders:
        try:
            if folder.is_dir():
                stamped.append((-folder.lstat().st_mtime_ns, os.fsencode(folder), folder))
        except OSError:
            continue
    return [folder for *_key, folder in sorted(stamped)]


def digest_paths(start, root):
    """(digest paths, Mix project seen). The selection of core/plugin/README.md
    (`digest-inject.sh`), the single written spec, plus one Codex step at the end:
    GUARDRAILS_DIGEST (that file only); else the nearest .claude/rules with a digest
    from start up to the Git root (start only outside Git); else the newest
    <start>/.worktrees/*/.claude/rules (or <start>/.claude/worktrees/*/.claude/rules)
    with a digest; else, for a Mix project between start and the root, the bundled
    Elixir digest. codex_hooks_test.sh pins equal results with digest-inject.sh."""
    override = os.environ.get("GUARDRAILS_DIGEST")
    if override:
        path = Path(override).expanduser()
        return ([path] if path.is_file() else []), False

    has_mix_project = False
    for directory in (start, *start.parents):
        has_mix_project = has_mix_project or (directory / "mix.exs").is_file()
        files = digests_in(directory / ".claude/rules")
        if files:
            return files, has_mix_project
        if root is None or directory == root:
            break
    # As the shell glob: `*` skips hidden worktree folders.
    worktrees = [rules for rules in (*start.glob(".worktrees/*/.claude/rules"),
                                     *start.glob(".claude/worktrees/*/.claude/rules"))
                 if not rules.parent.parent.name.startswith(".")]
    for rules in newest_first(worktrees):
        files = digests_in(rules)
        if files:
            return files, has_mix_project
    fallback = HOOKS / "elixir-digest.md"
    if has_mix_project and fallback.is_file():
        return [fallback], True
    return [], has_mix_project


def rule_context(payload, start, root):
    paths, has_mix_project = digest_paths(start, root)
    context = ["Read the project's AGENTS.md and matching path-scoped rules before editing. "
               "Project-specific rules take precedence over the upstream Bünzli guidance."]
    loaded = []
    for path in paths:
        try:
            digest = path.read_text(encoding="utf-8")
        except (OSError, UnicodeError):
            continue
        context.append(f"Project rule digest ({path}):\n{digest}")
        loaded.append(str(path))
    delivery = {key: payload[key] for key in
                ("hook_event_name", "session_id", "agent_id", "agent_type") if key in payload}
    delivery["cwd"] = payload.get("cwd")
    delivery["project_root"] = str(root or start)
    delivery["outcome"] = "delivered" if loaded else "no_digest"
    delivery["delivered_digest_paths"] = loaded
    try:
        # Captured: the logger's output must never reach the hook's JSON on stdout.
        subprocess.run(["sh", str(HOOKS / "instructions-log.sh")], input=json.dumps(delivery),
                       text=True, capture_output=True, timeout=3, check=False)
    except (OSError, subprocess.SubprocessError):
        pass

    if not loaded:
        # Outside a Mix project and without an explicit setting there is nothing to miss.
        if not (has_mix_project or os.environ.get("GUARDRAILS_PROJECT_ROOT")
                or os.environ.get("GUARDRAILS_DIGEST")):
            return ""
        guidance = (
            "Check that GUARDRAILS_DIGEST names a readable file, or unset it to use project discovery."
            if os.environ.get("GUARDRAILS_DIGEST")
            else "Start Codex in the intended worktree (GUARDRAILS_PROJECT_ROOT applies only "
                 "outside any Git repository), or set GUARDRAILS_DIGEST for the session."
        )
        context.append("Bünzli did not load a rule digest. " + guidance)
    return "\n\n".join(context)


def check_patch(payload, cwd, root):
    args = tool_args(payload)
    patch = next((args[key] for key in ("command", "patch", "input")
                  if isinstance(args.get(key), str)), "")
    files = re.findall(
        r"^\*\*\* (?:Add File: |Update File: )([^\r\n]+)(?:\r?\n\*\*\* Move to: ([^\r\n]+))?",
        patch, re.MULTILINE,
    )
    if not files:
        log_event({"outcome": "skipped", "cwd": str(cwd),
                   "reason": "no patch text" if not patch else "no file in patch text"})
        return 0
    return check_paths([(cwd / (destination or original)).resolve()
                        for original, destination in files], root)


def check_paths(paths, cwd, shell=False):
    """Run the changed-line Credo checker on each Elixir path below cwd (the root).

    apply_patch: blocking issues exit 2 with stderr feedback. Shell commands: a
    PostToolUse block (exit 2 or decision "block") replaces the command's own
    output (test results, compiler errors) with the feedback, so blocking issues
    are reported as additional context there and the hook exits 0.
    """
    notes, blockers = [], []
    deadline = time.monotonic() + 75
    for name in dict.fromkeys(paths):
        path = (cwd / name).resolve()
        if path.suffix not in (".ex", ".exs"):
            continue
        if not path.is_relative_to(cwd):
            log_event({"file": str(path), "outcome": "skipped", "root": str(cwd),
                       "reason": "outside the project root"})
            continue
        remaining = deadline - time.monotonic()
        # Leave room for Git's changed-line lookup, the lock, and process cleanup.
        available = int(remaining) - 23
        if available < 1:
            break
        budget = min(available, int(os.environ.get("CREDO_HOOK_BUDGET", "60")))
        env = dict(os.environ, CREDO_HOOK_BUDGET=str(budget))
        try:
            check = subprocess.run(
                [sys.executable, "-I", str(HOOKS / "credo_changed.py")],
                cwd=cwd, input=json.dumps({"tool_name": "Write", "tool_input": {
                    "file_path": str(path),
                }}), text=True, capture_output=True, timeout=remaining, check=False, env=env,
            )
        except subprocess.TimeoutExpired:
            log_event({"file": str(path), "outcome": "timeout", "reason": "hook time budget"})
            break
        if check.returncode == 2:
            blockers.append(check.stderr.strip())
        elif check.stdout.strip():
            try:
                notes.append(json.loads(check.stdout)["hookSpecificOutput"]["additionalContext"])
            except (ValueError, KeyError, TypeError) as error:
                log_event({"file": str(path), "outcome": "error",
                           "error": f"unreadable checker output: {type(error).__name__}"})
    if blockers and shell:
        emit("PostToolUse", "\n\n".join(blockers + notes))
        return 0
    if blockers:
        print("\n\n".join(blockers + notes), file=sys.stderr)
        return 2
    if notes:
        emit("PostToolUse", "\n\n".join(notes))
    return 0


def dirty_elixir(root):
    git = subprocess.run(
        ["git", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames",
         "--", "*.ex", "*.exs"],
        cwd=root, capture_output=True, timeout=4, check=True,
    )
    files = {}
    for entry in os.fsdecode(git.stdout).split("\0"):
        if not entry:
            continue
        name = entry[3:]
        path = root / name
        if path.is_symlink() or not path.resolve().is_relative_to(root):
            continue
        try:
            stat = path.stat()
        except FileNotFoundError:
            continue
        if path.is_file():
            files[name] = [stat.st_ino, stat.st_size, stat.st_mtime_ns, stat.st_ctime_ns]
    return files


def shell_edits(payload, cwd, root, before):
    directory = os.environ.get("PLUGIN_DATA")
    session = payload.get("session_id")
    call = payload.get("tool_use_id")
    missing = [name for name, value in (("Git worktree", root), ("PLUGIN_DATA", directory),
                                        ("session_id", session), ("tool_use_id", call))
               if not value]
    if missing:
        log_event({"outcome": "skipped", "reason": "shell check without " + ", ".join(missing),
                   "cwd": str(cwd)})
        return 0
    state_dir = Path(directory) / "shell-snapshots"
    key = hashlib.sha256(json.dumps([str(root), session, call]).encode()).hexdigest()
    snapshot = state_dir / key
    if not before and not snapshot.is_file():
        log_event({"outcome": "skipped", "reason": "no shell snapshot for this tool call",
                   "cwd": str(root)})
        return 0
    try:
        current = dirty_elixir(root)
    except subprocess.SubprocessError as error:
        timed_out = isinstance(error, subprocess.TimeoutExpired)
        log_event({"outcome": "skipped", "cwd": str(root),
                   "reason": "git status timed out" if timed_out else "git status failed"})
        if not before:
            snapshot.unlink(missing_ok=True)
        return 0
    if before:
        files = current
        state_dir.mkdir(mode=0o700, parents=True, exist_ok=True)
        # Interrupted invocations can leave a snapshot without a matching post event.
        cutoff = time.time() - 86400
        for stale in state_dir.iterdir():
            try:
                if stale.stat().st_mtime < cutoff:
                    stale.unlink(missing_ok=True)
            except FileNotFoundError:
                pass
        with tempfile.NamedTemporaryFile(mode="w", dir=state_dir, delete=False) as temp:
            json.dump(files, temp)
        Path(temp.name).replace(snapshot)
        return 0
    previous = json.loads(snapshot.read_text())
    snapshot.unlink(missing_ok=True)
    return check_paths(
        [name for name, fingerprint in current.items()
         if previous.get(name) != fingerprint],
        root, shell=True,
    )


def setup_context(payload, project):
    try:
        setup = subprocess.run(
            ["sh", str(HOOKS / "setup-check.sh")], cwd=project,
            input=json.dumps({**payload, "cwd": str(project)}),
            text=True, capture_output=True, timeout=8, check=False,
        )
        if setup.stdout.strip():
            return json.loads(setup.stdout)["hookSpecificOutput"]["additionalContext"]
    except (OSError, ValueError, KeyError, subprocess.SubprocessError):
        pass
    return ""


def main():
    payload = json.load(sys.stdin)
    if not isinstance(payload, dict):
        log_event({"outcome": "skipped", "reason": "payload is not a JSON object"})
        return 0
    cwd = Path(payload.get("cwd") or os.getcwd()).resolve()
    event = payload.get("hook_event_name")
    # One resolver for every event (resolve_root): the Git worktree of the directory the
    # event runs in, GUARDRAILS_PROJECT_ROOT only outside any Git repository.
    if event in ("SessionStart", "SubagentStart"):
        start, root = resolve_root(cwd)
        context = rule_context(payload, start, root)
        if event == "SessionStart":
            advisory = setup_context(payload, start)
            context = "\n\n".join(filter(None, (context, advisory)))
        if context:
            emit(event, context)
    elif payload.get("tool_name") in ("Bash", "exec_command"):
        # A shell call runs in its workdir when it names one.
        workdir = tool_args(payload).get("workdir")
        base = (cwd / workdir).resolve() if isinstance(workdir, str) else cwd
        _start, root = resolve_root(base)
        return shell_edits(payload, base, root, event == "PreToolUse")
    elif event == "PostToolUse":
        _start, root = resolve_root(cwd)
        if root is None:
            log_event({"outcome": "skipped", "reason": "patch check without Git worktree",
                       "cwd": str(cwd)})
            return 0
        # Relative patch paths resolve against the tool's cwd; the root bounds the check.
        return check_patch(payload, cwd, root)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as error:  # fail open: a broken hook never blocks a tool, but leaves a trace
        log_event({"outcome": "error", "error": type(error).__name__})
        sys.exit(0)

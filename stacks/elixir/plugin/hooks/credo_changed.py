#!/usr/bin/env python3
"""PostToolUse hook (Edit|Write|MultiEdit): run Credo on the edited Elixir file and
report only the issues on the lines this tool call changed.

Advisory by default (hookSpecificOutput.additionalContext, exit 0). Blocking (exit 2,
stderr) only for the near-certain checks in BLOCKING. Fails open on any error, a busy
lock or the time budget. Never runs for anything but .ex/.exs files.

Env: CREDO_HOOK_BUDGET (seconds, default 60), CREDO_HOOK_LOG (append check
outcomes, the runner and timings as JSON lines), CREDO_HOOK_LOG_STDERR=1 (also log
the last 500 characters of a failed run's stderr; off by default because it holds
compiler output).
"""
import fcntl
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time

BLOCKING = {"NoSystemClock", "UnboundedIdParse", "NoRawErrorInLogger", "NoCatchAllWithElse", "CatchAllElse"}
SKIP_PARTS = ("/deps/", "/_build/", "/node_modules/", "/.elixir_ls/", "/priv/static/")
MAX_ISSUES = 12


def find_root(path):
    d = os.path.dirname(os.path.abspath(path))
    while d != "/":
        if os.path.isfile(os.path.join(d, "mix.exs")) and os.path.isdir(os.path.join(d, "lib")):
            return d
        d = os.path.dirname(d)
    return None


def changed_lines(payload, path, root):
    """Set of changed line numbers, or None for 'all lines'."""
    tool = payload.get("tool_name", "")
    tin = payload.get("tool_input") or {}
    with open(path, encoding="utf-8") as f:
        text = f.read()
    if tool in ("Edit", "MultiEdit"):
        news = [tin.get("new_string", "")] if tool == "Edit" else [e.get("new_string", "") for e in tin.get("edits", [])]
        lines = set()
        for new in news:
            if not new:
                continue
            start = text.find(new)
            if start < 0:
                return None  # reformatted after the edit: fall back to all lines
            while start >= 0:
                first = text.count("\n", 0, start) + 1
                lines.update(range(first, first + new.count("\n") + 1))
                start = text.find(new, start + 1)
        return lines
    # Write: added lines against HEAD (staged edits count) for a tracked file, else everything.
    rel = os.path.relpath(path, root)
    try:
        tracked = subprocess.run(["git", "ls-files", "--error-unmatch", rel], cwd=root,
                                 capture_output=True, timeout=5).returncode == 0
        if not tracked:
            return None
        done = subprocess.run(["git", "diff", "-U0", "HEAD", "--", rel], cwd=root, capture_output=True,
                              text=True, timeout=5)
        if done.returncode != 0:  # e.g. no commit yet: all lines
            return None
        diff = done.stdout
    except (OSError, subprocess.SubprocessError):
        return None
    lines = set()
    for line in diff.splitlines():
        if line.startswith("@@"):
            plus = line.split("+", 1)[1].split(" ", 1)[0]
            start, _, count = plus.partition(",")
            count = int(count) if count else 1
            lines.update(range(int(start), int(start) + count))
    return lines


class NoRunner(Exception):
    """Mise manages Elixir or Erlang for the project but cannot resolve Mix, or the
    lookup itself failed (untrusted config, timeout)."""


def mise_manages_beam(mise, root):
    """True when the project's Mise config requests elixir or erlang. `mise ls --current
    --json elixir erlang` lists the versions the loaded config files request (installed or
    not); an empty list means Mise is used for other tools only. A failed or slow lookup
    (an untrusted config in paranoid mode, a broken config, a cold start) raises NoRunner."""
    try:
        lookup = subprocess.run([mise, "ls", "--current", "--json", "elixir", "erlang"],
                                cwd=root, capture_output=True, text=True, timeout=2, check=False)
    except (OSError, subprocess.SubprocessError) as error:
        raise NoRunner(f"mise ls: {type(error).__name__}") from error
    if lookup.returncode != 0:
        raise NoRunner(f"mise ls: exit {lookup.returncode}")
    try:
        requested = json.loads(lookup.stdout or "[]")
    except ValueError as error:
        raise NoRunner("mise ls: unreadable output") from error
    if isinstance(requested, dict):  # one key per tool
        return any(requested.values())
    return bool(requested)


def mix_runner(root):
    """(name, argv prefix) for Mix. Without Mise, or with a Mise that manages no Elixir or
    Erlang for the project (Elixir from asdf, nix or the distro), plain `mix` from the path.
    When Mise does manage them, Mix runs through `mise exec`, and a Mise that cannot
    resolve Mix within 2 s raises NoRunner: a system Elixir from the path could compile
    into the project's _build."""
    mise = shutil.which("mise")
    if not mise or not mise_manages_beam(mise, root):
        return "mix", ["mix"]
    try:
        lookup = subprocess.run([mise, "which", "mix"], cwd=root, capture_output=True,
                                timeout=2, check=False)
    except (OSError, subprocess.SubprocessError) as error:
        raise NoRunner(type(error).__name__) from error
    if lookup.returncode != 0:
        raise NoRunner(f"exit {lookup.returncode}")
    return "mise", [mise, "exec", "--", "mix"]


def run_credo(root, rel, budget, prefix=("mix",), runner="mix"):
    cmd = list(prefix) + ["credo", "--strict", "--format", "json", "--mute-exit-status", rel]
    # No scheduler busy-wait: a short-lived BEAM otherwise burns ~60 s of CPU across
    # all cores per run on a machine shared with a running workflow.
    env = dict(os.environ, ERL_FLAGS=(os.environ.get("ERL_FLAGS", "") + " +sbwt none +sbwtdcpu none +sbwtdio none").strip())
    # Own session, so a timeout kills mise, the BEAM and anything they started.
    proc = subprocess.Popen(cmd, cwd=root, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                            env=env, start_new_session=True)
    try:
        out, err = proc.communicate(timeout=budget)
    except subprocess.TimeoutExpired:
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except OSError:
            pass
        try:
            proc.communicate(timeout=5)
        except subprocess.TimeoutExpired:
            pass
        raise
    issues = parse_issues(out)
    if issues is None or proc.returncode != 0:
        event = {"file": rel, "outcome": "error", "runner": runner,
                 "error": "no credo json" if issues is None else "credo exited nonzero",
                 "exit": proc.returncode, "stderr_bytes": len(err.encode())}
        if os.environ.get("CREDO_HOOK_LOG_STDERR") == "1":
            event["stderr"] = err[-500:]
        log_event(event)
        return None
    return issues


def parse_issues(out):
    """The `issues` list of the first JSON object that starts with an `issues` key, else None."""
    decoder = json.JSONDecoder()
    for m in re.finditer(r'\{\s*"issues"', out):
        try:
            obj, _ = decoder.raw_decode(out, m.start())
        except ValueError:
            continue
        if isinstance(obj.get("issues"), list):
            return obj["issues"]
    return None


def log_event(event):
    log = os.environ.get("CREDO_HOOK_LOG")
    if not log:
        return
    try:
        with open(log, "a") as f:
            f.write(json.dumps(event) + "\n")
    except OSError:
        pass


def render(mine, rel):
    """(text, blocking?) for the issues on changed lines: blocking ones first, then a count of the rest."""
    def fmt(i):
        check = i.get("check", "").split(".")[-1]
        return f"{rel}:{i.get('line_no')}: [{check}] {i.get('message')}"

    is_blocking = lambda i: i.get("check", "").split(".")[-1] in BLOCKING
    ordered = [i for i in mine if is_blocking(i)] + [i for i in mine if not is_blocking(i)]
    text = "\n".join(fmt(i) for i in ordered[:MAX_ISSUES])
    if len(ordered) > MAX_ISSUES:
        text += f"\n(+{len(ordered) - MAX_ISSUES} more)"
    return text, any(is_blocking(i) for i in mine)


def main():
    t0 = time.time()
    payload = json.load(sys.stdin)
    path = (payload.get("tool_input") or {}).get("file_path") or ""
    if not path.endswith((".ex", ".exs")) or any(p in path for p in SKIP_PARTS):
        return 0
    root = find_root(path)
    if not root:
        log_event({"file": os.path.basename(path), "outcome": "skipped", "reason": "no Mix root"})
        return 0
    rel = os.path.relpath(os.path.abspath(path), root)
    try:
        lines = changed_lines(payload, path, root)
    except (OSError, UnicodeError) as error:
        log_event({"file": rel, "outcome": "error", "error": type(error).__name__})
        return 0
    if lines is not None and not lines:
        log_event({"file": rel, "outcome": "skipped", "reason": "no changed lines"})
        return 0
    budget = int(os.environ.get("CREDO_HOOK_BUDGET", "60"))

    os.makedirs(os.path.join(root, "_build"), exist_ok=True)
    with open(os.path.join(root, "_build", ".credo-hook.lock"), "w") as lock:
        deadline = time.time() + 10
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.time() > deadline:
                    log_event({"file": rel, "outcome": "skipped", "reason": "lock busy"})
                    return 0
                time.sleep(0.2)
        try:
            runner, prefix = mix_runner(root)
        except NoRunner as error:
            log_event({"file": rel, "outcome": "skipped", "reason": "mise cannot resolve mix",
                       "error": str(error)})
            return 0
        try:
            issues = run_credo(root, rel, budget, prefix, runner)
        except subprocess.TimeoutExpired:
            log_event({"file": rel, "outcome": "timeout", "runner": runner,
                       "seconds": round(time.time() - t0, 2)})
            return 0
        except OSError as error:
            log_event({"file": rel, "outcome": "error", "runner": runner,
                       "error": type(error).__name__})
            return 0

    if issues is None:
        return 0
    mine = [i for i in issues if lines is None or i.get("line_no") in lines]
    log_event({"file": rel, "outcome": "checked", "runner": runner, "seconds": round(time.time() - t0, 2),
               "issues": len(mine)})
    if not mine:
        return 0

    text, blocking = render(mine, rel)
    if blocking:
        sys.stderr.write("Credo (blocking checks) on the lines you just changed; fix before continuing:\n" + text + "\n")
        return 2
    print(json.dumps({"hookSpecificOutput": {"hookEventName": "PostToolUse",
                      "additionalContext": "Credo on the lines you just changed (advisory; `mix credo --strict` "
                                           "is the gate, see .claude/rules/digest.md):\n" + text}}))
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as e:  # fail open: a broken hook never blocks an edit, but leaves a trace
        log_event({"outcome": "error", "error": type(e).__name__})
        sys.exit(0)

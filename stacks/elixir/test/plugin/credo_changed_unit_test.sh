#!/bin/sh
# Unit tests of the pure parts of ../../plugin/hooks/credo_changed.py (no mix, no Hex):
#   sh stacks/elixir/test/plugin/credo_changed_unit_test.sh
# Needs python3 and git.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
export HOOK="$here/../../plugin/hooks/credo_changed.py"
exec python3 -I - <<'PY'
import importlib.machinery, importlib.util, json, os, shutil, subprocess, sys, tempfile, time, unittest

sys.dont_write_bytecode = True
loader = importlib.machinery.SourceFileLoader("credo_changed", os.environ["HOOK"])
mod = importlib.util.module_from_spec(importlib.util.spec_from_loader("credo_changed", loader))
loader.exec_module(mod)

GENV = {**os.environ, "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid",
        "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid",
        "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull}


def git(cwd, *a):
    return subprocess.run(["git", *a], cwd=cwd, env=GENV, capture_output=True, text=True, check=True)


def issue(check, line, msg="m"):
    return {"check": f"Elixir.PhoenixGuardrails.Credo.{check}", "line_no": line, "message": msg}


class Parse(unittest.TestCase):
    def test_json_after_noise_with_braces(self):
        out = 'warning {oops} text\n{"issues":[{"line_no":3,"check":"X"}],"n":1}\ntrailing {'
        self.assertEqual(mod.parse_issues(out), [{"line_no": 3, "check": "X"}])

    def test_skips_a_brace_that_is_not_the_report(self):
        out = '{"note": 1}\n{\n  "issues": []\n}'
        self.assertEqual(mod.parse_issues(out), [])

    def test_no_report_is_none(self):
        self.assertIsNone(mod.parse_issues("** (Mix) crashed {"))


class Render(unittest.TestCase):
    def test_blocking_issue_is_never_cut_from_the_text(self):
        mine = [issue("Other", n) for n in range(1, 30)] + [issue("NoSystemClock", 99, "clock")]
        text, blocking = mod.render(mine, "lib/a.ex")
        self.assertTrue(blocking)
        self.assertIn("[NoSystemClock]", text.splitlines()[0])
        self.assertIn("(+", text.splitlines()[-1])

    def test_advisory_only(self):
        text, blocking = mod.render([issue("Other", 1)], "lib/a.ex")
        self.assertFalse(blocking)
        self.assertEqual(text, "lib/a.ex:1: [Other] m")


class Lines(unittest.TestCase):
    def setUp(self):
        self.root = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.root, True)
        git(self.root, "init", "-q")
        self.path = os.path.join(self.root, "a.ex")
        with open(self.path, "w") as f:
            f.write("one\ntwo\nthree\n")
        git(self.root, "add", "-A")
        git(self.root, "commit", "-qm", "c")

    def test_write_of_a_staged_tracked_file_reports_its_lines(self):
        with open(self.path, "w") as f:
            f.write("one\nTWO\nthree\n")
        git(self.root, "add", "a.ex")  # staged: the index now equals the file
        got = mod.changed_lines({"tool_name": "Write", "tool_input": {}}, self.path, self.root)
        self.assertEqual(got, {2})

    def test_write_in_a_repo_without_commits_means_all_lines(self):
        fresh = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, fresh, True)
        git(fresh, "init", "-q")
        p = os.path.join(fresh, "b.ex")
        with open(p, "w") as f:
            f.write("x\n")
        git(fresh, "add", "-A")
        self.assertIsNone(mod.changed_lines({"tool_name": "Write", "tool_input": {}}, p, fresh))


class Timeout(unittest.TestCase):
    def test_timeout_kills_the_whole_process_group(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        marker = os.path.join(d, "child.pid")
        bindir = os.path.join(d, "bin")
        os.makedirs(bindir)
        fake = os.path.join(bindir, "mix")
        with open(fake, "w") as f:  # a "mix" that leaves a long-lived grandchild
            f.write(f'#!/bin/sh\nsleep 60 &\necho $! > "{marker}"\nwait\n')
        os.chmod(fake, 0o755)
        old = os.environ["PATH"]
        os.environ["PATH"] = bindir + ":" + "/usr/bin:/bin"
        try:
            t0 = time.monotonic()
            with self.assertRaises(subprocess.TimeoutExpired):
                mod.run_credo(d, "lib/a.ex", 1)
            elapsed = time.monotonic() - t0
        finally:
            os.environ["PATH"] = old
        pid = int(open(marker).read())
        alive = True
        for _ in range(20):  # SIGKILL is delivered at once; allow the reparented child to be reaped
            try:
                os.kill(pid, 0)
            except ProcessLookupError:
                alive = False
                break
            time.sleep(0.1)
        if alive:
            os.kill(pid, 9)
        # A plain proc.kill() leaves the grandchild holding the pipes: run_credo then
        # blocks until it exits (60 s here) and the grandchild is still alive on return.
        self.assertLess(elapsed, 5, "run_credo did not return right after the timeout")
        self.assertFalse(alive, "grandchild survived the timeout")


class Crash(unittest.TestCase):
    def test_a_non_json_run_is_logged(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        bindir = os.path.join(d, "bin")
        os.makedirs(bindir)
        fake = os.path.join(bindir, "mix")
        with open(fake, "w") as f:
            f.write('#!/bin/sh\necho "** (Mix) boom" >&2\nexit 1\n')
        os.chmod(fake, 0o755)
        log = os.path.join(d, "hook.log")
        os.environ["CREDO_HOOK_LOG"] = log
        old = os.environ["PATH"]
        os.environ["PATH"] = bindir + ":/usr/bin:/bin"
        try:
            self.assertEqual(mod.run_credo(d, "lib/a.ex", 20), [])
        finally:
            os.environ["PATH"] = old
            del os.environ["CREDO_HOOK_LOG"]
        entry = json.loads(open(log).read().splitlines()[0])
        self.assertEqual(entry["error"], "no credo json")
        self.assertIn("boom", entry["stderr"])


unittest.main(argv=["credo-changed-unit"], verbosity=1)
PY

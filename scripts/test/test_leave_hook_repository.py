"""Every shell test and every Elixir suite drops the variables of a git hook before anything else: a shell test sources
scripts/test/leave_hook_repository.sh, an Elixir suite unsets them in its test_helper.exs. Else the tests, started from a
hook, make their temporary repositories in the repository of the hook. Python tests do it in conftest.py, Go tests in
TestMain (guard: core/go/guards).
"""

import os
import re
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
SHARED = "scripts/test/leave_hook_repository.sh"
SOURCED = re.compile(r'\. "\$\(dirname "\$0"\)/((?:\.\./)*[\w./]*leave_hook_repository\.sh)"')


def shell_tests():
    files = []
    for lang in ("sh", "bash"):
        r = subprocess.run(["sh", "scripts/lint-files", lang], cwd=ROOT, capture_output=True, text=True, check=True)
        files += [f for f in r.stdout.splitlines() if re.search(r"[-_]test\.sh$", f)]
    return sorted(files)


def leaves_hook(rel, text):
    """The first command after `set` sources the shared file, by a path that leads to it."""
    commands = [line for line in text.splitlines() if line.strip() and not line.startswith(("#", "set "))]
    m = SOURCED.fullmatch(commands[0]) if commands else None
    return m is not None and os.path.normpath(os.path.join(os.path.dirname(rel), m[1])) == SHARED


def test_every_shell_test_leaves_the_hook_repository():
    files = shell_tests()
    assert len(files) > 10
    missing = [f for f in files if not leaves_hook(f, (ROOT / f).read_text(encoding="utf-8"))]
    assert missing == [], f"source {SHARED} as the first command after `set`: {missing}"


@pytest.mark.parametrize(
    "rel,text,ok",
    [
        ("scripts/test/a-test.sh", '#!/bin/sh\nset -u\n. "$(dirname "$0")/leave_hook_repository.sh"\ngit init\n', True),
        ("scripts/test/a-test.sh", '#!/bin/sh\ngit init\n. "$(dirname "$0")/leave_hook_repository.sh"\n', False),
        ("scripts/test/a-test.sh", '#!/bin/sh\n# . "$(dirname "$0")/leave_hook_repository.sh"\ngit init\n', False),
        ("stacks/s/a_test.sh", '. "$(dirname "$0")/../../scripts/test/leave_hook_repository.sh"\n', True),
        ("stacks/s/a_test.sh", '. "$(dirname "$0")/leave_hook_repository.sh"\n', False),
        ("scripts/test/a-test.sh", "#!/bin/sh\n", False),
    ],
)
def test_the_line_is_read_where_it_stands(rel, text, ok):
    assert leaves_hook(rel, text) is ok


def elixir_leaves_hook(text):
    """The variables git names are unset before ExUnit starts."""
    before, start, _ = text.partition("\nExUnit.start(")
    code = "\n".join(line for line in before.splitlines() if not line.lstrip().startswith("#"))
    return bool(start) and re.search(r'"--local-env-vars".*System\.delete_env\(', code, re.DOTALL) is not None


def test_every_elixir_suite_leaves_the_hook_repository():
    r = subprocess.run(["git", "ls-files", "stacks"], cwd=ROOT, capture_output=True, text=True, check=True)
    helpers = [f for f in r.stdout.splitlines() if re.search(r"(^|/)test_helper\.exs$", f)]
    helpers = [f for f in helpers if not re.search(r"/(fixtures|testdata)/", f)]
    assert helpers
    missing = [f for f in helpers if not elixir_leaves_hook((ROOT / f).read_text(encoding="utf-8"))]
    assert missing == [], f"unset the variables of `git rev-parse --local-env-vars` before ExUnit.start(): {missing}"


@pytest.mark.parametrize(
    "text,ok",
    [
        ('vars = f("--local-env-vars")\nSystem.delete_env(vars)\nExUnit.start()\n', True),
        ('ExUnit.start()\nvars = f("--local-env-vars")\nSystem.delete_env(vars)\n', False),
        ('# f("--local-env-vars") System.delete_env(\nExUnit.start()\n', False),
        ("\nExUnit.start()\n", False),
    ],
)
def test_the_helper_is_read_before_its_start(text, ok):
    assert elixir_leaves_hook(text) is ok


@pytest.mark.parametrize("shell", ["sh", "bash"])
def test_the_shared_file_drops_the_repository_and_keeps_settings(shell):
    env = os.environ | {"GIT_DIR": "/nowhere", "GIT_INDEX_FILE": "/nowhere/index", "GIT_CONFIG_PARAMETERS": "'a.b=c'"}
    script = f'set -eu; . {SHARED}; echo "${{GIT_DIR-unset}} ${{GIT_INDEX_FILE-unset}} $GIT_CONFIG_PARAMETERS"'
    r = subprocess.run([shell, "-c", script], cwd=ROOT, env=env, capture_output=True, text=True)
    assert (r.returncode, r.stdout, r.stderr) == (0, "unset unset 'a.b=c'\n", "")

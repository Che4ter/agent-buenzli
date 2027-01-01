"""scripts/git_env.py: a script of the maintainers that a git hook starts works on the repository it names."""

import os
import shutil
import subprocess
import sys
from pathlib import Path

import git_env
import pytest
from gate_copy import gate_copy

ROOT = Path(__file__).resolve().parents[2]
IDENTITY = ("-c", "user.name=t", "-c", "user.email=t@example.invalid")


def git(folder, *args):
    return subprocess.run(
        ["git", *IDENTITY, "-C", str(folder), *args], capture_output=True, text=True, check=True
    ).stdout


def script(path, text):
    path.write_text(text, encoding="utf-8")
    path.chmod(0o755)


@pytest.fixture
def hook(tmp_path):
    """A user's repository with one commit: the environment of a git hook in it, and its state as a function."""
    user = tmp_path / "user"
    user.mkdir()
    git(user, "init", "-q", "-b", "main")
    git(user, "commit", "-q", "--allow-empty", "-m", "own")
    env = {**os.environ, "GIT_DIR": str(user / ".git"), "GIT_INDEX_FILE": str(user / ".git" / "index")}
    return env, lambda: git(user, "for-each-ref") + git(user, "count-objects", "-v")


# the two ways a caller hands git a setting through the environment: `git -c` and GIT_CONFIG_COUNT
SETTINGS = {
    "GIT_CONFIG_PARAMETERS": "'buenzli.parameters=kept'",
    "GIT_CONFIG_COUNT": "1",
    "GIT_CONFIG_KEY_0": "buenzli.count",
    "GIT_CONFIG_VALUE_0": "kept",
}
READ_SETTINGS = "git config buenzli.parameters && git config buenzli.count"


def test_the_variables_of_a_hook_go_and_the_settings_stay(monkeypatch):
    names = subprocess.run(
        ["git", "rev-parse", "--local-env-vars"], capture_output=True, text=True, check=True
    ).stdout.split()
    for name in names:
        monkeypatch.setenv(name, "x")
    git_env.leave_hook_repository()
    assert [name for name in names if name in os.environ] == ["GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"]


def test_a_test_run_in_a_hook_commits_in_its_own_repository(tmp_path, hook):
    env, state = hook
    before = state()
    suite = tmp_path / "suite"
    suite.mkdir()
    shutil.copy(ROOT / "conftest.py", suite)
    (suite / "test_commit.py").write_text(
        "import subprocess\n\n\n"
        "def test_commit(tmp_path):\n"
        "    for args in (['init', '-q'], ['commit', '-q', '--allow-empty', '-m', 'test']):\n"
        f"        subprocess.run(['git', *{IDENTITY!r}, *args], cwd=tmp_path, check=True)\n"
        "    assert (tmp_path / '.git').is_dir()\n"
    )
    r = subprocess.run(
        [sys.executable, "-m", "pytest", "-q", "-p", "no:cacheprovider", f"--basetemp={tmp_path / 'base'}", str(suite)],
        cwd=suite,
        env={**env, "PYTHONPATH": str(ROOT / "scripts")},
        capture_output=True,
        text=True,
    )
    assert state() == before
    assert r.returncode == 0, r.stdout + r.stderr


COMMIT = f"git init -q && git {' '.join(IDENTITY)} commit -q --allow-empty -m suite"


def test_the_gate_in_a_hook_leaves_the_repository_alone(tmp_path, hook):
    env, state = hook
    before = state()
    root = tmp_path / "root"
    gate_copy(root, ["one: commit|mkdir own && cd own && " + COMMIT])
    r = subprocess.run([str(root / "scripts/check")], env=env, capture_output=True, text=True)
    assert state() == before
    assert r.returncode == 0, r.stdout + r.stderr
    assert (root / "own" / ".git").is_dir()


def test_gate_keeps_git_config(tmp_path, hook):
    env, _ = hook
    root = tmp_path / "root"
    gate_copy(root, [f"one: settings|({READ_SETTINGS}) >seen"])
    r = subprocess.run([str(root / "scripts/check")], env={**env, **SETTINGS}, capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr
    assert (root / "seen").read_text() == "kept\nkept\n"


def stage_copy(tmp_path, stage, env):
    """scripts/export-public-tests run in a copy whose export-stage is the shell text STAGE: (result, its stages)."""
    root, temp = tmp_path / "root", tmp_path / "temp"
    for folder in (root / "scripts", root / ".venv/bin", temp):
        folder.mkdir(parents=True)
    shutil.copy(ROOT / "scripts/export-public-tests", root / "scripts")
    script(root / "scripts/export-stage", f"#!/bin/sh\n{stage}\n")
    script(root / ".venv/bin/python", "#!/bin/sh\n")
    # exit 1: the stage holds none of the tests the script runs after its commit
    r = subprocess.run(
        [str(root / "scripts/export-public-tests")],
        env={**env, "TMPDIR": str(temp), "BUENZLI_KEEP_STAGE": "1"},
        capture_output=True,
        text=True,
    )
    return r, list(temp.glob("*/pub"))


STAGE_SKIP = pytest.mark.skipif(
    not (ROOT / "scripts/export-public-tests").exists(), reason="maintainers' script, not exported"
)


@STAGE_SKIP
def test_the_stage_in_a_hook_leaves_the_repository_alone(tmp_path, hook):
    env, state = hook
    before = state()
    r, stages = stage_copy(tmp_path, 'mkdir "$1" && echo staged >"$1/a.md"', env)
    assert state() == before
    assert len(stages) == 1, r.stdout + r.stderr
    assert git(stages[0], "log", "--format=%s") == "stage\n"


@STAGE_SKIP
def test_stage_keeps_git_config(tmp_path, hook):
    env, _ = hook
    r, stages = stage_copy(tmp_path, f'mkdir "$1" && ({READ_SETTINGS}) >"$1/seen"', {**env, **SETTINGS})
    assert len(stages) == 1, r.stdout + r.stderr
    assert (stages[0] / "seen").read_text() == "kept\nkept\n"


@STAGE_SKIP
def test_every_failing_part_of_the_public_tests_counts(tmp_path, hook):
    """The stage is empty, so every part fails but pytest, whose Python here is a stub."""
    env, _ = hook
    r, _ = stage_copy(tmp_path, 'mkdir "$1" && echo staged >"$1/a.md"', env)
    lines = r.stdout.splitlines()
    failed = [line for line in lines if line.startswith("FAIL ")]
    passed = [line for line in lines if line.startswith("ok   ")]
    assert r.returncode == 1
    assert [line.split(" (")[0] for line in passed] == ["ok   python -m pytest -q -p no:cacheprovider"]
    assert f"export-public-tests: {len(failed) + 1} run, {len(failed)} failed" in lines
    assert failed[-1] == "FAIL go test ./..."

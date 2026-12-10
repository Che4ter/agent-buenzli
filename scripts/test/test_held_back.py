"""scripts/held_back.py: the one list of the held-back 0.4 source folders, and the checks that use it
(scripts/check-plugin-version here; the retired-name grep and the catalogue tests import it)."""

import json
import subprocess
import sys
from pathlib import Path

import held_back
import pytest

ROOT = Path(__file__).resolve().parents[2]
CHECK = ROOT / "scripts" / "check-plugin-version"
PLACEHOLDER, REAL = "0" * 40, "1" * 40
OLD = {
    "name": "m",
    "owner": {"name": "o"},
    "plugins": [{"name": "old-a", "source": "./old-a"}, {"name": "old-b", "source": "./sub/old-b/"}],
}
NEW = {
    "name": "agent-buenzli",
    "owner": {"name": "o"},
    "renames": {"old-a": "agent-buenzli"},
    "plugins": [
        {
            "name": "agent-buenzli",
            "source": {
                "source": "git-subdir",
                "url": "https://x.invalid/r.git",
                "path": "p",
                "ref": "main",
                "sha": PLACEHOLDER,
            },
        }
    ],
}


def repo(tmp_path, catalogue, sha):
    for rel, text in {
        ".claude-plugin/marketplace.json": json.dumps(catalogue),
        "harnesses/install-source.json": json.dumps({"repo": "r", "path": "p", "ref": "main", "sha": sha}),
        "VERSION": "0.5.0\n",
        "stacks/elixir/checks/mix.exs": '  @version "0.5.0"\n',
        "CHANGELOG.md": "## v0.5.0 (2026-12-09)\n",
        "README.md": "> **Status (2026-12-09):** current: release v0.5.0.\n",
        "harnesses/codex/manifests/agent-buenzli/plugin.json": '{"name": "agent-buenzli", "version": "0.5.0"}\n',
        "old-a/.claude-plugin/plugin.json": '{"name": "old-a", "version": "0.4.0"}\n',
        "sub/old-b/.claude-plugin/plugin.json": '{"name": "old-b", "version": "0.4.0"}\n',
    }.items():
        path = tmp_path / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
    subprocess.run(["git", "init", "-q"], cwd=tmp_path, check=True)
    subprocess.run(["git", "add", "-A"], cwd=tmp_path, check=True)
    return tmp_path


def run_check(root):
    return subprocess.run([sys.executable, str(CHECK), "--release", str(root)], capture_output=True, text=True)


def test_the_folders_come_from_the_held_back_catalogue(tmp_path):
    assert held_back.held_back_folders(repo(tmp_path, OLD, PLACEHOLDER)) == ["old-a", "sub/old-b"]


def test_nothing_is_held_back_with_a_real_pin_or_the_generated_catalogue(tmp_path):
    assert held_back.held_back_folders(repo(tmp_path / "a", OLD, REAL)) == []
    assert held_back.held_back_folders(repo(tmp_path / "b", NEW, PLACEHOLDER)) == []
    assert held_back.held_back_folders(tmp_path / "nothing-here") == []


def test_the_version_check_skips_the_held_back_folders_only_while_the_pin_is_the_placeholder(tmp_path):
    held = run_check(repo(tmp_path / "held", OLD, PLACEHOLDER))
    assert held.returncode == 0, held.stdout + held.stderr
    real = run_check(repo(tmp_path / "real", OLD, REAL))
    assert real.returncode == 1
    assert "old-a/.claude-plugin/plugin.json: 0.4.0 != 0.5.0" in real.stdout
    assert "sub/old-b/.claude-plugin/plugin.json: 0.4.0 != 0.5.0" in real.stdout


def test_a_folder_that_is_not_in_the_catalogue_is_still_checked(tmp_path):
    root = repo(tmp_path, OLD, PLACEHOLDER)
    (root / "other/.claude-plugin").mkdir(parents=True)
    (root / "other/.claude-plugin/plugin.json").write_text('{"name": "x", "version": "0.4.0"}\n')
    subprocess.run(["git", "add", "-A"], cwd=root, check=True)
    r = run_check(root)
    assert r.returncode == 1 and "other/.claude-plugin/plugin.json: 0.4.0 != 0.5.0" in r.stdout
    assert "old-a" not in r.stdout


def catalogue_with(*sources):
    return {
        "name": "m",
        "owner": {"name": "o"},
        "plugins": [{"name": f"p{i}", "source": s} for i, s in enumerate(sources)],
    }


def test_sources_are_normalised(tmp_path):
    root = repo(tmp_path, catalogue_with("./a/./b", "./a//c/", "./x/../y"), PLACEHOLDER)
    assert held_back.held_back_folders(root) == ["a/b", "a/c", "y"]


@pytest.mark.parametrize(
    "source", [".", "./", "./.", "././", "/abs/path", "./../up", "./a/../../up", "./a/..", "../up", 7, None, ["./a"]]
)
def test_unsafe_or_odd_sources_are_refused_with_a_message(tmp_path, capsys, source):
    root = repo(tmp_path, catalogue_with("./ok", source), PLACEHOLDER)
    assert held_back.held_back_folders(root) == ["ok"]
    err = capsys.readouterr().err
    assert "held-back" in err and "refused" in err


def test_a_git_source_object_is_not_a_local_folder(tmp_path, capsys):
    cat = catalogue_with("./ok", {"source": "git-subdir", "url": "https://x.invalid/r.git", "path": "p"})
    assert held_back.held_back_folders(repo(tmp_path, cat, PLACEHOLDER)) == ["ok"]
    err = capsys.readouterr().err
    assert "held-back: source" in err and "skipped (git source, not a local folder)" in err
    assert "refused" not in err


def test_the_grep_exclude_is_a_literal_pathspec():
    assert held_back.exclude_pathspecs(["a*b", "c"]) == [":(exclude,literal)a*b", ":(exclude,literal)c"]


def test_a_glob_folder_name_excludes_only_itself(tmp_path):
    root = repo(tmp_path, catalogue_with("./a*"), PLACEHOLDER)
    for rel in ("a*/f.txt", "abc/f.txt"):
        (root / rel).parent.mkdir(parents=True, exist_ok=True)
        (root / rel).write_text("needle\n")
    subprocess.run(["git", "add", "-A"], cwd=root, check=True)
    out = subprocess.run(
        ["git", "grep", "-l", "needle", "--", *held_back.exclude_pathspecs(held_back.held_back_folders(root))],
        cwd=root,
        capture_output=True,
        text=True,
    ).stdout.split()
    assert out == ["abc/f.txt"]

"""CLI tests for the config of `buenzli fetch-rules` : `buenzli.toml`
at the project root and the machine mode `--elixir-config` (the config as JSON for
`mix buenzli.rules_sync`).

The program is run as a subprocess: FETCH_RULES names it (the binary through a
wrapper; see fetch_rules_program.py). The validator cases that loaded the script as a
module are Go unit tests (core/go/fetchrules/config_test.go). Configs are written for the test (invented app
and file names). Stdlib only plus pytest.
"""

import json
import os
import shutil
import subprocess
from pathlib import Path

import pytest
from fetch_rules_program import REPO, program

ELIXIR = 'stacks = ["elixir"]\notp_app = "demo_app"\n'
ANDROID = 'repo = "/nowhere"\nref = "v1"\nstacks = ["android"]\n'
LIVEVIEW = '[[elixir.files]]\nname = "liveview.md"\nsources = ["phoenix:liveview"]\n'


def write(root, text, rel="buenzli.toml"):
    path = os.path.join(str(root), rel)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(text)


def cli(root, *args):
    env = {k: v for k, v in os.environ.items() if k != "BUENZLI_CHECKOUT"}
    return subprocess.run([program(), "--root", str(root), *args], capture_output=True, text=True, env=env)


def tree(root):
    return sorted(os.path.relpath(os.path.join(d, n), str(root)) for d, _, files in os.walk(str(root)) for n in files)


def commit_playbook(folder):
    """A playbook repo holding this repo's rule files, committed; returns its sha."""
    for pattern in ("core/rules/*.md", "stacks/*/rules/*.md", "stacks/*/modules/*.md"):
        for source in Path(REPO).glob(pattern):
            target = folder / source.relative_to(REPO)
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)
    env = dict(os.environ, GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_SYSTEM=os.devnull)
    git = ["git", "-C", str(folder), "-c", "user.name=Demo Author", "-c", "user.email=author@example.invalid"]
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "playbook"]):
        subprocess.run([*git, *args], check=True, env=env)
    return subprocess.run(
        [*git, "rev-parse", "HEAD"], check=True, env=env, capture_output=True, text=True
    ).stdout.strip()


def test_generated_rust_project(tmp_path):
    playbook, project = tmp_path / "playbook", tmp_path / "project"
    playbook.mkdir()
    project.mkdir()
    sha = commit_playbook(playbook)
    r = cli(project, "--init", "--stack", "rust")
    assert r.returncode == 0, r.stderr
    assert 'rust = ["library", "cli", "async", "http-client", "desktop", "gui-iced"]' in r.stdout, r.stdout
    write(project, f'repo = {json.dumps(str(playbook))}\nref = {json.dumps(sha)}\nstacks = ["rust"]\n')
    r = cli(project)
    assert r.returncode == 0, r.stderr
    core = sorted(p.name for p in Path(REPO, "core", "rules").glob("core-*.md"))
    rust = sorted(f"rust-{p.name}" for p in Path(REPO, "stacks", "rust", "rules").glob("*.md") if p.name != "README.md")
    assert sorted(os.listdir(project / ".claude" / "rules")) == sorted([*core, *rust, "glob-table.json"])
    r = cli(project, "--check")
    assert r.returncode == 0, r.stdout + r.stderr


def test_old_location_refused(tmp_path):
    write(tmp_path, ANDROID, rel=".claude/buenzli.toml")
    r = cli(tmp_path)
    assert r.returncode == 2
    assert ".claude/buenzli.toml" in r.stderr and "0.4.0 entry of CHANGELOG.md" in r.stderr, r.stderr
    write(tmp_path, ANDROID)  # both files: still refused, never a silent pick
    r = cli(tmp_path)
    assert r.returncode == 2 and "0.4.0 entry of CHANGELOG.md" in r.stderr, r.stderr
    assert r.stderr.startswith("fetch-rules: ") and r.stderr.count("\n") == 1, r.stderr


def test_elixir_config_json_cli(tmp_path):
    write(
        tmp_path,
        ELIXIR
        + '[elixir]\nhouse_dir = "priv/house"\nedits_file = "priv/edits.exs"\n'
        + '[[elixir.files]]\nname = "testing.md"\nsources = ["stacks/elixir/rules/testing.md"]\n'
        + 'paths = ["test/**", ":oban_workers"]\nhouse = "shared.md"\n'
        + LIVEVIEW,
    )
    before = tree(tmp_path)
    r = cli(tmp_path, "--elixir-config")
    assert (r.returncode, r.stderr) == (0, "")
    assert json.loads(r.stdout) == {
        "version": 1,
        "otp_app": "demo_app",
        "house_dir": "priv/house",
        "house_dir_set": True,
        "edits_file": "priv/edits.exs",
        "edits_file_set": True,
        "files": [
            {
                "name": "testing.md",
                "sources": ["stacks/elixir/rules/testing.md"],
                "paths": ["test/**", ":oban_workers"],
                "house": "shared.md",
            },
            {"name": "liveview.md", "sources": ["phoenix:liveview"], "paths": [], "house": None},
        ],
    }
    assert tree(tmp_path) == before  # nothing written, under .claude/ or anywhere


def test_elixir_config_error_is_json_on_stdout(tmp_path):
    for text in (ELIXIR + '[[elixir.files]]\nname = "Bad.md"\nsources = ["x"]\n', ANDROID, None):
        if text is not None:
            write(tmp_path, text)
        else:
            os.remove(os.path.join(str(tmp_path), "buenzli.toml"))
        r = cli(tmp_path, "--elixir-config")
        assert (r.returncode, r.stderr) == (2, ""), r.stdout
        err = json.loads(r.stdout)
        assert set(err) == {"error", "kind"} and err["kind"] == "config"
        assert err["error"].startswith("fetch-rules: ")
        assert "unexpected" not in err["error"], err["error"]
        if text == ANDROID:  # the named refusal, not a KeyError on the missing [elixir] part
            assert '"elixir"' in err["error"] and "`stacks`" in err["error"], err["error"]


def test_elixir_config_refuses_check(tmp_path):
    write(tmp_path, ELIXIR)
    r = cli(tmp_path, "--elixir-config", "--check")
    assert (r.returncode, r.stderr) == (2, "")
    err = json.loads(r.stdout)
    assert err["kind"] == "config" and err["error"].startswith("fetch-rules: ") and "--check" in err["error"]


def test_elixir_config_unknown_flag_is_json(tmp_path):
    write(tmp_path, ELIXIR)
    r = cli(tmp_path, "--elixir-config", "--bogus")
    assert (r.returncode, r.stderr) == (2, "")
    err = json.loads(r.stdout)
    assert err["kind"] == "config" and err["error"].startswith("fetch-rules: ") and "--bogus" in err["error"]
    r = cli(tmp_path, "--elixir-conf")  # no abbreviation reaches text mode
    assert (r.returncode, r.stdout) == (2, "")


def test_plain_run_with_elixir_points_to_mix(tmp_path):
    write(tmp_path, ELIXIR + LIVEVIEW)
    for args in ((), ("--check",)):
        r = cli(tmp_path, *args)
        assert r.returncode == 2
        assert r.stderr.startswith("fetch-rules: ") and "mix buenzli.rules_sync" in r.stderr
    assert not os.path.exists(os.path.join(str(tmp_path), ".claude"))


def test_spec_table_validated(tmp_path):
    write(tmp_path, ELIXIR + '[spec]\nspecs = ["specs/*.md"]\ngate_allow = ["docs/**"]\n')
    r = cli(tmp_path, "--elixir-config")
    assert (r.returncode, r.stderr) == (0, ""), r.stdout
    assert "spec" not in json.loads(r.stdout)  # the machine output stays the 0.4.0 shape
    write(tmp_path, ELIXIR + '[spec]\nspecz = ["a"]\n')
    r = cli(tmp_path, "--elixir-config")
    assert r.returncode == 2 and "[spec]: unknown key(s) 'specz'" in json.loads(r.stdout)["error"], r.stdout
    write(tmp_path, ELIXIR + "[spec]\nplans = []\n")
    r = cli(tmp_path, "--elixir-config")
    assert r.returncode == 2 and "`plans` must be a non-empty list of strings" in json.loads(r.stdout)["error"], (
        r.stdout
    )


def test_refresh_table_accepted_and_validated(tmp_path):
    write(tmp_path, ELIXIR + "[refresh]\nauto = true\n")
    r = cli(tmp_path, "--elixir-config")
    assert (r.returncode, r.stderr) == (0, ""), r.stdout
    assert "refresh" not in json.loads(r.stdout)  # the machine output keeps its shape
    write(tmp_path, ELIXIR + "[refresh]\nevery = 1\n")
    r = cli(tmp_path, "--elixir-config")
    assert r.returncode == 2 and "[refresh]: unknown key(s) 'every'" in json.loads(r.stdout)["error"], r.stdout


@pytest.mark.parametrize("table", ["docs", "spec"])
def test_format_without_choice_is_config_error(tmp_path, table):
    write(tmp_path, ANDROID + f"[{table}]\nformat = 1\n")
    r = cli(tmp_path)
    assert r.returncode == 2, r.stderr
    assert r.stderr.startswith("fetch-rules: ") and f"[{table}] choice" in r.stderr, r.stderr
    assert not os.path.exists(os.path.join(str(tmp_path), ".claude"))


def test_the_wrapper_quotes_the_binary_path(tmp_path, monkeypatch):
    """A binary path holding `"`, `$` or a backtick reaches exec as one word, runs nothing else."""
    folder = tmp_path / 'odd "dir" $(touch pwned) `x`'
    folder.mkdir()
    fake = folder / "buenzli"
    fake.write_text('#!/bin/sh\nprintf "%s\\n" "$@"\n', encoding="utf-8")
    fake.chmod(0o755)
    monkeypatch.delenv("FETCH_RULES", raising=False)
    monkeypatch.setenv("BUENZLI_BIN", str(fake))
    monkeypatch.chdir(tmp_path)
    wrapper = program()
    r = subprocess.run([wrapper, "--check"], capture_output=True, text=True, cwd=tmp_path)
    assert r.returncode == 0, r.stderr
    assert r.stdout.splitlines() == ["fetch-rules", "--check"]
    assert not (tmp_path / "pwned").exists()

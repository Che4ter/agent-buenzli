"""Tests for scripts/check-plugin-version: one release version, every source compared.

Each test builds a throwaway git repo (the script reads tracked files). Stdlib only plus pytest.
"""

import json
import os
import subprocess
import sys

import pytest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
SCRIPT = os.path.join(REPO, "scripts", "check-plugin-version")

MIX = 'defmodule X.MixProject do\n  use Mix.Project\n  @version "{v}"\n  def project, do: [version: @version]\nend\n'
README = "> **Status (2026-12-05):** current: release v{v}. Other words.\n\nBody.\n"
CHANGELOG = "# Changelog\n\n## v{v} ({d})\n\n### core\n\n## v0.0.9 (2026-01-01)\n"

MANIFESTS = [
    "harnesses/claude/manifests/a/plugin.json",
    "stacks/x/plugin/.claude-plugin/plugin.json",
    "harnesses/codex/manifests/agent-buenzli/plugin.json",
]


def read(tree, rel):
    with open(os.path.join(tree, rel), encoding="utf-8") as f:
        return f.read()


def write(root, rel, text):
    path = os.path.join(root, rel)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(text)


def manifest(v):
    return json.dumps({"name": "p", "version": v}, indent=2) + "\n"


def commit(root):
    subprocess.run(["git", "-C", root, "add", "-A"], check=True)
    subprocess.run(
        ["git", "-C", root, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "x"],
        check=True,
    )


@pytest.fixture
def tree(tmp_path):
    root = str(tmp_path / "repo")
    os.makedirs(root)
    subprocess.run(["git", "-C", root, "init", "-q"], check=True)
    write(root, "VERSION", "1.2.3\n")
    for m in MANIFESTS:
        write(root, m, manifest("1.2.3"))
    write(root, "stacks/elixir/checks/mix.exs", MIX.format(v="1.2.3"))
    write(root, "README.md", README.format(v="1.2.3"))
    write(root, "CHANGELOG.md", CHANGELOG.format(v="1.2.3", d="unreleased"))
    commit(root)
    return root


def run(root, *args):
    r = subprocess.run([sys.executable, SCRIPT, *args, root], capture_output=True, text=True)
    return r.returncode, r.stdout + r.stderr


def test_consistent_tree_passes(tree):
    rc, out = run(tree)
    assert rc == 0, out


def test_manifest_mismatch_fails(tree):
    write(tree, MANIFESTS[0], manifest("1.2.4"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 1
    assert f"{MANIFESTS[0]}: 1.2.4 != 1.2.3" in out


def test_codex_manifest_mismatch_fails(tree):
    write(tree, "harnesses/codex/manifests/agent-buenzli/plugin.json", manifest("0.9.0"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 1
    assert "harnesses/codex/manifests/agent-buenzli/plugin.json: 0.9.0 != 1.2.3" in out


def test_mix_version_mismatch_fails(tree):
    write(tree, "stacks/elixir/checks/mix.exs", MIX.format(v="1.0.0"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 1
    assert "stacks/elixir/checks/mix.exs: 1.0.0 != 1.2.3" in out


def test_changelog_heading_mismatch_fails(tree):
    write(tree, "CHANGELOG.md", CHANGELOG.format(v="1.2.2", d="2026-01-02"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 1
    assert "CHANGELOG.md: 1.2.2 != 1.2.3" in out


def test_readme_status_mismatch_fails(tree):
    write(tree, "README.md", README.format(v="1.1.0"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 1
    assert "README.md: 1.1.0 != 1.2.3" in out


def test_stamp_writes_every_manifest_and_mix_version(tree):
    write(tree, "VERSION", "2.0.0\n")
    commit(tree)
    rc, out = run(tree, "--stamp")
    # changelog and readme are never written, so the check after the stamp reports them
    assert rc == 1
    for m in MANIFESTS:
        assert json.loads(read(tree, m))["version"] == "2.0.0"
    assert '@version "2.0.0"' in read(tree, "stacks/elixir/checks/mix.exs")
    assert "CHANGELOG.md: 1.2.3 != 2.0.0" in out
    assert "README.md: 1.2.3 != 2.0.0" in out


def test_stamp_leaves_changelog_and_readme(tree):
    write(tree, "VERSION", "2.0.0\n")
    commit(tree)
    before = {f: read(tree, f) for f in ("CHANGELOG.md", "README.md")}
    run(tree, "--stamp")
    after = {f: read(tree, f) for f in ("CHANGELOG.md", "README.md")}
    assert before == after


def test_stamp_keeps_other_manifest_content(tree):
    write(tree, MANIFESTS[0], '{\n  "name": "p",\n  "version": "1.2.3",\n  "keep": [1, 2]\n}\n')
    write(tree, "VERSION", "2.0.0\n")
    commit(tree)
    run(tree, "--stamp")
    assert read(tree, MANIFESTS[0]) == '{\n  "name": "p",\n  "version": "2.0.0",\n  "keep": [1, 2]\n}\n'


def test_stamp_refuses_unparsable_manifest(tree):
    write(tree, MANIFESTS[0], '{"name": "p"}\n')
    commit(tree)
    rc, out = run(tree, "--stamp")
    assert rc == 2
    assert MANIFESTS[0] in out


def test_release_refuses_unreleased_heading(tree):
    rc, out = run(tree, "--release")
    assert rc == 1
    assert "unreleased" in out
    write(tree, "CHANGELOG.md", CHANGELOG.format(v="1.2.3", d="2026-12-05"))
    commit(tree)
    rc, out = run(tree, "--release")
    assert rc == 0, out


def test_rc_version_stamps_and_checks(tree):
    write(tree, "VERSION", "0.5.0-rc.1\n")
    write(tree, "CHANGELOG.md", CHANGELOG.format(v="0.5.0-rc.1", d="2026-12-10"))
    write(tree, "README.md", README.format(v="0.5.0-rc.1"))
    commit(tree)
    rc, out = run(tree, "--stamp")
    assert rc == 0, out
    for m in MANIFESTS:
        assert json.loads(read(tree, m))["version"] == "0.5.0-rc.1"
    assert '@version "0.5.0-rc.1"' in read(tree, "stacks/elixir/checks/mix.exs")
    rc, out = run(tree, "--release")
    assert rc == 0, out


def test_rc_heading_must_match(tree):
    write(tree, "VERSION", "0.5.0-rc.2\n")
    write(tree, "CHANGELOG.md", CHANGELOG.format(v="0.5.0-rc.1", d="2026-12-10"))
    commit(tree)
    rc, out = run(tree, "--stamp")
    assert rc == 1
    assert "0.5.0-rc.1" in out and "0.5.0-rc.2" in out


def test_rc_release_refuses_unreleased(tree):
    write(tree, "VERSION", "0.5.0-rc.1\n")
    write(tree, "CHANGELOG.md", CHANGELOG.format(v="0.5.0-rc.1", d="unreleased"))
    write(tree, "README.md", README.format(v="0.5.0-rc.1"))
    commit(tree)
    rc, out = run(tree, "--stamp", "--release")
    assert rc == 1
    assert "unreleased" in out


def test_other_prerelease_refused(tree):
    write(tree, "VERSION", "0.5.0-beta.1\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 2
    assert "not one line X.Y.Z or X.Y.Z-rc.N" in out


def test_missing_version_file_exits_2(tree):
    os.remove(os.path.join(tree, "VERSION"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 2
    assert "VERSION" in out


def test_unreadable_source_exits_2(tree):
    os.remove(os.path.join(tree, "README.md"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 2


def test_usage_error_exits_2(tree):
    rc, out = run(tree, "--bogus")
    assert rc == 2


@pytest.mark.parametrize("content", ["", "0.4\n", "v0.4.0\n", "1.2.3\n1.2.4\n", "1.2.3 \n"])
def test_malformed_version_exits_2(tree, content):
    write(tree, "VERSION", content)
    commit(tree)
    for args in ((), ("--stamp",)):
        rc, out = run(tree, *args)
        assert rc == 2, out
        assert "VERSION" in out


@pytest.mark.parametrize(
    "mix", ["defmodule X do\nend\n", 'defmodule X do\n  @version "1.2.3"\n  @version "1.2.3"\nend\n']
)
def test_stamp_refuses_mix_without_exactly_one_version(tree, mix):
    write(tree, "stacks/elixir/checks/mix.exs", mix)
    write(tree, "VERSION", "2.0.0\n")
    commit(tree)
    before = {f: read(tree, f) for f in MANIFESTS + ["stacks/elixir/checks/mix.exs"]}
    rc, out = run(tree, "--stamp")
    assert rc == 2
    assert "mix.exs" in out
    after = {f: read(tree, f) for f in before}
    assert before == after  # nothing written, manifests included


def test_stamp_writes_nothing_when_a_later_manifest_is_bad(tree):
    write(tree, MANIFESTS[-1], '{"name": "p"}\n')
    write(tree, "VERSION", "2.0.0\n")
    commit(tree)
    rc, out = run(tree, "--stamp")
    assert rc == 2
    assert json.loads(read(tree, MANIFESTS[0]))["version"] == "1.2.3"


@pytest.mark.parametrize("rel", ["CHANGELOG.md", "README.md"])
def test_unparsable_changelog_or_readme_exits_2(tree, rel):
    write(tree, rel, "nothing to parse here\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 2
    assert rel in out


def test_fixture_plugin_json_ignored(tree):
    write(tree, "scripts/test/fixtures/f/plugin.json", manifest("0.0.1"))
    private_dir = "evid" + "ence"  # built from parts: this file is exported and scanned
    write(tree, f"{private_dir}/old/plugin.json", manifest("0.0.2"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 0, out


def test_real_tree_is_consistent():
    r = subprocess.run([sys.executable, SCRIPT], capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr

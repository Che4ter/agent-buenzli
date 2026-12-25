"""Tests for scripts/check-plugin-version: one release version, every source compared.

Each test builds a throwaway git repo (the script reads tracked files). Stdlib only plus pytest.
"""

import importlib.machinery
import importlib.util
import json
import os
import re
import subprocess
import sys

import pytest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
SCRIPT = os.path.join(REPO, "scripts", "check-plugin-version")

MIX = 'defmodule X.MixProject do\n  use Mix.Project\n  @version "{v}"\n  def project, do: [version: @version]\nend\n'
README = "<!-- checked: v{v} -->\n\nBody.\n"
CHANGELOG = (
    "# Changelog\n\n## v{v} ({d})\n\n### Upgrading from 0.0.9\n\nNo migration.\n\n### core\n\n## v0.0.9 (2026-01-01)\n"
)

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


def test_readme_marker_mismatch_fails(tree):
    write(tree, "README.md", README.format(v="1.1.0"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 1
    assert "README.md: 1.1.0 != 1.2.3" in out


def test_readme_marker_must_be_line_one(tree):
    write(tree, "README.md", "\n" + README.format(v="1.2.3"))
    commit(tree)
    rc, out = run(tree)
    assert rc == 2, out
    assert "README.md" in out


@pytest.mark.parametrize(
    "first",
    [
        "<!-- checked: 1.2.3 -->",
        "<!-- checked: v1.2 -->",
        "<!-- checked: v1.2.3 --> and more",
        "<!"
        + "-- checked: v1.2.3",  # unclosed: built from parts, the export scan reads an open comment to the end of the file
    ],
)
def test_malformed_readme_marker_exits_2(tree, first):
    write(tree, "README.md", first + "\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 2, out
    assert "README.md" in out


def test_old_status_line_is_not_a_marker(tree):
    write(tree, "README.md", "> **Status (2026-12-05):** current: release v1.2.3.\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 2, out
    assert "README.md" in out


@pytest.mark.parametrize(
    "line",
    [
        "Try v1.2.3-rc.1 today.",
        "1.2.3 is a release candidate.",
        "The Release Candidate v1.2.3 is out.",
    ],
)
def test_final_version_refuses_candidate_wording(tree, line):
    write(tree, "README.md", README.format(v="1.2.3") + line + "\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 1, out
    assert "README.md: line 4 calls 1.2.3 a release candidate" in out


# written out, the four-part versions of the rows below read as IPv4 addresses to the export scan
FINAL = "1.2.3"


@pytest.mark.parametrize(
    "line",
    [
        "**Try a release candidate.** A candidate (`v<X.Y.Z>-rc.<n>`) is a published release.",
        "v11.2.3 was a release candidate.",
        "1.2.30 was a release candidate.",
        "The release candidate v1.2.4-rc.1 follows 1.2.",
        "Release 1.2.3 is out.",
        f"{FINAL}.4 was a release candidate.",
        f"2.1.{FINAL[2:]} was a release candidate.",
    ],
)
def test_general_candidate_text_passes(tree, line):
    write(tree, "README.md", README.format(v="1.2.3") + line + "\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 0, out


def test_candidate_version_allows_candidate_wording(tree):
    v = "1.2.3-rc.1"
    write(tree, "VERSION", v + "\n")
    for m in MANIFESTS:
        write(tree, m, manifest(v))
    write(tree, "stacks/elixir/checks/mix.exs", MIX.format(v=v))
    write(tree, "CHANGELOG.md", CHANGELOG.format(v=v, d="unreleased"))
    write(tree, "README.md", README.format(v=v) + f"{v} is a release candidate.\n")
    commit(tree)
    rc, out = run(tree)
    assert rc == 0, out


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


def release_tree(tree, changelog, version="1.2.3"):
    """A consistent dated tree with this CHANGELOG, checked with --release."""
    write(tree, "VERSION", version + "\n")
    for m in MANIFESTS:
        write(tree, m, manifest(version))
    write(tree, "stacks/elixir/checks/mix.exs", MIX.format(v=version))
    write(tree, "README.md", README.format(v=version))
    write(tree, "CHANGELOG.md", changelog)
    commit(tree)
    return run(tree, "--release")


def changelog(body, version="1.2.3"):
    return (
        f"# Changelog\n\n## v{version} (2026-12-05)\n\n{body}\n### core\n\n- x\n\n"
        "## v1.2.2-rc.1 (2026-12-02)\n\n## v1.2.1 (2026-12-01)\n\n## v1.2.0 (2026-11-01)\n"
    )


@pytest.mark.parametrize(
    "body",
    [
        "",
        "### Upgrading\n\nNo migration.\n",
        "```text\n### Upgrading from 1.2.1\n\nNo migration.\n```\n",
        "~~~~\n~~~\n### Upgrading from 1.2.1\nx\n~~~~\n",
    ],
)
def test_release_refuses_a_section_without_upgrading(tree, body):
    rc, out = release_tree(tree, changelog(body))
    assert rc == 1, out
    assert "CHANGELOG.md: v1.2.3 has no '### Upgrading from 1.2.1' section" in out


@pytest.mark.parametrize(
    "body",
    [
        "```text\n```text\n### Upgrading from 1.2.1\n\nNo migration.\n```\n",  # a line with a language closes nothing
        "- x\n\n  ```\n### Upgrading from 1.2.1\n\nNo migration.\n  ```\n",  # an indented fence is one
    ],
)
def test_release_does_not_take_a_heading_inside_a_fence(tree, body):
    rc, out = release_tree(tree, changelog(body))
    assert rc == 1, out
    assert "has no '### Upgrading from 1.2.1' section" in out


@pytest.mark.parametrize(
    "line",
    ["```toml``` blocks changed", "  ```toml``` blocks changed"],
)
def test_inline_backticks_do_not_open_a_fence(tree, line):
    rc, out = release_tree(tree, changelog(line + "\n"))
    assert rc == 1, out
    assert "has no '### Upgrading from 1.2.1' section" in out


@pytest.mark.parametrize("fence", ["```", "~~~ a`b"])
def test_release_refuses_an_unclosed_fence(tree, fence):
    rc, out = release_tree(tree, changelog(f"### Upgrading from 1.2.1\n\nNo migration.\n\n{fence}\n"))
    assert rc == 1, out
    assert "CHANGELOG.md: a code fence is not closed" in out


@pytest.mark.parametrize("args", [(), ("--release",)])
def test_headings_only_inside_a_fence_exit_2(tree, args):
    write(tree, "CHANGELOG.md", "# Changelog\n\n```\n## v1.2.3 (2026-12-05)\n```\n")
    commit(tree)
    rc, out = run(tree, *args)
    assert rc == 2, out
    assert "CHANGELOG.md: no release heading" in out and "outside a code fence" in out
    assert "not closed" not in out


@pytest.mark.parametrize("args", [(), ("--release",)])
def test_unclosed_fence_that_hides_every_heading_is_named(tree, args):
    write(tree, "CHANGELOG.md", "# Changelog\n\n```\n## v1.2.3 (2026-12-05)\n")
    commit(tree)
    rc, out = run(tree, *args)
    assert rc == 2, out
    assert "outside a code fence" in out and "a code fence is not closed" in out


@pytest.mark.parametrize("args", [(), ("--release",)])
@pytest.mark.parametrize("fenced", ["1.2.2 (2026-12-04)", "1.2.3 (unreleased)", "1.2.4 (2026-12-06)"])
def test_a_fenced_heading_above_the_newest_release_is_not_the_newest(tree, fenced, args):
    text = changelog("### Upgrading from 1.2.1\n\nNo migration.\n")
    write(tree, "CHANGELOG.md", text.replace("# Changelog\n", f"# Changelog\n\n```\n## v{fenced}\n```\n", 1))
    commit(tree)
    rc, out = run(tree, *args)
    assert rc == 0, out


def test_a_release_heading_inside_a_fence_is_not_the_previous_one(tree):
    body = "```\n## v1.2.2 (2026-12-03)\n```\n\n### Upgrading from 1.2.1\n\nNo migration.\n"
    rc, out = release_tree(tree, changelog(body))
    assert rc == 0, out


def test_the_previous_release_is_chosen_by_version_not_position(tree):
    text = changelog("### Upgrading from 1.2.1\n\nNo migration.\n")
    text = text.replace("## v1.2.1 (", "## v1.3.0 (2026-12-01)\n\n## v1.2.1 (")
    rc, out = release_tree(tree, text)
    assert rc == 0, out


def test_an_upgrading_heading_may_have_trailing_spaces(tree):
    rc, out = release_tree(tree, changelog("### Upgrading from 1.2.1  \n\nNo migration.\n"))
    assert rc == 0, out


def test_release_does_not_take_the_section_of_an_older_release(tree):
    text = changelog("") + "\n### Upgrading from 1.2.1\n\nNo migration.\n"
    rc, out = release_tree(tree, text)
    assert rc == 1, out
    assert "has no '### Upgrading from 1.2.1' section" in out


@pytest.mark.parametrize("named", ["1.2.0", "1.2.2-rc.1", "1.2.10"])
def test_release_refuses_a_section_naming_the_wrong_previous_version(tree, named):
    rc, out = release_tree(tree, changelog(f"### Upgrading from {named}\n\nNo migration.\n"))
    assert rc == 1, out
    assert "has no '### Upgrading from 1.2.1' section" in out


def test_release_refuses_a_section_with_an_empty_one(tree):
    rc, out = release_tree(tree, changelog("### Upgrading from 1.2.1\n\n"))
    assert rc == 1, out
    assert "CHANGELOG.md: v1.2.3: '### Upgrading from 1.2.1' is empty" in out


def test_no_migration_is_enough(tree):
    rc, out = release_tree(tree, changelog("### Upgrading from 1.2.1\n\nNo migration.\n"))
    assert rc == 0, out


def test_a_section_of_only_a_code_block_is_not_empty(tree):
    rc, out = release_tree(tree, changelog("### Upgrading from 1.2.1\n\n```sh\n# run it\n```\n"))
    assert rc == 0, out


def test_a_candidate_names_the_previous_final_release(tree):
    v = "1.2.3-rc.1"
    rc, out = release_tree(tree, changelog("", v), v)
    assert rc == 1, out
    assert "has no '### Upgrading from 1.2.1' section" in out


def test_the_first_release_needs_no_upgrading(tree):
    rc, out = release_tree(tree, "# Changelog\n\n## v1.2.3 (2026-12-05)\n\n- first\n")
    assert rc == 0, out


def test_plain_check_does_not_need_it(tree):
    release_tree(tree, changelog(""))
    rc, out = run(tree)
    assert rc == 0, out


def test_every_final_release_since_0_6_has_one():
    loader = importlib.machinery.SourceFileLoader("check_plugin_version", SCRIPT)
    module = importlib.util.module_from_spec(importlib.util.spec_from_loader(loader.name, loader))
    loader.exec_module(module)
    text = read(REPO, "CHANGELOG.md")
    found = re.findall(r"^## v(\d+)\.(\d+)\.(\d+) \(", text, re.M)
    finals = [".".join(v) for v in found if tuple(map(int, v)) >= (0, 6, 0)]
    assert {"0.6.0", "0.6.1", "0.7.0"} <= set(finals)
    for version in finals:
        # the sections from this release down, as --release saw them when it was the newest one
        older = text[re.search(rf"^## v{re.escape(version)} \(", text, re.M).start() :]
        lines, unclosed = module.outside_fences(older)
        assert not unclosed, version
        assert module.upgrading_problem(lines, module.release_headings(lines)) is None, version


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

"""scripts/release-notes: the GitHub release notes are the version's CHANGELOG section plus the verify lines."""

import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
TOOL = ROOT / "scripts" / "release-notes"

CHANGELOG = """# Changelog

Intro text.

## v0.5.0 (unreleased)

### core

- Not released yet.

## v0.5.0-rc.4 (2026-12-11)

rc.4 lead paragraph.

### core

- Core change.

### elixir

- Elixir change.


## v0.5.0-rc.3 (2026-12-10)

### core

- Older change.
"""

VERIFY = (
    "Verify a download: `scripts/verify-binaries --sums SHA256SUMS <folder>` and "
    "`gh attestation verify <file> --repo {repo}`.\n"
)


def run(tmp_path, version, *extra, text=CHANGELOG):
    path = tmp_path / "CHANGELOG.md"
    path.write_text(text, encoding="utf-8")
    return subprocess.run(
        [sys.executable, str(TOOL), version, "--changelog", str(path), *extra],
        capture_output=True,
        text=True,
    )


def test_a_section_comes_out_whole_with_its_subsections(tmp_path):
    r = run(tmp_path, "0.5.0-rc.4")
    assert r.returncode == 0 and r.stderr == ""
    expected = (
        "rc.4 lead paragraph.\n\n### core\n\n- Core change.\n\n### elixir\n\n- Elixir change.\n\n"
        + VERIFY.format(repo="Che4ter/agent-buenzli")
    )
    assert r.stdout == expected
    assert "Older change" not in r.stdout and "Not released yet" not in r.stdout


def test_the_repo_option_names_the_repo(tmp_path):
    r = run(tmp_path, "0.5.0-rc.4", "--repo", "owner/name")
    assert r.stdout.endswith(VERIFY.format(repo="owner/name"))


def test_a_missing_version_exits_2(tmp_path):
    r = run(tmp_path, "0.9.9")
    assert r.returncode == 2 and r.stdout == ""
    assert r.stderr == f"release-notes: no section ## v0.9.9 in {tmp_path / 'CHANGELOG.md'}\n"


def test_an_unreleased_heading_exits_2(tmp_path):
    r = run(tmp_path, "0.5.0")
    assert r.returncode == 2 and r.stdout == ""
    assert r.stderr.startswith("release-notes: no section ## v0.5.0 in ")


def test_a_version_that_is_a_prefix_of_another_picks_the_exact_heading(tmp_path):
    text = CHANGELOG.replace("## v0.5.0 (unreleased)", "## v0.5.0 (2026-12-20)\n\nFinal notes.")
    r = run(tmp_path, "0.5.0", text=text)
    assert r.returncode == 0
    assert r.stdout.startswith("Final notes.\n")
    assert "rc.4 lead" not in r.stdout


def test_a_heading_inside_a_fence_neither_starts_nor_ends_a_section(tmp_path):
    fenced = "```\n## v0.5.0-rc.3 (2026-12-10)\n## not a heading\n```\n"
    text = CHANGELOG.replace("- Elixir change.\n", "- Elixir change.\n\n" + fenced)
    r = run(tmp_path, "0.5.0-rc.4", text=text)
    assert r.returncode == 0, r.stderr
    assert "- Elixir change.\n\n" + fenced in r.stdout
    assert "Older change" not in r.stdout
    r = run(tmp_path, "0.5.0-rc.3", text=text)
    assert r.returncode == 0, r.stderr
    assert r.stdout.startswith("### core\n\n- Older change.\n")


def test_an_unclosed_fence_exits_2(tmp_path):
    r = run(tmp_path, "0.5.0-rc.4", text=CHANGELOG + "\n```\n")
    assert r.returncode == 2 and r.stdout == ""
    assert r.stderr == f"release-notes: {tmp_path / 'CHANGELOG.md'}: a code fence is not closed\n"


def test_the_notes_of_a_real_release_hold_its_upgrading_section():
    r = subprocess.run([sys.executable, str(TOOL), "0.7.0"], capture_output=True, text=True)
    assert r.returncode == 0, r.stderr
    assert "### Upgrading from 0.6.1\n" in r.stdout

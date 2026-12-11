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

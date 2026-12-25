"""The allow-list is grouped by area, with its explicit denies last."""

from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]

# the allow-list is maintainer tooling and is not in the public export
pytestmark = pytest.mark.skipif(
    not (ROOT / "export/allow-list.txt").exists(),
    reason="export/allow-list.txt is private and not in the public export",
)
ORDER = [
    "root",
    "core",
    "scripts",
    "setup",
    "stacks/elixir",
    "stacks/android",
    "stacks/go",
    "stacks/rust",
    "harnesses",
    "harnesses/claude",
    "harnesses/codex",
    "docs",
    "denies",
]
NO_PREFIX = {"root", "denies"}


def entries():
    """(line number, area, line) for every glob line; area is the last `# <area>` header."""
    out, area = [], None
    for n, raw in enumerate((ROOT / "export/allow-list.txt").read_text().splitlines(), 1):
        line = raw.strip()
        if line.startswith("# ") and line[2:] in ORDER:
            area = line[2:]
        elif line and not line.startswith("#"):
            out.append((n, area, line))
    return out


def headers():
    return [
        ln[2:]
        for ln in (ROOT / "export/allow-list.txt").read_text().splitlines()
        if ln.startswith("# ") and ln[2:] in ORDER
    ]


def misplaced():
    bad = []
    for n, area, glob in entries():
        if area is None:
            bad.append((n, glob))
        elif area in NO_PREFIX:
            continue
        elif area == "harnesses":
            if not (glob.startswith("harnesses/") and not glob.startswith(("harnesses/claude/", "harnesses/codex/"))):
                bad.append((n, glob))
        elif not glob.startswith(area + "/"):
            bad.append((n, glob))
    return bad


def denies():
    return [g for _, area, g in entries() if area == "denies"]


def no_glob_after_denies():
    seen = False
    for _, area, glob in entries():
        seen = seen or area == "denies"
        if seen and not glob.startswith("!"):
            return False
    return True


def test_sections_in_order():
    assert headers() == ORDER


def test_every_glob_sits_under_its_area():
    assert misplaced() == []


def test_denies_present_and_last():
    assert set(denies()) >= {"!MOVED.md", "!*/MOVED.md", "!export/exports.log", "!*.pyc"}
    assert no_glob_after_denies()
    assert [a for _, a, _ in entries()][-len(denies()) :] == ["denies"] * len(denies())

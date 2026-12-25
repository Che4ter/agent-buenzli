"""Pointers in the contributor texts: where a change is recorded and how it is tested."""

import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

# A per-area CHANGELOG, named by path, by stack, or as a row of a folder's file table.
PER_AREA = re.compile(
    r"\b(core|stacks/[\w<>-]+)/CHANGELOG\.md"
    r"|stack's `?CHANGELOG"
    r"|CHANGELOG of the affected stack"
    r"|^\| *`CHANGELOG\.md` *\|"
)


def test_no_pointer_to_a_frozen_changelog():
    out = subprocess.run(["git", "ls-files", "-z", "*.md"], cwd=ROOT, check=True, capture_output=True, text=True)
    hits = []
    for rel in filter(None, out.stdout.split("\0")):
        if rel.startswith(("evidence/", ".superpowers/")) or rel.endswith("CHANGELOG.md"):
            continue
        for n, line in enumerate((ROOT / rel).read_text(encoding="utf-8").splitlines(), 1):
            if PER_AREA.search(line) and not ("frozen" in line or "former ids" in line):  # history stays where it is
                hits.append(f"{rel}:{n}")
    assert not hits, "a per-area CHANGELOG is frozen; name the root CHANGELOG.md: " + ", ".join(hits)


def bullet(text, start):
    return next(line for line in text.splitlines() if line.startswith(start))


def how_to_test(rel):
    """The "How to test" section of a file."""
    text = (ROOT / rel).read_text(encoding="utf-8")
    return text.split("\n## How to test\n", 1)[1].split("\n## ", 1)[0]


def test_claude_md_points_to_the_test_descriptions():
    claude = (ROOT / "CLAUDE.md").read_text(encoding="utf-8")
    assert "](scripts/README.md)" in claude, "CLAUDE.md does not link scripts/README.md"
    commands = re.findall(r"`([^`\n]+)`", how_to_test("CLAUDE.md"))
    assert "scripts/check" in commands, commands
    described = how_to_test("scripts/README.md")
    missing = [c for c in commands if c not in described]
    assert not missing, f"scripts/README.md lacks commands of CLAUDE.md: {missing}"


def test_contributing_commands_match_the_test_descriptions():
    described = (ROOT / "scripts/README.md").read_text(encoding="utf-8")
    contributing = (ROOT / "CONTRIBUTING.md").read_text(encoding="utf-8")
    commands = re.findall(r"`(cd stacks/elixir/checks [^`]+)`", bullet(described, "- Elixir:"))
    commands += re.findall(r"`(go test [^`]+)`", bullet(described, "- Go ("))
    assert len(commands) == 3, commands
    missing = [c for c in commands if f"`{c}`" not in contributing]
    assert not missing, f"CONTRIBUTING.md lacks commands of the test descriptions: {missing}"

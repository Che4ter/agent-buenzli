"""Every lint suppression in the files the lint suites read carries a reason (CLAUDE.md "Lint file lists", the P6b-5
Global Constraints): a ruff `# noqa: <rule>  # reason: ...`, a `# shellcheck disable=SCxxxx # reason: ...` and a
PowerShell `SuppressMessageAttribute(..., Justification = 'reason: ...')`. The lists come from scripts/lint-files.
Stdlib only plus pytest.
"""

import re
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
SELF = Path(__file__).resolve().relative_to(ROOT).as_posix()

# (lint-files language, the suppression, what the same line must also hold)
KINDS = {
    "python": (re.compile(r"#\s*noqa\b", re.IGNORECASE), re.compile(r"#\s*noqa:\s*[A-Z]+\d+.*#\s*reason:\s*\S")),
    "sh": (re.compile(r"#\s*shellcheck\s+disable="), re.compile(r"#\s*reason:\s*\S")),
    "bash": (re.compile(r"#\s*shellcheck\s+disable="), re.compile(r"#\s*reason:\s*\S")),
    "powershell": (
        re.compile(r"SuppressMessage(Attribute)?\s*\(", re.IGNORECASE),
        re.compile(r"Justification\s*=\s*['\"]reason:\s*\S", re.IGNORECASE),
    ),
}


def lint_files(lang):
    r = subprocess.run(["sh", "scripts/lint-files", lang], cwd=ROOT, capture_output=True, text=True, check=True)
    return [line for line in r.stdout.splitlines() if line]


def bare(lang, rel, root=ROOT):
    suppression, reason = KINDS[lang]
    text = (root / rel).read_text(encoding="utf-8")
    return [
        f"{rel}:{n}"
        for n, line in enumerate(text.splitlines(), 1)
        if suppression.search(line) and not reason.search(line)
    ]


@pytest.mark.parametrize("lang", sorted(KINDS))
def test_every_suppression_carries_a_reason(lang):
    files = lint_files(lang)
    assert files, lang
    # this file is left out: its docstring and its pattern cases quote suppressions on purpose
    found = [hit for rel in files if rel != SELF for hit in bare(lang, rel)]
    assert found == [], f"suppressions without `reason:` ({lang}): {found}"


@pytest.mark.parametrize(
    "lang,line,ok",
    [
        ("python", "import x  # noqa: E402  # reason: the sibling module", True),
        ("python", "import x  # noqa: E402", False),
        ("python", "import x  # noqa", False),
        ("python", "import x  # noqa  # reason: no rule named", False),
        ("sh", "# shellcheck disable=SC2086 # reason: split on purpose", True),
        ("sh", "# shellcheck disable=SC2086", False),
        (
            "powershell",
            "[Diagnostics.CodeAnalysis.SuppressMessageAttribute('R', '', Justification = 'reason: x')]",
            True,
        ),
        ("powershell", "[Diagnostics.CodeAnalysis.SuppressMessageAttribute('R', '')]", False),
    ],
)
def test_the_reason_patterns(tmp_path, lang, line, ok):
    (tmp_path / "f").write_text(line + "\n", encoding="utf-8")
    assert (bare(lang, "f", tmp_path) == []) is ok

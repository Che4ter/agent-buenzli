"""Public text never cites a private document (N7).

Scope: every tracked file except evidence/, export/ and .superpowers/, and in CHANGELOG.md only
the text above the first released heading (released sections keep their wording). A citation such
as "design 7.2" or "review section 3" points at a document the public copy does not hold; the
text must name the public place that holds the content, or give the reason in plain words.
This file is excluded from the scan (it holds the patterns).
"""

import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SELF = "scripts/test/test_private_citations.py"
SKIP_PREFIXES = ("evidence/", "export/", ".superpowers/")

PATTERNS = [
    re.compile(r"\bdesign (P6b )?§?\d+(\.\d+)*[a-z]?\b", re.I),
    re.compile(r"\breview (section|§) ?\d+", re.I),
    re.compile(r"\bdetection table\b", re.I),
    re.compile(r"\breview rec \d+", re.I),
    re.compile(r"P6b design", re.I),
]


def _files():
    out = subprocess.run(["git", "ls-files", "-z"], cwd=ROOT, capture_output=True, check=True).stdout.decode()
    for rel in filter(None, out.split("\0")):
        if rel == SELF or rel.startswith(SKIP_PREFIXES):
            continue
        yield rel


def _lines(rel):
    path = ROOT / rel
    if not path.is_file():
        return
    try:
        text = path.read_text(encoding="utf-8")
    except (UnicodeDecodeError, OSError):
        return
    lines = text.splitlines()
    if rel == "CHANGELOG.md":
        for i, line in enumerate(lines):
            if line.startswith("## ") and "(unreleased)" not in line:
                lines = lines[:i]
                break
    yield from enumerate(lines, 1)


def test_no_private_document_citation():
    hits = []
    for rel in _files():
        for n, line in _lines(rel):
            if any(p.search(line) for p in PATTERNS):
                hits.append(f"{rel}:{n}")
    assert not hits, "private document cited in public text:\n" + "\n".join(hits)

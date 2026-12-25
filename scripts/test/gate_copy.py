"""The tables of scripts/check, and a copy of it with stub suites for the tests that run the gate's own loop."""

import re
import shlex
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def table(name, text):
    """The text of the bash array NAME in TEXT, from its first to its last line."""
    found = re.findall(rf"^{name}=\(\n.*?^\)\n", text, flags=re.M | re.S)
    assert len(found) == 1, name
    return found[0]


def suites_text():
    """scripts/check without SUITE_GROUPS, whose entries look like suites."""
    text = (ROOT / "scripts/check").read_text(encoding="utf-8")
    return text.replace(table("SUITE_GROUPS", text), "")


def executable(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")
    path.chmod(0o755)


def gate_copy(folder, suites, groups=(), build="#!/bin/sh\n"):
    """The path of scripts/check in FOLDER (no private folder, no Python requirements), its tables SUITES and
    SUITE_GROUPS replaced and scripts/build-binary a stub with the text BUILD."""
    text = (ROOT / "scripts/check").read_text(encoding="utf-8")
    for name, entries in (("SUITES", suites), ("SUITE_GROUPS", groups)):
        text = text.replace(
            table(name, text), f"{name}=(\n" + "".join(f"  {shlex.quote(e)}\n" for e in entries) + ")\n"
        )
    executable(folder / "scripts/check", text)
    executable(folder / "scripts/build-binary", build)
    return folder / "scripts/check"

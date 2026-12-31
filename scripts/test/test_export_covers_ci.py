"""Every repo script that ci.yml steps or scripts/check suites run is in the public export.

The exported ci.yml and scripts/check run in the public copy; a script they name
that the allow-list leaves out breaks the public gate (the install-ps1 test did).
So does a file that such a script reads: every tracked file is exported or private on purpose.
"""

import fnmatch
import re
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]

pytestmark = pytest.mark.skipif(
    not (ROOT / "export/allow-list.txt").exists(),
    reason="export/allow-list.txt is private and not in the public export",
)

# Scripts that CI or scripts/check run but the export leaves out on purpose.
# path -> reason. Keep empty unless the public copy really skips them.
PRIVATE_OK = {
    "scripts/export-public-tests": "maintainers' gate suite on the staged export; needs the private lists",
}

# Tracked files outside the private folder that the export leaves out on purpose: glob -> reason. A new file that is in neither list fails.
PRIVATE_FILES = {
    "export/*": "the private lists and the log of the export",
    ".claude/rules/*": "generated for this checkout",
    "buenzli.toml": "the pin of this checkout",
    ".lint-files-exclude": "names private folders",
    "MOVED.md": "private history",
    "stacks/*/MOVED.md": "private history",
    "scripts/export-public-tests": "maintainers' gate suite on the staged export",
}

# a repo-relative path a step runs or names, under any top folder of the repo: with or without an extension
# (`harnesses/claude/build`); only paths that are files in the tree count (see named_paths)
_TRACKED = subprocess.run(["git", "ls-files"], cwd=ROOT, capture_output=True, text=True, check=True).stdout.split("\n")
# top folders of tracked files only: untracked or ignored folders must not change the pattern
TOPS = "|".join(sorted(re.escape(t) for t in {f.split("/")[0] for f in _TRACKED if "/" in f} if not t.startswith(".")))
PATH_RE = re.compile(rf"(?<![\w./-])((?:{TOPS})/[\w./-]+)")


def selected(allow_text=None, files=None):
    if files is None:
        files = subprocess.run(["git", "ls-files"], cwd=ROOT, capture_output=True, text=True, check=True).stdout.split(
            "\n"
        )
    files = [f for f in files if f]
    chosen = set()
    allow_text = (ROOT / "export/allow-list.txt").read_text() if allow_text is None else allow_text
    for raw in allow_text.splitlines():
        ln = raw.strip()
        if not ln or ln.startswith("#"):
            continue
        drop, glob = ln.startswith("!"), ln.lstrip("!")
        hit = {f for f in files if fnmatch.fnmatchcase(f, glob)}
        chosen = chosen - hit if drop else chosen | hit
    return chosen


def named_paths(texts=None, root=ROOT):
    names = set()
    for text in texts or [(ROOT / ".github/workflows/ci.yml").read_text(), (ROOT / "scripts/check").read_text()]:
        for m in PATH_RE.finditer(text):
            p = m.group(1).rstrip(".")
            if (root / p).is_file():
                names.add(p)
    return names


def test_ci_and_check_paths_are_exported():
    chosen = selected()
    missing = sorted(p for p in named_paths() if p not in chosen and p not in PRIVATE_OK)
    assert not missing, f"named by ci.yml or scripts/check, not in the export allow-list: {missing}"


def test_every_file_is_exported_or_private_on_purpose():
    chosen = selected()
    left_out = [f for f in _TRACKED if f and f not in chosen and f.split("/")[0] != "evidence"]
    unknown = [f for f in left_out if not any(fnmatch.fnmatchcase(f, glob) for glob in PRIVATE_FILES)]
    assert not unknown, f"neither in export/allow-list.txt nor in PRIVATE_FILES: {unknown}"


def test_private_list_entries_have_reasons():
    for path, reason in (PRIVATE_OK | PRIVATE_FILES).items():
        assert reason.strip(), path


def test_guard_sees_the_installer_tests():
    assert "scripts/test/install-ps1-test.ps1" in named_paths()
    assert "scripts/test/install-sh-test.sh" in named_paths()


def test_an_extensionless_path_outside_scripts_is_reported():
    """A synthetic ci.yml names `harnesses/claude/build`; a synthetic allow-list without it leaves it out."""
    ci = "      - run: harnesses/claude/build --check\n"
    named = named_paths([ci])
    assert named == {"harnesses/claude/build"}
    assert "harnesses/claude/build" not in selected("scripts/**\n", ["harnesses/claude/build", "scripts/check"])
    assert "harnesses/claude/build" in selected("harnesses/claude/build\n", ["harnesses/claude/build"])

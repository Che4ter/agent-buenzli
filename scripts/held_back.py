"""The held-back 0.4 source folders: the one place that says which folders a version check or a name grep skips.

While `harnesses/install-source.json` still carries the all-zero placeholder pin, the public export keeps the
public clone's 0.4 catalogue (a catalogue without `agent-buenzli`) and the local plugin folders it points at
(`scripts/export-stage`, `core/process/public-release.md` section 5). Those folders are 0.4 trees: their
`plugin.json` carries version 0.4.0 and the retired plugin names. So, and only so, the folders of that catalogue's
local sources (`./folder` entries) are skipped by `scripts/check-plugin-version` and by the retired-name grep.
With a real pin, or with the generated catalogue (it has `agent-buenzli`), nothing is held back and nothing is
skipped. The list comes from the catalogue file; no path is written here.

`python3 scripts/held_back.py [ROOT]` prints one folder per line.
"""

import json
import posixpath
import sys
from pathlib import Path

CATALOGUE = ".claude-plugin/marketplace.json"
INSTALL_SOURCE = "harnesses/install-source.json"
PLACEHOLDER = "0" * 40


def placeholder_pin(root):
    try:
        sha = json.loads((Path(root) / INSTALL_SOURCE).read_text(encoding="utf-8")).get("sha")
    except (OSError, ValueError, AttributeError):
        return False
    return sha == PLACEHOLDER


def catalogue_plugins(root):
    try:
        plugins = json.loads((Path(root) / CATALOGUE).read_text(encoding="utf-8"))["plugins"]
    except (OSError, ValueError, KeyError, TypeError):
        return []
    return [p for p in plugins if isinstance(p, dict)] if isinstance(plugins, list) else []


def is_held_back(root):
    """True while the pin is the placeholder and the catalogue is the kept 0.4 one (no `agent-buenzli` entry)."""
    plugins = catalogue_plugins(root)
    return bool(plugins) and placeholder_pin(root) and "agent-buenzli" not in [p.get("name") for p in plugins]


def normalise_source(src):
    """The repo-relative folder of a local source (`./folder`), or None when the source is refused.

    Refused: a non-string, an absolute path, a source that is `.` or only `./`, and one that escapes the tree
    with `..` (checked after `posixpath.normpath`).
    """
    if not isinstance(src, str) or not src.startswith("./"):
        return None
    folder = posixpath.normpath(src)
    if folder == "." or folder == ".." or folder.startswith("../") or posixpath.isabs(folder):
        return None
    return folder


def held_back_folders(root):
    """Sorted normalised repo-relative folders of the held-back catalogue's local sources; [] when not held back.

    A git source (an object) is named as skipped, a bad local path as refused; both on stderr, both left out.
    """
    if not is_held_back(root):
        return []
    out = set()
    for p in catalogue_plugins(root):
        src = p.get("source")
        if isinstance(src, dict):  # any object source is a non-local (git) source
            print(
                f"held-back: source {src!r} of plugin {p.get('name')!r} skipped (git source, not a local folder)",
                file=sys.stderr,
            )
            continue
        folder = normalise_source(src)
        if folder is None:
            print(
                f"held-back: source {src!r} of plugin {p.get('name')!r} refused (not a local folder below the tree)",
                file=sys.stderr,
            )
        else:
            out.add(folder)
    return sorted(out)


def exclude_pathspecs(folders):
    """`git grep` exclude pathspecs that take each folder literally (no glob, no magic)."""
    return [f":(exclude,literal){f}" for f in folders]


def inside(path, folders):
    return any(path == f or path.startswith(f + "/") for f in folders)


if __name__ == "__main__":
    for folder in held_back_folders(sys.argv[1] if len(sys.argv) > 1 else Path(__file__).resolve().parent.parent):
        print(folder)

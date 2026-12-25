"""The git environment of the maintainers' scripts that work on several repositories."""

import os
import subprocess

KEPT = ("GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT")


def leave_hook_repository():
    """Removes from os.environ what a git hook sets for its own repository (GIT_DIR, GIT_INDEX_FILE, ...), so each
    `git -C <folder>` of the script works on that folder. The list is git's own (https://git-scm.com/docs/githooks,
    DESCRIPTION); the two variables that only carry `-c` settings stay, as in gitrun.ForeignEnv of the binary."""
    out = subprocess.run(["git", "rev-parse", "--local-env-vars"], capture_output=True, text=True, check=True).stdout
    for name in out.split():
        if name not in KEPT:
            os.environ.pop(name, None)

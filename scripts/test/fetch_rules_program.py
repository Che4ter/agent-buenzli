"""The program the fetch-rules CLI tests drive (a test support module, imported by the CLI test files).

`FETCH_RULES` names an executable that takes fetch-rules' arguments: any such program
or a wrapper around the binary.
Unset, the tests use the binary named by `BUENZLI_BIN` (scripts/check builds it once), else build
one with the global build flags, and write a wrapper `exec <binary> fetch-rules "$@"` into a temp
folder that lives for the test run.
"""

import atexit
import os
import shlex
import shutil
import subprocess
import tempfile

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
_made = []


def _cleanup():
    for d in _made:
        shutil.rmtree(d, ignore_errors=True)


atexit.register(_cleanup)


def program():
    """The path of the fetch-rules executable; also exported as FETCH_RULES for child processes."""
    found = os.environ.get("FETCH_RULES")
    if found:
        return found
    tmp = tempfile.mkdtemp(prefix="fetch-rules-program-")
    _made.append(tmp)
    binary = os.environ.get("BUENZLI_BIN")
    if not binary or not os.access(binary, os.X_OK):
        binary = os.path.join(tmp, "buenzli")
        # the release flags live in scripts/build-binary only
        subprocess.run([os.path.join(REPO, "scripts", "build-binary"), binary], cwd=REPO, check=True)
    wrapper = os.path.join(tmp, "fetch-rules")
    with open(wrapper, "w", encoding="utf-8") as f:
        f.write(f'#!/bin/sh\nexec {shlex.quote(binary)} fetch-rules "$@"\n')
    os.chmod(wrapper, 0o755)
    os.environ["FETCH_RULES"] = wrapper
    return wrapper

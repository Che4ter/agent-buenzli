"""The rule files and the prefix registry: the one reader `scripts/check-rule-lines` and `scripts/next-rule-id` share.

Rule files: core/rules/*.md, stacks/*/rules/*.md and stacks/*/modules/*.md, README.md files skipped. Registry:
core/id-prefixes.txt, one `<PREFIX> <stack>` per line, `#` comments and blank lines skipped; a line without a
stack registers nothing. A file that cannot be read as UTF-8 raises ReadError naming it.
"""

from pathlib import Path

RULE_GLOBS = ("core/rules/*.md", "stacks/*/rules/*.md", "stacks/*/modules/*.md")
REGISTRY = "core/id-prefixes.txt"


class ReadError(Exception):
    """A rule file or the registry cannot be read; the message names the file (relative to the root)."""


def rule_files(root):
    for pattern in RULE_GLOBS:
        for path in sorted(Path(root).glob(pattern)):
            if path.name != "README.md":
                yield path


def read_lines(root, path):
    try:
        return Path(path).read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeDecodeError):
        raise ReadError(f"{Path(path).relative_to(root)}: cannot be read as UTF-8 text") from None


def registry(root):
    """{prefix: stack} of core/id-prefixes.txt."""
    table = {}
    for line in read_lines(root, Path(root) / REGISTRY):
        fields = line.split()
        if len(fields) >= 2 and not fields[0].startswith("#"):
            table[fields[0]] = fields[1]
    return table

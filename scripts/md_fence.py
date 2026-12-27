"""The one reader of Markdown code fences: scripts/export-stage strips no private marker inside one, the
dead-link rule of scripts/denylist-scan --export reads no link there, and scripts/changelog_sections.py no heading.
"""

import re

# After a backtick run no further backtick: such a line is inline code (CommonMark 0.31.2, section 4.5).
FENCE = re.compile(r"^ {0,3}(`{3,}(?=[^`]*$)|~{3,})")


def fence_step(fence, line):
    """The code-fence state after `line`: (fence, is_fence_line). `fence` is the
    opening run (``` or ~~~, three or more) or None outside a block. A block
    closes only on a line holding nothing but a run of the same character, at
    least as long as the opening run (no info string)."""
    f = FENCE.match(line)
    if fence is None:
        return (f.group(1), True) if f else (None, False)
    s = line.strip()
    if f and f.group(1)[0] == fence[0] and len(f.group(1)) >= len(fence) and not s.strip(fence[0]):
        return None, True
    return fence, False


def unfenced(lines):
    """The numbers (from 1) of the `lines` that are neither a fence line nor inside a block. A byte order mark
    hides no fence."""
    out, fence = set(), None
    for n, line in enumerate(lines, 1):
        was_open = fence is not None
        fence, fence_line = fence_step(fence, line.replace("\ufeff", ""))
        if not (was_open or fence_line):
            out.add(n)
    return out

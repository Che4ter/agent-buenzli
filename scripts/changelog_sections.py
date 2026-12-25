"""The one reader of CHANGELOG sections for check-plugin-version and release-notes.

A line inside a code fence is text of its section, never a heading.
"""

import re

FENCE_RE = re.compile(r"\s*(`{3,}|~{3,})(.*)")


def outside_fences(text):
    """([(line, is Markdown)], a fence is still open); False inside a code fence, its two fence lines included."""
    fence = ""
    lines = []
    for line in text.split("\n"):
        m = FENCE_RE.match(line)
        if m and m.group(1)[0] == "`" and "`" in m.group(2):
            m = None  # inline code at the start of a line: a backtick fence takes no backtick after it
        if fence:
            if m and m.group(1).startswith(fence) and not m.group(2).strip():
                fence = ""
            lines.append((line, False))
        elif m:
            fence = m.group(1)
            lines.append((line, False))
        else:
            lines.append((line, True))
    return lines, bool(fence)


def section_body(lines, start):
    """The (line, is Markdown) pairs below the release heading at `start`, up to the next `## ` heading."""
    for line, markdown in lines[start + 1 :]:
        if markdown and line.startswith("## "):
            return
        yield line, markdown

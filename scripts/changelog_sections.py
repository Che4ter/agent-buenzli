"""The one reader of CHANGELOG sections for check-plugin-version and release-notes.

A line inside a code fence is text of its section, never a heading.
"""

import md_fence


def outside_fences(text):
    """([(line, is Markdown)], a fence is still open); False inside a code fence, its two fence lines included."""
    fence = None
    lines = []
    for line in text.split("\n"):
        was_open = fence is not None
        fence, fence_line = md_fence.fence_step(fence, line)
        lines.append((line, not (was_open or fence_line)))
    return lines, fence is not None


def section_body(lines, start):
    """The (line, is Markdown) pairs below the release heading at `start`, up to the next `## ` heading."""
    for line, markdown in lines[start + 1 :]:
        if markdown and line.startswith("## "):
            return
        yield line, markdown

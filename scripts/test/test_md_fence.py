"""scripts/md_fence.py: the one reader of Markdown code fences (CommonMark 0.31.2, section 4.5)."""

import changelog_sections
import md_fence
import pytest


@pytest.mark.parametrize("line", ["```toml``` blocks changed", "   ```a``` b", "````a``` b"])
def test_a_backtick_after_the_run_makes_it_inline_code(line):
    assert md_fence.fence_step(None, line) == (None, False)
    assert md_fence.unfenced([line, "text"]) == {1, 2}


@pytest.mark.parametrize("line", ["```", "```toml", "   ````", "~~~ a`b", "~~~ a~~~", "```toml\n"])
def test_a_run_with_any_other_info_string_opens_a_block(line):
    fence, is_fence_line = md_fence.fence_step(None, line)
    assert fence and is_fence_line


def test_inline_code_inside_a_block_does_not_close_it():
    assert md_fence.unfenced(["```", "```a``` b", "text", "```", "after"]) == {5}


@pytest.mark.parametrize("text", ["```a``` b\n## h", "```\n## h\n```\n## i", "  ~~~\n## h\n~~~\nx", "```\n````\n## h"])
def test_the_changelog_reader_sees_the_same_fences(text):
    lines, _open = changelog_sections.outside_fences(text)
    assert {n for n, (_line, markdown) in enumerate(lines, 1) if markdown} == md_fence.unfenced(text.split("\n"))

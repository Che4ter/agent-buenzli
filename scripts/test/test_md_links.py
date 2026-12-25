"""Markdown link checks: relative links and GitHub blob links must name existing paths.

Scope: tracked *.md outside evidence/, core/templates/ (their links target the consumer repo),
fixtures and the kept old plugin folders of `scripts/held_back.py` (only while the install-source pin
is the placeholder: byte copies of an older public tree). Fenced code blocks and code spans are skipped. Stdlib only. The link reader and the
resolver are the export scan's (`scripts/denylist-scan`: link_targets, dead_link) and the fence tracker is
`scripts/md_fence.py`, which the export strip and the scan use too, so this test and the export agree on what a broken
link is.
"""

import importlib.machinery
import importlib.util
import json
import os
import re
import subprocess
import sys

import held_back
import md_fence
import pytest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
FIXTURES = os.path.join(HERE, "fixtures", "md_links")


def load(name):
    loader = importlib.machinery.SourceFileLoader(name.replace("-", "_"), os.path.join(REPO, "scripts", name))
    spec = importlib.util.spec_from_loader(loader.name, loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


SCAN = load("denylist-scan")
BLOB = re.compile(r"https://github\.com/Che4ter/agent-buenzli/blob/main/([^\s)>\]\"'`#?]+)")
EXCLUDED_PREFIXES = ("evidence/", "core/templates/")


def tracked(root):
    out = subprocess.run(["git", "-C", root, "ls-files", "-z"], check=True, capture_output=True, text=True).stdout
    return [p for p in out.split("\0") if p]


def in_scope(path):
    return not path.startswith(EXCLUDED_PREFIXES) and "/fixtures/" not in "/" + path


def read(root, path):
    with open(os.path.join(root, path), encoding="utf-8") as fh:
        return fh.read()


def broken_relative_links(root, files):
    held = held_back.held_back_folders(root)
    """Return "file:line: target" for each relative link whose path does not exist."""
    broken = []
    for path in files:
        if not path.endswith(".md") or not in_scope(path) or held_back.inside(path, held):
            continue
        full = os.path.join(os.path.abspath(root), path)
        lines = read(root, path).splitlines()
        for n in sorted(md_fence.unfenced(lines)):
            for target in SCAN.link_targets(lines[n - 1]):
                if SCAN.dead_link(full, target, os.path.abspath(root)):
                    broken.append(f"{path}:{n}: {target}")
    return broken


def broken_blob_links(root, files):
    held = held_back.held_back_folders(root)
    """Return "file:line: path" for each repo blob link naming an untracked path (directories too)."""
    known = set(files)
    broken = []
    for path in files:
        if not in_scope(path) or path.startswith("evidence/") or held_back.inside(path, held):
            continue
        full = os.path.join(root, path)
        if not os.path.isfile(full):
            continue
        try:
            text = read(root, path)
        except (UnicodeDecodeError, OSError):
            continue
        for n, line in enumerate(text.splitlines(), 1):
            for target in BLOB.findall(line):
                target = target.rstrip(".,;:")
                if target not in known:
                    broken.append(f"{path}:{n}: {target}")
    return broken


def fixture_root(tmp_path, name):
    """Copy fixtures/md_links/<name> into a throwaway git repo and return it."""
    root = tmp_path / name
    src = os.path.join(FIXTURES, name)
    for dirpath, _dirs, names in os.walk(src):
        for fname in names:
            rel = os.path.relpath(os.path.join(dirpath, fname), src)
            dest = root / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            with open(os.path.join(dirpath, fname), "rb") as fh:
                dest.write_bytes(fh.read())
    subprocess.run(["git", "-C", str(root), "init", "-q"], check=True)
    subprocess.run(["git", "-C", str(root), "add", "-A"], check=True)
    return str(root)


def test_tree_relative_links_resolve():
    assert broken_relative_links(REPO, tracked(REPO)) == []


def test_tree_github_blob_links_resolve():
    assert broken_blob_links(REPO, tracked(REPO)) == []


def held_back_root(tmp_path, sha):
    """A throwaway repo whose catalogue keeps an old plugin folder (`old/`) with a dead link, and a doc with one."""
    root = tmp_path / ("held-" + sha[:1])
    (root / ".claude-plugin").mkdir(parents=True)
    (root / "harnesses").mkdir()
    (root / "old").mkdir()
    (root / "docs").mkdir()
    (root / ".claude-plugin" / "marketplace.json").write_text(
        '{ "name": "m", "plugins": [ { "name": "old", "source": "./old" } ] }\n'
    )
    (root / "harnesses" / "install-source.json").write_text('{ "sha": "' + sha + '" }\n')
    (root / "old" / "README.md").write_text("[gone](../codex/README.md)\n")
    (root / "docs" / "a.md").write_text("[gone](missing.md)\n")
    subprocess.run(["git", "-C", str(root), "init", "-q"], check=True)
    subprocess.run(["git", "-C", str(root), "add", "-A"], check=True)
    return str(root)


def test_kept_old_plugin_folders_are_out_of_scope(tmp_path):
    root = held_back_root(tmp_path, "0" * 40)
    assert broken_relative_links(root, tracked(root)) == ["docs/a.md:1: missing.md"]


def test_with_a_real_pin_the_old_folder_is_checked(tmp_path):
    root = held_back_root(tmp_path, "1" * 40)
    assert broken_relative_links(root, tracked(root)) == [
        "docs/a.md:1: missing.md",
        "old/README.md:1: ../codex/README.md",
    ]


def test_hit_broken_relative_link_reported(tmp_path):
    root = fixture_root(tmp_path, "broken_relative")
    found = broken_relative_links(root, tracked(root))
    assert found == ["docs/guide.md:3: missing.md", "docs/guide.md:4: ../nowhere/x.md#frag"]


def test_hit_broken_blob_link_reported(tmp_path):
    root = fixture_root(tmp_path, "broken_blob")
    found = broken_blob_links(root, tracked(root))
    assert found == ["README.md:3: gone/away.md", "README.md:5: sub"]


def test_non_hit_anchor_and_url_links_ignored(tmp_path):
    root = fixture_root(tmp_path, "ignored_links")
    assert broken_relative_links(root, tracked(root)) == []
    assert broken_blob_links(root, tracked(root)) == []


def test_non_hit_link_inside_code_fence_ignored(tmp_path):
    root = fixture_root(tmp_path, "fenced")
    assert broken_relative_links(root, tracked(root)) == []


def test_a_long_fence_is_not_closed_by_a_shorter_inner_fence(tmp_path):
    """A four-backtick block holding a three-backtick line stays open until its own closing run."""
    root = tmp_path / "long_fence"
    (root / "docs").mkdir(parents=True)
    (root / "docs" / "a.md").write_text(
        "````\n```\n[x](inside-the-block.md)\n````\n[y](after-the-block.md)\n", encoding="utf-8"
    )
    subprocess.run(["git", "-C", str(root), "init", "-q"], check=True)
    subprocess.run(["git", "-C", str(root), "add", "-A"], check=True)
    assert broken_relative_links(str(root), tracked(str(root))) == ["docs/a.md:5: after-the-block.md"]


def test_a_fence_line_itself_holds_no_link(tmp_path):
    (tmp_path / "a.md").write_text("~~~ [x](info-string.md)\n~~~\n", encoding="utf-8")
    assert broken_relative_links(str(tmp_path), ["a.md"]) == []


with open(os.path.join(FIXTURES, "code_spans.json"), encoding="utf-8") as fh:
    CODE_SPANS = json.load(fh)


@pytest.mark.parametrize("case", CODE_SPANS, ids=lambda c: c["name"])
def test_a_code_span_holds_no_link(case, tmp_path):
    """One case table for both readers: this test's and the export scan's dead-link rule."""
    doc = tmp_path / "a.md"
    doc.write_text(case["line"] + "\n", encoding="utf-8")
    subprocess.run(["git", "-C", str(tmp_path), "init", "-q"], check=True)
    subprocess.run(["git", "-C", str(tmp_path), "add", "-A"], check=True)
    want = case["targets"]
    assert broken_relative_links(str(tmp_path), ["a.md"]) == [f"a.md:1: {t}" for t in want]
    hits = SCAN.scan_data(doc.read_bytes(), "a.md", [], links=(str(doc), str(tmp_path)))
    assert [n for n, _ in hits] == ([1] if want else [])


def test_templates_excluded(tmp_path):
    root = fixture_root(tmp_path, "templates")
    assert broken_relative_links(root, tracked(root)) == []


if __name__ == "__main__":
    sys.exit(pytest.main([__file__]))


def test_sibling_adds_the_scripts_folder_to_the_path_once(monkeypatch):
    folder = os.path.join(REPO, "scripts")
    monkeypatch.setattr(sys, "path", [p for p in sys.path if p != folder])
    SCAN.sibling("md_fence")
    SCAN.sibling("held_back")
    assert sys.path.count(folder) == 1

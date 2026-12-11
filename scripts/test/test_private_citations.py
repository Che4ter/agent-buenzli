"""Public text never cites a private document (N7).

Scope: every tracked file except evidence/, export/ and .superpowers/, and in CHANGELOG.md only
the text above the first released heading (released sections keep their wording). A citation such
as "design 7.2" or "review section 3" points at a document the public copy does not hold; the
text must name the public place that holds the content, or give the reason in plain words.
This file is excluded from the scan (it holds the patterns).
"""

import os
import re
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
SELF = "scripts/test/test_private_citations.py"
SKIP_PREFIXES = ("evidence/", "export/", ".superpowers/")

PATTERNS = [
    re.compile(r"\bdesign (P6b )?§?\d+(\.\d+)*[a-z]?\b", re.I),
    re.compile(r"\breview (section|§) ?\d+", re.I),
    re.compile(r"\bdetection table\b", re.I),
    re.compile(r"\breview rec \d+", re.I),
    re.compile(r"P6b design", re.I),
]


def _files():
    out = subprocess.run(["git", "ls-files", "-z"], cwd=ROOT, capture_output=True, check=True).stdout.decode()
    for rel in filter(None, out.split("\0")):
        if rel == SELF or rel.startswith(SKIP_PREFIXES):
            continue
        yield rel


def _lines(rel):
    path = ROOT / rel
    if not path.is_file():
        return
    try:
        text = path.read_text(encoding="utf-8")
    except (UnicodeDecodeError, OSError):
        return
    lines = text.splitlines()
    if rel == "CHANGELOG.md":
        for i, line in enumerate(lines):
            if line.startswith("## ") and "(unreleased)" not in line:
                lines = lines[:i]
                break
    yield from enumerate(lines, 1)


def test_no_private_document_citation():
    hits = []
    for rel in _files():
        for n, line in _lines(rel):
            if any(p.search(line) for p in PATTERNS):
                hits.append(f"{rel}:{n}")
    assert not hits, "private document cited in public text:\n" + "\n".join(hits)


# Consumer-delivered text never names a repo-internal path bare (final rc.3 review I1). A consumer
# project has no `core/` or `stacks/` folder of the playbook, so the agent reading the text could
# not open the file; the text links it on GitHub instead (`[core/x.md](https://github.com/...)`).
# Scanned: the files that reach a consumer as text an agent reads: the generated rules (core and
# stack rule files, the stack modules), the skills (core, stack and Codex-only), the hook texts of
# the stack.toml files (comment lines are builder notes, not shipped), the Credo check sources
# (explanations and messages; `mix credo explain` prints them) and the workflow templates a
# project copies. The rule folders' README files and the Mix tasks' docs about the playbook
# checkout are maintainer text and are not scanned.
BARE_PATH = re.compile(r"(?<![\w/.:-])(?:core|stacks)/[\w.-]+(?:/[\w.#-]+)*")
LINKED = re.compile(r"\[[^\]]*\]\(https?://[^)]*\)")
URL = re.compile(r"https?://\S+")
ORIGIN = re.compile(r"^<!-- (?:core|stacks)/\S+ · ")  # a rule file's own origin line
CONSUMER_GLOBS = (
    "core/rules/core-*.md",
    "stacks/*/rules/*.md",
    "stacks/*/modules/*.md",
    "core/skills/*/**/*.md",
    "stacks/*/skills/*/**/*.md",
    "harnesses/codex/manifests/*/skills/**/*.md",
    "core/stack.toml",
    "stacks/*/stack.toml",
    "stacks/elixir/checks/lib/buenzli/credo/**/*.ex",
    "harnesses/claude/templates/workflow/*",
)
# (file, path): a bare path that names a value, not a file to read. rules-migrate reads the
# `playbook_file` field of `buenzli rules compare`, whose values are playbook paths.
BARE_PATH_ALLOWED = {("core/skills/rules-migrate/SKILL.md", "stacks/elixir/")}


def _consumer_files():
    seen = set()
    for pattern in CONSUMER_GLOBS:
        for path in sorted(ROOT.glob(pattern)):
            rel = path.relative_to(ROOT).as_posix()
            if path.is_file() and not rel.endswith("/README.md") and rel not in seen:
                seen.add(rel)
                yield rel


def bare_repo_paths(rel, text):
    """The (line, path) pairs of bare `core/…` or `stacks/…` paths in text of file rel."""
    hits = []
    for n, line in enumerate(text.splitlines(), 1):
        if ORIGIN.match(line) or (rel.endswith(".toml") and line.lstrip().startswith("#")):
            continue
        rest = URL.sub("", LINKED.sub("", line))
        for m in BARE_PATH.finditer(rest):
            if rest[m.end() : m.end() + 1] == "<":  # a placeholder form, `core/rules/core-<x>.md`
                continue
            path = m.group(0) + ("/" if rest[m.end() : m.end() + 1] == "/" else "")
            if (rel, path) not in BARE_PATH_ALLOWED:
                hits.append((n, path))
    return hits


def test_bare_repo_path_finder():
    assert bare_repo_paths("a.md", "see `core/process/checks.md` first") == [(1, "core/process/checks.md")]
    assert bare_repo_paths("a.md", "(stacks/elixir/checks/README.md, x)") == [(1, "stacks/elixir/checks/README.md")]
    linked = "see [core/process/checks.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/process/checks.md)"
    assert bare_repo_paths("a.md", linked) == []
    assert bare_repo_paths("a.js", "(https://github.com/Che4ter/agent-buenzli/blob/main/core/process/checks.md)") == []
    assert bare_repo_paths("a.md", "<!-- core/rules/core-spec.md · loads on specs -->") == []
    assert bare_repo_paths("a.md", "`core/rules/core-<x>.md` needs") == []
    assert bare_repo_paths("a.md", "lib/core/x.ex and deps/stacks/y") == []
    assert bare_repo_paths("s.toml", "# see core/process/x.md") == []
    assert bare_repo_paths("s.toml", 'fix = "read core/process/x.md"') == [(1, "core/process/x.md")]


def test_no_bare_repo_path_in_consumer_text():
    files = list(_consumer_files())
    assert any(f.startswith("core/rules/") for f in files) and any(f.endswith(".ex") for f in files)
    hits = [
        f"{rel}:{n}: {path}"
        for rel in files
        for n, path in bare_repo_paths(rel, (ROOT / rel).read_text(encoding="utf-8"))
    ]
    assert not hits, "bare repo path in consumer text (link it on GitHub instead):\n" + "\n".join(hits)


# The binary's own text and the embedded templates also reach a consumer: the `--help` output of
# every subcommand (the built binary, found in BUENZLI_BIN as `scripts/check` exports it) and the
# docs templates that core/templates/embed.go embeds. Go comments are not consumer text and are
# not scanned.
HELP_COMMANDS = (
    [],
    ["version"],
    ["explain"],
    ["setup"],
    ["fetch-rules"],
    ["spec-check"],
    ["docs"],
    ["docs", "inventory"],
    ["docs", "check"],
    ["docs", "template"],
    ["rules"],
    ["rules", "compare"],
)


def embedded_templates():
    text = (ROOT / "core/templates/embed.go").read_text(encoding="utf-8")
    return sorted(re.findall(r"^//go:embed (\S+)$", text, re.M))


def test_embedded_templates_found():
    names = embedded_templates()
    assert "reference-spec.md" in names and len(names) >= 8


def test_no_bare_repo_path_in_embedded_templates():
    hits = [
        f"core/templates/{name}:{n}: {path}"
        for name in embedded_templates()
        for n, path in bare_repo_paths(name, (ROOT / "core/templates" / name).read_text(encoding="utf-8"))
    ]
    assert not hits, "bare repo path in an embedded template (link it on GitHub instead):\n" + "\n".join(hits)


def test_no_bare_repo_path_in_help_output():
    binary = os.environ.get("BUENZLI_BIN")
    if not binary:
        pytest.skip("BUENZLI_BIN not set (scripts/check builds the binary and exports it)")
    hits = []
    for cmd in HELP_COMMANDS:
        run = subprocess.run([binary, *cmd, "--help"], capture_output=True, text=True, timeout=30)
        for n, path in bare_repo_paths("help.txt", run.stdout + run.stderr):
            hits.append(f"buenzli {' '.join(cmd)} --help:{n}: {path}")
    assert not hits, "bare repo path in --help output (link it on GitHub instead):\n" + "\n".join(hits)

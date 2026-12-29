"""Public text never cites a private document (N7).

Scope: every tracked file except evidence/, export/ and .superpowers/, and in CHANGELOG.md only
the text above the first released heading (released sections keep their wording). A citation such
as "design 7.2" or "review section 3" points at a document the public copy does not hold; the
text must name the public place that holds the content, or give the reason in plain words.
This file is excluded from the scan (it holds the patterns).
"""

import fnmatch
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
BARE_PATH_ALLOWED = {
    ("core/skills/rules-migrate/SKILL.md", "stacks/elixir/"),
    ("core/skills/rules-migrate/preview.md", "stacks/elixir/"),
}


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


# Private ledgers and plan files by name. The ledger file name alone is a normal project path (a
# template offers it), so only a numbered entry or the "real-install check" form is a citation.
LEDGER = re.compile(r"\bOWNER-QUESTIONS(\.md)?(,? \d|, real-install)")
PLAN_FILE = re.compile(r"\bp\d+[a-z]?-[\w-]+\.md\b", re.I)
# The two decision records that name their evidence files (as maintainers' evidence).
PLAN_FILE_ALLOWED = (
    "docs/decisions/0006-one-go-binary.md",
    "docs/decisions/0007-release-pipeline-and-install-source.md",
)


def private_name_lines(rel, text):
    """The line numbers of text (file rel) that name a private ledger entry or plan file."""
    patterns = [LEDGER] if rel in PLAN_FILE_ALLOWED else [LEDGER, PLAN_FILE]
    return [n for n, line in enumerate(text.splitlines(), 1) if any(p.search(line) for p in patterns)]


def test_private_name_reader():
    text = (
        "(OWNER-QUESTIONS 27)\n(OWNER-QUESTIONS.md 37)\nOWNER-QUESTIONS, 4\n(OWNER-QUESTIONS.md, real-install check)\n"
        "see p2-install-source.md\nP6b-design.md\n"
        "docs/plans/OWNER-QUESTIONS.md>\nstep-2-source.md\np2p.md\n"
    )
    assert private_name_lines("x.md", text) == [1, 2, 3, 4, 5, 6]
    assert private_name_lines(PLAN_FILE_ALLOWED[0], "p2-verify.md\nOWNER-QUESTIONS 4") == [2]


def test_no_private_ledger_or_plan_name():
    hits = [
        f"{rel}:{n}" for rel in _files() for n in private_name_lines(rel, "\n".join(line for _, line in _lines(rel)))
    ]
    assert not hits, "private ledger or plan file named in public text (say the point in words):\n" + "\n".join(hits)


# A README the reader of delivered text does not have: the playbook folder around a rule file is
# not in a consumer project. A README with its folder path is a different case (an origin line
# names it for whoever copies the file by hand); a link is removed before the search. A section
# pointer (`README "Tools"`, `the README section X`) is a hit too, except of the "package README",
# which a consumer has in deps/ with the Mix package.
MISSING_README = re.compile(
    r"(?<![\w/.-])README\.md\b|(?<![\w-])\.\./README\.md\b|\bstack README\b"
    r'|(?<![\w/.-])(?<!package )README(?:,? ["\u201c]|,? section\b)'
)


def missing_readme_lines(rel, text):
    """The line numbers of delivered text (file rel) that point at a README the reader lacks."""
    return [
        n
        for n, line in enumerate(text.splitlines(), 1)
        if not (rel.endswith(".toml") and line.lstrip().startswith("#"))
        and MISSING_README.search(URL.sub("", LINKED.sub("", line)))
    ]


def test_missing_readme_finder():
    text = (
        'see ../README.md\n<!-- a.md · see ../../README.md -->\nthe stack README, "Tools"\n(README.md, "Markers")\n'
        "see `stacks/x/rules/README.md`\n`docs/README.md` and docs-README.md\n"
        "[Tools](https://github.com/o/r/blob/main/stacks/x/README.md#tools)\n[package README](https://x.test/a)\n"
        '(README "Exemptions and markers")\n(README section CI, https://x.test/a)\nthe README, section "CI"\n'
        'the package README, "Markers"\n'
    )
    assert missing_readme_lines("a.md", text) == [1, 2, 3, 4, 9, 10, 11]
    assert missing_readme_lines("s.toml", '# see README.md\nfix = "README.md"') == [2]


def test_no_missing_readme_in_delivered_text():
    hits = [
        f"{rel}:{n}"
        for rel in _consumer_files()
        for n in missing_readme_lines(rel, (ROOT / rel).read_text(encoding="utf-8"))
    ]
    hits += [
        f"core/templates/{name}:{n}"
        for name in embedded_templates()
        for n in missing_readme_lines(name, (ROOT / "core/templates" / name).read_text(encoding="utf-8"))
    ]
    assert not hits, "delivered text points at a README the reader lacks (link it on GitHub):\n" + "\n".join(hits)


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


# Private plan, task and finding ids stay out of public non-Go text. The Go twin is `privateID` in
# core/go/guards/guards_test.go (TestNoPrivateIDsInComments); keep the two one grammar. The ids
# point at documents the public copy does not hold, so the text gives the reason in words.
PRIVATE_ID = re.compile(r"\bP[0-9][a-zA-Z]?(-[0-9]+)?\b|\bTask [0-9]+\b|\b(FR|IDIOM|AFTER|O)-[0-9]+\b", re.ASCII)
# History kept as written (path glob: reason).
HISTORY_ALLOW = {
    "stacks/*/CHANGELOG.md": "released stack history keeps its wording",
    "docs/decisions/*": "decision records are history",
    "docs/roadmap.md": "the roadmap names its phases",
    "docs/product/decisions.md": "decision headings keep the owner-ruling ids as decided",
}
# Where an id is example data, not a citation (path glob: reason).
EXAMPLE_ALLOW = {
    "core/templates/reference-spec.md": "the `### Task N:` headings of the template",
    "stacks/elixir/hooks/specresolve/testdata/**": "spec fixtures with `### Task N:` headings",
    "harnesses/test/fixtures/golden/spec_phase/*.json": "plan text inside golden hook payloads",
    "scripts/test/workflow-template-test.sh": "plan ids in the anchored-match example",
    "harnesses/claude/templates/workflow/wf-status.mjs": "plan ids in the anchored-match example",
    "core/process/overnight-workflow.md": "plan ids in the anchored-match example",
}


def private_id_lines(rel, text):
    """The line numbers of text (file rel) that name a private id."""
    return [n for n, line in enumerate(text.splitlines(), 1) if PRIVATE_ID.search(line)]


def _exported_files():
    """The exported paths: the private repo's export manifest, or, in the public repo (which has no
    manifest, being the export itself), every tracked file."""
    manifest = ROOT / "export/manifest.txt"
    if manifest.is_file():
        return manifest.read_text(encoding="utf-8").splitlines()
    out = subprocess.run(["git", "ls-files"], cwd=ROOT, capture_output=True, text=True, check=True).stdout
    return out.splitlines()


def _manifest_text_files():
    for line in _exported_files():
        if line and not line.startswith("#") and line != "SELF" and line != SELF and not line.endswith(".go"):
            yield line


def _glob_match(rel, pattern):
    return fnmatch.fnmatchcase(rel, pattern)  # whole repo-relative path; `*` and `**` both cross folders


def test_private_id_reader(tmp_path):
    f = tmp_path / "x.txt"
    f.write_text(
        "checked in the P0 spike\na Task 4 review\nFR-20\nP6D-1\nO-7\nP256 curve\nTaskRunner 4\nFR-x\nISO-8601\n",
        encoding="utf-8",
    )
    assert private_id_lines("x.txt", f.read_text(encoding="utf-8")) == [1, 2, 3, 4, 5]


def test_no_private_phase_id_in_public_text():
    hits, used = [], set()
    allow = {**HISTORY_ALLOW, **EXAMPLE_ALLOW}
    for rel in _manifest_text_files():
        found = private_id_lines(rel, "\n".join(line for _, line in _lines(rel)))
        if not found:
            continue
        pats = [p for p in allow if _glob_match(rel, p)]
        used.update(pats)
        if not pats:
            hits.extend(f"{rel}:{n}" for n in found)
    unused = sorted(set(allow) - used)
    assert not unused, "allow-list entries that match no hit:\n" + "\n".join(unused)
    assert not hits, "private plan/task/finding id in public text (say the reason in words):\n" + "\n".join(hits)

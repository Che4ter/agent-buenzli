"""The forms and cross-references the rule texts name stay current.

A rule that names `errors.As` also names `errors.AsType` (Go 1.26), the form `go fix` writes.
A design file that sends a change without screens to SPEC-01 also names SPEC-10, which takes
its place with `[spec] ui = false`.
Corrected rule lines keep the token of their fix; the README quotes no heading that is gone
and its sample rule line equals the rule file's.
Stdlib only plus pytest.
"""

import re
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]

# One token per corrected rule line: without it the line is back to its old advice.
CORRECTED_LINES = [
    ("GOCONC-22", "WithoutCancel"),
    ("GOCONC-23", "ResponseHeaderTimeout"),
    ("GO-52", "Go 1.27"),
    ("GO-53", "200"),
    ("GO-24", "encoding/json/v2"),
    ("GOTEST-14", "NewTestServer"),
    ("GOERR-16", "cause (the wrapped error becomes part of your API)"),
    ("GO-32", "in a package with generated files, put the package comment in `doc.go`"),
]

# Headings the cited pages no longer have, as the README quotes a section.
OLD_HEADINGS = ['"Supporting packages"', '"Funcs and Methods"', '"Consts and Vars"']

# A rule line or a numbered line of a digest.
RULE_LINE = re.compile(r"^(- \*\*[A-Z0-9]+-\d+\*\*|\d+\. )")


def lines_without(paths, needed, wanted):
    return [
        f"{path.relative_to(ROOT)}:{number}"
        for path in paths
        for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1)
        if needed.search(line) and wanted not in line
    ]


def go_rule_files():
    paths = sorted((ROOT / "stacks" / "go").glob("*/*.md"))
    rules = [p for p in paths if p.parent.name in ("rules", "modules")]
    assert rules, "no Go rule files found"
    return rules


def test_errors_as_names_astype():
    # `As` alone is the short form of a line that names `Is` beside it.
    named = re.compile(RULE_LINE.pattern + r".*(errors\.As\b|`As`)")
    bad = lines_without(go_rule_files(), named, "AsType")
    assert not bad, f"errors.As without errors.AsType: {bad}"


@pytest.mark.parametrize("design", sorted((ROOT / "stacks").glob("*/rules/design.md")), ids=lambda path: path.parts[-3])
def test_design_file_names_spec_10(design):
    bad = lines_without([design], re.compile(r"\bSPEC-01\b"), "SPEC-10")
    assert not bad, f"SPEC-01 without SPEC-10: {bad}"


@pytest.mark.parametrize("rule_id,token", CORRECTED_LINES)
def test_corrected_line_keeps_its_fix(rule_id, token):
    found = [
        line
        for path in go_rule_files()
        for line in path.read_text(encoding="utf-8").splitlines()
        if line.startswith(f"- **{rule_id}** ")
    ]
    assert len(found) == 1, f"{rule_id}: {len(found)} rule lines"
    assert token in found[0], f"{rule_id} without {token}"


def test_readme_cites_current_headings():
    text = (ROOT / "stacks" / "go" / "README.md").read_text(encoding="utf-8")
    bad = [heading for heading in OLD_HEADINGS if heading in text]
    assert not bad, f"headings the pages no longer have: {bad}"


def test_pointer_file_holds_no_rule():
    # The file keeps its name (output names are a contract); its content lives in id'd rules.
    path = ROOT / "stacks" / "elixir" / "rules" / "writing-better-phoenix-code.md"
    text = path.read_text(encoding="utf-8")
    assert len(text.encode("utf-8")) < 1000
    numbered = [line for line in text.splitlines() if re.match(r"\d+\. ", line)]
    assert not numbered, f"numbered items: {numbered}"


# Instructions that left the pointer file: each needs its rule line, with this token in it.
MOVED_LINES = [
    ("LV-46", "update/2"),
    ("LV-47", "for-ok"),
    ("FP-19", "outage"),
    ("WEB-23", "bounded helper"),
    ("TEST-32", "async: true"),
    ("TEST-32", "DDL"),
    ("TEST-32", "or use a database"),
    ("OTP-22", "every `:exit`"),
]


@pytest.mark.parametrize("rule_id, token", MOVED_LINES, ids=[f"{r}-{t}" for r, t in MOVED_LINES])
def test_moved_instruction_has_its_rule_line(rule_id, token):
    paths = sorted((ROOT / "stacks" / "elixir" / "rules").glob("*.md"))
    lines = [
        line
        for path in paths
        for line in path.read_text(encoding="utf-8").splitlines()
        if line.startswith(f"- **{rule_id}** ")
    ]
    assert len(lines) == 1 and token in lines[0], f"{rule_id} without {token!r}: {lines}"


# Core rule wording a review restored: without the token the line reads another way.
CORE_LINES = [
    ("core-input.md", "INPUT-03", "is the client check only for a limit in that unit"),
    ("core-writes.md", "WRITE-07", "as WRITE-04, with the parent deleted"),
]


@pytest.mark.parametrize("name, rule_id, token", CORE_LINES, ids=[rule_id for _, rule_id, _ in CORE_LINES])
def test_core_line_keeps_its_wording(name, rule_id, token):
    text = (ROOT / "core" / "rules" / name).read_text(encoding="utf-8")
    lines = [line for line in text.splitlines() if line.startswith(f"- **{rule_id}** ")]
    assert len(lines) == 1 and token in lines[0], f"{rule_id} without {token!r}: {lines}"


# Elixir lines whose words were cut: each keeps its exceptions, markers and API names.
SHORTENED_LINES = [
    (
        "security-web.md",
        "- **WEB-12** ",
        [
            "`:filter_parameters`",
            "`<name>=`",
            '`"password%5D"`',
            "Logger filter",
            "`handle_event/3` wrapper does not help",
            "FP-15",
            "CFG-06",
        ],
    ),
    (
        "security-web.md",
        "- **WEB-18** ",
        ["same code path", "after the response", "AUTHGEN-02", "enumeration by timing"],
    ),
    (
        "security-web.md",
        "- **WEB-22** ",
        [
            "`'unsafe-inline'`",
            "CSSOM",
            '`setAttribute("style", ...)`',
            "`el.style.cssText = ...`",
            "inline-style-ok",
            "NoInlineStyle",
        ],
    ),
    ("liveview.md", "- **LV-16** ", ["`at: -1`", "`at: 0`", "usage-rules", "`stream_delete`"]),
    (
        "liveview.md",
        "- **LV-18** ",
        ["for-key-ok", "slot", "outer loop's variable", "filter in the assign", "ForWithoutKey"],
    ),
    (
        "liveview.md",
        "- **LV-29** ",
        [
            "server-rendered `id`",
            "CFG-14",
            "`.claude/rules/assets-js.md`",
            "`.heex`",
            "apply to a colocated hook's script too",
        ],
    ),
    ("liveview.md", "- **LV-35** ", ["`JS.pop_focus()`", "exactly once", "`dispatch: :before`", "Escape"]),
    (
        "liveview.md",
        "- **LV-37** ",
        ["`Phoenix.Router.route_info/4`", "private socket fields", "`push_navigate`", "logo links"],
    ),
    ("liveview.md", "- **LV-38** ", ["`FunctionClauseError`", "`UndefinedFunctionError`", "`false`"]),
    (
        "liveview.md",
        "- **LV-39** ",
        ["ignores the event", "never crashes on a late or forged event", "nothing is written"],
    ),
    ("liveview.md", "- **LV-43** ", ["FP-11", "TEST-12", "actor check", "lost broadcast"]),
    ("liveview.md", "- **LV-45** ", ["this user's own actions", "TEST-20", "TEST-26", "real browser"]),
    (
        "elixir.md",
        "- **ELX-01** ",
        ["`_ =`", "no caller passes", "upstream", "real precondition", "--warnings-as-errors"],
    ),
    (
        "liveview.md",
        "- **LV-34** ",
        ["`mix buenzli.gen.form`", "skipped test", "`get_x!(scope, id)`", "`mix phx.gen.live`", "SEC-01", "SEC-02"],
    ),
    (
        "elixir.md",
        "- **ELX-05** ",
        ["`strict:`", "`Mix.raise/1`", "non-zero exit", "whole data set"],
    ),
    (
        "elixir.md",
        "- **ELX-06** ",
        ["`dynamic()`", "gradual-set-theoretic-types.md", "recorded decision", "does the gate still run Dialyzer"],
    ),
    (
        "elixir.md",
        "- **ELX-07** ",
        [
            "STRUCT-01",
            "STRUCT-03",
            "SEC-01",
            "archived, deleted, private",
            "cross_context_boundaries.md",
            "join",
            "preload",
            "does a module outside the context",
        ],
    ),
    (
        "unsafe-apis.md",
        "- **UNSAFE-02** ",
        [
            "rescue-ok",
            "unsafe-ok",
            "parser, NIF or job",
            "closing paren",
            "`fn`",
            "A marker without a reason does not exempt",
            "stale entry",
        ],
    ),
    ("digest.md", "19. ", ["for-key-ok", "row id", "never a label or content", "`render/1`", "LV-18"]),
    ("digest.md", "10. ", ["every list query is bounded", "every paged or latest query", "ECTO-24"]),
    (
        "digest.md",
        "27. ",
        ["decompression", "rescue-ok", "`mix credo explain <Check>`", "baselines only fall", "UNSAFE-02"],
    ),
]


# The same for the Go lines.
GO_SHORTENED_LINES = [
    (
        "errors.md",
        "- **GOERR-04** ",
        [
            "documented never to fail",
            "`http.ResponseWriter` after the headers are sent",
            "static type",
            "`*strings.Builder`",
            "`*bytes.Buffer`",
            "`hash.Hash`",
            "interface embedding it",
            "not an `io.Writer` that may hold one",
            "`os.Stdout` or `os.Stderr`",
            "stdout or stderr writer a command's entry function receives in their place",
            "helper it passes it to",
            "never a file or network writer",
            "`Close` of a file opened read-only",
            "SA4006",
        ],
    ),
    (
        "code.md",
        "- **GO-08** ",
        [
            "exported writable variables",
            "extension-point registry of GO-09",
            "service locators or singletons",
            "`var ErrX = errors.New(…)`",
            "no code reassigns or writes into after initialisation",
            "computed from the key alone",
            "never changed once stored",
            "bounded in number",
            "at a size cap",
            "never reset or written by tests",
            "connections, files, clients",
            "configuration, time or the environment",
            "`sync.OnceValue`",
            "`syscall.LazyDLL`",
            "`windows.LazyDLL`",
            "`NewProc`",
        ],
    ),
    (
        "errors.md",
        "- **GOERR-10** ",
        [
            "recovers in its exported entry",
            "process or goroutine boundary",
            "one per boundary",
            "fail-open isolation",
            "third-party dependency known to panic on bad input",
            "keeps the panic value",
        ],
    ),
    (
        "errors.md",
        "- **GOERR-17** ",
        [
            "Go 1.26",
            "lower `go` line",
            "does not embed `error`",
            "`%T`",
            "`io.EOF` from a `Read`",
            "not wrapped",
            "errorsas",
            "SA1032",
        ],
    ),
    (
        "security.md",
        "- **GOSEC-06** ",
        [
            "Go 1.24",
            "`os.OpenInRoot`",
            "`filepath.Rel`",
            "no one else can write below the root",
            "symlinks",
            "`filepath.Join`",
            "permission check",
            "comment at the call",
        ],
    ),
    ("api.md", "- **GO-21** ", ["second implementation or a test", "import cycle", "may return the interface"]),
    ("api.md", "- **GO-32** ", ["blank line", "DO NOT EDIT.", "`doc.go`", "ST1000", "needs review"]),
    ("code.md", "- **GO-03** ", ["generated", "`staticcheck.conf`", '`"inherit"`', "`Id`, `Url`"]),
    ("concurrency.md", "- **GOCONC-05** ", ["`context.WithCancel`", "`Start`", "only to stop those goroutines"]),
    ("concurrency.md", "- **GOCONC-18** ", ["`defer t.Stop()`", "`go 1.23`"]),
    ("digest.md", "4. ", ["derived at start", "stop its own goroutines", "Go 1.24", "GOCONC-07"]),
]


@pytest.mark.parametrize(
    "stack, name, start, tokens",
    [("elixir", *row) for row in SHORTENED_LINES] + [("go", *row) for row in GO_SHORTENED_LINES],
    ids=[s.strip("-* .") for _, s, _ in SHORTENED_LINES] + ["go " + s.strip("-* .") for _, s, _ in GO_SHORTENED_LINES],
)
def test_shortened_line_keeps_its_terms(stack, name, start, tokens):
    text = (ROOT / "stacks" / stack / "rules" / name).read_text(encoding="utf-8")
    # A rule's block: its first line and the indented text below it (UNSAFE-02 has a table of families).
    blocks = re.split(r"\n(?=- \*\*|\d+\. |#)", text)
    found = [block for block in blocks if block.startswith(start)]
    assert len(found) == 1, f"{start}: {len(found)} rules"
    missing = [token for token in tokens if token not in found[0]]
    assert not missing, f"{start}without {missing}"


# The `(policy)` legend of the Elixir files an edit of app code loads: the short form of core/rules.
POLICY_LEGEND = "`(policy)`: a project decision, not an official doc; a project overlay may differ."
LEGEND_FILES = ["ecto.md", "failure-paths.md", "liveview.md", "otp.md", "unsafe-apis.md"]


@pytest.mark.parametrize(
    "stack, name", [("elixir", name) for name in LEGEND_FILES] + [("go", "api.md"), ("go", "errors.md")]
)
def test_policy_legend_is_short(stack, name):
    text = (ROOT / "stacks" / stack / "rules" / name).read_text(encoding="utf-8")
    lines = [line for line in text.splitlines() if line.startswith("`(policy)`")]
    assert len(lines) == 1 and lines[0].startswith(POLICY_LEGEND), lines


# Words that told a reason or a fact twice on those lines: they do not come back.
CUT_WORDS = [
    ("digest.md", "the authoritative list for a check"),
    ("digest.md", "instead of inventing a key"),
    ("elixir.md", "a defensive clause for a shape no caller passes"),
    ("elixir.md", "the task with defaults (the"),
    ("elixir.md", "a call that breaks a spec"),
    ("elixir.md", "other than a context joining or preloading"),
    ("liveview.md", "an upstream usage-rules line that says"),
    ("liveview.md", "and does not compile on a slot"),
    ("liveview.md", "it does not load by path"),
    ("liveview.md", "`current_scope` first in every context call"),
    ("liveview.md", "each a failed live join"),
    ("liveview.md", "when the control is used"),
    ("liveview.md", "*prevents* a crash, or a write"),
    ("liveview.md", "a change whose pieces"),
    ("liveview.md", "LiveView keeps a focused input's value"),
    ("security-web.md", "so the response time does not reveal"),
    ("security-web.md", "and they break when a CSP"),
    ("security-web.md", "Secrets therefore never reach a log"),
    ("unsafe-apis.md", "two slots like `unsafe-ok`"),
    ("unsafe-apis.md", "two families"),
    ("unsafe-apis.md", "details in the sources file"),
]


@pytest.mark.parametrize("name, words", CUT_WORDS, ids=[f"{name}-{words}" for name, words in CUT_WORDS])
def test_cut_words_stay_cut(name, words):
    assert words not in (ROOT / "stacks" / "elixir" / "rules" / name).read_text(encoding="utf-8")


GO_CUT_WORDS = [
    ("code.md", "is not mutable state; nor is"),
    ("code.md", "add the project's own initialisms"),
    ("code.md", "commands as GO-45 places them"),
    ("api.md", "returning the named results"),
    ("api.md", "a contract, not history"),
    ("errors.md", "documented never to return an error"),
    ("errors.md", "their testable form"),
    ("errors.md", "the package that raised it"),
    ("concurrency.md", "the collector reclaims"),
    ("concurrency.md", "runs only when the function returns"),
    ("concurrency.md", "declared elsewhere"),
    ("security.md", "A program whose purpose is"),
    ("digest.md", "some lines above cite"),
    ("code.md", "in one case throughout"),
    ("code.md", "short, lowercase and one word"),
    ("code.md", "holding them all"),
    ("api.md", "the methods that package calls"),
    ("api.md", "a constructor that registers into"),
    ("api.md", "more than one type satisfy this interface"),
    ("errors.md", "with a comment that says why"),
    ("errors.md", "a value whose static type is"),
    ("errors.md", "into an error or a log line"),
    ("errors.md", "turning that panic into an error"),
    ("errors.md", "since the wrapped error becomes"),
    ("errors.md", "its text or its dynamic type name"),
    ("concurrency.md", "it derives with `context.WithCancel`"),
    ("security.md", "a file name that comes from outside"),
    ("security.md", "since it is lexical"),
]


@pytest.mark.parametrize("name, words", GO_CUT_WORDS, ids=[f"{name}-{words}" for name, words in GO_CUT_WORDS])
def test_go_cut_words_stay_cut(name, words):
    assert words not in (ROOT / "stacks" / "go" / "rules" / name).read_text(encoding="utf-8")


# The root README shows one rule "as the agent receives it": the line of the rule file, whole.
def test_readme_sample_rule_is_the_rule_line():
    start = "- **WEB-22** "
    rules, readme = (
        [line for line in (ROOT / path).read_text(encoding="utf-8").splitlines() if line.startswith(start)]
        for path in ("stacks/elixir/rules/security-web.md", "README.md")
    )
    assert len(rules) == 1 and readme == rules


# The checks a rule still announces; the ones dropped leave their rule review-only.
PLANNED_CHECKS: list[str] = []
DROPPED_CHECKS = [
    "CrossLiveSessionNavigate",
    "EmptyRejectionHandler",
    "OptionParserStrict",
    "OutlineWithoutFocusStyle",
    "TaskStartsFullApp",
    "struct in a broadcast payload",
]


def test_planned_checks_are_the_ones_still_planned():
    paths = [p for d in ("rules", "modules") for p in (ROOT / "stacks" / "elixir" / d).glob("*.md")]
    text = "".join(p.read_text(encoding="utf-8") for p in paths if p.name != "README.md")
    assert sorted(re.findall(r"planned check: (.+?)\)\*", text)) == PLANNED_CHECKS
    assert [name for name in DROPPED_CHECKS if name in text] == []


# Model tiers: the rule line of core-spec.md and the rows of the process file that say the same.
EXPENSIVE_MISTAKES = "(concurrency, saving, merging, file formats, access)"


def test_model_tier_rule():
    text = (ROOT / "core" / "rules" / "core-spec.md").read_text(encoding="utf-8")
    lines = [line for line in text.splitlines() if line.startswith("- **SPEC-11** ")]
    assert len(lines) == 1, lines
    tokens = [
        "`(policy)`",
        "(cheap, mid, strongest)",
        "short reason",
        "how hard the task's idiom is, not by its size",
        "strongest tier where a mistake in thinking is expensive " + EXPENSIVE_MISTAKES,
        "else on the mid tier",
        "every dispatch",
        "without agents says so once",
        "working-with-agents.md",
        "*prevents*",
        "*(review: does each task name a tier and a reason that fits?)*",
    ]
    assert [token for token in tokens if token not in lines[0]] == []


def test_model_routing_table_splits_reviews_like_the_rule():
    text = (ROOT / "core" / "process" / "working-with-agents.md").read_text(encoding="utf-8")
    section = text.split("## 8. Model routing")[1].split("## 9.")[0]
    rows = {line.split("|")[1].strip(): line for line in section.splitlines() if line.startswith("| **")}
    assert "task reviews where a mistake in thinking is expensive " + EXPENSIVE_MISTAKES in rows["**Strongest**"]
    assert "first task reviews of all other tasks" in rows["**Mid**"]


def test_checks_readme_markers_name_the_ratchets():
    text = (ROOT / "stacks" / "elixir" / "checks" / "README.md").read_text(encoding="utf-8")
    markers = text.split("\n## Markers\n")[1].split("\n## ")[0]
    one_line = " ".join(markers.split())
    readers = one_line.split("pass `previous_line: false`")[0]
    readers = readers[readers.index("NoPollingTick") :]
    checks = sorted((ROOT / "stacks" / "elixir" / "checks" / "lib" / "buenzli" / "credo").glob("*.ex"))
    names = [
        "".join(part.title() for part in path.stem.split("_"))
        for path in checks
        if "previous_line: false" in path.read_text(encoding="utf-8")
    ]
    assert names, "no check reads markers with previous_line: false"
    for name in [*names, "`order_by_without_unique_last`", "`second_precision_timestamps`"]:
        assert name in readers, name
    for marker in ("`order-ok:`", "`timestamps-ok:`"):
        assert marker in one_line, marker


# A rule cites a row of the Android structure test by name; the row names its rule in the comment above it.
def structure_test_citations(texts: list[str]) -> set[tuple[str, str]]:
    cited = set()
    for text in texts:
        for rule, note in re.findall(r"^- \*\*([A-Z0-9]+-\d+)\*\*.*\*\(check: (.+?)\)\*$", text, re.M):
            cited |= {(rule, row) for row in re.findall(r"structure test (\w+)", note)}
    return cited


def structure_test_rows(template: str) -> set[tuple[str, str]]:
    rows, rule = set(), ""
    for match in re.finditer(r"^ {4}// ([A-Z0-9]+-\d+)\b|\b(?:Ban|Shape)\(\s*\"(\w+)\"", template, re.M):
        rule = match[1] or rule
        if match[2]:
            rows.add((rule, match[2]))
    return rows


def test_android_rules_and_structure_test_rows_agree():
    android = ROOT / "stacks" / "android"
    paths = [p for d in ("rules", "modules") for p in (android / d).glob("*.md") if p.name != "README.md"]
    texts = [p.read_text(encoding="utf-8") for p in paths]
    rows = structure_test_rows((android / "templates" / "StructureTest.kt").read_text(encoding="utf-8"))
    assert len(rows) >= 24
    assert structure_test_citations(texts) == rows
    assert not [p.name for p, text in zip(paths, texts, strict=True) if "planned check: " in text]

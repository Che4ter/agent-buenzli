"""The delivery table of core/process/rule-delivery.md ("Delivery per harness") lists every hook
registration of core/stack.toml and stacks/*/stack.toml; the doc and the builder input cannot drift."""

import re
import tomllib
from pathlib import Path

from build_lib import HARNESS_EVENTS

REPO = Path(__file__).resolve().parents[2]
DOC = REPO / "core" / "process" / "rule-delivery.md"
HARNESSES = ("claude", "codex")


def _expected():
    rows = set()
    for toml in [REPO / "core" / "stack.toml", *sorted((REPO / "stacks").glob("*/stack.toml"))]:
        data = tomllib.loads(toml.read_text(encoding="utf-8"))
        for hook in data.get("hooks", []):
            events = list(hook["events"])
            if hook.get("shell"):
                events.append("pre_shell")
            for harness in hook.get("harnesses", HARNESSES):
                for event in events:
                    rows.add((harness, event, hook["name"], HARNESS_EVENTS[event][harness][0]))
    return rows


def _documented():
    text = DOC.read_text(encoding="utf-8")
    section = text.split("### Delivery per harness", 1)[1]
    section = re.split(r"\n#{2,3} ", section, maxsplit=1)[0]
    rows = set()
    for line in section.splitlines():
        cells = [c.strip().strip("`") for c in line.strip().strip("|").split("|")]
        if line.startswith("|") and len(cells) >= 4 and cells[0] in HARNESSES:
            rows.add((cells[0], cells[1], cells[2], cells[3]))
    return rows


def test_delivery_table_matches_stack_toml():
    assert _documented() == _expected()


def test_delivery_section_names_both_harnesses_and_limits():
    text = DOC.read_text(encoding="utf-8")
    section = text.split("### Delivery per harness", 1)[1]
    for needle in ("10,000", "additionalContextLimit", "glob-table.json", "Codex"):
        assert needle in section


def test_documented_limits_match_stack_toml_context_limit():
    text = DOC.read_text(encoding="utf-8")
    line = next(ln for ln in text.splitlines() if ln.startswith("Written limits"))
    documented = {name: int(n) for name, n in re.findall(r"`(\w+)` (\d+)", line)}
    expected = {}
    for toml in [REPO / "core" / "stack.toml", *sorted((REPO / "stacks").glob("*/stack.toml"))]:
        for hook in tomllib.loads(toml.read_text(encoding="utf-8")).get("hooks", []):
            if "context_limit" in hook:
                expected[hook["name"]] = hook["context_limit"]
    assert documented == expected


def test_core_hooks_readme_names_every_call():
    """The hooks README next to a stack.toml names each handler the file calls: a user who sees a
    hook in dispatch.json or `buenzli explain` finds there what it does and when."""
    missing = []
    for toml in [REPO / "core" / "stack.toml", *sorted((REPO / "stacks").glob("*/stack.toml"))]:
        readme = toml.parent / "hooks" / "README.md"
        text = readme.read_text(encoding="utf-8")
        for hook in tomllib.loads(toml.read_text(encoding="utf-8")).get("hooks", []):
            if f"`{hook['call']}`" not in text:
                missing.append(f"{readme.relative_to(REPO)}: {hook['call']}")
    assert missing == []


CHARS_PER_TOKEN = 3  # a conservative bound for Markdown rule text (code and symbols run low)


def test_path_rules_budget_fits_the_codex_token_limit():
    """budget_chars counts characters, additionalContextLimit approximate tokens: the budget must
    not exceed the limit at CHARS_PER_TOKEN characters per token, else Codex cuts the injected
    text before the trailing "Read <rule file>" lines."""
    hooks = tomllib.loads((REPO / "core" / "stack.toml").read_text(encoding="utf-8"))["hooks"]
    rules = next(hook for hook in hooks if hook["name"] == "path_rules")
    assert rules["options"]["budget_chars"] <= rules["context_limit"] * CHARS_PER_TOKEN

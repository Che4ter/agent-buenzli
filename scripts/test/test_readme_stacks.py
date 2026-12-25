"""Every stack of stacks/*/ reaches the user-facing lists: the root README's table of what the
plugin does and its Adopt links, the descriptions a user sees before installing, the lists of
layer tables and tool versions for an issue, and the texts that name a stack's hooks.

A stack is a folder of stacks/; its display name is the folder name capitalised. Stdlib only plus
pytest.
"""

import json
import re
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "harnesses"))

import build_lib  # noqa: E402  # reason: the builder module, found through the path set above

STACKS = sorted(p.name for p in (ROOT / "stacks").iterdir() if p.is_dir())


def section(text: str, heading: str) -> str:
    """The body of the `## <heading>` section, up to the next `## ` heading."""
    found = re.search(rf"^## {re.escape(heading)}\n(.*?)(?=^## |\Z)", text, re.M | re.S)
    assert found, f"no section ## {heading}"
    return found.group(1)


def stacks_with_hooks() -> list[str]:
    return [s.name for s in build_lib.read_all(ROOT) if s.name in STACKS and s.hooks]


def test_every_stack_with_hooks_has_a_row():
    table = section((ROOT / "README.md").read_text(encoding="utf-8"), "What the plugin does")
    with_hooks = stacks_with_hooks()
    assert with_hooks, "no stack with hooks found"
    for stack in with_hooks:
        link = f"](stacks/{stack}/hooks/README.md)"
        assert any(link in row for row in table.splitlines() if row.startswith("|")), (
            f"README.md, 'What the plugin does': no table row for the {stack} hooks ({link})"
        )


def test_every_adopt_section_is_linked():
    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    for stack in STACKS:
        doc = ROOT / "stacks" / stack / "README.md"
        if re.search(r"^## Adopt$", doc.read_text(encoding="utf-8"), re.M):
            assert f"](stacks/{stack}/README.md#adopt)" in readme, f"README.md: no Adopt link for {stack}"


def descriptions() -> dict[str, str]:
    """Each description a user reads before installing, by where it stands."""

    def load(rel):
        return json.loads((ROOT / rel).read_text(encoding="utf-8"))

    catalogue = load(".claude-plugin/marketplace.json")
    found = {
        "catalogue metadata": catalogue["metadata"]["description"],
        "catalogue plugin": catalogue["plugins"][0]["description"],
    }
    for harness in ("claude", "codex"):
        rel = f"harnesses/{harness}/manifests/agent-buenzli/plugin.json"
        found[rel] = load(rel)["description"]
    return found


@pytest.mark.parametrize("where,text", descriptions().items())
def test_descriptions_name_every_stack(where, text):
    missing = [s for s in STACKS if not re.search(rf"\b{s.capitalize()}\b", text)]
    assert not missing, f"{where} does not name: {', '.join(missing)}"


def layer_table(stack: str) -> str:
    """The file holding the layer table of a stack, as the path the lists link."""
    readme = f"stacks/{stack}/README.md"
    if re.search(r"^## Layer globs$", (ROOT / readme).read_text(encoding="utf-8"), re.M):
        return readme
    rules = f"stacks/{stack}/rules/README.md"
    assert re.search(r"^\| File \| Loads on", (ROOT / rules).read_text(encoding="utf-8"), re.M), (
        f"{stack}: no layer table in {readme} or {rules}"
    )
    return rules


def line_after(rel: str, pattern: str) -> str:
    """The rest of the line of `rel` that `pattern` starts."""
    found = re.search(rf"{pattern}(.*)$", (ROOT / rel).read_text(encoding="utf-8"), re.M)
    assert found, f"{rel}: no line {pattern!r}"
    return found.group(1)


@pytest.mark.parametrize("stack", STACKS)
def test_every_layer_table_is_listed(stack):
    table = layer_table(stack)
    contributing = line_after("CONTRIBUTING.md", r"^1\. \*\*Pick the file\.\*\*")
    assert re.search(rf"\]\({re.escape(table)}[)#]", contributing), f"CONTRIBUTING.md: no link to {table}"
    form = line_after(".github/ISSUE_TEMPLATE/rule-proposal.yml", r"label: Stack and file\n\s*description:")
    assert table in form, f"rule-proposal.yml, 'Stack and file': does not name {table}"


def test_codex_readme_names_every_stack_with_hooks():
    package = line_after("harnesses/codex/README.md", r"^Run `harnesses/codex/build")
    for stack in stacks_with_hooks():
        assert f"{stack.capitalize()}: " in package, f"harnesses/codex/README.md: no hooks listed for {stack}"


def test_adopt_step_installing_the_plugin_names_the_stack_hooks():
    seen = []
    for stack in stacks_with_hooks():
        adopt = section((ROOT / "stacks" / stack / "README.md").read_text(encoding="utf-8"), "Adopt")
        for step in re.findall(r"^\d+\. Install the plugin .*$", adopt, re.M):
            seen.append(stack)
            assert f"{stack.capitalize()} hooks" in step, f"stacks/{stack}/README.md: step names no hooks"
    assert "go" in seen, "stacks/go/README.md: Adopt has no 'Install the plugin' step"


def test_bug_form_asks_for_every_stack_version():
    form = line_after(".github/ISSUE_TEMPLATE/bug.yml", r"label: Version\n\s*description:")
    missing = [s for s in STACKS if not re.search(rf"\b{s.capitalize()}\b", form)]
    assert not missing, f"bug.yml, 'Version': no tool version asked for {', '.join(missing)}"

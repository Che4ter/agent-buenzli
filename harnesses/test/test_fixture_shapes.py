"""Shape tests for the hook payload fixtures (spec E-1, I14): each fixture holds only documented
fields, and the README fact rows and the fixtures name each other."""

import json
import re
from pathlib import Path

HERE = Path(__file__).resolve().parent
FIXTURES = HERE / "fixtures"
READMES = {"codex": HERE.parent / "codex" / "README.md", "claude": HERE.parent / "claude" / "README.md"}
SESSION_SOURCES = {"startup", "resume", "clear", "compact", "fork"}


def load(harness, name):
    return json.loads((FIXTURES / harness / f"{name}.json").read_text())


def all_fixtures(harness):
    return sorted((FIXTURES / harness).glob("*.json"))


def fact_rows(harness):
    """(id, line) for each table row of the 'Verified hook facts' section of a harness README."""
    text = READMES[harness].read_text()
    assert "## Verified hook facts" in text, f"{harness} README has no 'Verified hook facts' section"
    section = text.split("## Verified hook facts", 1)[1]
    section = re.split(r"\n## ", section, maxsplit=1)[0]
    rows = []
    for line in section.splitlines():
        m = re.match(r"\|\s*([CK]\d+)\s*\|", line)
        if m:
            rows.append((m.group(1), line))
    return rows


def test_codex_apply_patch_fixture_has_command_patch():
    d = load("codex", "post_tool_use_apply_patch")
    assert d["tool_name"] == "apply_patch"
    patch = d["tool_input"]["command"]
    assert patch.startswith("*** Begin Patch") and "*** Update File: " in patch
    assert patch.rstrip().endswith("*** End Patch")


def test_codex_shell_fixtures_use_documented_tool_names():
    # learn.chatgpt.com/docs/hooks: shell commands and unified exec (exec_command) both match as Bash.
    for name in ("pre_tool_use_bash", "post_tool_use_bash", "post_tool_use_bash_workdir", "post_tool_use_exec_command"):
        d = load("codex", name)
        assert d["tool_name"] == "Bash", name
        assert isinstance(d["tool_input"]["command"], str), name


def test_workdir_appears_in_exactly_one_fixture():
    named = [
        p.name
        for h in ("codex", "claude")
        for p in all_fixtures(h)
        if "workdir" in json.dumps(json.loads(p.read_text()))
    ]
    assert named == ["post_tool_use_bash_workdir.json"]


def test_every_post_tool_use_fixture_has_tool_use_id():
    seen = 0
    for harness in ("codex", "claude"):
        for p in all_fixtures(harness):
            d = json.loads(p.read_text())
            if d["hook_event_name"] in ("PostToolUse", "PreToolUse"):
                seen += 1
                assert isinstance(d.get("tool_use_id"), str) and d["tool_use_id"], p.name
    assert seen >= 10


def test_session_start_fixtures_use_documented_sources():
    seen = set()
    for harness in ("codex", "claude"):
        for p in all_fixtures(harness):
            d = json.loads(p.read_text())
            if d["hook_event_name"] == "SessionStart":
                assert d["source"] in SESSION_SOURCES, p.name
                seen.add(d["source"])
    assert {"startup", "compact"} <= seen


def test_fixtures_carry_common_fields():
    for harness in ("codex", "claude"):
        for p in all_fixtures(harness):
            d = json.loads(p.read_text())
            for key in ("session_id", "cwd", "hook_event_name"):
                assert isinstance(d.get(key), str), (p.name, key)
            assert d["cwd"].startswith("/tmp/"), p.name  # synthetic paths only


def test_every_fixture_named_in_readme_facts():
    for harness in ("codex", "claude"):
        rows = fact_rows(harness)
        assert rows, harness
        named = set()
        for rid, line in rows:
            refs = set(re.findall(r"fixtures/(?:codex|claude)/(\w+\.json)", line))
            for ref in refs:
                assert (FIXTURES / harness / ref).is_file(), (harness, rid, ref)
            if not refs:
                assert "pinned by `" in line or "not testable here" in line, (
                    f"{harness} {rid} names no fixture and no pinning test"
                )
            named |= refs
        on_disk = {p.name for p in all_fixtures(harness)}
        assert on_disk == named, (harness, sorted(on_disk ^ named))
        for rid, line in rows:
            cells = [c.strip() for c in line.strip().strip("|").split("|")]
            assert re.search(r"https://\S+", cells[2]), f"{rid} has no URL"
            assert re.fullmatch(r"\d{4}-\d{2}-\d{2}", cells[3]), f"{rid} has no read date"


def test_fixtures_readme_names_every_fixture_and_a_row():
    text = (FIXTURES / "README.md").read_text()
    ids = {rid for h in ("codex", "claude") for rid, _ in fact_rows(h)}
    for harness in ("codex", "claude"):
        for p in all_fixtures(harness):
            m = re.search(rf"`{harness}/{p.name}`: row ([CK]\d+)", text)
            assert m, f"fixtures/README.md does not name {harness}/{p.name}"
            assert m.group(1) in ids, (p.name, m.group(1))


COMMON = {"session_id", "transcript_path", "cwd", "hook_event_name"}
TOOL = COMMON | {"tool_name", "tool_input", "tool_use_id", "permission_mode"}
# Documented keys per harness and event (README fact rows); a fixture may hold only these.
ALLOWED_KEYS = {
    "codex": {
        "SessionStart": COMMON | {"model", "permission_mode", "source"},
        "SubagentStart": COMMON | {"model", "permission_mode"},
        "PreToolUse": TOOL | {"model", "turn_id", "tool_target_is_remote"},
        "PostToolUse": TOOL | {"model", "turn_id", "tool_response", "tool_target_is_remote"},
    },
    "claude": {
        "SessionStart": COMMON | {"model", "source"},
        "SubagentStart": COMMON | {"agent_id", "agent_type"},
        "InstructionsLoaded": COMMON | {"file_path", "memory_type", "load_reason"},
        "PreToolUse": TOOL,
        "PostToolUse": TOOL | {"tool_response"},
    },
}
ALLOWED_TOOL_INPUT = {
    ("codex", "apply_patch"): {"command"},
    ("codex", "Bash"): {"command", "workdir"},
    ("claude", "Bash"): {"command", "description", "run_in_background", "timeout"},
    ("claude", "Edit"): {"file_path", "old_string", "new_string", "replace_all"},
    ("claude", "MultiEdit"): {"file_path", "edits"},
    ("claude", "Write"): {"file_path", "content"},
}


def test_fixtures_hold_only_documented_keys():
    for harness in ("codex", "claude"):
        for p in all_fixtures(harness):
            d = json.loads(p.read_text())
            allowed = ALLOWED_KEYS[harness].get(d["hook_event_name"])
            assert allowed is not None, (p.name, "event has no allow-list")
            assert set(d) <= allowed, (p.name, sorted(set(d) - allowed))
            if "tool_input" in d:
                tool = ALLOWED_TOOL_INPUT.get((harness, d["tool_name"]))
                assert tool is not None, (p.name, "tool has no allow-list")
                assert set(d["tool_input"]) <= tool, (p.name, sorted(set(d["tool_input"]) - tool))


def test_tool_target_is_remote_only_on_real_patch_fixtures():
    # Real Codex 0.175.0 sends tool_target_is_remote: false on patch events only; no hook reads it.
    named = {}
    for p in all_fixtures("codex"):
        d = json.loads(p.read_text())
        if "tool_target_is_remote" in d:
            assert d["tool_name"] == "apply_patch" and d["tool_target_is_remote"] is False, p.name
            assert set(d["tool_input"]) == {"command"}, p.name
            named[p.name] = d["hook_event_name"]
    assert named == {
        "post_tool_use_apply_patch_real.json": "PostToolUse",
        "pre_tool_use_apply_patch_real.json": "PreToolUse",
    }


def test_real_bash_fixture_has_no_workdir_and_a_subfolder_cwd():
    d = load("codex", "post_tool_use_bash_subfolder_cwd")
    assert d["tool_input"] == {"command": "mix test"}
    assert d["cwd"].startswith("/tmp/demo_app/") and d["cwd"] != "/tmp/demo_app"

"""The Codex build (harnesses/codex/build): the one package agent-buenzli (core hooks first, then the
Elixir stack's) and its catalogue, from core/stack.toml and stacks/elixir/stack.toml through
harnesses/build_lib.py (ADR 0006).
The CLI is run on the real repo into a temporary folder; the cases that need a source the repo
does not hold (a foreign file, a bad stack.toml) use the throwaway repo of harnesses/build_support.py.
A package holds no Python: its hooks are run through bin/buenzli (scripts/test/build-local-test.sh)."""

import json
import os
import re
import subprocess

import pytest
from build_support import PLUGIN, REPO, codex_build, make_repo

VERSION = (REPO / "VERSION").read_text(encoding="utf-8").strip()
CORE_HOOKS = ["digest_session", "setup_check", "digest", "path_rules", "spec_phase", "reported_reset"]
ELIXIR_HOOKS = ["bundled_digest", "credo_changed", "flow_reminder"]


@pytest.fixture(scope="module")
def packages(tmp_path_factory):
    out = tmp_path_factory.mktemp("codex") / "out"
    result = codex_build(REPO, out)
    assert result.returncode == 0, result.stderr
    return out


def hooks_json(packages):
    return json.loads((packages / PLUGIN / "hooks" / "hooks.json").read_text(encoding="utf-8"))


def handlers(doc, event):
    return [(group.get("matcher"), handler) for group in doc["hooks"][event] for handler in group["hooks"]]


def test_one_package_and_its_catalogue_built(packages):
    assert sorted(path.name for path in packages.iterdir()) == [".agents", PLUGIN]
    root = packages / PLUGIN
    manifest = json.loads((root / ".codex-plugin" / "plugin.json").read_text("utf-8"))
    assert manifest["name"] == PLUGIN and manifest["hooks"] == "./hooks/hooks.json"
    for name in ("hooks.json", "dispatch.json"):
        assert (root / "hooks" / name).is_file(), name
    assert (root / "bin" / "buenzli").read_bytes() == (REPO / "harnesses/launcher/buenzli").read_bytes()
    assert os.access(root / "bin" / "buenzli", os.X_OK)
    assert sorted(p.name for p in (root / "bin").iterdir()) == ["buenzli"]  # no binary in the tree
    for old in ("codex_hook.py", "instructions-log.sh", "setup_check.py", "codex_entry.py"):
        assert not (root / "hooks" / old).exists(), old
    # the Codex-only skill is renamed with the plugin (Names contract)
    skills = sorted(p.name for p in (root / "skills").iterdir())
    assert skills == [
        "adopt",
        "agent-buenzli-elixir",
        "docs-migrate",
        "find-faults",
        "phoenix-liveview-dataflow",
        "rules-migrate",
        "spec-upgrade",
    ]
    # the core skills (core/skills/README.md)
    for core_skill in ("docs-migrate", "find-faults", "rules-migrate", "spec-upgrade"):
        assert (root / "skills" / core_skill / "SKILL.md").read_bytes() == (
            REPO / "core" / "skills" / core_skill / "SKILL.md"
        ).read_bytes()
    catalogue = json.loads((packages / ".agents" / "plugins" / "marketplace.json").read_text("utf-8"))
    assert catalogue["name"] == PLUGIN
    [entry] = catalogue["plugins"]
    assert entry["name"] == PLUGIN and entry["source"] == {"source": "local", "path": "./agent-buenzli"}
    assert entry["policy"]["installation"] == "AVAILABLE"


def test_the_one_dispatch_runs_core_hooks_then_the_stacks(packages):
    dispatch = json.loads((packages / PLUGIN / "hooks" / "dispatch.json").read_text("utf-8"))
    assert dispatch["plugin"] == PLUGIN and dispatch["harness"] == "codex"
    assert [(hook["stack"], hook["name"]) for hook in dispatch["hooks"]] == (
        [("core", name) for name in CORE_HOOKS]
        + [("elixir", name) for name in ELIXIR_HOOKS]
        + [("go", "vet_changed"), ("go", "staticcheck_commit")]
        + [("rust", "fmt_changed"), ("rust", "clippy_commit"), ("rust", "deny_commit")]
    )
    assert [stack["name"] for stack in dispatch["stacks"]] == ["android", "elixir", "go", "rust"]


def test_the_registrations_of_the_merged_plugin(packages):
    doc = hooks_json(packages)
    assert sorted(doc["hooks"]) == ["PostToolUse", "PreToolUse", "SessionStart", "SubagentStart"]
    # one registration per event: the path rules, the spec phase, the Credo check and the flow reminder share the apply_patch
    # registration, whose context limit is 8000 (the Credo check adds none)
    assert [m for m, _ in handlers(doc, "PostToolUse")] == ["^apply_patch$", "^(Bash|exec_command)$"]
    assert handlers(doc, "PostToolUse")[0][1]["command"].endswith('exec "$f" hook codex post_edit')


def test_context_limit_values(packages):
    doc = hooks_json(packages)

    def limit(event):
        return [h.get("additionalContextLimit") for _, h in handlers(doc, event)]

    assert limit("SessionStart") == limit("SubagentStart") == [16000]
    assert limit("PostToolUse") == [
        8000,
        None,
    ]  # the path rules and the spec phase; the shell check produces no context
    assert limit("PreToolUse") == [None]


def test_dispatch_context_limits_equal_the_registrations(packages):
    # the binary reads its per-event output budget from dispatch.json: the registrations' limits
    limits = json.loads((packages / PLUGIN / "hooks" / "dispatch.json").read_text("utf-8"))["context_limits"]
    events = {"SessionStart": "session_start", "SubagentStart": "subagent_start", "PostToolUse": "post_edit"}
    registered = {
        events[event]: handler["additionalContextLimit"]
        for event, groups in hooks_json(packages)["hooks"].items()
        for group in groups
        for handler in group["hooks"]
        if "additionalContextLimit" in handler
    }
    assert limits == registered


def test_status_message_on_codex_handlers_only(packages, tmp_path):
    def status(event):
        return [h.get("statusMessage") for _, h in handlers(hooks_json(packages), event)]

    # it runs in every project, so it names no language
    assert status("PostToolUse") == [
        "agent-buenzli: Checking the edited files",
        "agent-buenzli: Checking the changed files",
    ]
    out = tmp_path / "claude"
    result = subprocess.run(
        [str(REPO / "harnesses/claude/build"), str(out)], capture_output=True, text=True, timeout=60
    )
    assert result.returncode == 0, result.stderr
    claude = json.loads((out / PLUGIN / "hooks" / "hooks.json").read_text(encoding="utf-8"))
    assert all("statusMessage" not in h for ev in claude["hooks"] for _, h in handlers(claude, ev))


def test_registration_timeout_is_the_sum_of_the_entries_on_the_event(packages):
    # dispatch runs the entries of one event one after the other in one process and caps none of
    # them itself, so the harness waits for the sum: core 20 (path rules, spec phase) + Credo 90 + flow reminder 10 + Go vet 45 + Rust fmt 20 after an apply_patch
    doc = hooks_json(packages)
    dispatch = json.loads((packages / PLUGIN / "hooks" / "dispatch.json").read_text("utf-8"))
    assert "timeout" not in json.dumps(dispatch)  # no per-hook cap in the dispatch file

    def timeouts(event):
        return [h["timeout"] for _, h in handlers(doc, event)]

    assert timeouts("SessionStart") == [35]  # digest 10 + bundled digest 10 + setup check 10 + reported reset 5
    assert timeouts("SubagentStart") == [20]  # digest 10 + bundled digest 10
    assert timeouts("PostToolUse") == [
        185,
        155,
    ]  # path rules 10, spec phase 10, Credo 90, flow reminder 10, Go vet 45, Rust fmt 20
    assert timeouts("PreToolUse") == [
        275
    ]  # snapshots Credo 90, Go vet 45, Rust fmt 20 + staticcheck 45 + Clippy 45 + cargo-deny 30
    # the number that the Rust hooks README states is the one of the build
    readme = (REPO / "stacks/rust/hooks/README.md").read_text("utf-8")
    assert re.findall(r"It is (\d+) s:", readme) == [str(timeouts("PreToolUse")[0])]
    for event in ("SessionStart", "SubagentStart", "PostToolUse"):
        for _, handler in handlers(doc, event):
            assert handler["statusMessage"], (event, handler)


def test_commands_call_the_launcher_behind_a_guard(packages):
    for event, groups in hooks_json(packages)["hooks"].items():
        for _, handler in handlers({"hooks": {event: groups}}, event):
            command = handler["command"]
            assert command.startswith('f="${PLUGIN_ROOT}/bin/buenzli"; [ -x "$f" ] || exit 0; ')
            assert command.endswith('exec "$f" hook codex ' + command.rsplit(" ", 1)[1])
            assert handler["type"] == "command"
            # Windows: PowerShell calls the .exe directly (a .cmd stub failed in a Windows CI run)
            windows = handler["commandWindows"]
            assert windows.startswith(
                '$f = "$env:PLUGIN_ROOT\\bin\\buenzli-windows-$($env:PROCESSOR_ARCHITECTURE.ToLower()).exe"; '
            )
            assert "if (Test-Path -LiteralPath $f) { & $f hook codex " in windows
            assert "python" not in command + windows


def run_command(command, plugin_root, path=None, stdin="{}"):
    env = {"PLUGIN_ROOT": str(plugin_root), "PATH": path or os.environ["PATH"]}
    return subprocess.run(
        ["/bin/sh", "-c", command], input=stdin, capture_output=True, text=True, env=env, timeout=30, check=False
    )


def test_a_broken_install_never_blocks(tmp_path, packages):
    # a missing launcher, a launcher without its binary, or a PATH without tools exits 0 and
    # silent for every registered command (a PreToolUse exit 2 would block a shell call)
    commands = [
        h["command"] for groups in hooks_json(packages)["hooks"].values() for group in groups for h in group["hooks"]
    ]
    for command in commands:
        empty = tmp_path / "empty"
        empty.mkdir(exist_ok=True)
        assert run_command(command, empty).returncode == 0
        bin_dir = tmp_path / "notools"
        bin_dir.mkdir(exist_ok=True)
        for path in (None, str(bin_dir)):
            ran = run_command(command, packages / PLUGIN, path=path, stdin="not json")
            assert (ran.returncode, ran.stdout, ran.stderr) == (0, "", ""), command


PREAMBLE_BOUND = 512  # bytes; core/go/digest PREAMBLE is about 250 bytes (core/go/digest tests pin its text)


def test_bundled_digest_fits_the_context_limit_inline(packages):
    # above additionalContextLimit Codex writes the text to disk and sends a preview; the limit
    # counts approximate tokens, bytes are an upper bound, so the bundled digest with its
    # preamble stays below half of it, which leaves room for larger project digests
    limit = handlers(hooks_json(packages), "SessionStart")[0][1]["additionalContextLimit"]
    size = len((packages / PLUGIN / "hooks" / "elixir-digest.md").read_bytes()) + PREAMBLE_BOUND
    assert size < limit // 2, (size, limit)


def test_rebuild_replaces_and_refuses_foreign_content(tmp_path, packages):
    root = make_repo(tmp_path)
    out = tmp_path / "out"
    assert codex_build(root, out).returncode == 0
    stale = out / PLUGIN / "hooks" / "stale.json"
    stale.write_text("x\n")
    assert codex_build(root, out).returncode == 0  # an earlier build is replaced ...
    assert not stale.exists()  # ... and a file no longer generated does not linger
    for foreign in (out / "notes.txt", out / PLUGIN / "notes.txt"):
        foreign.write_text("mine\n")
        before = (out / PLUGIN / "hooks" / "dispatch.json").read_bytes()
        result = codex_build(root, out)
        assert result.returncode == 2 and "choose an empty directory" in result.stderr
        assert foreign.read_text() == "mine\n"  # nothing was removed
        assert (out / PLUGIN / "hooks" / "dispatch.json").read_bytes() == before
        foreign.unlink()
    # a symlink in the destination is refused, never followed
    elsewhere = tmp_path / "elsewhere"
    elsewhere.mkdir()
    (out / PLUGIN / "hooks").rename(tmp_path / "moved")
    (out / PLUGIN / "hooks").symlink_to(elsewhere)
    assert codex_build(root, out).returncode == 2
    assert not list(elsewhere.iterdir())


def test_version_equals_release(packages):
    manifest = json.loads((packages / PLUGIN / ".codex-plugin" / "plugin.json").read_text("utf-8"))
    assert manifest["version"] == VERSION


def test_no_symlink_no_dotdot(packages):
    for base, dirs, names in os.walk(packages):
        for name in dirs + names:
            assert not os.path.islink(os.path.join(base, name)), name
    for name in ("hooks.json", "dispatch.json"):
        text = (packages / PLUGIN / "hooks" / name).read_text(encoding="utf-8")
        assert ".." not in text.replace("...", "")


def test_no_python_and_no_binary_in_packages(packages):
    # a package holds no binary and no Python (so no bytecode either)
    found = [p.relative_to(packages).as_posix() for p in packages.rglob("*") if p.is_file()]
    assert not [
        rel
        for rel in found
        if rel.endswith((".py", ".pyc", ".pyo", ".exe")) or "__pycache__" in rel or "/bin/buenzli-" in rel
    ], found


def test_bad_stack_toml_exits_two_and_writes_nothing(tmp_path):
    root = make_repo(tmp_path)
    toml = root / "stacks" / "demo" / "stack.toml"
    toml.write_text(toml.read_text().replace('call = "demo.lint"', 'call = "demo/lint.py:handle"'))
    out = tmp_path / "out"
    result = codex_build(root, out)
    assert result.returncode == 2 and result.stderr.startswith("build: ")
    assert not out.exists()


# Documented fields, read 2026-12-08:
#   hooks file and handlers: https://learn.chatgpt.com/docs/hooks (event names, `description` and
#     `hooks` at the top, `matcher` and `hooks` per group, handler `type`, `command`, `timeout`,
#     `statusMessage`, `additionalContextLimit`, ...)
#   .codex-plugin/plugin.json: https://developers.openai.com/codex/plugins/build (the hooks page names
#     only `name` and `hooks`; the build page lists `version`, `description`, `skills`, ... as well)
DOC_EVENTS = {
    "SessionStart",
    "SessionEnd",
    "PreToolUse",
    "PermissionRequest",
    "PostToolUse",
    "PreCompact",
    "PostCompact",
    "UserPromptSubmit",
    "SubagentStart",
    "SubagentStop",
    "Stop",
    "Interrupt",
    "PreModelRequest",
    "PostModelRequest",
}
DOC_FILE_KEYS = {"description", "hooks"}
DOC_GROUP_KEYS = {"matcher", "hooks"}
DOC_HANDLER_KEYS = {"type", "command", "commandWindows", "timeout", "statusMessage", "additionalContextLimit", "async"}
DOC_PLUGIN_KEYS = {
    "name",
    "version",
    "description",
    "skills",
    "apps",
    "hooks",
    "author",
    "homepage",
    "repository",
    "license",
    "keywords",
    "interface",
    "onboardingSkill",
}


def test_built_packages_match_the_documented_shape(packages):
    problems = []
    for plugin in (PLUGIN,):
        manifest = json.loads((packages / plugin / ".codex-plugin" / "plugin.json").read_text("utf-8"))
        problems += [f"{plugin} plugin.json: unknown key {k}" for k in manifest if k not in DOC_PLUGIN_KEYS]
        doc = hooks_json(packages)
        problems += [f"{plugin} hooks.json: unknown key {k}" for k in doc if k not in DOC_FILE_KEYS]
        for event, groups in doc["hooks"].items():
            if event not in DOC_EVENTS:
                problems.append(f"{plugin} hooks.json: unknown event {event}")
            for group in groups:
                problems += [f"{plugin} {event}: unknown group key {k}" for k in group if k not in DOC_GROUP_KEYS]
                for handler in group["hooks"]:
                    problems += [
                        f"{plugin} {event}: unknown handler key {k}" for k in handler if k not in DOC_HANDLER_KEYS
                    ]
                    if handler.get("type") != "command" or not isinstance(handler.get("command"), str):
                        problems.append(f"{plugin} {event}: handler needs type command and a command string")
                    timeout = handler.get("timeout")
                    if not isinstance(timeout, int) or isinstance(timeout, bool):
                        problems.append(f"{plugin} {event}: timeout must be an integer")
    assert problems == []


def test_fact_row_ids_are_unique_and_in_order():
    # the facts table of harnesses/codex/README.md: C1, C2, ... once each; every "row Cn" the fixtures
    # README names exists
    readme = (REPO / "harnesses" / "codex" / "README.md").read_text(encoding="utf-8")
    ids = [int(n) for n in re.findall(r"^\| C(\d+) \|", readme, re.M)]
    assert ids == list(range(1, len(ids) + 1)), ids
    fixtures = (REPO / "harnesses" / "test" / "fixtures" / "README.md").read_text(encoding="utf-8")
    for n in re.findall(r"\brow C(\d+)\b", fixtures):
        assert int(n) in ids, f"row C{n}"


def test_the_package_holds_the_images_its_manifest_names(packages):
    root = packages / PLUGIN
    interface = json.loads((root / ".codex-plugin" / "plugin.json").read_text("utf-8"))["interface"]
    assert interface["brandColor"] == "#123B36"
    for field, size in (("composerIcon", 64), ("logo", 256)):
        name = f"buenzli-{size}.png"
        assert interface[field] == f"./assets/{name}"
        assert (root / "assets" / name).read_bytes() == (REPO / "docs/assets/buenzli" / name).read_bytes()
    assert sorted(p.name for p in (root / "assets").iterdir()) == ["buenzli-256.png", "buenzli-64.png"]

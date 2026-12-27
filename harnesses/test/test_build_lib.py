"""harnesses/build_lib.py, the one builder: stack.toml validation (paths once, for both harnesses),
the registrations from harnesses/hook-events.json, dispatch.json, the launcher commands and the
Claude Code tree file map. Repo trees are checked against the generated hooks.json here; the
throwaway repo of build_support holds the stack `demo`."""

import json
import os
import re
from pathlib import Path

import build_lib
import pytest
from build_support import CORE_TOML, DEMO_TOML, PLUGIN, REPO, build, make_repo

GUARD = re.compile(
    r'^f="(?P<root>[^"]+)/bin/buenzli"; \[ -x "\$f" \] \|\| exit 0; '
    r'exec "\$f" hook (?P<harness>claude|codex) (?P<kind>[a-z_]+)$'
)


BUNDLE = '"demo-digest.md" = "rules/digest.md"'


def stacks(root):
    return {stack.name: stack for stack in build_lib.read_all(root)}


def demo(tmp_path, text=DEMO_TOML):
    root = make_repo(tmp_path, demo=text)
    return root, stacks(root)["demo"]


def doc(files, rel):
    return json.loads(files[rel].data)


def command(root, kind):
    return {"type": "command", "command": build_lib.command("claude", root, kind)}


def test_ok_case_reads(tmp_path):
    _root, stack = demo(tmp_path)
    assert [hook.name for hook in stack.hooks] == ["bundled_digest", "setup", "lint"]


@pytest.mark.parametrize(
    "old,new",
    [
        ('call = "demo.check"', 'call = "demo/check.py:handle"'),  # a Python-style call
        ('call = "demo.check"', 'call = "demo.check:handle"'),
        ('call = "demo.check"', 'call = "check"'),
        ('call = "demo.check"', 'call = "Demo.check"'),
        ('call = "demo.check"', 'call = "demo.../check"'),
        ('call = "demo.check"', 'call = "other.check"'),  # not core and not the stack's namespace
        ('call = "demo.check"', 'call = "demo.check"\nsource = "hooks/check.py"'),  # no source key
        ('skills = ["skills/one"]', 'skills = ["../demo/skills/one"]'),
        ('skills = ["skills/one"]', 'skills = ["skills/two"]'),
        ('"demo-digest.md" = "rules/digest.md"', '"demo-digest.md" = "/etc/hostname"'),
        (BUNDLE, BUNDLE + '\n"../x.md" = "rules/digest.md"'),
        (BUNDLE, BUNDLE + '\n"dispatch.json" = "rules/digest.md"'),
    ],
)
def test_paths_refused(tmp_path, old, new):
    assert old in DEMO_TOML
    root = make_repo(tmp_path, demo=DEMO_TOML.replace(old, new, 1))
    with pytest.raises(build_lib.BuildError) as refused:
        build_lib.read_all(root)
    # refused for the changed line, not for the bundled digest losing its file
    assert "options.file" not in str(refused.value)
    # the CLI exits 2 and writes nothing
    result = build(root, tmp_path / "out")
    assert result.returncode == 2 and result.stderr.startswith("build: ")
    assert not (tmp_path / "out").exists()


@pytest.mark.parametrize("target", ["skills/one", "skills/one/SKILL.md", "rules/digest.md", "stack.toml"])
def test_symlinks_refused(tmp_path, target):
    root = make_repo(tmp_path)
    path = root / "stacks" / "demo" / target
    moved = path.with_name(path.name + ".real")
    path.rename(moved)
    os.symlink(moved, path)
    with pytest.raises(build_lib.BuildError):
        build_lib.claude_tree(build_lib.read_plugin(root), root)


def test_stack_toml_missing_or_symlinked_refused(tmp_path):
    root = make_repo(tmp_path)
    core = root / "core" / "stack.toml"
    real = tmp_path / "core-stack.toml"
    core.rename(real)
    with pytest.raises(build_lib.BuildError, match="missing, or a symlink"):
        build_lib.read_all(root)
    core.symlink_to(real)
    with pytest.raises(build_lib.BuildError, match="missing, or a symlink"):
        build_lib.read_all(root)


def test_two_skills_sharing_a_folder_name_refused(tmp_path):
    root = make_repo(tmp_path, demo=DEMO_TOML.replace('skills = ["skills/one"]', 'skills = ["skills/one", "more/one"]'))
    (root / "stacks" / "demo" / "more" / "one").mkdir(parents=True)
    with pytest.raises(build_lib.BuildError, match="share a folder name"):
        build_lib.read_all(root)


def test_unknown_key_refused(tmp_path):
    for text in (
        DEMO_TOML + 'extra = "x"\n',
        DEMO_TOML.replace("timeout = 90", 'timeout = 90\nmatcher = "Bash"'),
        DEMO_TOML.replace('name = "demo"', 'name = "other"', 1),
        DEMO_TOML.replace('name = "demo"', 'name = "demo"\nplugin = "buenzli-demo"'),
        DEMO_TOML.replace("timeout = 90", 'timeout = "90"'),
        DEMO_TOML.replace("timeout = 90", "timeout = 0"),
        DEMO_TOML.replace("shell = true", 'shell = "yes"'),
        DEMO_TOML.replace('suffixes = [".dm"]', 'suffixes = ["dm"]'),
        DEMO_TOML.replace('suffixes = [".dm"]', ""),
        DEMO_TOML.replace('name = "lint"', 'name = "setup"'),
        DEMO_TOML.replace('marker = "demo.toml"', 'marker = "../demo.toml"'),
        DEMO_TOML.replace('file = "demo-digest.md"', 'file = "other.md"'),
        "not = [toml\n",
    ):
        root = make_repo(tmp_path / str(abs(hash(text))), demo=text)
        with pytest.raises(build_lib.BuildError):
            build_lib.read_all(root)


@pytest.mark.parametrize(
    "old,new,message",
    [
        (
            'events = ["post_edit", "post_shell"]',
            'events = ["post_edit", "post_shell", "post_edit"]',
            "events repeats a name",
        ),
        ("timeout = 90", 'timeout = 90\nharnesses = ["claude", "claude"]', "harnesses repeats a name"),
        ('sources = ["startup", "clear"]', 'sources = ["startup", "startup"]', "sources repeats a name"),
        ('status = "Linting"', 'status = ""', "status must be a non-empty string"),
        ("timeout = 90", 'timeout = 90\noptions = "x"', "options must be a table"),
    ],
)
def test_bad_value_refused(tmp_path, old, new, message):
    assert old in DEMO_TOML
    root = make_repo(tmp_path, demo=DEMO_TOML.replace(old, new, 1))
    with pytest.raises(build_lib.BuildError, match=message):
        build_lib.read_all(root)


def test_unknown_event_refused(tmp_path):
    for old, new in (
        ('events = ["post_edit", "post_shell"]', 'events = ["post_everything"]'),
        ('events = ["post_edit", "post_shell"]', "events = []"),
        ("timeout = 90", 'timeout = 90\nharnesses = ["vim"]'),
        ('sources = ["startup", "clear"]', 'sources = ["boot"]'),
        # sources belong to session_start, instructions_loaded has no Codex event
        ("timeout = 90", 'timeout = 90\nsources = ["startup"]'),
        ('events = ["post_edit", "post_shell"]', 'events = ["post_edit", "post_shell", "instructions_loaded"]'),
    ):
        root = make_repo(tmp_path / str(abs(hash(new))), demo=DEMO_TOML.replace(old, new, 1))
        with pytest.raises(build_lib.BuildError):
            build_lib.read_all(root)


def test_hooks_json_from_entries():
    # the repo's stack.toml files give exactly this event table for Claude Code (core: the setup check on SessionStart, SubagentStart and InstructionsLoaded; elixir: the bundled digest
    # on SessionStart, the Credo check on edits and, with its snapshot, on Bash)
    found = stacks(REPO)
    root = "${CLAUDE_PLUGIN_ROOT}"
    assert build_lib.claude_hooks_json(found["core"]) == {
        "hooks": {
            "SessionStart": [
                {"matcher": "startup|clear|compact", "hooks": [{**command(root, "session_start"), "timeout": 15}]}
            ],  # the setup check and the reported-set reset
            "SubagentStart": [{"hooks": [{**command(root, "subagent_start"), "timeout": 10}]}],
            "InstructionsLoaded": [{"hooks": [command(root, "instructions_loaded")]}],
            "PostToolUse": [
                {"matcher": "Edit|Write|MultiEdit", "hooks": [{**command(root, "post_edit"), "timeout": 10}]}
            ],  # the spec phase
        }
    }
    assert build_lib.claude_hooks_json(found["elixir"]) == {
        "hooks": {
            "SessionStart": [
                {"matcher": "startup|clear|compact", "hooks": [{**command(root, "session_start"), "timeout": 10}]}
            ],  # bundled digest
            "SubagentStart": [{"hooks": [{**command(root, "subagent_start"), "timeout": 10}]}],
            "PreToolUse": [{"matcher": "Bash|PowerShell", "hooks": [{**command(root, "pre_shell"), "timeout": 90}]}],
            "PostToolUse": [
                {
                    "matcher": "Edit|Write|MultiEdit",
                    "hooks": [{**command(root, "post_edit"), "timeout": 100}],
                },  # Credo 90 + flow reminder 10
                {"matcher": "Bash|PowerShell", "hooks": [{**command(root, "post_shell"), "timeout": 90}]},
            ],
        }
    }
    # the one plugin registers both: core hooks first, then the stack's, one group per event
    merged = build_lib.claude_hooks_json(build_lib.read_plugin(REPO))["hooks"]
    assert set(merged) == {"SessionStart", "SubagentStart", "InstructionsLoaded", "PreToolUse", "PostToolUse"}
    # the entries of one event run one after the other: the registration waits for the sum
    assert merged["SubagentStart"] == [{"hooks": [{**command(root, "subagent_start"), "timeout": 20}]}]
    # PostToolUse: the spec phase (10), the Credo check (90), the flow reminder (10), the Go vet check (45) and the Rust format check (20) share the edit event; Credo, Go vet and the format check on Bash
    assert merged["PostToolUse"] == [
        {"matcher": "Edit|Write|MultiEdit", "hooks": [{**command(root, "post_edit"), "timeout": 175}]},
        {"matcher": "Bash|PowerShell", "hooks": [{**command(root, "post_shell"), "timeout": 155}]},
    ]
    # PreToolUse: the Credo (90), Go vet (45) and Rust format (20) snapshots, staticcheck (45), Clippy (45) and cargo-deny (30) before a commit
    assert merged["PreToolUse"] == [
        {"matcher": "Bash|PowerShell", "hooks": [{**command(root, "pre_shell"), "timeout": 275}]}
    ]


def test_context_limit_only_on_context_events(tmp_path):
    _root, stack = demo(tmp_path)
    codex = {reg.kind: reg for reg in build_lib.registrations(stack, "codex")}
    # the lint hook's limit reaches its own events, not the pre_shell snapshot registration
    assert codex["post_edit"].context_limit == codex["post_shell"].context_limit == 4000
    assert codex["pre_shell"].context_limit is None
    assert codex["session_start"].context_limit is None
    assert codex["post_edit"].status == "Linting" and codex["pre_shell"].timeout == 90
    # the snapshot is not the check: pre_shell shows no status of the shell hook
    assert codex["pre_shell"].status is None
    # Claude Code has neither setting
    assert all(reg.context_limit is None and reg.status is None for reg in build_lib.registrations(stack, "claude"))
    hooks = json.dumps(build_lib.claude_hooks_json(stack))
    assert "Limit" not in hooks and "status" not in hooks
    # a limit on an entry whose events take no context is refused
    text = DEMO_TOML + (
        '\n[[hooks]]\nname = "log"\ncall = "core.instlog"\n'
        'events = ["instructions_loaded"]\nharnesses = ["claude"]\n'
        "context_limit = 100\n"
    )
    with pytest.raises(build_lib.BuildError, match="context_limit"):
        build_lib.read_all(make_repo(tmp_path / "limit", demo=text))


def test_registration_merges_entries_on_one_event(tmp_path):
    # two entries on session_start: the registration waits for the sum of their timeouts
    _root, stack = demo(
        tmp_path,
        DEMO_TOML.replace(
            'sources = ["startup", "clear"]\ntimeout = 10', 'sources = ["startup", "clear"]\ntimeout = 30'
        ),
    )
    for harness in ("claude", "codex"):
        found = {reg.kind: reg for reg in build_lib.registrations(stack, harness)}
        assert found["session_start"].timeout == 40  # 10 + 30: the entries run one after the other
    # an entry asking for the full text (0) beside one with a limit: the full text wins
    text = DEMO_TOML + (
        '\n[[hooks]]\nname = "rules"\ncall = "core.path_rules"\n'
        'events = ["post_edit"]\nharnesses = ["codex"]\ncontext_limit = 0\n'
    )
    _root, stack = demo(tmp_path / "zero", text)
    codex = {reg.kind: reg for reg in build_lib.registrations(stack, "codex")}
    assert codex["post_edit"].context_limit == 0
    assert codex["post_shell"].context_limit == 4000


def test_sources_become_session_start_matcher(tmp_path):
    _root, stack = demo(tmp_path)
    groups = build_lib.claude_hooks_json(stack)["hooks"]["SessionStart"]
    assert [group["matcher"] for group in groups] == ["startup|clear|compact"]
    codex = build_lib.registrations(stack, "codex")
    assert [reg.matcher for reg in codex if reg.kind == "session_start"] == ["startup|clear|compact"]
    # an entry without sources takes every source: no matcher
    _root, open_stack = demo(tmp_path / "open", DEMO_TOML.replace('sources = ["startup", "clear"]\n', ""))
    group = build_lib.claude_hooks_json(open_stack)["hooks"]["SessionStart"][0]
    assert "matcher" not in group


def test_dispatch_json_lists_entries_per_harness(tmp_path):
    root, _stack = demo(tmp_path)
    found = stacks(root)
    claude = build_lib.dispatch_doc(found["core"], "claude")
    assert (claude["plugin"], claude["harness"]) == (PLUGIN, "claude")
    assert [hook["name"] for hook in claude["hooks"]] == ["digest", "instlog"]
    codex = build_lib.dispatch_doc(found["core"], "codex")
    assert [hook["name"] for hook in codex["hooks"]] == ["digest_session", "digest", "path_rules"]
    assert codex["hooks"][0]["sources"] == ["startup", "clear", "compact"]
    lint = build_lib.dispatch_doc(found["demo"], "claude")["hooks"][2]
    assert lint == {
        "name": "lint",
        "call": "demo.lint",
        "stack": "demo",
        "events": ["post_edit", "post_shell"],
        "shell": True,
        "suffixes": [".dm"],
    }
    plugin = build_lib.read_plugin(root)
    files = build_lib.claude_tree(plugin, root)
    assert doc(files, "hooks/dispatch.json") == build_lib.dispatch_doc(plugin, "claude")
    # merged: core hooks first, then the stack's, each tagged with its stack
    assert [(h["stack"], h["name"]) for h in doc(files, "hooks/dispatch.json")["hooks"]] == [
        ("core", "digest"),
        ("core", "instlog"),
        ("demo", "bundled_digest"),
        ("demo", "setup"),
        ("demo", "lint"),
    ]


def test_guidance_flag_reaches_dispatch_json_only_when_set(tmp_path):
    text = DEMO_TOML.replace(
        'sources = ["startup", "clear"]\ntimeout = 10', 'sources = ["startup", "clear"]\ntimeout = 10\nguidance = true'
    )
    assert text != DEMO_TOML
    _root, stack = demo(tmp_path, text)
    hooks = {hook["name"]: hook for hook in build_lib.dispatch_doc(stack, "claude")["hooks"]}
    assert hooks["setup"]["guidance"] is True
    assert "guidance" not in hooks["bundled_digest"] and "guidance" not in hooks["lint"]
    # the registrations (events, matcher, timeout) do not change
    _root, plain = demo(tmp_path / "plain")
    assert build_lib.registrations(stack, "claude") == build_lib.registrations(plain, "claude")


@pytest.mark.parametrize(
    "old,new,message",
    [
        (
            'sources = ["startup", "clear"]\ntimeout = 10',
            'sources = ["startup", "clear"]\ntimeout = 10\nguidance = "yes"',
            "guidance must be true or false",
        ),
        (
            'call = "demo.lint"\nevents = ["post_edit", "post_shell"]\nshell = true\nsuffixes = [".dm"]\ntimeout = 90\nstatus = "Linting"\ncontext_limit = 4000\n',
            'call = "demo.lint"\nevents = ["instructions_loaded"]\nharnesses = ["claude"]\nguidance = true\n',
            "guidance needs an event that takes context",
        ),
    ],
)
def test_bad_guidance_refused(tmp_path, old, new, message):
    assert old in DEMO_TOML
    root = make_repo(tmp_path, demo=DEMO_TOML.replace(old, new, 1))
    with pytest.raises(build_lib.BuildError, match=message):
        build_lib.read_all(root)


def test_tree_files(tmp_path):
    root, _stack = demo(tmp_path)
    files = build_lib.claude_tree(build_lib.read_plugin(root), root)
    assert files[".claude-plugin/plugin.json"].data == b'{"name": "agent-buenzli"}\n'
    assert files["bin/buenzli"].executable
    assert files["bin/buenzli"].data == (REPO / "harnesses/launcher/buenzli").read_bytes()
    assert files["hooks/demo-digest.md"].data == b"1. Demo rule. (DEMO-01)\n"
    # src/: the fixed files and the packages main imports (no test, no goldentest file)
    src = sorted(rel for rel in files if rel.startswith("src/"))
    assert src == sorted(
        f"src/{n}" for n in (*build_lib.SRC_FIXED, "core/go/cmd/buenzli/main.go", "core/go/util/util.go")
    )
    assert files["src/scripts/build-binary"].data == b"# scripts/build-binary\n"
    # no Python, no bytecode and no binary in a tree
    assert sorted(set(files) - set(src)) == [
        ".claude-plugin/plugin.json",
        "bin/buenzli",
        "hooks/demo-digest.md",
        "hooks/dispatch.json",
        "hooks/hooks.json",
        "hooks/settings.snippet.json",
        "skills/one/SKILL.md",
    ]


def test_no_hooks_for_the_harness_no_hooks_folder(tmp_path):
    text = DEMO_TOML.replace(
        'sources = ["startup", "clear"]\ntimeout = 10\n',
        'sources = ["startup", "clear"]\ntimeout = 10\nharnesses = ["codex"]\n',
    )
    text = text.replace(
        'events = ["session_start", "subagent_start"]\n',
        'events = ["session_start", "subagent_start"]\nharnesses = ["codex"]\n',
    )
    text = text.replace('status = "Linting"\n', 'status = "Linting"\nharnesses = ["codex"]\n')
    root, stack = demo(tmp_path, text)
    assert all(hook.harnesses == ("codex",) for hook in stack.hooks)
    # core still has Claude hooks; a repo whose core has none gets a plugin without a hooks folder
    (root / "core" / "stack.toml").write_text('name = "core"\n')
    files = build_lib.claude_tree(build_lib.read_plugin(root), root)
    assert sorted(rel for rel in files if not rel.startswith("src/")) == [
        ".claude-plugin/plugin.json",
        "skills/one/SKILL.md",
    ]
    out = tmp_path / "out"
    assert build(root, out).returncode == 0
    assert not (out / PLUGIN / "hooks").exists()


@pytest.mark.parametrize("how", ["missing", "symlink"])
def test_missing_launcher_refused(tmp_path, how):
    root = make_repo(tmp_path)
    stack = build_lib.read_plugin(root)
    path = root / "harnesses" / "launcher" / "buenzli"
    moved = tmp_path / "moved"
    path.rename(moved)
    if how == "symlink":
        path.symlink_to(moved)
    with pytest.raises(build_lib.BuildError, match="missing launcher"):
        build_lib.claude_tree(stack, root)
    assert build(root, tmp_path / "out").returncode == 2


def test_snippet_paths_point_into_tree():
    files = build_lib.claude_tree(build_lib.read_plugin(REPO), REPO)
    hooks, snippet = doc(files, "hooks/hooks.json"), doc(files, "hooks/settings.snippet.json")
    assert json.loads(json.dumps(snippet).replace("<plugin folder>", "${CLAUDE_PLUGIN_ROOT}")) == hooks
    for groups in snippet["hooks"].values():
        for group in groups:
            for handler in group["hooks"]:
                assert GUARD.match(handler["command"])["root"] == "<plugin folder>"
    # the snippet registers the launcher, a file of the built tree
    assert files["bin/buenzli"].executable


def test_no_symlink_no_dotdot_in_tree(tmp_path):
    files = build_lib.claude_tree(build_lib.read_plugin(REPO), REPO)
    for rel in files:
        parts = rel.split("/")
        assert not rel.startswith("/") and ".." not in parts and "" not in parts, rel
    build_lib.write_tree(tmp_path / PLUGIN, files)
    for base, dirs, names in os.walk(tmp_path / PLUGIN):
        for name in dirs + names:
            assert not os.path.islink(os.path.join(base, name)), os.path.join(base, name)


def test_bundle_markers_filled_from_stacks(tmp_path):
    root, _stack = demo(tmp_path)
    for found, markers in ((stacks(root), ["demo.toml"]), (stacks(REPO), ["mix.exs"])):
        digests = [hook for hook in found["core"].hooks if hook.call == "core.digest"]
        assert [hook.options["bundle_markers"] for hook in digests] == [markers, markers]
    # a second stack's marker joins, sorted
    second = root / "stacks" / "aaa"
    (second / "rules").mkdir(parents=True)
    (second / "rules" / "d.md").write_text("x\n")
    (second / "stack.toml").write_text(
        'name = "aaa"\n[bundle]\n"aaa-digest.md" = "rules/d.md"\n'
        '[[hooks]]\nname = "b"\ncall = "core.digest_bundled"\n'
        'events = ["subagent_start"]\noptions = { file = "aaa-digest.md", marker = "go.mod" }\n'
    )
    core = stacks(root)["core"]
    assert core.hooks[1].options["bundle_markers"] == ["demo.toml", "go.mod"]
    assert build_lib.dispatch_doc(core, "claude")["hooks"][0]["options"] == {
        "bundle_markers": ["demo.toml", "go.mod"],
        "bundle_stacks": ["aaa", "demo"],
    }


def test_hook_commands_call_the_launcher():
    files = build_lib.claude_tree(build_lib.read_plugin(REPO), REPO)
    for rel in ("hooks/hooks.json", "hooks/settings.snippet.json"):
        for event, groups in doc(files, rel)["hooks"].items():
            for group in groups:
                for handler in group["hooks"]:
                    found = GUARD.match(handler["command"])
                    assert found and found["harness"] == "claude", handler["command"]
                    assert found["kind"] in build_lib.EVENTS, event
                    assert "commandWindows" not in handler


def test_codex_commands_and_windows_commands():
    files = build_lib.codex_tree(build_lib.read_plugin(REPO), REPO)
    for _event, groups in doc(files, "hooks/hooks.json")["hooks"].items():
        for group in groups:
            for handler in group["hooks"]:
                found = GUARD.match(handler["command"])
                assert found and found["harness"] == "codex" and found["root"] == "${PLUGIN_ROOT}"
                assert handler["commandWindows"] == (
                    '$f = "$env:PLUGIN_ROOT\\bin\\buenzli-windows-'
                    '$($env:PROCESSOR_ARCHITECTURE.ToLower()).exe"; if (Test-Path -LiteralPath $f) '
                    f"{{ & $f hook codex {found['kind']} }}"
                )


def test_python_style_call_exits_two_and_writes_nothing(tmp_path):
    root = make_repo(tmp_path, demo=DEMO_TOML.replace('call = "demo.lint"', 'call = "demo/lint.py:handle"'))
    result = build(root, tmp_path / "out")
    assert result.returncode == 2 and "Go handler name" in result.stderr
    assert not (tmp_path / "out").exists()


def test_codex_dispatch_carries_the_registrations_limits(tmp_path):
    root, stack = demo(tmp_path)
    codex = build_lib.dispatch_doc(stack, "codex")
    limits = {
        reg.kind: reg.context_limit for reg in build_lib.registrations(stack, "codex") if reg.context_limit is not None
    }
    assert codex["context_limits"] == limits and limits["post_edit"] == 4000
    assert "context_limits" not in build_lib.dispatch_doc(stack, "claude")
    core = stacks(root)["core"]
    assert build_lib.dispatch_doc(core, "codex")["context_limits"] == {
        "session_start": 16000,
        "subagent_start": 16000,
        "post_edit": 8000,
    }


def test_two_stacks_cannot_share_a_hook_skill_or_bundle_name(tmp_path):
    # the one plugin holds every stack's hooks, skills and bundled files side by side
    root = make_repo(tmp_path / "hook", demo=DEMO_TOML.replace('name = "lint"', 'name = "digest"'))
    with pytest.raises(build_lib.BuildError, match="share the hook name digest"):
        build_lib.read_plugin(root)
    root = make_repo(tmp_path / "skill")
    (root / "core" / "skills" / "one").mkdir(parents=True)
    (root / "core" / "skills" / "one" / "SKILL.md").write_text("# one\n")
    (root / "core" / "stack.toml").write_text('skills = ["skills/one"]\n' + CORE_TOML)
    with pytest.raises(build_lib.BuildError, match="share the skill name one"):
        build_lib.read_plugin(root)
    root = make_repo(tmp_path / "bundle")
    second = root / "stacks" / "aaa"
    (second / "rules").mkdir(parents=True)
    (second / "rules" / "d.md").write_text("x\n")
    (second / "stack.toml").write_text('name = "aaa"\n[bundle]\n"demo-digest.md" = "rules/d.md"\n')
    with pytest.raises(build_lib.BuildError, match="bundle hooks/demo-digest.md"):
        build_lib.read_plugin(root)


def test_missing_manifest_refused(tmp_path):
    root = make_repo(tmp_path)
    (root / "harnesses/claude/manifests/agent-buenzli/plugin.json").unlink()
    with pytest.raises(build_lib.BuildError, match="manifest"):
        build_lib.claude_tree(build_lib.read_plugin(root), root)
    assert build(root, tmp_path / "out").returncode == 2


def put_manifest(root, harness, doc):
    path = root / "harnesses" / harness / "manifests" / PLUGIN / "plugin.json"
    path.write_text(doc if isinstance(doc, str) else json.dumps(doc), encoding="utf-8")


def put_art(root, name="a.png", data=b"\x89PNG-art"):
    (root / "docs/assets/buenzli").mkdir(parents=True, exist_ok=True)
    (root / "docs/assets/buenzli" / name).write_bytes(data)


def test_manifest_images_are_copied_under_assets(tmp_path):
    root = make_repo(tmp_path)
    put_art(root, "a.png", b"one")
    put_art(root, "b.png", b"two")
    put_manifest(root, "claude", {"name": PLUGIN, "icon": "./assets/a.png"})
    put_manifest(
        root, "codex", {"name": PLUGIN, "interface": {"composerIcon": "./assets/a.png", "logo": "./assets/b.png"}}
    )
    plugin = build_lib.read_plugin(root)
    claude, codex = build_lib.claude_tree(plugin, root), build_lib.codex_tree(plugin, root)
    assert claude["assets/a.png"].data == b"one" and "assets/b.png" not in claude
    assert codex["assets/a.png"].data == b"one" and codex["assets/b.png"].data == b"two"


def test_a_manifest_without_images_adds_no_assets(tmp_path):
    root = make_repo(tmp_path)
    plugin = build_lib.read_plugin(root)
    for files in (build_lib.claude_tree(plugin, root), build_lib.codex_tree(plugin, root)):
        assert not [rel for rel in files if rel.startswith("assets/")]


@pytest.mark.parametrize(
    "harness, doc, message",
    [
        ("claude", {"name": PLUGIN, "icon": 5}, "icon must be an image path under ./assets/"),
        ("claude", {"name": PLUGIN, "icon": "assets/a.png"}, "icon must be an image path under ./assets/"),
        ("claude", {"name": PLUGIN, "icon": "../a.png"}, "icon must be an image path under ./assets/"),
        ("claude", {"name": PLUGIN, "icon": "./a.png"}, "icon must be an image path under ./assets/"),
        ("claude", {"name": PLUGIN, "icon": "./assets/sub/a.png"}, "icon must name a file directly under ./assets/"),
        ("claude", {"name": PLUGIN, "icon": "./assets/../a.png"}, "icon must name a file directly under ./assets/"),
        ("claude", {"name": PLUGIN, "icon": "./assets/missing.png"}, "missing file 'docs/assets/buenzli/missing.png'"),
        ("claude", [], "expected a JSON object"),
        ("claude", "{not json", "invalid JSON"),
        ("codex", {"name": PLUGIN, "interface": []}, "interface must be an object"),
        (
            "codex",
            {"name": PLUGIN, "interface": {"logo": ["./assets/a.png"]}},
            "logo must be an image path under ./assets/",
        ),
        ("codex", {"name": PLUGIN, "interface": {"composerIcon": "/abs/a.png"}}, "composerIcon must be an image path"),
        ("codex", {"name": PLUGIN, "interface": {"logo": "./assets/x/a.png"}}, "logo must name a file directly under"),
        ("codex", {"name": PLUGIN, "interface": {"logo": "./assets/missing.png"}}, "missing file"),
    ],
)
def test_manifest_image_refusals_name_the_manifest(tmp_path, harness, doc, message):
    root = make_repo(tmp_path)
    put_art(root)
    put_manifest(root, harness, doc)
    tree = build_lib.claude_tree if harness == "claude" else build_lib.codex_tree
    with pytest.raises(build_lib.BuildError, match=re.escape(message)) as raised:
        tree(build_lib.read_plugin(root), root)
    assert f"harnesses/{harness}/manifests/{PLUGIN}/plugin.json" in str(raised.value)


def test_a_symlinked_image_is_refused(tmp_path):
    root = make_repo(tmp_path)
    put_art(root, "real.png")
    (root / "docs/assets/buenzli/link.png").symlink_to("real.png")
    put_manifest(root, "claude", {"name": PLUGIN, "icon": "./assets/link.png"})
    with pytest.raises(build_lib.BuildError, match="symlink"):
        build_lib.claude_tree(build_lib.read_plugin(root), root)


def test_both_package_folder_lists_hold_assets():
    assert "assets" in build_lib.CODEX_PACKAGE_DIRS and "assets" in build_lib.CLAUDE_PACKAGE_DIRS


def test_documented_guard_matches_the_generated_command():
    """The READMEs quote the hook command; its guard test is the builder's (-x, not -f)."""
    guard = re.search(r'\[ (-\w) "\$f" \]', build_lib.GUARD)[1]
    for rel in ("harnesses/claude/README.md", "harnesses/codex/README.md", "core/hooks/README.md"):
        quoted = re.findall(r'\[ (-\w) "\$f" \] \|\| exit 0', (REPO / rel).read_text(encoding="utf-8"))
        assert quoted and set(quoted) == {guard}, rel


# --- stack markers and run-time detection (ADR 0006) ---


@pytest.mark.parametrize(
    "old,new,message",
    [
        ('markers = ["demo.toml"]', 'markers = "demo.toml"', "markers must be a non-empty list"),
        ('markers = ["demo.toml"]', "markers = []", "markers must be a non-empty list"),
        ('markers = ["demo.toml"]', 'markers = [""]', "markers must be a non-empty list"),
        ('markers = ["demo.toml"]', "markers = [1]", "markers must be a non-empty list"),
        ('markers = ["demo.toml"]', 'markers = ["a/b"]', "bad marker"),
        ('markers = ["demo.toml"]', 'markers = ["demo.toml", "demo.toml"]', "markers repeats a name"),
        ('markers = ["demo.toml"]', "", "detect needs markers"),
        ('detect = "demo.root"', "", "markers need detect"),
        ('detect = "demo.root"', "detect = 3", "detect must be a detector name"),
        ('detect = "demo.root"', 'detect = "demo/root.py:x"', "detect must be a detector name"),
        ('detect = "demo.root"', 'detect = "core.root"', "namespace 'demo'"),
        ('detect = "demo.root"', 'detect = "other.root"', "namespace 'demo'"),
    ],
)
def test_detect_and_markers_validated(tmp_path, old, new, message):
    assert old in DEMO_TOML
    root = make_repo(tmp_path, demo=DEMO_TOML.replace(old, new, 1))
    with pytest.raises(build_lib.BuildError, match=message):
        build_lib.read_all(root)
    # the CLI exits 2 and writes nothing
    result = build(root, tmp_path / "out")
    assert result.returncode == 2 and result.stderr.startswith("build: ")
    assert not (tmp_path / "out").exists()


def test_core_has_no_detector(tmp_path):
    for extra in ('detect = "core.root"\nmarkers = ["x"]\n', 'markers = ["x"]\n'):
        root = make_repo(
            tmp_path / str(abs(hash(extra))), core=CORE_TOML.replace('name = "core"\n', 'name = "core"\n' + extra)
        )
        with pytest.raises(build_lib.BuildError, match="core has no detector"):
            build_lib.read_all(root)


def test_unknown_stack_key_in_a_hook_is_refused(tmp_path):
    # a hook's stack is its folder, never a key
    root = make_repo(tmp_path, demo=DEMO_TOML.replace("timeout = 90", 'timeout = 90\nstack = "core"'))
    with pytest.raises(build_lib.BuildError, match="unknown key stack"):
        build_lib.read_all(root)


def test_dispatch_json_names_the_stack_of_every_hook_and_lists_the_stacks(tmp_path):
    root, _stack = demo(tmp_path)
    found = stacks(root)
    expected = [{"name": "demo", "detect": "demo.root", "markers": ["demo.toml"]}]
    for harness in ("claude", "codex"):
        core = build_lib.dispatch_doc(found["core"], harness)
        assert {hook["stack"] for hook in core["hooks"]} == {"core"}
        assert core["stacks"] == expected  # every tree lists every stack: the core digest needs them
        own = build_lib.dispatch_doc(found["demo"], harness)
        assert {hook["stack"] for hook in own["hooks"]} == {"demo"} and own["stacks"] == expected
        assert list(own)[:3] == ["plugin", "harness", "stacks"]
    # the hook keeps its key order: name, call, stack, events
    first = build_lib.dispatch_doc(found["demo"], "claude")["hooks"][0]
    assert list(first)[:4] == ["name", "call", "stack", "events"]


def test_a_stack_without_detect_is_listed_without_one(tmp_path):
    text = DEMO_TOML.replace('detect = "demo.root"\nmarkers = ["demo.toml"]\n', "")
    root, _stack = demo(tmp_path, text)
    assert build_lib.dispatch_doc(stacks(root)["core"], "claude")["stacks"] == [{"name": "demo"}]


def test_digest_gets_bundle_stacks_next_to_bundle_markers(tmp_path):
    root, _stack = demo(tmp_path)
    core = stacks(root)["core"]
    options = build_lib.dispatch_doc(core, "claude")["hooks"][0]["options"]
    assert options == {"bundle_markers": ["demo.toml"], "bundle_stacks": ["demo"]}


# [[setup]] items (zero setup): merged into the options of the core.setup_check hook.
SETUP_HOOK = """
[[hooks]]
name = "setup_check"
call = "core.setup_check"
events = ["session_start"]
"""
CORE_ITEM = """
[[setup]]
id = "launcher"
detect = "core.launcher"
scope = "machine"
message = "Run {buenzli} for {root}."
fix = "Run {buenzli} setup."
"""
DEMO_ITEMS = """
[[setup]]
id = "package"
detect = "demo.package"
scope = "project"
requires = ["config", "core.launcher"]
harnesses = ["claude", "codex"]
message = "Missing {name} in {root}."
fix_claude = "claude: {buenzli} add {name}"
fix_codex = "codex: {buenzli} add {name}"
options = { vars = ["name"], limit = 3 }

[[setup]]
id = "config"
detect = "core.config"
scope = "project"
optional = true
harnesses = ["codex"]
message = "No config."
fix = "Write one."
"""


def setup_plugin(tmp_path, core_items=CORE_ITEM, demo_items=DEMO_ITEMS, hook=SETUP_HOOK):
    root = make_repo(tmp_path, demo=DEMO_TOML + demo_items, core=CORE_TOML + hook + core_items)
    return build_lib.read_plugin(root)


def setup_entry(plugin, harness):
    hooks = [h for h in build_lib.dispatch_doc(plugin, harness)["hooks"] if h["call"] == "core.setup_check"]
    return hooks[0]["options"]["setup_items"]


def test_setup_items_merged_core_first(tmp_path):
    items = setup_entry(setup_plugin(tmp_path), "claude")
    assert [i["id"] for i in items] == ["core.launcher", "demo.package"]  # config is codex-only
    assert items[0] == {
        "id": "core.launcher",
        "stack": "core",
        "detect": "core.launcher",
        "scope": "machine",
        "optional": False,
        "requires": [],
        "message": "Run {buenzli} for {root}.",
        "fix": "Run {buenzli} setup.",
        "options": {},
    }
    assert items[1]["requires"] == ["demo.config", "core.launcher"] and items[1]["stack"] == "demo"
    codex = setup_entry(setup_plugin(tmp_path / "c"), "codex")
    assert [i["id"] for i in codex] == ["core.launcher", "demo.package", "demo.config"]
    assert codex[2]["optional"] is True


def test_setup_fix_per_harness(tmp_path):
    plugin = setup_plugin(tmp_path)
    assert setup_entry(plugin, "claude")[1]["fix"] == "claude: {buenzli} add {name}"
    assert setup_entry(plugin, "codex")[1]["fix"] == "codex: {buenzli} add {name}"
    assert setup_entry(plugin, "codex")[0]["fix"] == "Run {buenzli} setup."


def test_setup_item_options_copied(tmp_path):
    assert setup_entry(setup_plugin(tmp_path), "claude")[1]["options"] == {"vars": ["name"], "limit": 3}


def test_setup_requires_unknown_refused(tmp_path):
    with pytest.raises(build_lib.BuildError, match="requires demo.nope"):
        setup_plugin(tmp_path, demo_items=DEMO_ITEMS.replace('"config", ', '"nope", ', 1))
    with pytest.raises(build_lib.BuildError, match="itself"):
        setup_plugin(tmp_path / "s", demo_items=DEMO_ITEMS.replace('"config", ', '"package", ', 1))


def test_setup_duplicate_id_refused(tmp_path):
    with pytest.raises(build_lib.BuildError, match="share the id demo.config"):
        setup_plugin(tmp_path, demo_items=DEMO_ITEMS + DEMO_ITEMS.split("[[setup]]")[2].join(["[[setup]]", ""]))


@pytest.mark.parametrize(
    "old,new",
    [
        ("Missing {name}", "Missing {nme}"),
        ("in {root}.", "in {Root}."),
        ("in {root}.", "in {}."),
        ('"claude: {buenzli} add {name}"', '"claude: {nope}"'),
        ('vars = ["name"]', 'vars = ["Name"]'),
    ],
)
def test_setup_bad_placeholder_refused(tmp_path, old, new):
    assert old in DEMO_ITEMS
    with pytest.raises(build_lib.BuildError):
        setup_plugin(tmp_path, demo_items=DEMO_ITEMS.replace(old, new, 1))


@pytest.mark.parametrize(
    "old,new",
    [
        ('id = "package"', 'id = "Package"'),
        ('id = "package"', 'id = "pack.age"'),
        ('detect = "demo.package"', 'detect = "other.package"'),
        ('detect = "demo.package"', 'detect = "package"'),
        ('scope = "project"\nrequires', 'scope = "user"\nrequires'),
        ("fix_claude", 'fix = "x"\nfix_claude'),
        ('fix_codex = "codex: {buenzli} add {name}"', ""),
        ("limit = 3", "limit = 3 }\nbogus = { a = 1"),
    ],
)
def test_setup_bad_item_refused(tmp_path, old, new):
    assert old in DEMO_ITEMS
    with pytest.raises(build_lib.BuildError):
        setup_plugin(tmp_path, demo_items=DEMO_ITEMS.replace(old, new, 1))


def test_setup_items_without_setup_check_refused(tmp_path):
    with pytest.raises(build_lib.BuildError, match="core.setup_check"):
        setup_plugin(tmp_path, hook="")


def setup_registrations(text):
    """Names wired as setup detectors: the keys of a `map[string]Detector{` or
    `map[string]setup.Detector{` table (the built-in coreDetectors of package setup, the Elixir
    stack's setupcheck.Detectors); other tables (stack detectors, handlers) do not count."""
    names = set()
    for table in re.finditer(r"map\[string\](?:setup\.)?Detector\{\n(.*?)^\s*\}", text, re.M | re.S):
        names |= set(re.findall(r'^\s*"([a-z0-9_.]+)":', table.group(1), re.M))
    return names


def test_setup_registration_pin_ignores_other_registries():
    text = (
        'Handlers: map[string]model.Handler{\n\t"core.setup_check": h,\n}\n'
        'StackDetectors: map[string]stacks.Detector{\n\t"elixir.mix_root": d,\n}\n'
        'return map[string]setup.Detector{\n\t\t"elixir.package": d,\n\t}\n'
    )
    assert setup_registrations(text) == {"elixir.package"}
    table = 'var coreDetectors = map[string]Detector{\n\t"core.docs": detectDocs,\n}\n'
    assert setup_registrations(table) == {"core.docs"}


def test_every_repo_setup_detector_is_registered():
    # the core detectors are the built-in table coreDetectors (detectors.go), the stacks' the tables
    # of setupcheck.Detectors, golayout.Detectors, staticcheckcommit.Detectors and lintsetup.Detectors (wired by main.go;
    # TestWireCoversDispatchNames checks the wiring)
    registered = set()
    for rel in (
        "core/go/setup/detectors.go",
        "stacks/elixir/hooks/setupcheck/detectors.go",
        "stacks/go/hooks/golayout/detect.go",
        "stacks/go/hooks/staticcheckcommit/setup.go",
        "stacks/rust/hooks/lintsetup/lintsetup.go",
    ):
        registered |= setup_registrations((REPO / rel).read_text("utf-8"))
    detects = {item.detect for stack in build_lib.read_all(REPO) for item in stack.setup}
    assert detects and detects <= registered, detects - registered


@pytest.mark.parametrize(
    "harness,name", [("claude", "setup-core-items.json"), ("codex", "setup-core-items-codex.json")]
)
def test_golden_setup_dispatch_matches_build(harness, name):
    """The golden dispatch files carry the real core setup items, so a text change in
    core/stack.toml shows in the golden cases (regenerate the file from the build)."""
    path = REPO / "harnesses/test/fixtures/golden/dispatch-files" / name
    golden = json.loads(path.read_text("utf-8"))
    hooks = [
        h
        for h in build_lib.dispatch_doc(build_lib.read_plugin(REPO), harness)["hooks"]
        if h["call"] == "core.setup_check"
    ]
    core = [i for i in hooks[0]["options"]["setup_items"] if i["stack"] == "core"]
    assert core, "core/stack.toml declares no setup items"
    assert golden["hooks"][0]["options"]["setup_items"] == core


def test_golden_setup_check_dispatch_matches_build():
    """setup-check.json (the Elixir setup_check cases) carries the real core and Elixir items and the
    stacks list of the Claude build, so a text change in a stack.toml shows in the golden cases."""
    path = REPO / "harnesses/test/fixtures/golden/dispatch-files/setup-check.json"
    golden = json.loads(path.read_text("utf-8"))
    doc = build_lib.dispatch_doc(build_lib.read_plugin(REPO), "claude")
    hooks = [h for h in doc["hooks"] if h["call"] == "core.setup_check"]
    assert golden["stacks"] == doc["stacks"]
    assert golden["hooks"] == hooks


def test_golden_dispatch_copies_carry_current_setup_texts():
    """Every golden dispatch file that copies a real setup item carries its current message and fix
    (of the Claude or the Codex build), so a stale or reverted text in a stack.toml is red."""
    plugin = build_lib.read_plugin(REPO)
    built: dict[str, list[tuple[str, str]]] = {}
    for harness in ("claude", "codex"):
        for item in setup_entry(plugin, harness):
            built.setdefault(item["id"], []).append((item["message"], item["fix"]))
    checked = set()
    stale = []
    for path in sorted((REPO / "harnesses/test/fixtures/golden/dispatch-files").glob("*.json")):
        for hook in json.loads(path.read_text("utf-8")).get("hooks", []):
            # some cases carry deliberately malformed entries
            options = hook.get("options") if isinstance(hook, dict) else None
            if not isinstance(options, dict):
                continue
            for item in options.get("setup_items", []):
                if item["id"] not in built:
                    continue  # an item made up for a case
                checked.add((path.name, item["id"]))
                if (item["message"], item["fix"]) not in built[item["id"]]:
                    stale.append((path.name, item["id"]))
    for name in ("budget-real.json", "explain-all.json", "setup-check.json"):
        assert (name, "elixir.config") in checked
    assert not stale


def test_rust_hooks_get_the_rust_files():
    """The suffixes decide which changed files reach a hook: with another one the hook stays
    silent, and neither the delivery table nor the timeouts show it."""
    stack = next(s for s in build_lib.read_all(REPO) if s.name == "rust")
    assert [(h.name, h.call, list(h.suffixes)) for h in stack.hooks] == [
        ("fmt_changed", "rust.fmt_changed", [".rs"]),
        ("clippy_commit", "rust.clippy_commit", []),
        ("deny_commit", "rust.deny_commit", []),
    ]


def test_update_texts_derived():
    """The update texts are written once, as the fixes of core.rule_header; the builder copies them
    into the options of core.rules_ref and elixir.version."""
    plugin = build_lib.read_plugin(REPO)
    header = next(i for i in plugin.setup if i.id == "core.rule_header")
    for index, harness in enumerate(("claude", "codex")):
        built = {i["id"]: i for i in setup_entry(plugin, harness)}
        for ident in ("core.rules_ref", "elixir.version"):
            options = built[ident]["options"]
            assert options["update_claude"] == header.fix[0], (harness, ident)
            assert options["update_codex"] == header.fix[1], (harness, ident)
        assert built["core.rule_header"]["fix"] == header.fix[index]


def test_hand_written_update_text_refused(tmp_path):
    rules_ref = (
        '\n[[setup]]\nid = "rules_ref"\ndetect = "core.rules_ref"\nscope = "project"\n'
        'message = "m"\nfix = "f"\noptions = { update_claude = "mine" }\n'
    )
    header = (
        '\n[[setup]]\nid = "rule_header"\ndetect = "core.rule_header"\nscope = "project"\n'
        'message = "m"\nfix_claude = "a"\nfix_codex = "b"\n'
    )
    with pytest.raises(build_lib.BuildError, match="update_claude"):
        setup_plugin(tmp_path, core_items=CORE_ITEM + header + rules_ref)


def test_two_update_sources_refused(tmp_path):
    """A second item with detect core.rule_header would have its fixes ignored silently: refused."""
    header = (
        '\n[[setup]]\nid = "rule_header"\ndetect = "core.rule_header"\nscope = "project"\n'
        'message = "m"\nfix_claude = "a"\nfix_codex = "b"\n'
    )
    with pytest.raises(build_lib.BuildError, match="one item with detect core.rule_header"):
        setup_plugin(
            tmp_path, core_items=CORE_ITEM + header + header.replace('id = "rule_header"', 'id = "rule_header_2"')
        )


def test_setup_items_option_refused(tmp_path):
    hook = SETUP_HOOK + "options = { setup_items = [] }\n"
    with pytest.raises(build_lib.BuildError, match="setup_check.*setup_items"):
        setup_plugin(tmp_path, hook=hook)


def test_check_setup_runs_once(tmp_path, monkeypatch):
    root = make_repo(tmp_path, demo=DEMO_TOML + DEMO_ITEMS, core=CORE_TOML + SETUP_HOOK + CORE_ITEM)
    calls = []
    real = build_lib._check_setup
    monkeypatch.setattr(build_lib, "_check_setup", lambda s: (calls.append(1), real(s))[1])
    build_lib.read_plugin(root)
    assert len(calls) == 1


def test_setup_brace_escape_accepted(tmp_path):
    items = DEMO_ITEMS.replace('fix = "Write one."', 'fix = "Add {{:demo, \\"~> 1\\"}} to {root}."')
    plugin = setup_plugin(tmp_path, demo_items=items)
    assert setup_entry(plugin, "codex")[2]["fix"] == 'Add {{:demo, "~> 1"}} to {root}.'
    with pytest.raises(build_lib.BuildError, match="unknown placeholder"):
        setup_plugin(tmp_path / "n", demo_items=DEMO_ITEMS.replace("Write one.", "Write {nope}."))
    with pytest.raises(build_lib.BuildError, match="unknown placeholder"):
        setup_plugin(tmp_path / "m", demo_items=DEMO_ITEMS.replace("Write one.", "{{ok}} {nope}"))


@pytest.mark.parametrize("name", ["root", "buenzli"])
def test_setup_var_shadowing_refused(tmp_path, name):
    with pytest.raises(build_lib.BuildError, match="always fills"):
        setup_plugin(tmp_path, demo_items=DEMO_ITEMS.replace('vars = ["name"]', f'vars = ["{name}"]'))


def test_rebuild_after_partial_write_tree(tmp_path, monkeypatch):
    files = build_lib.claude_tree(build_lib.read_plugin(REPO), REPO)
    out = tmp_path / "out"
    tree = out / PLUGIN / "claude"
    real, count = Path.write_bytes, []

    def failing(self, data):
        count.append(1)
        if len(count) == 3:
            raise OSError("disk full")
        return real(self, data)

    monkeypatch.setattr(Path, "write_bytes", failing)
    with pytest.raises(OSError):
        build_lib.write_tree(tree, files)
    monkeypatch.undo()
    assert not build_lib.foreign(out, {"claude"})
    build_lib.write_tree(tree, files)
    assert build_lib.actual_files(tree) == set(files)


def test_embedded_ignores_doc_comment_mention(tmp_path):
    (tmp_path / "a.md").write_text("a")
    text = "// Package x.\n// The line below is prose:\n//go:embed *.md\npackage x\n\nvar y = 1\n"
    assert build_lib._embedded(tmp_path, text) == []


def test_embedded_reads_several_directives(tmp_path):
    for name in ("a.md", "b.md", "c.md"):
        (tmp_path / name).write_text(name)
    text = "package x\n\n//go:embed a.md\n//go:embed b.md\n\n//go:embed c.md\nvar FS embed.FS\n"
    assert [p.name for p in build_lib._embedded(tmp_path, text)] == ["a.md", "b.md", "c.md"]


def test_embedded_comment_between_directive_and_var(tmp_path):
    # Go allows blank lines and // comments between the directive and its declaration
    (tmp_path / "a.md").write_text("a")
    text = "package x\n\n//go:embed a.md\n// FS holds the templates.\n//\nvar FS embed.FS\n"
    assert [p.name for p in build_lib._embedded(tmp_path, text)] == ["a.md"]


def test_embedded_indented_directive_in_var_block(tmp_path):
    for name in ("a.md", "b.md", "c.md"):
        (tmp_path / name).write_text(name)
    text = (
        "package x\n\nvar (\n\t//go:embed a.md\n\tFS embed.FS\n\n\t// Other is the rest.\n"
        "\t//go:embed b.md\n\tOther embed.FS\n\tplain = 1\n)\n\n//go:embed c.md\nfunc f() {}\n"
    )
    assert [p.name for p in build_lib._embedded(tmp_path, text)] == ["a.md", "b.md"]


def test_embedded_directive_closing_a_var_block_is_not_an_embed(tmp_path):
    (tmp_path / "a.md").write_text("a")
    text = "package x\n\nvar (\n\tx = 1\n\t//go:embed a.md\n)\n\nfunc f() {}\n"
    assert build_lib._embedded(tmp_path, text) == []


def test_python_caches_in_a_skill_folder_are_never_copied(tmp_path):
    """A local test run can leave __pycache__/, *.pyc or *.pyo in a skill folder; no tree ships them."""
    root = make_repo(tmp_path)
    one = root / "stacks" / "demo" / "skills" / "one"
    (one / "__pycache__").mkdir()
    (one / "__pycache__" / "x.cpython-312.pyc").write_bytes(b"\0")
    (one / "stale.pyc").write_bytes(b"\0")
    (one / "stale.pyo").write_bytes(b"\0")
    plugin = build_lib.read_plugin(root)
    for files in (build_lib.claude_tree(plugin, root), build_lib.codex_tree(plugin, root)):
        assert "skills/one/SKILL.md" in files
        assert not [rel for rel in files if "__pycache__" in rel or rel.endswith((".pyc", ".pyo"))]

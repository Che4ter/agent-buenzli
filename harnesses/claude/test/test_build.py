"""Tests of harnesses/claude/build: the CLI over build_lib, the one plugin `agent-buenzli` built into
a folder from the stack.toml files (a throwaway repo from build_support; path validation lives in
harnesses/test/test_build_lib.py), its local catalogue and the public catalogue. Stdlib + pytest."""

import json
import os
import re
import stat
import subprocess
import sys

import held_back
import pytest
from build_support import CLAUDE_BUILD, PLUGIN, REPO, build, make_repo


def tree(out):
    return out / PLUGIN


def test_build_writes_one_plugin_and_its_catalogue(tmp_path):
    root, out = make_repo(tmp_path), tmp_path / "out"
    result = build(root, out)
    assert result.returncode == 0, result.stderr
    assert sorted(p.name for p in out.iterdir()) == [".claude-plugin", PLUGIN]
    assert (tree(out) / ".claude-plugin" / "plugin.json").read_text() == f'{{"name": "{PLUGIN}"}}\n'
    assert (tree(out) / "hooks" / "hooks.json").is_file()
    assert (tree(out) / "skills" / "one" / "SKILL.md").exists()
    assert os.stat(tree(out) / "bin" / "buenzli").st_mode & stat.S_IXUSR
    assert not os.stat(tree(out) / "hooks/dispatch.json").st_mode & stat.S_IXUSR
    assert not list(tree(out).rglob("*.py"))
    # the local catalogue points at the built folder
    catalogue = json.loads((out / ".claude-plugin" / "marketplace.json").read_text())
    assert catalogue["name"] == PLUGIN
    assert [(p["name"], p["source"]) for p in catalogue["plugins"]] == [(PLUGIN, "./agent-buenzli")]
    # nothing is written into the repo (no committed trees)
    assert not (root / "harnesses" / "claude" / PLUGIN).exists()


def test_the_one_dispatch_lists_core_first_then_each_stack(tmp_path):
    root, out = make_repo(tmp_path), tmp_path / "out"
    assert build(root, out).returncode == 0
    dispatch = json.loads((tree(out) / "hooks" / "dispatch.json").read_text())
    assert dispatch["plugin"] == PLUGIN
    assert [(h["stack"], h["name"]) for h in dispatch["hooks"]] == [
        ("core", "digest"),
        ("core", "instlog"),
        ("demo", "bundled_digest"),
        ("demo", "setup"),
        ("demo", "lint"),
    ]
    assert [s["name"] for s in dispatch["stacks"]] == ["demo"]


def test_rebuild_replaces_and_removes_stale_files(tmp_path):
    root, out = make_repo(tmp_path), tmp_path / "out"
    build(root, out)
    (tree(out) / "hooks/stale.sh").write_text("x\n")
    assert build(root, out).returncode == 0
    assert not (tree(out) / "hooks/stale.sh").exists()


def test_foreign_content_in_out_is_refused_before_anything_is_written(tmp_path):
    root, out = make_repo(tmp_path), tmp_path / "out"
    out.mkdir()
    (out / "notes.txt").write_text("keep\n")
    result = build(root, out)
    assert result.returncode == 2 and "notes.txt" in result.stderr
    assert not tree(out).exists() and (out / "notes.txt").read_text() == "keep\n"
    (out / "notes.txt").unlink()
    assert build(root, out).returncode == 0
    (tree(out) / "extra").mkdir()
    result = build(root, out)
    assert result.returncode == 2 and f"{PLUGIN}/extra" in result.stderr


def test_the_old_check_option_is_gone(tmp_path):
    result = build(make_repo(tmp_path), "--check")
    assert result.returncode == 2 and "Usage" in result.stderr


def test_bad_stack_toml_exit_2(tmp_path):
    root = make_repo(tmp_path, demo='name = "demo"\nnope = 1\n')
    result = build(root, tmp_path / "out")
    assert result.returncode == 2 and "unknown key nope" in result.stderr
    assert not (tmp_path / "out").exists()


def test_the_plugin_key_of_a_stack_toml_is_gone(tmp_path):
    root = make_repo(tmp_path, demo='name = "demo"\nplugin = "buenzli-demo"\n')
    result = build(root, tmp_path / "out")
    assert result.returncode == 2 and "unknown key plugin" in result.stderr


def test_bad_arguments_exit_2():
    for args in (["--nope"], [], ["--allow-placeholder", "out"]):
        result = subprocess.run([sys.executable, str(CLAUDE_BUILD), *args], capture_output=True, text=True, timeout=60)
        assert result.returncode == 2 and "Usage" in result.stderr, args


def test_catalogue_refuses_the_placeholder_pin(tmp_path):
    root, target = make_repo(tmp_path), tmp_path / "marketplace.json"
    result = build(root, "--catalogue", target)
    assert result.returncode == 2 and "placeholder" in result.stderr
    assert not target.exists()
    assert not (root / ".claude-plugin").exists()


def test_catalogue_with_a_real_pin_writes_the_git_subdir_source(tmp_path):
    root, target = make_repo(tmp_path), tmp_path / "marketplace.json"
    sha = "a" * 40
    pin = root / "harnesses" / "install-source.json"
    pin.write_text(pin.read_text().replace("0" * 40, sha))
    assert build(root, "--catalogue", target).returncode == 0
    doc = json.loads(target.read_text())
    assert doc["name"] == PLUGIN and [p["name"] for p in doc["plugins"]] == [PLUGIN]
    assert doc["plugins"][0]["source"] == {
        "source": "git-subdir",
        "url": "https://github.com/Che4ter/agent-buenzli-marketplace.git",
        "path": "claude/agent-buenzli",
        "ref": "main",
        "sha": sha,
    }
    # the default target is the file the export ships
    assert build(root, "--catalogue").returncode == 0
    assert json.loads((root / ".claude-plugin" / "marketplace.json").read_text()) == doc


def test_public_catalogue_renames_the_two_retired_plugins(tmp_path):
    """ADR 0007: `renames` makes `marketplace update` retire the 0.4 plugins in place of a second
    install. The names are built from parts: the names guard allows them only in the catalogue and
    its source."""
    retired = ["buenzli-" + "core", "buenzli-" + "elixir"]
    target = tmp_path / "marketplace.json"
    assert build(make_repo(tmp_path), "--catalogue", "--allow-placeholder", target).returncode == 0
    assert json.loads(target.read_text())["renames"] == {name: PLUGIN for name in retired}


def test_catalogue_allow_placeholder_writes_the_placeholder(tmp_path):
    root, target = make_repo(tmp_path), tmp_path / "marketplace.json"
    assert build(root, "--catalogue", "--allow-placeholder", target).returncode == 0
    assert json.loads(target.read_text())["plugins"][0]["source"]["sha"] == "0" * 40


def test_a_bad_install_source_exit_2(tmp_path):
    for text in (
        "not json",
        '{"repo": "x"}',
        '{"repo":"u","path":"p","ref":"r","sha":"abc"}',
        '{"repo":"u","path":"p","ref":"r","sha":"' + "a" * 40 + '"}',
        '{"repo":"u","path":"p","ref":"r","sha":"' + "a" * 40 + '","renames":{"x":1}}',
    ):
        root = make_repo(tmp_path / str(abs(hash(text))))
        (root / "harnesses" / "install-source.json").write_text(text)
        result = build(root, "--catalogue", "--allow-placeholder", tmp_path / "x.json")
        assert result.returncode == 2 and "install-source.json" in result.stderr, text


def test_the_committed_catalogue_is_what_the_writer_writes(tmp_path):
    if held_back.is_held_back(REPO):
        pytest.skip("the held-back 0.4 catalogue (public export before the pin export), see scripts/held_back.py")
    target = tmp_path / "marketplace.json"
    result = subprocess.run(
        [sys.executable, str(CLAUDE_BUILD), "--catalogue", "--allow-placeholder", str(target)],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 0, result.stderr
    assert (REPO / ".claude-plugin" / "marketplace.json").read_text() == target.read_text()


# The registration of the real plugin (lifted from the 0.4.0 test_setup_check.py).
def real_tree_files():
    import build_lib

    return build_lib.claude_tree(build_lib.read_plugin(REPO), REPO)


def test_hooks_json_matcher_and_command():
    files = real_tree_files()
    hooks = json.loads(files["hooks/hooks.json"].data)["hooks"]["SessionStart"][0]
    # one registration for the plugin; the setup check's own sources are filtered by dispatch
    assert {"startup", "clear"} <= set(hooks["matcher"].split("|"))
    command = hooks["hooks"][0]
    assert isinstance(command["timeout"], (int, float))
    assert command["command"] == (
        'f="${CLAUDE_PLUGIN_ROOT}/bin/buenzli"; [ -x "$f" ] || exit 0; exec "$f" hook claude session_start'
    )
    entry = [hook for hook in json.loads(files["hooks/dispatch.json"].data)["hooks"] if hook["name"] == "setup_check"]
    # a core hook now (stack.toml of core; its items come from the [[setup]] tables of every stack)
    assert [{k: v for k, v in hook.items() if k != "options"} for hook in entry] == [
        {
            "name": "setup_check",
            "call": "core.setup_check",
            "stack": "core",
            "events": ["session_start"],
            "sources": ["startup", "clear"],
            "guidance": True,
        }
    ]
    items = entry[0]["options"]["setup_items"]
    assert [i["id"] for i in items if i["stack"] == "core"] == [
        "core.superpowers",
        "core.rtk",
        "core.team_settings",
        "core.rule_header",
        "core.rules_ref",
        "core.rules_refresh",
        "core.hand_copy",
        "core.config",
        "core.stacks",
        "core.docs",
        "core.spec_format",
        "core.rules",
        "core.ci",
        "core.spec_gate",
        "core.agent_file",
    ]
    assert files["bin/buenzli"].executable


def test_the_core_skills_ship_with_the_stack_skills():
    """core/skills/README.md: the core skills come from core/skills, beside the Elixir skills."""
    files = real_tree_files()
    skills = sorted({path.split("/")[1] for path in files if path.startswith("skills/")})
    assert skills == [
        "adopt",
        "docs-migrate",
        "find-faults",
        "phoenix-liveview-dataflow",
        "rules-migrate",
        "spec-upgrade",
    ]
    for name in ("docs-migrate", "find-faults", "rules-migrate", "spec-upgrade"):
        assert files[f"skills/{name}/SKILL.md"].data == (REPO / "core" / "skills" / name / "SKILL.md").read_bytes()


def test_settings_snippet_names_the_plugin_folder():
    snippet = json.loads(real_tree_files()["hooks/settings.snippet.json"].data)["hooks"]
    entry = snippet["SessionStart"][0]
    assert {"startup", "clear"} <= set(entry["matcher"].split("|"))
    assert entry["hooks"][0]["command"] == (
        'f="<plugin folder>/bin/buenzli"; [ -x "$f" ] || exit 0; exec "$f" hook claude session_start'
    )
    for group in snippet.values():
        for item in group:
            for hook in item["hooks"]:
                assert hook["command"].startswith('f="<plugin folder>/bin/buenzli"; ')


def test_no_generated_file_is_tracked():
    """The plugin is built into a folder; harnesses/claude holds only inputs, the builder and tests."""
    listed = subprocess.run(
        ["git", "-C", str(REPO), "ls-files", "-z", "--", "harnesses/claude"], capture_output=True, text=True, check=True
    ).stdout.split("\0")
    tracked = [p for p in listed if p]
    allowed = ("harnesses/claude/manifests/", "harnesses/claude/templates/", "harnesses/claude/test/")
    kept = held_back.held_back_folders(REPO)  # the 0.4 folders of the public export until the pin export
    stray = [
        p
        for p in tracked
        if not p.startswith(allowed)
        and not held_back.inside(p, kept)
        and p not in ("harnesses/claude/build", "harnesses/claude/README.md")
    ]
    assert tracked and stray == []


def test_the_built_tree_holds_the_icon_its_manifest_names(tmp_path):
    out = tmp_path / "out"
    assert build(REPO, out).returncode == 0
    root = out / PLUGIN
    icon = json.loads((root / ".claude-plugin" / "plugin.json").read_text("utf-8"))["icon"]
    assert icon == "./assets/buenzli-256.png"
    assert (root / icon).read_bytes() == (REPO / "docs/assets/buenzli/buenzli-256.png").read_bytes()
    assert sorted(p.name for p in (root / "assets").iterdir()) == ["buenzli-256.png"]


# A shell line that an agent runs: `grep` with its pattern after `--` fails in Claude Code's shell (grep
# is a function there that runs ugrep), and a pipeline around it still exits 0. `git grep` takes
# paths after `--` and is not the shell's grep.
GREP_AFTER_DASHES = re.compile(r"(?<!git )\bgrep\b(?:[ \t]+-(?!-[ \t])[^ \t`|;]*(?:[ \t]+\d+)?)*[ \t]+--[ \t]")


def delivered_shell_texts():
    listed = subprocess.run(
        ["git", "ls-files", "-z", "--", "*.md", "*/stack.toml", ":!evidence", ":!**/fixtures/**", ":!**/testdata/**"],
        cwd=REPO,
        capture_output=True,
        text=True,
        timeout=60,
        check=True,
    ).stdout
    for rel in filter(None, listed.split("\0")):
        if not rel.endswith("CHANGELOG.md") and (REPO / rel).is_file():
            yield rel, (REPO / rel).read_text()


def test_grep_after_dashes_finder():
    assert GREP_AFTER_DASHES.search("git ls-remote x | grep -v -- '-' | sort")
    assert GREP_AFTER_DASHES.search("grep -- -x file")
    # an option that takes its number as a separate word
    assert GREP_AFTER_DASHES.search("grep -m 1 -- '-' f")
    assert GREP_AFTER_DASHES.search("grep -m 1 -v -- '-'")
    assert GREP_AFTER_DASHES.search("grep -A 3 -- -x f")
    assert not GREP_AFTER_DASHES.search("grep -v -e '-' | sort")
    assert not GREP_AFTER_DASHES.search("git grep -n x -- '*.md'")
    assert not GREP_AFTER_DASHES.search("grep -rn 'defmodule X' lib")


def test_no_delivered_shell_line_greps_a_pattern_after_dashes():
    texts = dict(delivered_shell_texts())
    assert "stacks/elixir/skills/adopt/SKILL.md" in texts and "stacks/elixir/README.md" in texts
    hits = [
        f"{rel}:{n}"
        for rel, text in texts.items()
        for n, line in enumerate(text.splitlines(), 1)
        if GREP_AFTER_DASHES.search(line)
    ]
    assert hits == []


def test_readmes_name_the_snippet_placeholder():
    import build_lib

    for rel in ("core/hooks/README.md", "stacks/elixir/hooks/README.md"):
        text = (REPO / rel).read_text()
        assert f"`{build_lib.SNIPPET_ROOT}`" in text, rel
        assert "<playbook>" not in text, rel

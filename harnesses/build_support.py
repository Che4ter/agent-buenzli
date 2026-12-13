"""Test support for the build tests (harnesses/test/test_build_lib.py,
harnesses/claude/test/test_build.py, harnesses/codex/test/test_codex_build.py; pytest.ini puts
harnesses/ on the path): a throwaway repo with the real launcher (harnesses/launcher/buenzli),
the stack `demo` and a core stack.toml written for the test (both merge into the plugin
agent-buenzli)."""

import json
import shutil
import subprocess
import sys
from pathlib import Path

import build_lib

REPO = Path(__file__).resolve().parents[1]
PLUGIN = "agent-buenzli"
CLAUDE_BUILD = REPO / "harnesses" / "claude" / "build"
CODEX_BUILD = REPO / "harnesses" / "codex" / "build"

CORE_TOML = """\
name = "core"

[[hooks]]
name = "digest_session"
call = "core.digest"
events = ["session_start"]
harnesses = ["codex"]
sources = ["startup", "clear", "compact"]
context_limit = 16000

[[hooks]]
name = "digest"
call = "core.digest"
events = ["subagent_start"]
context_limit = 16000

[[hooks]]
name = "path_rules"
call = "core.path_rules"
events = ["post_edit"]
harnesses = ["codex"]
context_limit = 8000

[[hooks]]
name = "instlog"
call = "core.instlog"
events = ["instructions_loaded"]
harnesses = ["claude"]
"""

DEMO_TOML = """\
name = "demo"
detect = "demo.root"
markers = ["demo.toml"]
skills = ["skills/one"]

[bundle]
"demo-digest.md" = "rules/digest.md"

[[hooks]]
name = "bundled_digest"
call = "core.digest_bundled"
events = ["session_start", "subagent_start"]
sources = ["startup", "clear", "compact"]
timeout = 10
options = { file = "demo-digest.md", marker = "demo.toml" }

[[hooks]]
name = "setup"
call = "demo.check"
events = ["session_start"]
sources = ["startup", "clear"]
timeout = 10

[[hooks]]
name = "lint"
call = "demo.lint"
events = ["post_edit", "post_shell"]
shell = true
suffixes = [".dm"]
timeout = 90
status = "Linting"
context_limit = 4000
"""


def make_repo(tmp_path, demo=DEMO_TOML, core=CORE_TOML):
    """A repo root with core/stack.toml, stacks/demo/, the manifest of the plugin and an
    install-source.json with the placeholder pin."""
    root = Path(tmp_path) / "repo"
    (root / "core").mkdir(parents=True)
    (root / "core" / "stack.toml").write_text(core, encoding="utf-8")
    launcher = root / "harnesses" / "launcher"
    launcher.mkdir(parents=True)
    shutil.copy2(REPO / "harnesses" / "launcher" / "buenzli", launcher / "buenzli")
    claude = root / "harnesses" / "claude"
    claude.mkdir(parents=True)
    codex = root / "harnesses" / "codex"
    codex.mkdir(parents=True)
    for folder in (claude, codex):
        (folder / "manifests" / PLUGIN).mkdir(parents=True)
        (folder / "manifests" / PLUGIN / "plugin.json").write_text(f'{{"name": "{PLUGIN}"}}\n', encoding="utf-8")
    # the Go source every tree carries as src/: a tiny module of this repo's shape (one entry package
    # that imports one package of the module, plus a test file and a goldentest file that stay out)
    for name in build_lib.SRC_FIXED:
        (root / name).parent.mkdir(parents=True, exist_ok=True)
        (root / name).write_text(f"# {name}\n", encoding="utf-8")
    (root / "go.mod").write_text("module example.test/demo\n\ngo 1.24\n", encoding="utf-8")
    entry, util = root / "core" / "go" / "cmd" / "buenzli", root / "core" / "go" / "util"
    entry.mkdir(parents=True)
    util.mkdir(parents=True)
    (entry / "main.go").write_text(
        'package main\n\nimport "example.test/demo/core/go/util"\n\nfunc main() { util.Run() }\n', encoding="utf-8"
    )
    (entry / "main_goldentest.go").write_text("//go:build goldentest\n\npackage main\n", encoding="utf-8")
    (util / "util.go").write_text("package util\n\nfunc Run() {}\n", encoding="utf-8")
    (util / "util_test.go").write_text("package util\n", encoding="utf-8")
    # the repo's file with the placeholder pin, whatever the repo pins now
    pin = json.loads((REPO / "harnesses" / "install-source.json").read_text(encoding="utf-8"))
    pin["sha"] = "0" * 40
    (root / "harnesses" / "install-source.json").write_text(json.dumps(pin, indent=2) + "\n", encoding="utf-8")
    stack = root / "stacks" / "demo"
    (stack / "rules").mkdir(parents=True)
    (stack / "skills" / "one").mkdir(parents=True)
    (stack / "rules" / "digest.md").write_text("1. Demo rule. (DEMO-01)\n", encoding="utf-8")
    (stack / "skills" / "one" / "SKILL.md").write_text("# one\n", encoding="utf-8")
    (stack / "stack.toml").write_text(demo, encoding="utf-8")
    return root


def build(root, *args):
    """harnesses/claude/build of this repo run on `root`; `args` are its arguments (the OUT folder
    last, or --catalogue)."""
    return subprocess.run(
        [sys.executable, str(CLAUDE_BUILD), "--root", str(root), *args],
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )


def codex_build(root, out, *args):
    """harnesses/codex/build of this repo run on `root`, the packages written below `out`."""
    return subprocess.run(
        [sys.executable, str(CODEX_BUILD), "--root", str(root), *args, str(out)],
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )

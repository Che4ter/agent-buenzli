"""The Go source every built plugin tree carries as `src/` (ADR 0007): the file list is
a pure function of the checkout (the same in the Claude and the Codex tree), holds what the binary
links and nothing else, and building the binary from `src/` alone gives the host build's bytes."""

import hashlib
import os
import shutil
import subprocess
import sys
from pathlib import Path

import build_lib
import pytest
from build_support import CLAUDE_BUILD, CODEX_BUILD, PLUGIN, REPO

MODULE = "github.com/Che4ter/agent-buenzli"
FIXED = {
    "go.mod",
    "go.sum",
    ".tool-versions",
    "VERSION",
    "scripts/build-binary",
    "scripts/build-binaries",
    "scripts/verify-binaries",
}


def src_files():
    return {
        rel[len("src/") :]: item
        for rel, item in build_lib.claude_tree(build_lib.read_plugin(REPO), REPO).items()
        if rel.startswith("src/")
    }


def go_env():
    return {**os.environ, "GOTOOLCHAIN": "local"}


needs_go = pytest.mark.skipif(shutil.which("go") is None, reason="go is not on PATH (run under mise)")


def test_src_holds_the_fixed_files_and_only_go_and_embedded_files_beside_them():
    names = set(src_files())
    assert FIXED <= names
    # beside the Go files only what a //go:embed line names: the templates of `buenzli docs template`
    embedded = {n for n in names if n.startswith("core/templates/") and n.endswith(".md")}
    assert "core/templates/adr-template.md" in embedded
    # the two rule-author templates are not docs templates and not embedded
    not_docs = {"claude-rules-example.md", "rule-file-template.md"}
    assert embedded == {
        "core/templates/" + p.name for p in (REPO / "core/templates").glob("*.md") if p.name not in not_docs
    }
    rest = names - FIXED - embedded
    assert rest and all(n.endswith(".go") and n.startswith(("core/go/", "stacks/", "core/templates/")) for n in rest)
    assert not [n for n in rest if n.endswith("_test.go")]
    assert not [n for n in names if "testhooks" in n or n.endswith("main_goldentest.go")]
    assert "core/go/cmd/buenzli/main.go" in names
    assert "core/go/hooklog/hooklog.go" in names
    assert "stacks/elixir/hooks/credochanged/credochanged.go" in names
    # the builds for every OS need the OS-specific files
    assert "core/go/shell/fingerprint_windows.go" in names
    assert not [n for n in names if n.startswith(("harnesses/", "docs/", "evidence/"))]
    assert os.access(REPO / "scripts/build-binary", os.X_OK) and src_files()["scripts/build-binary"].executable


@needs_go
def test_src_packages_are_the_ones_the_binary_links():
    out = subprocess.run(
        ["go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./core/go/cmd/buenzli"],
        cwd=REPO,
        env=go_env(),
        capture_output=True,
        text=True,
        check=True,
    ).stdout
    linked = {line.removeprefix(MODULE + "/") for line in out.split() if line.startswith(MODULE + "/")}
    carried = {n.rsplit("/", 1)[0] for n in src_files() if n.endswith(".go")}
    assert carried == linked


def test_src_is_the_same_in_both_trees_and_every_build(tmp_path):
    seen = []
    for number, script in enumerate((CLAUDE_BUILD, CODEX_BUILD, CLAUDE_BUILD)):
        out = tmp_path / f"out{number}"
        subprocess.run([sys.executable, str(script), str(out)], check=True, capture_output=True)
        src = out / PLUGIN / "src"
        files = {}
        for base, _dirs, names in os.walk(src):
            for name in names:
                path = os.path.join(base, name)
                files[os.path.relpath(path, src)] = (Path(path).read_bytes(), os.access(path, os.X_OK))
        seen.append(files)
    assert seen[0] and seen[0] == seen[1] == seen[2]
    assert set(seen[0]) == set(src_files())


@needs_go
def test_the_binary_built_from_src_equals_the_host_build(tmp_path):
    out = tmp_path / "out"
    subprocess.run([sys.executable, str(CLAUDE_BUILD), str(out)], check=True, capture_output=True)
    src = out / PLUGIN / "src"
    from_src, host = tmp_path / "from-src", tmp_path / "host"
    # inside src/ and alone: its own scripts/build-binary finds go.mod, VERSION and .tool-versions there
    done = subprocess.run(
        [str(src / "scripts" / "build-binary"), str(from_src)], cwd=src, env=go_env(), capture_output=True, text=True
    )
    assert done.returncode == 0, done.stderr
    subprocess.run([str(REPO / "scripts" / "build-binary"), str(host)], env=go_env(), check=True)

    def digest(path):
        return hashlib.sha256(path.read_bytes()).hexdigest()

    assert digest(from_src) == digest(host)

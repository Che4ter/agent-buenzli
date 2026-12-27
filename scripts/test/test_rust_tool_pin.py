"""The tagged Rust tests (build tag rusttools) fail for another cargo or Clippy than the rust row of
harnesses/toolchains.txt: each package that starts a real tool, run against stand-in tools. Needs go."""

import os
import subprocess
from pathlib import Path

import pytest
from test_toolchain_pins import toolchain_rows

ROOT = Path(__file__).resolve().parents[2]

# package of stacks/rust/hooks -> one of its tests that asks for cargo
PACKAGES = {
    "cargoproj": "TestRealTextsClassify",
    "clippycommit": "TestRealCommit",
    "denycommit": "TestRealDeny",
    "fmtchanged": "TestRealFmt",
    "lintsetup": "TestRealSetup",
}


def stand_ins(folder, cargo, clippy, deny="0.0.1"):
    """cargo, cargo-clippy, rustfmt and cargo-deny that only say a version."""
    body = f'#!/bin/sh\ncase "$*" in\n--version) echo "cargo {cargo} (x)";;\n"clippy --version") echo "clippy {clippy} (x)";;\n*) exit 9;;\nesac\n'
    for tool in ("cargo", "cargo-clippy", "rustfmt"):
        (folder / tool).write_text(body, encoding="utf-8")
        (folder / tool).chmod(0o755)
    (folder / "cargo-deny").write_text(f"#!/bin/sh\necho cargo-deny {deny}\n", encoding="utf-8")
    (folder / "cargo-deny").chmod(0o755)


@pytest.mark.parametrize("package", PACKAGES)
def test_another_version_than_the_pin_fails(tmp_path, package):
    pin = toolchain_rows()["rust"][0]
    clippy = "0.1." + pin.split(".")[1]
    env = {**os.environ, "PATH": f"{tmp_path}{os.pathsep}{os.environ['PATH']}", "GOTOOLCHAIN": "local"}
    command = ["go", "test", "-count=1", "-tags", "rusttools", "-run", f"^{PACKAGES[package]}$"]
    for cargo, lint, want in (
        ("1.0.0", clippy, f"needs cargo --version: {pin},"),
        (pin, "0.0.1", f"needs cargo clippy --version: {clippy},"),
    ):
        stand_ins(tmp_path, cargo, lint)
        r = subprocess.run(
            [*command, f"./stacks/rust/hooks/{package}"], cwd=ROOT, env=env, capture_output=True, text=True, timeout=600
        )
        assert r.returncode != 0 and want in r.stdout, r.stdout + r.stderr


def test_another_cargo_deny_than_the_pin_fails(tmp_path):
    rust, deny = toolchain_rows()["rust"][0], toolchain_rows()["cargo-deny"][0]
    stand_ins(tmp_path, rust, "0.1." + rust.split(".")[1])
    env = {**os.environ, "PATH": f"{tmp_path}{os.pathsep}{os.environ['PATH']}", "GOTOOLCHAIN": "local"}
    command = [
        "go",
        "test",
        "-count=1",
        "-tags",
        "rusttools",
        "-run",
        "^TestRealDeny$",
        "./stacks/rust/hooks/denycommit",
    ]
    r = subprocess.run(command, cwd=ROOT, env=env, capture_output=True, text=True, timeout=600)
    assert r.returncode != 0 and f"needs cargo-deny --version: {deny}," in r.stdout, r.stdout + r.stderr

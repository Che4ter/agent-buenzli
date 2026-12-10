"""One SHA256SUMS grammar, one case table (scripts/test/fixtures/sha256sums/cases.json).

The grammar is defined in core/process/public-release.md ("Release assets and SHA256SUMS"). Each reader of
the file is tested against the table: the grammar parser of scripts/publish-install-source and scripts/verify-binaries
(--parse-only, the format check a user can run on a download). Completeness (all six assets) is a rule of the
caller, not of the grammar, so an empty file is grammar-ok."""

import importlib.machinery
import importlib.util
import json
import re
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
CASES = json.loads((ROOT / "scripts/test/fixtures/sha256sums/cases.json").read_text())
IDS = [c["name"] for c in CASES]


def load_publish():
    loader = importlib.machinery.SourceFileLoader(
        "publish_install_source", str(ROOT / "scripts/publish-install-source")
    )
    spec = importlib.util.spec_from_loader("publish_install_source", loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


PUBLISH = load_publish()


def refusal_pattern(case):
    """The message a refusing reader gives: the line number, or for a whole-file refusal its reason."""
    expect = case["expect"]
    return re.escape(expect["error"]) if "error" in expect else rf"line {expect['error_line']}\b"


def test_the_table_covers_the_required_shapes():
    required = {
        "star markers",
        "CRLF line ends",
        "no final newline",
        "one 63-hex line",
        "uppercase hex",
        "tab separator",
        "single space separator",
        "duplicate name",
        "unknown arch riscv64",
        "windows without .exe",
        "linux with .exe",
        "path in name",
        "empty middle line",
        "empty file",
        "form feed inside a line",
        "U+2028 inside a line",
        "nul byte",
    }
    assert required <= set(IDS), sorted(required - set(IDS))
    assert any(c["expect"] == "ok" and not c["entries"] for c in CASES)


@pytest.mark.parametrize("case", CASES, ids=IDS)
def test_publish_install_source_parse_sums(case):
    data = case["text"].encode("utf-8")
    if case["expect"] == "ok":
        assert PUBLISH.parse_sums(data, "sums") == case["entries"]
    else:
        with pytest.raises(PUBLISH.Refusal, match=refusal_pattern(case)):
            PUBLISH.parse_sums(data, "sums")


@pytest.mark.parametrize("case", CASES, ids=IDS)
def test_verify_binaries_parse_only(case, tmp_path):
    f = tmp_path / "SHA256SUMS"
    f.write_bytes(case["text"].encode("utf-8"))
    r = subprocess.run(
        [str(ROOT / "scripts/verify-binaries"), "--parse-only", "--sums", str(f)], capture_output=True, text=True
    )
    if case["expect"] == "ok":
        assert r.returncode == 0, r.stderr
    else:
        assert r.returncode == 2, r.stderr
        assert re.search(refusal_pattern(case), r.stderr), r.stderr
        assert "skipped" not in r.stderr


def load_zip_builder():
    loader = importlib.machinery.SourceFileLoader("build_release_zip", str(ROOT / "scripts/build-release-zip"))
    spec = importlib.util.spec_from_loader("build_release_zip", loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


ZIPPER = load_zip_builder()


@pytest.mark.parametrize("case", CASES, ids=IDS)
def test_build_release_zip_parse_sums(case, tmp_path):
    f = tmp_path / "SHA256SUMS"
    f.write_bytes(case["text"].encode("utf-8"))
    if case["expect"] == "ok":
        assert ZIPPER.parse_sums(f) == case["entries"]
    else:
        with pytest.raises(ZIPPER.Refusal, match=refusal_pattern(case)):
            ZIPPER.parse_sums(f)


def test_publish_install_source_requires_all_six_assets():
    one = next(c for c in CASES if c["name"] == "host asset only")
    entries = PUBLISH.parse_sums(one["text"].encode(), "sums")
    with pytest.raises(PUBLISH.Refusal, match="six"):
        PUBLISH.require_six(entries, "sums")
    empty = PUBLISH.parse_sums(b"", "sums")
    with pytest.raises(PUBLISH.Refusal, match="six"):
        PUBLISH.require_six(empty, "sums")


def test_verify_binaries_full_run_needs_all_six_before_building(tmp_path):
    f = tmp_path / "SHA256SUMS"
    f.write_bytes(b"")
    r = subprocess.run([str(ROOT / "scripts/verify-binaries"), "--sums", str(f)], capture_output=True, text=True)
    assert r.returncode == 2 and "six" in r.stderr

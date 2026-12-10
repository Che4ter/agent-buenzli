"""scripts/build-release-zip: a deterministic zip laid out as the install source (ADR 0007):
the two trees with six binaries and a src/ each, the Codex catalogue,
SHA256SUMS, nothing else; sorted entries, one mtime, modes 755 for bin/* and for the files that are 100755 in git (src/scripts/*), 644 otherwise."""

import hashlib
import subprocess
import sys
import zipfile
from pathlib import Path

import build_lib
import pytest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "build-release-zip"
SIX = build_lib.RELEASE_ASSETS
EPOCH = 1796688000  # 2026-12-08, the tag date of a test run
VERSION = (ROOT / "VERSION").read_text().strip()


def namelist(path):
    with zipfile.ZipFile(path) as z:
        return z.namelist()


def read_entry(path, name):
    with zipfile.ZipFile(path) as z:
        return z.read(name)


def fake_binaries(folder, salt=""):
    """Six invented binaries and their SHA256SUMS (the format of scripts/build-binaries)."""
    folder.mkdir(parents=True, exist_ok=True)
    lines = []
    for n in SIX:
        data = f"fake binary {n} {salt}\n".encode()
        (folder / n).write_bytes(data)
        lines.append(f"{hashlib.sha256(data).hexdigest()}  {n}\n")
    (folder / "SHA256SUMS").write_text("".join(lines))
    return folder


def zip_it(bindir, out, version=VERSION, epoch=EPOCH, extra=()):
    return subprocess.run(
        [sys.executable, str(SCRIPT), "--mtime", str(epoch), *extra, version, str(bindir), str(out)],
        capture_output=True,
        text=True,
    )


@pytest.fixture(scope="module")
def built(tmp_path_factory):
    d = tmp_path_factory.mktemp("zip")
    bins = fake_binaries(d / "bins")
    a, b = d / "a.zip", d / "b.zip"
    ra, rb = zip_it(bins, a), zip_it(bins, b)
    assert ra.returncode == 0, ra.stderr
    assert rb.returncode == 0, rb.stderr
    return {"dir": d, "bins": bins, "a": a, "b": b}


def test_two_runs_give_one_hash(built):
    assert hashlib.sha256(built["a"].read_bytes()).digest() == hashlib.sha256(built["b"].read_bytes()).digest()


def test_entries_are_sorted_and_have_no_directory_entries(built):
    names = namelist(built["a"])
    assert names == sorted(names)
    assert not [n for n in names if n.endswith("/")]


def test_nothing_outside_the_layout(built):
    names = namelist(built["a"])
    outside = [
        n
        for n in names
        if not (
            n in ("SHA256SUMS", ".agents/plugins/marketplace.json")
            or n.startswith(("claude/agent-buenzli/", "codex/agent-buenzli/"))
        )
    ]
    assert outside == []
    # src/ stays inside each tree (spec 7.5), none at the root; the two copies are byte-identical
    assert not [n for n in names if n.startswith("src/")]
    with zipfile.ZipFile(built["a"]) as z:
        for h in ("claude", "codex"):
            assert [n for n in names if n.startswith(f"{h}/agent-buenzli/src/")]
        pairs = {n.split("/", 1)[1]: z.read(n) for n in names if n.startswith("claude/agent-buenzli/src/")}
        assert pairs and all(z.read("codex/" + k) == v for k, v in pairs.items())


def test_the_codex_catalogue_points_at_the_codex_tree(built):
    import json

    cat = json.loads(read_entry(built["a"], ".agents/plugins/marketplace.json"))
    assert cat["plugins"][0]["source"] == {"source": "local", "path": "./codex/agent-buenzli"}


def test_each_tree_holds_the_six_binaries_and_the_launcher(built):
    names = set(namelist(built["a"]))
    for h in ("claude", "codex"):
        for n in SIX + ["buenzli"]:
            assert f"{h}/agent-buenzli/bin/{n}" in names
    assert "claude/agent-buenzli/.claude-plugin/plugin.json" in names
    assert "codex/agent-buenzli/.codex-plugin/plugin.json" in names


def test_modes_and_mtime_are_fixed(built):
    with zipfile.ZipFile(built["a"]) as z:
        for zi in z.infolist():
            if "/agent-buenzli/src/" in zi.filename:
                continue  # src/ keeps the git file modes: test_src_modes_are_the_git_file_modes
            want = 0o755 if "/bin/" in zi.filename else 0o644
            assert (zi.external_attr >> 16) == 0o100000 | want, zi.filename
            assert zi.date_time == (2026, 12, 8, 0, 0, 0), zi.filename


def test_binaries_and_sums_inside_equal_the_input(built):
    with zipfile.ZipFile(built["a"]) as z:
        assert z.read("SHA256SUMS") == (built["bins"] / "SHA256SUMS").read_bytes()
        for h in ("claude", "codex"):
            for n in SIX:
                assert z.read(f"{h}/agent-buenzli/bin/{n}") == (built["bins"] / n).read_bytes()


def test_other_mtime_gives_other_hash(built):
    out = built["dir"] / "c.zip"
    assert zip_it(built["bins"], out, epoch=EPOCH + 86400 * 2).returncode == 0
    assert out.read_bytes() != built["a"].read_bytes()


def test_a_binary_not_in_the_sums_is_refused(tmp_path):
    bins = fake_binaries(tmp_path / "bins")
    (bins / SIX[0]).write_bytes(b"tampered")
    r = zip_it(bins, tmp_path / "x.zip")
    assert r.returncode == 2 and "does not match" in r.stderr
    assert not (tmp_path / "x.zip").exists()


def test_a_malformed_sums_line_is_refused(tmp_path):
    bins = fake_binaries(tmp_path / "bins")
    sums = (bins / "SHA256SUMS").read_text().replace(" ", "", 1)
    (bins / "SHA256SUMS").write_text(sums)
    r = zip_it(bins, tmp_path / "x.zip")
    assert r.returncode == 2 and "line 1" in r.stderr


def test_a_missing_binary_is_refused(tmp_path):
    bins = fake_binaries(tmp_path / "bins")
    (bins / SIX[2]).unlink()
    r = zip_it(bins, tmp_path / "x.zip")
    assert r.returncode == 2 and "missing" in r.stderr


def test_a_version_that_is_not_this_checkouts_is_refused(tmp_path):
    bins = fake_binaries(tmp_path / "bins")
    r = zip_it(bins, tmp_path / "x.zip", version="9.9.9")
    assert r.returncode == 2 and "VERSION" in r.stderr


def test_usage_errors_exit_2(tmp_path):
    bins = fake_binaries(tmp_path / "bins")
    r = subprocess.run(
        [sys.executable, str(SCRIPT), VERSION, str(bins), str(tmp_path / "x.zip")], capture_output=True, text=True
    )
    assert r.returncode == 2 and "usage" in r.stderr  # no --mtime
    assert zip_it(bins, tmp_path / "y.zip", epoch=100).returncode == 2


def git_mode(rel):
    out = subprocess.run(["git", "-C", str(ROOT), "ls-files", "-s", "--", rel], capture_output=True, text=True).stdout
    return out.split()[0] if out else None


def test_src_modes_are_the_git_file_modes(built):
    """src/X is a copy of the repo file X: the zip keeps its git mode (100755 stays 755), so the proof from an
    unpacked plugin (src/scripts/verify-binaries) can run its own build scripts."""
    with zipfile.ZipFile(built["a"]) as z:
        seen = {}
        for zi in z.infolist():
            if "/agent-buenzli/src/" not in zi.filename:
                continue
            rel = zi.filename.split("/agent-buenzli/src/", 1)[1]
            want = {"100755": 0o755, "100644": 0o644}[git_mode(rel)]
            assert (zi.external_attr >> 16) & 0o777 == want, zi.filename
            seen[rel] = want
        assert seen["scripts/build-binary"] == 0o755
        assert seen["scripts/verify-binaries"] == 0o755


def test_a_checkout_without_version_is_a_refusal(tmp_path):
    """A missing VERSION is exit 2 naming it (documented codes are 0 and 2), never a traceback."""
    import shutil

    (tmp_path / "scripts").mkdir()
    shutil.copy2(SCRIPT, tmp_path / "scripts" / "build-release-zip")
    (tmp_path / "harnesses").symlink_to(ROOT / "harnesses")
    r = subprocess.run(
        [
            sys.executable,
            str(tmp_path / "scripts" / "build-release-zip"),
            "--mtime",
            str(EPOCH),
            VERSION,
            str(tmp_path / "bins"),
            str(tmp_path / "out.zip"),
        ],
        capture_output=True,
        text=True,
    )
    assert r.returncode == 2 and "VERSION" in r.stderr and "Traceback" not in r.stderr

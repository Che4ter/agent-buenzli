"""scripts/publish-install-source against a local fixture "release" (a folder standing in for
`gh release download`, through BUENZLI_RELEASE_ASSETS_DIR, an env seam for tests only), a source clone
holding the tag and an install-source clone: no network, nothing pushed (ADR 0007, WRITE-01/WRITE-02)."""

import hashlib
import json
import os
import subprocess
import sys
from pathlib import Path

import build_lib
import pytest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "publish-install-source"
ZIP = ROOT / "scripts" / "build-release-zip"
VERSION = (ROOT / "VERSION").read_text().strip()
SIX = build_lib.RELEASE_ASSETS
EPOCH = 1796688000
ZIP_NAME = f"agent-buenzli-{VERSION}.zip"


def git(cwd, *args, check=True, env=None):
    e = {
        **os.environ,
        "GIT_AUTHOR_NAME": "T",
        "GIT_AUTHOR_EMAIL": "t@example.invalid",
        "GIT_COMMITTER_NAME": "T",
        "GIT_COMMITTER_EMAIL": "t@example.invalid",
        **(env or {}),
    }
    r = subprocess.run(
        ["git", "-C", str(cwd), "-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false", *args],
        capture_output=True,
        text=True,
        env=e,
    )
    if check and r.returncode != 0:
        raise AssertionError(f"git {args}: {r.stderr}")
    return r.stdout.strip()


def make_release(folder, salt=""):
    """A release folder: six fake binaries, SHA256SUMS and the zip built from them."""
    folder.mkdir(parents=True)
    lines = []
    for n in SIX:
        data = f"fake binary {n} {salt}\n".encode()
        (folder / n).write_bytes(data)
        lines.append(f"{hashlib.sha256(data).hexdigest()}  {n}\n")
    (folder / "SHA256SUMS").write_text("".join(lines))
    r = subprocess.run(
        [sys.executable, str(ZIP), "--mtime", str(EPOCH), VERSION, str(folder), str(folder / ZIP_NAME)],
        capture_output=True,
        text=True,
    )
    assert r.returncode == 0, r.stderr
    return folder


@pytest.fixture
def world(tmp_path):
    """release folder, source clone (SHA256SUMS at the tag), empty install-source clone, identity file."""
    rel = make_release(tmp_path / "release")
    src = tmp_path / "source"
    src.mkdir()
    git(src, "init", "-q", "-b", "main")
    (src / "SHA256SUMS").write_bytes((rel / "SHA256SUMS").read_bytes())
    (src / "VERSION").write_text(VERSION + "\n")
    git(src, "add", "-A")
    git(src, "commit", "-q", "-m", "export")
    git(src, "tag", "-a", f"v{VERSION}", "-m", "release")
    remote = tmp_path / "remote.git"
    git(tmp_path, "init", "-q", "--bare", "-b", "main", str(remote))
    ins = tmp_path / "install"
    git(tmp_path, "clone", "-q", str(remote), str(ins))
    ident = tmp_path / "ident"
    ident.write_text("Public Bot\nbot@example.invalid\n")
    return {"rel": rel, "src": src, "ins": ins, "remote": remote, "ident": ident, "tmp": tmp_path}


def publish(w, version=VERSION, rel=None, extra_env=None):
    env = {
        **os.environ,
        "BUENZLI_RELEASE_ASSETS_DIR": str(rel or w["rel"]),
        "BUENZLI_PUBLIC_IDENTITY": str(w["ident"]),
        **(extra_env or {}),
    }
    return subprocess.run(
        [sys.executable, str(SCRIPT), version, str(w["src"]), str(w["ins"])], capture_output=True, text=True, env=env
    )


def head(w):
    return git(w["ins"], "rev-parse", "-q", "--verify", "HEAD", check=False)


def test_happy_path_commits_the_layout_with_the_exec_bit(world):
    r = publish(world)
    assert r.returncode == 0, r.stderr
    commit = head(world)
    assert commit and f"install-source commit: {commit}" in r.stdout
    assert f"git -C {world['ins']} push origin main" in r.stdout
    tree = git(world["ins"], "ls-tree", "-r", commit).splitlines()
    modes = {line.split("\t")[1]: line.split()[0] for line in tree}
    for h in ("claude", "codex"):
        for n in SIX + ["buenzli"]:
            assert modes[f"{h}/agent-buenzli/bin/{n}"] == "100755", n
    for h in ("claude", "codex"):
        assert modes[f"{h}/agent-buenzli/src/scripts/verify-binaries"] == "100755"
        assert modes[f"{h}/agent-buenzli/src/scripts/build-binary"] == "100755"
        assert modes[f"{h}/agent-buenzli/src/go.mod"] == "100644"
    assert modes["SHA256SUMS"] == "100644"
    assert modes[".agents/plugins/marketplace.json"] == "100644"
    for h in ("claude", "codex"):
        assert any(p.startswith(f"{h}/agent-buenzli/src/") for p in modes)
    assert not [p for p in modes if p.startswith("src/")]
    assert {p.split("/")[0] for p in modes} <= {"claude", "codex", "SHA256SUMS", ".agents"}


def test_a_hook_of_another_repository_does_not_redirect_the_run(world):
    user = world["tmp"] / "user"
    user.mkdir()
    git(user, "init", "-q", "-b", "main")
    (user / "own.txt").write_text("own\n")
    git(user, "add", "-A")
    git(user, "commit", "-q", "-m", "own")
    before = git(user, "for-each-ref") + git(user, "count-objects", "-v")
    hook = {"GIT_DIR": str(user / ".git"), "GIT_INDEX_FILE": str(user / ".git" / "index")}
    r = publish(world, extra_env=hook)
    assert r.returncode == 0, r.stderr
    assert f"install-source commit: {head(world)}" in r.stdout
    assert git(user, "for-each-ref") + git(user, "count-objects", "-v") == before


def test_codex_catalogue_is_local_and_points_at_the_codex_tree(world):
    assert publish(world).returncode == 0
    cat = json.loads(git(world["ins"], "show", "HEAD:.agents/plugins/marketplace.json"))
    assert cat["plugins"][0]["source"] == {"source": "local", "path": "./codex/agent-buenzli"}
    assert cat["plugins"][0]["policy"]["installation"] == "AVAILABLE"


def test_commit_carries_identity_sizes_and_the_release_trailer(world):
    assert publish(world).returncode == 0
    who = git(world["ins"], "log", "-1", "--format=%an|%ae|%cn|%ce")
    assert who == "Public Bot|bot@example.invalid|Public Bot|bot@example.invalid"
    msg = git(world["ins"], "log", "-1", "--format=%B")
    assert f"Release: v{VERSION}" in msg
    for n in SIX:
        assert f"{n} {len((world['rel'] / n).read_bytes())}" in msg


def test_nothing_is_pushed_and_the_clone_stays_clean(world):
    assert publish(world).returncode == 0
    assert git(world["remote"], "for-each-ref") == ""
    assert git(world["ins"], "status", "--porcelain", "--ignored") == ""


def test_rerun_with_the_same_content_makes_no_commit(world):
    first = publish(world)
    assert first.returncode == 0
    commit = head(world)
    second = publish(world)
    assert second.returncode == 0, second.stderr
    assert head(world) == commit
    assert git(world["ins"], "rev-list", "--count", "HEAD") == "1"
    assert f"install-source commit: {commit}" in second.stdout


def test_same_version_with_different_content_exits_1(world):
    assert publish(world).returncode == 0
    commit = head(world)
    other = make_release(world["tmp"] / "release2", salt="changed")
    git(world["src"], "tag", "-f", "-a", f"v{VERSION}", "-m", "again", check=False)
    (world["src"] / "SHA256SUMS").write_bytes((other / "SHA256SUMS").read_bytes())
    git(world["src"], "commit", "-q", "-am", "other")
    git(world["src"], "tag", "-f", "-a", f"v{VERSION}", "-m", "again")
    r = publish(world, rel=other)
    assert r.returncode == 1, r.stderr
    assert "different content" in r.stderr
    assert head(world) == commit


def test_a_binary_not_matching_the_tags_sums_is_refused(world):
    (world["rel"] / SIX[2]).write_bytes(b"swapped after the release was built")
    r = publish(world)
    assert r.returncode == 2 and SIX[2] in r.stderr
    assert head(world) == ""


def test_sums_asset_differing_from_the_tags_sums_is_refused(world):
    (world["src"] / "SHA256SUMS").write_text("0" * 64 + f"  {SIX[0]}\n")
    git(world["src"], "commit", "-q", "-am", "x")
    git(world["src"], "tag", "-f", "-a", f"v{VERSION}", "-m", "again")
    r = publish(world)
    assert r.returncode == 2 and head(world) == ""


def test_a_missing_tag_is_refused(world):
    git(world["src"], "tag", "-d", f"v{VERSION}")
    r = publish(world)
    assert r.returncode == 2 and f"v{VERSION}" in r.stderr and head(world) == ""


def test_an_extra_asset_is_refused(world):
    (world["rel"] / "notes.txt").write_text("hello")
    r = publish(world)
    assert r.returncode == 2 and "notes.txt" in r.stderr and head(world) == ""


def test_a_missing_asset_is_refused(world):
    (world["rel"] / ZIP_NAME).unlink()
    r = publish(world)
    assert r.returncode == 2 and head(world) == ""


def test_a_zip_with_a_path_outside_the_layout_is_refused(world):
    import zipfile

    zp = world["rel"] / ZIP_NAME
    with zipfile.ZipFile(zp, "a") as z:
        z.writestr("../evil", "x")
    r = publish(world)
    assert r.returncode == 2 and "evil" in r.stderr and head(world) == ""


def test_a_binary_inside_the_zip_not_matching_the_sums_is_refused(world):
    import zipfile

    zp = world["rel"] / ZIP_NAME
    with zipfile.ZipFile(zp) as old:
        items = [(zi, old.read(zi.filename)) for zi in old.infolist()]
    with zipfile.ZipFile(zp, "w") as z:
        for zi, data in items:
            z.writestr(zi, b"tampered" if zi.filename == f"claude/agent-buenzli/bin/{SIX[0]}" else data)
    r = publish(world)
    assert r.returncode == 2 and SIX[0] in r.stderr and head(world) == ""


def test_a_dirty_install_clone_is_refused(world):
    (world["ins"] / "stray.txt").write_text("x")
    r = publish(world)
    assert r.returncode == 2 and "not clean" in r.stderr
    assert head(world) == ""


def test_usage_errors_exit_2(world):
    r = subprocess.run(
        [sys.executable, str(SCRIPT), "not-a-version", str(world["src"]), str(world["ins"])],
        capture_output=True,
        text=True,
    )
    assert r.returncode == 2
    r = subprocess.run([sys.executable, str(SCRIPT)], capture_output=True, text=True)
    assert r.returncode == 2 and "usage" in r.stderr


def objects(w):
    return git(w["ins"], "count-objects", "-v")


def test_a_refused_or_repeated_run_writes_no_object(world):
    before = objects(world)
    (world["rel"] / SIX[2]).write_bytes(b"swapped")
    assert publish(world).returncode == 2
    assert objects(world) == before


def test_a_repeated_run_writes_no_object(world):
    assert publish(world).returncode == 0
    before = objects(world)
    assert publish(world).returncode == 0
    assert objects(world) == before


def test_a_refusal_after_the_tree_is_built_writes_no_object(world):
    """Different content for a published version: refused (exit 1) after write_tree ran."""
    assert publish(world).returncode == 0
    before = objects(world)
    rewrite_zip(
        world, lambda zi, data: (zi, data + b"\n// changed") if zi.filename.endswith("/src/go.mod") else (zi, data)
    )
    r = publish(world)
    assert r.returncode == 1, r.stderr
    assert objects(world) == before


def rewrite_zip(w, change, compress=None):
    """Rewrite the release zip, each entry through change(zipinfo, data) -> (zipinfo, data)."""
    import zipfile

    zp = w["rel"] / ZIP_NAME
    with zipfile.ZipFile(zp) as old:
        items = [change(zi, old.read(zi.filename)) for zi in old.infolist()]
    with zipfile.ZipFile(zp, "w") as z:
        for zi, data in items:
            if compress is not None:
                zi.compress_type = compress
            z.writestr(zi, data)
    return zp


def test_a_zip_entry_with_a_bad_crc_is_a_refusal(world):
    import zipfile

    probe = b"crc probe content 0123456789"
    zp = rewrite_zip(
        world,
        lambda zi, data: (zi, probe) if zi.filename.endswith("/src/go.mod") else (zi, data),
        compress=zipfile.ZIP_STORED,
    )
    raw = zp.read_bytes()
    assert raw.count(probe) == 2  # the claude and the codex copy
    zp.write_bytes(raw.replace(probe, probe[:-1] + b"X"))
    r = publish(world)
    assert r.returncode == 2, r.stderr
    assert "Traceback" not in r.stderr and "go.mod" in r.stderr and head(world) == ""


def test_a_manifest_that_is_not_an_object_is_a_refusal(world):
    rewrite_zip(
        world,
        lambda zi, data: (
            (zi, b"[]") if zi.filename == "claude/agent-buenzli/.claude-plugin/plugin.json" else (zi, data)
        ),
    )
    r = publish(world)
    assert r.returncode == 2, r.stderr
    assert "Traceback" not in r.stderr and "not a JSON object" in r.stderr


def test_an_identity_file_that_is_not_utf8_is_a_refusal(world):
    world["ident"].write_bytes(b"\xff\xfe name\nmail\n")
    r = publish(world)
    assert r.returncode == 2, r.stderr
    assert "Traceback" not in r.stderr and "public-identity" in r.stderr


def test_an_unexpected_error_exits_2_naming_only_its_kind(world, tmp_path):
    shim = tmp_path / "shim.py"
    shim.write_text(
        "import runpy, sys\n"
        "import zipfile\n"
        "def boom(*a, **k):\n    raise ZeroDivisionError('x')\n"
        "zipfile.ZipFile = boom\n"
        f"sys.argv = [{str(SCRIPT)!r}] + sys.argv[1:]\n"
        f"runpy.run_path({str(SCRIPT)!r}, run_name='__main__')\n"
    )
    env = {
        **os.environ,
        "BUENZLI_RELEASE_ASSETS_DIR": str(world["rel"]),
        "BUENZLI_PUBLIC_IDENTITY": str(world["ident"]),
    }
    r = subprocess.run(
        [sys.executable, str(shim), VERSION, str(world["src"]), str(world["ins"])],
        capture_output=True,
        text=True,
        env=env,
    )
    assert r.returncode == 2 and "unexpected ZeroDivisionError" in r.stderr and "Traceback" not in r.stderr


def test_a_bin_entry_without_the_exec_bit_is_still_755(world):
    def drop_x(zi, data):
        if zi.filename == "claude/agent-buenzli/bin/buenzli":
            zi.external_attr = 0o100644 << 16
        return zi, data

    rewrite_zip(world, drop_x)
    r = publish(world)
    assert r.returncode == 0, r.stderr
    line = git(world["ins"], "ls-tree", "HEAD", "claude/agent-buenzli/bin/buenzli")
    assert line.startswith("100755 ")


def test_a_root_src_in_the_zip_is_refused(world):
    import zipfile

    with zipfile.ZipFile(world["rel"] / ZIP_NAME, "a") as z:
        z.writestr("src/main.go", "package main")
    r = publish(world)
    assert r.returncode == 2 and "src/main.go" in r.stderr and head(world) == ""


def test_a_tree_without_src_is_refused(world):
    import zipfile

    zp = world["rel"] / ZIP_NAME
    with zipfile.ZipFile(zp) as old:
        items = [
            (zi, old.read(zi.filename))
            for zi in old.infolist()
            if not zi.filename.startswith("codex/agent-buenzli/src/")
        ]
    with zipfile.ZipFile(zp, "w") as z:
        for zi, data in items:
            z.writestr(zi, data)
    r = publish(world)
    assert r.returncode == 2 and "src/" in r.stderr and head(world) == ""


def test_the_asset_seam_warns_loudly(world):
    r = publish(world)
    assert "test seam in use" in r.stderr

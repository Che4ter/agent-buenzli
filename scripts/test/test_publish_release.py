"""scripts/publish-install-source's sibling scripts/publish-release against a fake `gh` first on PATH: it logs
its arguments and answers `release view` from JSON fixtures (the first and the second read), so no network and
no real repo is touched."""

import json
import os
import subprocess
import sys
from pathlib import Path

import build_lib
import pytest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "publish-release"
VERSION = "0.5.0-rc.9"
TAG = f"v{VERSION}"

FAKE_GH = f"""#!{sys.executable}
import json, os, sys
from pathlib import Path

d = Path(os.environ["FAKE_GH_DIR"])
with open(d / "log", "a") as f:
    f.write(" ".join(sys.argv[1:]) + "\\n")
if sys.argv[1:3] == ["release", "view"]:
    n = len(list(d.glob("seen-*"))) + 1
    (d / f"seen-{{n}}").write_text("")
    p = d / f"view{{n}}.json"
    if not p.exists():
        print("release not found", file=sys.stderr)
        sys.exit(1)
    print(p.read_text())
elif sys.argv[1:3] == ["release", "edit"]:
    if (d / "edit-fails").exists():
        print("HTTP 502", file=sys.stderr)
        sys.exit(1)
    sys.exit(0)
elif sys.argv[1] == "api":
    p = d / "immutable"
    status, out = json.loads(p.read_text()) if p.exists() else (200, '{{"enabled": true}}')
    print(out)
    if status != 200:
        print(f"gh: nope (HTTP {{status}})", file=sys.stderr)
        sys.exit(1)
else:
    sys.exit(3)
"""


def names(version=VERSION):
    return [*build_lib.RELEASE_ASSETS, "SHA256SUMS", f"agent-buenzli-{version}.zip"]


def assets(ns=None):
    return [{"name": n, "state": "uploaded", "size": 10} for n in (names() if ns is None else ns)]


def view(**over):
    v = {
        "isDraft": True,
        "isPrerelease": "-" in VERSION,
        "isImmutable": False,
        "name": TAG,
        "body": "notes",
        "assets": assets(),
    }
    v.update(over)
    return v


def published(**over):
    return view(**{"isDraft": False, "isImmutable": True, **over})


@pytest.fixture
def gh(tmp_path):
    d = tmp_path / "gh"
    d.mkdir()
    bindir = tmp_path / "bin"
    bindir.mkdir()
    (bindir / "gh").write_text(FAKE_GH)
    (bindir / "gh").chmod(0o755)

    class Gh:
        dir = d

        def case(self, first, second=None):
            (d / "view1.json").write_text(json.dumps(first))
            if second is not None:
                (d / "view2.json").write_text(json.dumps(second))

        def immutable(self, status, out="{}"):
            (d / "immutable").write_text(json.dumps([status, out]))

        def log(self):
            p = d / "log"
            return p.read_text().splitlines() if p.exists() else []

        def edits(self):
            return [line for line in self.log() if line.startswith("release edit")]

        def run(self, *args, version=VERSION, env=None):
            e = {**os.environ, "PATH": f"{bindir}{os.pathsep}{os.environ['PATH']}", "FAKE_GH_DIR": str(d)}
            e.pop("BUENZLI_RELEASE_REPO", None)
            e.update(env or {})
            return subprocess.run(
                [sys.executable, str(SCRIPT), *([version] if version else []), *args],
                capture_output=True,
                text=True,
                env=e,
            )

    return Gh()


def test_publishes_complete_draft(gh):
    gh.case(view(), published())
    r = gh.run()
    assert r.returncode == 0, r.stderr
    assert gh.edits() == [f"release edit {TAG} --draft=false --repo Che4ter/agent-buenzli"]
    assert "buenzli-linux-amd64" in r.stdout


def test_repo_option_and_env(gh):
    gh.case(view(), published())
    assert gh.run("--repo", "o/n").returncode == 0
    assert all("--repo o/n" in line or line == "api repos/o/n/immutable-releases" for line in gh.log())
    for p in gh.dir.glob("seen-*"):
        p.unlink()
    (gh.dir / "log").unlink()
    assert gh.run(env={"BUENZLI_RELEASE_REPO": "x/y"}).returncode == 0
    assert all("--repo x/y" in line or line == "api repos/x/y/immutable-releases" for line in gh.log())


def test_refuses_published(gh):
    gh.case(published())
    r = gh.run()
    assert r.returncode == 1
    assert "already published" in r.stderr
    assert gh.edits() == []


def test_refuses_published_incomplete_says_what_to_do(gh):
    gh.case(published(assets=[]))
    r = gh.run()
    assert r.returncode == 1
    assert "published but incomplete" in r.stderr
    assert "burn the version" in r.stderr
    assert gh.edits() == []


def test_refuses_published_complete_says_so(gh):
    gh.case(published())
    r = gh.run()
    assert r.returncode == 1
    assert "complete" in r.stderr
    assert "incomplete" not in r.stderr
    assert gh.edits() == []


@pytest.mark.parametrize("bad", [{"state": "starter"}, {"size": 0}])
def test_refuses_broken_upload(gh, bad):
    a = assets()
    a[0].update(bad)
    gh.case(view(assets=a))
    r = gh.run()
    assert r.returncode == 1
    assert names()[0] in r.stderr
    assert gh.edits() == []


def test_edit_fails_still_draft(gh):
    (gh.dir / "edit-fails").write_text("")
    gh.case(view(), view())
    r = gh.run()
    assert r.returncode == 2
    assert "still a draft" in r.stderr
    assert "502" in r.stderr


def test_edit_fails_but_published(gh):
    (gh.dir / "edit-fails").write_text("")
    gh.case(view(), published())
    r = gh.run()
    assert r.returncode == 0
    assert "published" in r.stdout


def test_edit_fails_published_incomplete(gh):
    (gh.dir / "edit-fails").write_text("")
    gh.case(view(), published(assets=[]))
    r = gh.run()
    assert r.returncode == 1
    assert "published but incomplete" in r.stderr
    assert len(gh.edits()) == 1


def test_reread_fails_after_edit(gh):
    gh.case(view())
    r = gh.run()
    assert r.returncode == 2
    assert "may be published" in r.stderr
    assert f"gh release view {TAG}" in r.stderr
    assert "burn the version" in r.stderr
    assert len(gh.edits()) == 1


def test_reread_malformed_after_edit(gh):
    gh.case(view())
    (gh.dir / "view2.json").write_text("[]")
    r = gh.run()
    assert r.returncode == 2
    assert "may be published" in r.stderr


def test_refuses_missing_asset(gh):
    gh.case(view(assets=assets(names()[:-1])))
    r = gh.run()
    assert r.returncode == 1
    assert f"agent-buenzli-{VERSION}.zip" in r.stderr
    assert gh.edits() == []


def test_refuses_extra_asset(gh):
    gh.case(view(assets=assets([*names(), "stray.txt"])))
    r = gh.run()
    assert r.returncode == 1
    assert "stray.txt" in r.stderr
    assert gh.edits() == []


def test_refuses_empty_notes(gh):
    gh.case(view(body="  \n"))
    r = gh.run()
    assert r.returncode == 1
    assert "body" in r.stderr or "notes" in r.stderr
    assert gh.edits() == []


def test_refuses_name_not_tag(gh):
    gh.case(view(name="Release 9"))
    r = gh.run()
    assert r.returncode == 1
    assert "name" in r.stderr
    assert gh.edits() == []


@pytest.mark.parametrize("flag", [False, True])
def test_refuses_prerelease_mismatch(gh, flag):
    version = "0.5.0" if flag else VERSION
    v = view(name=f"v{version}", isPrerelease=flag, assets=assets(names(version)))
    gh.case(v)
    r = gh.run(version=version)
    assert r.returncode == 1
    assert "prerelease" in r.stderr.lower()
    assert gh.edits() == []


def test_after_publish_incomplete(gh):
    gh.case(view(), published(assets=[]))
    r = gh.run()
    assert r.returncode == 1
    assert "published but incomplete" in r.stderr
    assert "delete the release" in r.stderr
    assert len(gh.edits()) == 1


def test_after_publish_not_immutable(gh):
    gh.case(view(), published(isImmutable=False))
    r = gh.run()
    assert r.returncode == 1
    assert "published but incomplete" in r.stderr
    assert "immutable" in r.stderr
    assert len(gh.edits()) == 1


def test_after_publish_still_draft(gh):
    gh.case(view(), view())
    r = gh.run()
    assert r.returncode == 2
    assert "still a draft" in r.stderr
    assert "burn" not in r.stderr
    assert len(gh.edits()) == 1


def test_no_release(gh):
    r = gh.run()
    assert r.returncode == 2
    assert gh.edits() == []


def test_gh_missing(tmp_path):
    r = subprocess.run(
        [sys.executable, str(SCRIPT), VERSION],
        capture_output=True,
        text=True,
        env={**os.environ, "PATH": str(tmp_path)},
    )
    assert r.returncode == 2
    assert "gh" in r.stderr


def test_malformed_answer(gh):
    (gh.dir / "view1.json").write_text("[]")
    r = gh.run()
    assert r.returncode == 2
    assert gh.edits() == []


@pytest.mark.parametrize("bad", ["v0.5.0", "0.5", "x", "0.5.0 rc"])
def test_bad_version(gh, bad):
    r = gh.run(version=bad)
    assert r.returncode == 2
    assert gh.log() == []


def test_usage(gh):
    assert gh.run(version=None).returncode == 2
    assert gh.run("--bogus").returncode == 2


@pytest.mark.parametrize(
    ("status", "out"),
    [(404, "{}"), (200, '{"enabled": false}'), (200, '{"enabled": null}'), (200, '{"enabled": "false"}')],
)
def test_refuses_when_immutable_releases_are_off(gh, status, out):
    gh.immutable(status, out)
    gh.case(view(), published())
    r = gh.run()
    assert r.returncode == 1
    assert "immutable releases" in r.stderr
    assert gh.edits() == []


def test_immutable_setting_unreadable_warns(gh):
    gh.immutable(403)
    gh.case(view(), published())
    r = gh.run()
    assert r.returncode == 0, r.stderr
    assert "warning" in r.stderr
    assert "immutable releases" in r.stderr
    assert len(gh.edits()) == 1


@pytest.mark.parametrize(
    ("status", "out", "said"),
    [(500, "{}", "HTTP 500"), (200, "[]", "no `enabled`"), (200, "no json", "no `enabled`")],
)
def test_immutable_setting_bad_answer_stops(gh, status, out, said):
    gh.immutable(status, out)
    gh.case(view(), published())
    r = gh.run()
    assert r.returncode == 2
    assert "immutable-releases" in r.stderr
    assert said in r.stderr
    assert gh.edits() == []


def test_duplicate_asset_is_named(gh):
    gh.case(view(assets=assets([*names(), "SHA256SUMS"])))
    r = gh.run()
    assert r.returncode == 1
    assert "duplicate: ['SHA256SUMS']" in r.stderr
    assert "unexpected: []" not in r.stderr
    assert gh.edits() == []


@pytest.mark.parametrize("bad", ["x", "a/b/c", "o/..", "../n", "o/n?x=1", "o n/x"])
@pytest.mark.parametrize("source", ["option", "env"])
def test_bad_repo_is_usage(gh, bad, source):
    r = gh.run("--repo", bad) if source == "option" else gh.run(env={"BUENZLI_RELEASE_REPO": bad})
    assert r.returncode == 2
    assert "OWNER/NAME" in r.stderr
    assert gh.log() == []


def test_not_found_names_the_draft_access(gh):
    r = gh.run()
    assert r.returncode == 2
    assert "release not found" in r.stderr
    assert "cannot see drafts" in r.stderr

"""Tests for Elixir mode of `buenzli fetch-rules` (the program comes from FETCH_RULES): `--checkout DIR --sha SHA [--check]`, the mode
`mix buenzli.rules_sync` runs for the core rules and the other listed stacks.

The playbook is a temp git repo built from the synthetic files in fixtures/elixir-mode/ with a fixed
git identity and dates; projects are written for the test (invented app `demo_app`). Stdlib + pytest.
"""

import json
import os
import shutil
import subprocess

from fetch_rules_program import program

HERE = os.path.dirname(os.path.abspath(__file__))
FIXTURE = os.path.join(HERE, "fixtures", "elixir-mode")

GIT_ENV = {
    "GIT_AUTHOR_NAME": "Demo Author",
    "GIT_AUTHOR_EMAIL": "author@example.invalid",
    "GIT_COMMITTER_NAME": "Demo Committer",
    "GIT_COMMITTER_EMAIL": "committer@example.invalid",
    "GIT_AUTHOR_DATE": "2026-01-01T00:00:00+00:00",
    "GIT_COMMITTER_DATE": "2026-01-01T00:00:00+00:00",
    "GIT_CONFIG_GLOBAL": os.devnull,
    "GIT_CONFIG_SYSTEM": os.devnull,
}
MIX_HEADER = "<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Sources, in order:\n  demo-dep 1 x\n-->\n"


def git(cwd, *args):
    r = subprocess.run(["git", *args], cwd=cwd, capture_output=True, text=True, env={**os.environ, **GIT_ENV})
    assert r.returncode == 0, r.stderr
    return r.stdout.strip()


def playbook(tmp_path):
    """Return (dir, head sha) of a committed copy of the fixture playbook."""
    d = str(tmp_path / "deps" / "demo_playbook")
    shutil.copytree(FIXTURE, d)
    git(d, "init", "-q")
    git(d, "add", "-A")
    git(d, "commit", "-q", "--no-gpg-sign", "-m", "fixture")
    return d, git(d, "rev-parse", "HEAD")


def project(tmp_path, stacks='["elixir"]', extra=""):
    root = tmp_path / "proj"
    root.mkdir(exist_ok=True)
    (root / "buenzli.toml").write_text(f'stacks = {stacks}\notp_app = "demo_app"\n{extra}', encoding="utf-8")
    return str(root)


def run(root, *args, env=None):
    base = {k: v for k, v in os.environ.items() if k not in ("BUENZLI_CHECKOUT", "XDG_CACHE_HOME")}
    return subprocess.run(
        [program(), "--root", root, *args],
        capture_output=True,
        text=True,
        env={**base, **(env or {})},
    )


def rules(root):
    d = os.path.join(root, ".claude", "rules")
    return sorted(os.listdir(d)) if os.path.isdir(d) else []


def read(root, name):
    with open(os.path.join(root, ".claude", "rules", name), encoding="utf-8") as f:
        return f.read()


def ok(root, pb, sha, *more):
    r = run(root, "--checkout", pb, "--sha", sha, *more)
    assert r.returncode == 0, r.stdout + r.stderr
    return r


def test_elixir_mode_writes_core_with_otp_app_globs(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    ok(root, pb, sha)
    assert rules(root) == ["core-structure.md", "core-time.md", "core-writes.md", "glob-table.json"]
    text = read(root, "core-writes.md")
    assert f"  agent-buenzli {sha} core/rules/core-writes.md\n" in text
    assert '  - "lib/demo_app/**"' in text and '  - "lib/demo_app_web/controllers/**"' in text
    assert "my_app" not in text
    assert json.loads(read(root, "glob-table.json"))["core-time.md"] == ["lib/demo_app/**"]


def test_core_structure_written_with_06_config(tmp_path):
    # a 0.6-shaped config: [[elixir.files]] entries without review.md; the core files do not depend on it
    pb, sha = playbook(tmp_path)
    extra = (
        '[elixir]\n\n[[elixir.files]]\nname = "digest.md"\nsources = ["stacks/elixir/rules/digest.md"]\n\n'
        '[[elixir.files]]\nname = "liveview.md"\nsources = ["stacks/elixir/rules/liveview.md"]\npaths = ["lib/**"]\n'
    )
    root = project(tmp_path, extra=extra)
    r = ok(root, pb, sha)
    assert "core-structure.md" in rules(root)
    assert '  - "lib/**"' in read(root, "core-structure.md")
    assert "up to date" in ok(root, pb, sha, "--check").stdout
    assert r.returncode == 0


def test_elixir_mode_writes_other_listed_stack(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path, stacks='["elixir", "android"]')
    ok(root, pb, sha)
    names = rules(root)
    assert "android-testing.md" in names
    assert not any("liveview" in n for n in names)  # stacks/elixir is never read
    assert "stacks/elixir" not in "".join(read(root, n) for n in names if n.endswith(".md"))
    # the Android row joins the Elixir row for the core globs
    assert '  - "**/src/main/**/domain/**"' in read(root, "core-time.md")


def test_elixir_mode_code_globs_reach_a_marked_core_file(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path, stacks='["elixir", "go"]', extra='[code]\ngo = ["auth/**/*.go"]\n')
    ok(root, pb, sha)
    text = read(root, "core-writes.md")
    assert text.startswith("---\npaths:\n") and text.split("---\n")[1].rstrip().endswith('- "auth/**/*.go"')
    assert "code:" not in text.split("-->")[0]
    assert "auth/**/*.go" not in read(root, "core-time.md")
    assert json.loads(read(root, "glob-table.json"))["core-writes.md"][-1] == "auth/**/*.go"
    assert "up to date" in ok(root, pb, sha, "--check").stdout


def test_elixir_mode_keeps_mix_files(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    os.makedirs(os.path.join(root, ".claude", "rules"))
    with open(os.path.join(root, ".claude", "rules", "liveview.md"), "w", encoding="utf-8") as f:
        f.write(MIX_HEADER + "\nmix body\n")
    with open(os.path.join(root, ".claude", "rules", "glob-table.json"), "w", encoding="utf-8") as f:
        json.dump({"liveview.md": ["lib/demo_app_web/**"]}, f)
    ok(root, pb, sha)
    assert read(root, "liveview.md") == MIX_HEADER + "\nmix body\n"
    assert json.loads(read(root, "glob-table.json"))["liveview.md"] == ["lib/demo_app_web/**"]
    r = ok(root, pb, sha, "--check")
    assert "up to date" in r.stdout


def test_elixir_mode_umbrella_warning(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    with open(os.path.join(root, "mix.exs"), "w", encoding="utf-8") as f:
        f.write('defmodule Demo.MixProject do\n  def project, do: [apps_path: "apps"]\nend\n')
    r = ok(root, pb, sha)
    assert "umbrella" in r.stderr and "core-time.md" in r.stderr
    covered = project(
        tmp_path, extra='[overrides."core-time.md"]\npaths = ["apps/**"]\n[overrides."core-writes.md"]\npaths = []\n'
    )
    r = ok(covered, pb, sha)
    assert "umbrella" not in r.stderr


def test_checkout_dirty_refused(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    with open(os.path.join(pb, "core", "rules", "core-time.md"), "a", encoding="utf-8") as f:
        f.write("- edited after the commit\n")
    r = run(root, "--checkout", pb, "--sha", sha)
    assert r.returncode == 2 and r.stderr.startswith("fetch-rules: ")
    assert "uncommitted" in r.stderr and "the dependency checkout" in r.stderr
    assert rules(root) == []


def test_checkout_sha_mismatch_refused(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    other = "0123456789abcdef0123456789abcdef01234567"
    r = run(root, "--checkout", pb, "--sha", other)
    assert r.returncode == 2 and "does not match HEAD" in r.stderr
    r = run(root, "--checkout", pb, "--sha", sha[:12])
    assert r.returncode == 2 and "40-character" in r.stderr
    assert rules(root) == []


def test_checkout_missing_refused(tmp_path):
    root = project(tmp_path)
    missing = str(tmp_path / "deps" / "buenzli_elixir")
    r = run(root, "--checkout", missing, "--sha", "0123456789abcdef0123456789abcdef01234567")
    assert r.returncode == 2 and missing in r.stderr and "mix deps.get" in r.stderr
    assert rules(root) == []


def test_flags_without_elixir_refused(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    with open(os.path.join(root, "buenzli.toml"), "w", encoding="utf-8") as f:
        f.write(f'repo = "{pb}"\nref = "{sha}"\nstacks = ["android"]\n')
    r = run(root, "--checkout", pb, "--sha", sha)
    assert r.returncode == 2 and 'need "elixir"' in r.stderr and "Elixir mode" in r.stderr
    assert rules(root) == []


def test_checkout_without_sha_refused(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    for args in (("--checkout", pb), ("--sha", sha)):
        r = run(root, *args)
        assert r.returncode == 2 and "go together" in r.stderr
    assert rules(root) == []


def test_check_drift_exit_1(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    r = run(root, "--checkout", pb, "--sha", sha, "--check")
    assert r.returncode == 1 and "core-time.md is missing" in r.stdout
    assert r.stdout.rstrip().endswith("Run `mix buenzli.rules_sync` to regenerate.")
    ok(root, pb, sha)
    assert "up to date" in ok(root, pb, sha, "--check").stdout
    with open(os.path.join(root, ".claude", "rules", "core-time.md"), "a", encoding="utf-8") as f:
        f.write("hand edit\n")
    r = run(root, "--checkout", pb, "--sha", sha, "--check")
    assert r.returncode == 1 and "core-time.md is changed" in r.stdout


def test_check_refuses_symlinked_core_output(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    ok(root, pb, sha)
    d = os.path.join(root, ".claude", "rules")
    keep = os.path.join(d, "core-time.keep")  # not *.md: extras() does not list it
    shutil.copyfile(os.path.join(d, "core-time.md"), keep)
    with open(keep, encoding="utf-8") as f:
        kept = f.read()
    os.remove(os.path.join(d, "core-time.md"))
    os.symlink("core-time.keep", os.path.join(d, "core-time.md"))
    r = run(root, "--checkout", pb, "--sha", sha, "--check")
    assert r.returncode == 2, r.stdout + r.stderr
    assert "core-time.md" in r.stderr and "symlink" in r.stderr
    r = run(root, "--checkout", pb, "--sha", sha)
    assert r.returncode == 2, r.stdout + r.stderr
    with open(keep, encoding="utf-8") as f:
        assert f.read() == kept


def test_elixir_mode_ignores_env_checkout_and_cache(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    junk = str(tmp_path / "junk")
    ok_run = run(root, "--checkout", pb, "--sha", sha, env={"BUENZLI_CHECKOUT": junk, "XDG_CACHE_HOME": junk})
    assert ok_run.returncode == 0, ok_run.stderr
    assert not os.path.exists(junk)


def test_elixir_folder_of_checkout_never_matters(tmp_path):
    # stacks/elixir belongs to the mix task: untracked files, or the folder gone, change nothing here
    pb, sha = playbook(tmp_path)
    with open(os.path.join(pb, "stacks", "elixir", "rules", "scratch.md"), "w", encoding="utf-8") as f:
        f.write("untracked\n")
    root = project(tmp_path)
    ok(root, pb, sha)
    shutil.rmtree(os.path.join(pb, "stacks", "elixir"))
    ok(root, pb, sha, "--check")


def test_elixir_config_refuses_checkout_and_sha(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    r = run(root, "--elixir-config", "--checkout", pb, "--sha", sha)
    assert r.returncode == 2
    assert "error" in json.loads(r.stdout)
    assert not os.path.exists(os.path.join(root, ".claude"))


def test_core_false_reads_no_folder_so_dirty_checkout_is_fine(tmp_path):
    # nothing to read: git status must not scan the whole checkout
    pb, sha = playbook(tmp_path)
    with open(os.path.join(pb, "stacks", "elixir", "rules", "liveview.md"), "a", encoding="utf-8") as f:
        f.write("edited\n")
    with open(os.path.join(pb, "stray.txt"), "w", encoding="utf-8") as f:
        f.write("stray\n")
    root = project(tmp_path, extra="core = false\n")
    ok(root, pb, sha)
    assert not any(n.startswith("core-") for n in rules(root))


def playbook_without(tmp_path, folder):
    """A committed playbook whose HEAD lacks `folder` (a deleted tracked folder would be dirty instead)."""
    d = str(tmp_path / "deps" / "demo_playbook")
    shutil.copytree(FIXTURE, d)
    shutil.rmtree(os.path.join(d, *folder.split("/")))
    git(d, "init", "-q")
    git(d, "add", "-A")
    git(d, "commit", "-q", "--no-gpg-sign", "-m", "fixture")
    return d, git(d, "rev-parse", "HEAD")


def test_checkout_missing_core_or_stack_folder_named(tmp_path):
    pb, sha = playbook_without(tmp_path / "one", "stacks/android")
    root = project(tmp_path / "one", stacks='["elixir", "android"]')
    r = run(root, "--checkout", pb, "--sha", sha)
    assert r.returncode == 2 and "stacks/android/ not found in the dependency checkout" in r.stderr
    assert "raise the tag of `buenzli_elixir` in mix.exs" in r.stderr and "`ref`" not in r.stderr
    pb2, sha2 = playbook_without(tmp_path / "two", "core")
    root2 = project(tmp_path / "two")
    r = run(root2, "--checkout", pb2, "--sha", sha2)
    assert r.returncode == 2 and "core/ not found in the dependency checkout" in r.stderr
    assert "buenzli_elixir" not in r.stderr and "`ref`" not in r.stderr


def test_uppercase_sha_stamps_lowercase(tmp_path):
    pb, sha = playbook(tmp_path)
    root = project(tmp_path)
    ok(root, pb, sha.upper())
    text = read(root, "core-writes.md")
    assert f"  agent-buenzli {sha} core/rules/core-writes.md\n" in text
    assert sha.upper() not in text

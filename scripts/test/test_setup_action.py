"""setup/action.yml (0.5.0-P3 Task 7): the composite action that installs the pinned buenzli binary.

A text test: actionlint (suite `ci: actionlint`) lints ci.yml and release.yml only, never setup/action.yml, so
this file is the only static check of the action. Its live proof is the `setup-scripts` job of ci.yml (a
fixture copy of the action) and the mirror run listed in core/process/public-release.md."""

import os
import re
import subprocess
import textwrap
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
ACTION = (ROOT / "setup/action.yml").read_text()
CI = (ROOT / ".github/workflows/ci.yml").read_text()


def steps(text=None):
    """The list items of `steps:`, as text dedented so the `- ` marker sits in column 0.

    No fixed indent: the item indent is that of the first `- ` line below `steps:`; the test
    below re-indents the file and still reads the same steps."""
    lines = (ACTION if text is None else text).split("\n")
    start = next(i for i, ln in enumerate(lines) if re.fullmatch(r" *steps:", ln))
    base = len(lines[start]) - len(lines[start].lstrip())
    marker = None
    blocks = []
    for ln in lines[start + 1 :]:
        if ln.strip() and len(ln) - len(ln.lstrip()) <= base:
            break
        if marker is None and ln.lstrip().startswith("- "):
            marker = len(ln) - len(ln.lstrip())
        if marker is None:
            continue
        if ln.startswith(" " * marker + "- "):
            blocks.append([])
        blocks[-1].append(ln[marker:])
    return ["\n".join(b).rstrip("\n") + "\n" for b in blocks]


def test_the_step_reader_ignores_the_indent():
    shifted = "\n".join(("  " + ln if ln.strip() else ln) for ln in ACTION.split("\n"))
    assert steps(shifted) == steps() and len(steps()) >= 2


def run_bodies():
    """Every `run: |` body (indented block) and every one-line `run:` value."""
    out = []
    for m in re.finditer(r"^( +)run: (\|[-+]?)?(.*)\n((?:\1 +.*\n|\n)*)", ACTION, re.M):
        out.append(m.group(3) + "\n" + m.group(4))
    return out


def test_it_is_a_composite_action():
    assert re.search(r"^runs:\n  using: composite$", ACTION, re.M)


def test_inputs_and_output():
    for name in ("version", "verify-attestation", "repository", "token"):
        assert re.search(rf"^  {name}:$", ACTION, re.M), name
    assert re.search(r"verify-attestation:\n(?:    .*\n)*?    default: \"true\"", ACTION)
    assert "default: ${{ github.token }}" in ACTION
    assert re.search(r"^outputs:\n  path:$", ACTION, re.M)


def test_no_uses_step():
    assert not re.search(r"^\s*(- )?uses:", ACTION, re.M)


def test_every_run_has_shell_bash():
    ss = steps()
    assert ss
    for s in ss:
        assert re.search(r"^  run:", s, re.M), s
        assert re.search(r"^  shell: bash$", s, re.M), s


def test_no_expression_inside_a_run_body():
    bodies = run_bodies()
    assert bodies
    for b in bodies:
        assert "${{" not in b, b


def test_the_token_is_in_the_env_of_the_attestation_step_only():
    with_token = [s for s in steps() if "inputs.token" in s]
    assert len(with_token) == 1
    s = with_token[0]
    assert re.search(r"^  env:\n(?:    .*\n)*?    GH_TOKEN: \$\{\{ inputs\.token \}\}", s, re.M)
    assert "--require-attestation" in s or "--no-attestation" in s
    assert ACTION.count("inputs.token") == 1


def test_sums_and_version_come_from_the_actions_own_checkout():
    assert "$GITHUB_ACTION_PATH/../SHA256SUMS" in ACTION
    assert 'root="$GITHUB_ACTION_PATH/.."' in ACTION
    assert "--sums" in ACTION and "install.sh" in ACTION
    assert '"$RUNNER_TEMP/buenzli-' in ACTION
    assert "GITHUB_PATH" in ACTION and "GITHUB_OUTPUT" in ACTION


def test_an_unknown_repository_is_refused_never_defaulted():
    assert "setup: cannot tell the release repository; set the repository input" in ACTION
    assert "${GITHUB_ACTION_REPOSITORY" not in ACTION
    assert "repo=${ACTION_REPOSITORY:-}" in ACTION
    assert "ACTION_REPOSITORY: ${{ github.action_repository }}" in ACTION
    assert "Che4ter" not in ACTION


def test_a_version_input_must_equal_the_checkouts_version():
    assert re.search(r"inputs\.version", ACTION) or "INPUT_VERSION" in ACTION
    assert "does not match" in ACTION


def test_ci_setup_scripts_job_calls_the_fixture_action_on_all_three_oses():
    job = re.search(r"^  setup-scripts:\n(?:(?:    .*|)\n)*", CI, re.M).group(0)
    assert re.search(r"os:\s*\[ubuntu-24\.04,\s*macos-15,\s*windows-latest\]", job)
    assert "uses: ./.fixture/setup-action/setup" in job
    assert 'verify-attestation: "false"' in job
    assert "repository: Che4ter/agent-buenzli" in job
    assert "buenzli version" in job
    assert ".fixture/" in (ROOT / ".gitignore").read_text()


def test_the_repository_is_validated_before_any_output_write():
    resolve = steps()[0]
    check = resolve.index("A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
    assert check < resolve.index('>> "$GITHUB_OUTPUT"')


def test_the_install_exit_code_is_kept_and_the_path_is_computed():
    install = steps()[1]
    assert 'exit "$rc"' in install
    assert "##*: " not in install
    assert "$dir/buenzli" in install and ".exe" in install
    assert "unset GH_TOKEN" in install


def test_version_is_read_through_root():
    assert ACTION.count('"$root/VERSION"') == 2 and "/../VERSION" not in ACTION


def _resolve(tmp_path, repository):
    """Execute the resolve step's run body against a fake action checkout; (rc, stderr, output file)."""
    body = textwrap.dedent(re.search(r"^ +run: \|\n((?: {4}.*\n|\n)+)", steps()[0], re.M).group(1))
    (tmp_path / "action").mkdir(exist_ok=True)
    (tmp_path / "VERSION").write_text("1.2.3\n")
    out = tmp_path / "out"
    out.write_text("")
    env = {
        "PATH": os.environ["PATH"],
        "GITHUB_ACTION_PATH": str(tmp_path / "action"),
        "GITHUB_OUTPUT": str(out),
        "INPUT_VERSION": "",
        "INPUT_REPOSITORY": repository,
        "ACTION_REPOSITORY": "",
    }
    r = subprocess.run(["bash", "-c", body], env=env, capture_output=True, text=True)
    return r.returncode, r.stderr, out.read_text()


def test_the_resolve_step_refuses_dot_segments(tmp_path):
    for bad in ["./b", "a/.", "../b", "a/..", "bad repo", "a/b/c"]:
        rc, err, out = _resolve(tmp_path, bad)
        assert rc == 1 and "OWNER/REPO" in err and out == "", bad
    rc, err, out = _resolve(tmp_path, "o/r.x")
    assert rc == 0 and "repo=o/r.x" in out


def test_with_both_repository_sources_empty_the_step_refuses(tmp_path):
    rc, err, out = _resolve(tmp_path, "")
    assert rc == 1 and out == ""
    assert "setup: cannot tell the release repository; set the repository input" in err

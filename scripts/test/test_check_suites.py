"""Pins suites of scripts/check: the plugin validation suite runs `claude plugin validate --strict .` (without
--strict an unknown manifest field only warns and the gate would stay green), and the `python: ruff`, `shell: shellcheck`,
`powershell: PSScriptAnalyzer` and `go: gofmt` suites fail when scripts/lint-files fails or lists nothing (gofmt also on
its own exit code and on any file it prints). Runs the loop of scripts/check on stub suites for what it prints.
Stdlib only plus pytest.
"""

import os
import re
import shutil
import subprocess
from pathlib import Path

import pytest
from gate_copy import gate_copy, suites_text
from test_ci_covers_check import IN_CI

ROOT = Path(__file__).resolve().parents[2]


def test_plugin_validate_suite_is_strict():
    text = suites_text()
    lines = [ln for ln in text.splitlines() if ln.strip().startswith('"claude: plugin validate|')]
    assert len(lines) == 1
    assert re.search(r"claude plugin validate --strict \.", lines[0])


def test_plugin_validate_suite_names_a_missing_cli():
    text = suites_text()
    line = [ln for ln in text.splitlines() if ln.strip().startswith('"claude: plugin validate|')][0]
    assert "claude CLI not on PATH" in line


def suite_command(name):
    """The command of suite NAME as scripts/check hands it to `bash -c` (its SUITES line evaluated by bash)."""
    lines = suites_text().splitlines()
    line = [ln for ln in lines if f'SUITES+=("{name}|' in ln]
    if line:
        assert len(line) == 1, name
        script = 'SUITES=(); cd "$1" || exit 9; ' + line[0] + '; printf "%s" "${SUITES[0]#*|}"'
    else:
        entry = [ln.strip() for ln in lines if ln.strip().startswith(f'"{name}|')]
        assert len(entry) == 1, name
        script = "SUITES=(" + entry[0] + '); printf "%s" "${SUITES[0]#*|}"'
    return subprocess.run(["bash", "-c", script, "bash", str(ROOT)], capture_output=True, text=True, check=True).stdout


def run_check(tmp_path, *suites):
    return subprocess.run([str(gate_copy(tmp_path, suites))], capture_output=True, text=True)


def test_skip_lines_of_a_passing_suite_are_printed(tmp_path):
    # the NUL byte: grep takes the log for binary and prints none of these lines without -a
    noisy = (
        "printf 'a\\0b\\n'; "
        "echo 'SKIP: no pwsh'; echo built; echo 'EXEMPT a 1 (x)'; echo 'NOTE b' >&2; echo 'SKIPPED c'; echo ' NOTE d'"
    )
    r = run_check(tmp_path, f"one: noisy|{noisy}", "two: quiet|echo fine", "three: silent|true")
    assert r.returncode == 0, r.stdout + r.stderr
    assert [re.sub(r" \(\d+s\)$", "", ln) for ln in r.stdout.splitlines()[:-1]] == [
        "ok   one: noisy",
        "     SKIP: no pwsh",
        "     EXEMPT a 1 (x)",
        "     NOTE b",
        "ok   two: quiet",
        "ok   three: silent",
        "CHECK: 3 passed, 0 failed",
    ]


def test_a_failing_suite_with_a_skip_line_still_fails(tmp_path):
    r = run_check(tmp_path, "one: red|echo 'SKIP: part'; exit 1", "two: quiet|true")
    logs = re.search(r"^CHECK logs kept in (.+)$", r.stdout, re.M)
    shutil.rmtree(logs[1])
    assert r.returncode == 1
    assert "FAIL one: red" in r.stdout and "CHECK: 1 passed, 1 failed" in r.stdout


def test_freshness_suite_runs_the_check_without_a_release_flag():
    assert suite_command("toolchain: freshness") == "scripts/check-freshness"


def stub_tree(tmp_path, lister):
    """A folder with a stub scripts/lint-files (body LISTER) and a stub .venv/bin/ruff that logs its arguments."""
    (tmp_path / "scripts").mkdir()
    (tmp_path / ".venv" / "bin").mkdir(parents=True)
    for rel, body in (("scripts/lint-files", lister), (".venv/bin/ruff", 'printf "%s\\n" "$*" >> ruff.log\n')):
        (tmp_path / rel).write_text("#!/bin/sh\n" + body, encoding="utf-8")
        (tmp_path / rel).chmod(0o755)
    return tmp_path


@pytest.mark.parametrize("lister", ["exit 2\n", "echo a.py; exit 2\n", "exit 0\n"])
def test_ruff_suite_fails_when_the_lister_fails_or_lists_nothing(tmp_path, lister):
    root = stub_tree(tmp_path, lister)
    r = subprocess.run(["bash", "-c", suite_command("python: ruff")], cwd=root, capture_output=True, text=True)
    assert r.returncode != 0
    assert not (root / "ruff.log").exists()  # ruff never ran on the bare folder


def test_ruff_suite_passes_the_listed_files(tmp_path):
    root = stub_tree(tmp_path, 'printf "a.py\\nb dir/c.py\\n"\n')
    r = subprocess.run(["bash", "-c", suite_command("python: ruff")], cwd=root, capture_output=True, text=True)
    assert r.returncode == 0, r.stderr
    assert (root / "ruff.log").read_text(encoding="utf-8").splitlines() == [
        "check a.py b dir/c.py",
        "format --check a.py b dir/c.py",
    ]


def shellcheck_tree(tmp_path, lister):
    """A folder with a stub scripts/lint-files (body LISTER, given the language in $1), a toolchains.txt row and a
    stub podman on PATH that logs its arguments."""
    (tmp_path / "scripts").mkdir()
    (tmp_path / "harnesses").mkdir()
    (tmp_path / "bin").mkdir()
    (tmp_path / "harnesses/toolchains.txt").write_text("shellcheck docker.io/x/sc:v1.0.0 sha256:" + "0" * 64 + "\n")
    for rel, body in (("scripts/lint-files", lister), ("bin/podman", 'printf "%s\\n" "$*" >> "$LOG"\n')):
        (tmp_path / rel).write_text("#!/bin/sh\n" + body, encoding="utf-8")
        (tmp_path / rel).chmod(0o755)
    for tool in ("awk", "xargs"):  # the PATH holds only bin/, so a host podman is never found
        (tmp_path / "bin" / tool).symlink_to(shutil.which(tool))
    return tmp_path


def run_shellcheck_suite(root):
    env = {"PATH": str(root / "bin"), "LOG": str(root / "podman.log")}
    return subprocess.run(
        [shutil.which("bash"), "-c", suite_command("shell: shellcheck")],
        cwd=root,
        capture_output=True,
        text=True,
        env=env,
    )


@pytest.mark.parametrize(
    "lister",
    [
        "exit 2\n",
        "echo a.sh; exit 2\n",
        "exit 0\n",
        '[ "$1" = sh ] && echo a.sh; exit 0\n',
        '[ "$1" = sh ] && echo a.sh; [ "$1" = bash ] && exit 2; exit 0\n',
    ],
)
def test_shellcheck_suite_fails_when_a_lister_fails_or_lists_nothing(tmp_path, lister):
    root = shellcheck_tree(tmp_path, lister)
    r = run_shellcheck_suite(root)
    assert r.returncode != 0
    assert not (root / "podman.log").exists()  # shellcheck never ran on the bare folder


def test_shellcheck_suite_runs_both_lists_with_their_dialect(tmp_path):
    root = shellcheck_tree(tmp_path, 'if [ "$1" = sh ]; then printf "a.sh\\nb dir/c\\n"; else echo d; fi\n')
    r = run_shellcheck_suite(root)
    assert r.returncode == 0, r.stderr
    # tag and digest apart, as in harnesses/toolchains.txt (the export scan reads `tag@sha256` as an ssh user@host)
    image = "docker.io/x/sc:v1.0.0" + chr(64) + "sha256:" + "0" * 64
    mount = f"--rm --security-opt label=disable -v {root}:/mnt:ro -w /mnt {image}"
    assert (root / "podman.log").read_text(encoding="utf-8").splitlines() == [
        f"run {mount} -s sh a.sh b dir/c",
        f"run {mount} -s bash d",
    ]


def test_shellcheck_suite_fails_without_podman(tmp_path):
    root = shellcheck_tree(tmp_path, "echo a.sh\n")
    (root / "bin/podman").unlink()
    r = run_shellcheck_suite(root)
    assert r.returncode != 0
    assert "podman not on PATH" in r.stdout


def pssa_tree(tmp_path, lister, pwsh_rc=0):
    """A folder with a stub scripts/lint-files (body LISTER) and a stub pwsh on PATH that logs each argument on its own
    line and exits PWSH_RC."""
    (tmp_path / "scripts").mkdir()
    (tmp_path / "bin").mkdir()
    for rel, body in (("scripts/lint-files", lister), ("bin/pwsh", f'printf "%s\\n" "$@" >> "$LOG"; exit {pwsh_rc}\n')):
        (tmp_path / rel).write_text("#!/bin/sh\n" + body, encoding="utf-8")
        (tmp_path / rel).chmod(0o755)
    (tmp_path / "bin" / "xargs").symlink_to(shutil.which("xargs"))  # the PATH holds only bin/: no host pwsh
    return tmp_path


def run_pssa_suite(root):
    env = {"PATH": str(root / "bin"), "LOG": str(root / "pwsh.log")}
    return subprocess.run(
        [shutil.which("bash"), "-c", suite_command("powershell: PSScriptAnalyzer")],
        cwd=root,
        capture_output=True,
        text=True,
        env=env,
    )


@pytest.mark.parametrize("lister", ["exit 2\n", "echo a.ps1; exit 2\n", "exit 0\n"])
def test_pssa_suite_fails_when_the_lister_fails_or_lists_nothing(tmp_path, lister):
    root = pssa_tree(tmp_path, lister)
    r = run_pssa_suite(root)
    assert r.returncode != 0
    assert not (root / "pwsh.log").exists()  # the analyzer never ran without a list


def test_pssa_suite_passes_the_listed_files(tmp_path):
    root = pssa_tree(tmp_path, 'printf "a.ps1\\nb dir/c.psd1\\n"\n')
    r = run_pssa_suite(root)
    assert r.returncode == 0, r.stderr
    # one argument per line: the path with a space arrives as one argument
    assert (root / "pwsh.log").read_text(encoding="utf-8").splitlines() == [
        "-NoProfile",
        "-File",
        "scripts/lint-powershell.ps1",
        "a.ps1",
        "b dir/c.psd1",
    ]


def test_pssa_suite_fails_on_a_record(tmp_path):
    root = pssa_tree(tmp_path, "echo a.ps1\n", pwsh_rc=1)
    assert run_pssa_suite(root).returncode != 0


def test_pssa_suite_skips_without_pwsh(tmp_path):
    root = pssa_tree(tmp_path, "exit 2\n")
    (root / "bin/pwsh").unlink()
    r = run_pssa_suite(root)
    assert r.returncode == 0
    assert r.stdout.strip() == "SKIP: pwsh not installed (CI runs it)"


def gofmt_tree(tmp_path, lister, gofmt_body="exit 0\n"):
    """A folder with a stub scripts/lint-files (body LISTER) and a stub gofmt on PATH that logs each argument on its own
    line, then runs GOFMT_BODY."""
    (tmp_path / "scripts").mkdir()
    (tmp_path / "bin").mkdir()
    for rel, body in (("scripts/lint-files", lister), ("bin/gofmt", 'printf "%s\\n" "$@" >> "$LOG"\n' + gofmt_body)):
        (tmp_path / rel).write_text("#!/bin/sh\n" + body, encoding="utf-8")
        (tmp_path / rel).chmod(0o755)
    (tmp_path / "bin" / "xargs").symlink_to(shutil.which("xargs"))  # the PATH holds only bin/: no host gofmt
    return tmp_path


def run_gofmt_suite(root):
    env = {"PATH": str(root / "bin"), "LOG": str(root / "gofmt.log")}
    return subprocess.run(
        [shutil.which("bash"), "-c", suite_command("go: gofmt")], cwd=root, capture_output=True, text=True, env=env
    )


@pytest.mark.parametrize("lister", ["exit 2\n", "echo a.go; exit 2\n", "exit 0\n"])
def test_gofmt_suite_fails_when_the_lister_fails_or_lists_nothing(tmp_path, lister):
    root = gofmt_tree(tmp_path, lister)
    r = run_gofmt_suite(root)
    assert r.returncode != 0
    assert not (root / "gofmt.log").exists()  # gofmt never ran without a list


@pytest.mark.parametrize("gofmt_body", ["exit 2\n", 'echo "a.go: expected declaration" >&2; exit 2\n'])
def test_gofmt_suite_fails_on_gofmts_exit_code(tmp_path, gofmt_body):
    # a file gofmt cannot parse, or a broken gofmt: empty stdout, non-zero exit (SH-4)
    root = gofmt_tree(tmp_path, "echo a.go\n", gofmt_body)
    assert run_gofmt_suite(root).returncode != 0


def test_gofmt_suite_fails_on_a_printed_file(tmp_path):
    root = gofmt_tree(tmp_path, "echo a.go\n", "echo a.go\n")
    r = run_gofmt_suite(root)
    assert r.returncode != 0
    assert "a.go" in r.stdout


def test_gofmt_suite_passes_the_listed_files(tmp_path):
    root = gofmt_tree(tmp_path, 'printf "a.go\\nb dir/c.go\\n"\n')
    r = run_gofmt_suite(root)
    assert r.returncode == 0, r.stderr
    # one argument per line: the path with a space arrives as one argument
    assert (root / "gofmt.log").read_text(encoding="utf-8").splitlines() == ["-l", "a.go", "b dir/c.go"]


@pytest.mark.skipif(shutil.which("pwsh") is None, reason="pwsh not installed (CI runs it)")
def test_lint_powershell_exits_2_when_the_module_cannot_be_fetched(tmp_path):
    """A failed fetch is a missing tool (exit 2, one line), never exit 1, which means records were found. The pin names
    a version PSGallery does not have, so the fetch fails with and without a network. pwsh gets a cache folder of its
    own: the gate runs the suites that write ~/.cache/powershell beside this one."""
    cache = tmp_path / "cache"
    (tmp_path / "scripts").mkdir()
    (tmp_path / "harnesses").mkdir()
    shutil.copy(ROOT / "scripts/lint-powershell.ps1", tmp_path / "scripts/lint-powershell.ps1")
    (tmp_path / "harnesses/toolchains.txt").write_text("psscriptanalyzer 0.0.1\n", encoding="utf-8")
    (tmp_path / "a.ps1").write_text("1\n", encoding="utf-8")
    r = subprocess.run(
        [shutil.which("pwsh"), "-NoProfile", "-File", str(tmp_path / "scripts/lint-powershell.ps1"), "a.ps1"],
        cwd=tmp_path,
        env={**os.environ, "XDG_CACHE_HOME": str(cache)},
        capture_output=True,
        text=True,
        timeout=300,
    )
    assert (cache / "powershell").is_dir()
    assert r.returncode == 2, (r.stdout, r.stderr)
    assert r.stderr.startswith("lint-powershell: cannot fetch PSScriptAnalyzer 0.0.1: "), r.stderr


def test_go_test_suite_never_reads_the_test_cache():
    """harnesses/golden builds the binary in a child process, so Go's test cache does not see the handler sources and
    would answer `ok (cached)` after a handler changed."""
    runs = [c for c in suite_command("go: test").split(" && ") if " go test " in f" {c} "]
    assert len(runs) == 2
    assert all(" -count=1 " in f"{c} " for c in runs), runs


def rust_suite(name):
    """The `-run` pattern of the rust suite NAME and the test files of the folders it runs."""
    command = suite_command(name)
    pattern = re.search(r" -run '([^']+)' ", command)[1]
    folder = command.split()[-1]
    path = ROOT / folder.removesuffix("...")
    files = path.rglob("*_test.go") if folder.endswith("...") else path.glob("*_test.go")
    return pattern, sorted(files)


def funcs_of(files):
    return sorted(n for f in files for n in re.findall(r"^func (Test\w+)\(t \*testing\.T\)", f.read_text(), re.M))


@pytest.mark.parametrize(
    ("suite", "wanted"),
    [
        # every test that runs a real tool: those of the *_real_test.go files
        ("rust: hooks on the real tools", "*_real_test.go"),
        ("rust: ban paths", "bans_rusttools_test.go"),
    ],
)
def test_rust_suites_name_a_test(suite, wanted):
    """`go test` exits 0 when -run matches nothing, so a renamed test would leave its suite green and empty. The
    command is the one test_ci_covers_check asks of ci.yml: without its tag a missing tool only skips."""
    assert suite_command(suite) == IN_CI[suite]
    pattern, files = rust_suite(suite)
    want = funcs_of(f for f in files if f.match(wanted))
    assert want
    assert [n for n in funcs_of(files) if re.search(pattern, n)] == want

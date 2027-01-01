"""Every suite of scripts/check is either run by .github/workflows/ci.yml or named here with the reason
it cannot run in the public CI. A new suite fails `test_every_gate_suite_is_decided` until it is placed."""

import re
import subprocess
from pathlib import Path

from gate_copy import suites_text

ROOT = Path(__file__).resolve().parents[2]

# suite name in scripts/check -> the command(s) a `run:` line of ci.yml must hold: the whole line, or whole
# `&&`-separated commands of it in order (never a substring of one command; covers())
IN_CI = {
    "elixir: mix test": "mix test --warnings-as-errors",
    "elixir: format": "mix format --check-formatted",
    "elixir: compile": "mix compile --warnings-as-errors",
    "elixir: credo": "mix credo --strict",
    "plugin: credo_changed fixture": "bash ../test/hooks/credo_changed_test.sh",
    "plugin: refresh end to end": "bash ../test/refresh_test.sh",
    "elixir: fresh project": "bash ../test/fresh_app_test.sh",
    "plugin: build-local and launcher": "bash scripts/test/build-local-test.sh",
    "plugin: skill names": "bash stacks/elixir/test/skills/skill_names_test.sh",
    "scripts: build and verify binaries": "bash scripts/test/build-binaries-test.sh",
    "scripts: fetch-rules": "bash scripts/test/fetch-rules-test.sh",
    "scripts: check-rule-lines": "bash scripts/test/check-rule-lines-test.sh",
    "scripts: next-rule-id": "bash scripts/test/next-rule-id-test.sh",
    "scripts: lint-files": "bash scripts/test/lint-files-test.sh",
    "version: consistency": "scripts/check-plugin-version",
    "scripts: check venv bootstrap": "bash scripts/test/check-venv-bootstrap-test.sh",
    "scripts: workflow template": "bash scripts/test/workflow-template-test.sh",
    "scripts: denylist-scan tests": "bash scripts/test/denylist-scan-test.sh",
    "scripts: export-stage": "bash scripts/test/export-stage-test.sh",
    "scripts: public-release": "bash scripts/test/public-release-test.sh",
    "setup: install.sh": "bash scripts/test/install-sh-test.sh",
    "setup: install.ps1": "pwsh -File scripts/test/install-ps1-test.ps1",
    "powershell: PSScriptAnalyzer": 'files=$(scripts/lint-files powershell) && [ -n "$files" ]'
    " && printf '%s\\n' \"$files\" | xargs -d '\\n' pwsh -NoProfile -File scripts/lint-powershell.ps1",
    "tree: rule lines": "scripts/check-rule-lines",
    "go: gofmt": 'files=$(scripts/lint-files go) && [ -n "$files" ]'
    " && out=$(printf '%s\\n' \"$files\" | xargs -d '\\n' gofmt -l) && printf '%s' \"$out\" && [ -z \"$out\" ]",
    "go: vet": "go vet ./...",
    "go: vet other targets": "GOOS=windows go vet ./... && GOOS=darwin go vet ./...",
    "go: staticcheck": "go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...",
    "go: govulncheck": "go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...",
    "go: test": "CGO_ENABLED=1 go test -race ./... && CGO_ENABLED=1 go test -race -tags goldentest ./core/go/testhooks/ ./core/go/cmd/buenzli/",
    "rust: hooks on the real tools": 'deny=$(scripts/pinned-cargo-deny) && PATH="$deny:$PATH"'
    " go test -count=1 -tags rusttools -run '^TestReal' ./stacks/rust/...",
    "rust: ban paths": "go test -count=1 -tags rusttools -run '^TestBanPaths$' ./stacks/rust/hooks/lintsetup/",
    "android: structure test": "bash stacks/android/test/structure_test.sh",
    "docs: check": "go run ./core/go/cmd/buenzli docs check --root .",
    "rules: fetch-rules check": "go run ./core/go/cmd/buenzli fetch-rules --check",
    "python: pytest": ".venv/bin/python -m pytest -q",
    "python: ruff": 'files=$(scripts/lint-files python) && [ -n "$files" ]'
    " && printf '%s\\n' \"$files\" | xargs -d '\\n' .venv/bin/ruff check"
    " && printf '%s\\n' \"$files\" | xargs -d '\\n' .venv/bin/ruff format --check",
    "python: pip-audit": ".venv/bin/pip-audit -r requirements-dev.txt --strict",
    "shell: shellcheck": '{ command -v podman >/dev/null || { echo \'podman not on PATH (required for the gate)\'; exit 1; }; } && image=$(awk \'$1 == "shellcheck" {print $2 "@" $3}\' harnesses/toolchains.txt) && [ -n "$image" ] && sh_files=$(scripts/lint-files sh) && [ -n "$sh_files" ] && bash_files=$(scripts/lint-files bash) && [ -n "$bash_files" ] && printf \'%s\\n\' "$sh_files" | xargs -d \'\\n\' podman run --rm --security-opt label=disable -v "$PWD:/mnt:ro" -w /mnt "$image" -s sh && printf \'%s\\n\' "$bash_files" | xargs -d \'\\n\' podman run --rm --security-opt label=disable -v "$PWD:/mnt:ro" -w /mnt "$image" -s bash',
}
# suite name -> reason it cannot run in the public CI
NOT_IN_CI = {
    "go: slow Git": "it stands in for CI's Windows jobs, where a program starts slowly by itself",
    "tree: denylist scan": "needs the maintainers' private lists",
    "export: stage scan": "needs the maintainers' private lists",
    "export: public tests": "runs the public CI's tests on the staged export; needs the maintainers' private lists",
    "claude: plugin validate": "the CLI is not installed in CI; scripts/test/test_manifest_schema.py runs in the pytest job",
    "plugin: install from build-local": "needs the claude CLI, which CI's shell job does not have (the suite skips itself without it)",
    "scripts: release zip and workflow": "the pytest job runs these files with the whole suite",
    "scripts: publish-install-source": "the pytest job runs this file with the whole suite",
    "scripts: publish-release": "the pytest job runs this file with the whole suite",
    "ci: actionlint": "lints the workflow file itself; runs in the local gate",
    "toolchain: freshness": "judges by the date: an unchanged public commit would turn red with time; runs in the local gate and at the release",
    "go: build": "the CI go jobs build through go vet and go test; the binary build is the local prelude of scripts/check",
    "python: venv bootstrap": "exists only when the local bootstrap failed",
}


def suite_names():
    """The text before `|` of every SUITES entry in scripts/check, also the entries appended later."""
    names = []
    for line in suites_text().splitlines():
        m = re.search(r'(?:^\s*|SUITES\+=\()"([^"|]+)\|', line)
        if m:
            names.append(m.group(1))
    return names


def job_blocks(text):
    """The text of ci.yml split per job: (name, lines) for every key two spaces deep under `jobs:`."""
    jobs, name, block, in_jobs = [], None, [], False
    for line in text.splitlines():
        if re.match(r"^jobs:\s*$", line):
            in_jobs = True
            continue
        if not in_jobs:
            continue
        m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
        if m:
            if name is not None:
                jobs.append((name, block))
            name, block = m.group(1), []
        elif name is not None:
            block.append(line)
    if name is not None:
        jobs.append((name, block))
    return jobs


def run_lines(lines):
    """The text of every `run:` step in LINES, block scalars included, one string per line."""
    out = []
    for i, line in enumerate(lines):
        m = re.match(r"^(\s*)(- )?run:\s*(.*)$", line)
        if not m:
            continue
        if m.group(3) in ("|", ">"):
            key_indent = len(m.group(1)) + (2 if m.group(2) else 0)
            for follow in lines[i + 1 :]:
                if follow.strip() and len(follow) - len(follow.lstrip()) <= key_indent:
                    break
                out.append(follow.strip())
        else:
            out.append(m.group(3))
    return out


def ci_run_lines(text=None):
    """The `run:` lines of the jobs that fail the workflow: a job with `continue-on-error: true` is left out,
    so a suite that only an allowed-to-fail job runs does not count as covered. So is a job that runs only on
    Windows (`runs-on: windows-*`): the gate suites run on Linux, and that job has its own test below."""
    if text is None:
        text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    out = []
    for _name, block in job_blocks(text):
        if any(re.match(r"^\s+continue-on-error:\s*true\s*$", ln) for ln in block):
            continue
        if any(re.match(r"^\s+runs-on:\s*windows-", ln) for ln in block):
            continue
        out += run_lines(block)
    return out


def commands(line):
    return [c.strip() for c in line.split(" && ")]


def covers(run, text):
    """True when the run line is TEXT, or TEXT's commands are whole consecutive commands of the line."""
    have, want = commands(run), commands(text)
    return any(have[i : i + len(want)] == want for i in range(len(have) - len(want) + 1))


def test_cover_is_exact_per_command():
    assert covers("go vet ./...", "go vet ./...")
    assert covers("python3 -m venv .venv && .venv/bin/python -m pytest -q", ".venv/bin/python -m pytest -q")
    assert covers("a && b && c", "b && c")
    assert not covers("GOOS=windows go vet ./... && GOOS=darwin go vet ./...", "go vet ./...")
    assert not covers("mix test --warnings-as-errors --cover", "mix test --warnings-as-errors")
    assert not covers("a && b && c", "a && c")


def test_windows_only_jobs_do_not_count():
    text = (
        "name: ci\njobs:\n"
        "  win:\n    runs-on: windows-latest\n    steps:\n      - run: go vet ./...\n"
        "  linux:\n    runs-on: ubuntu-26.04\n    steps:\n      - run: go test ./...\n"
    )
    assert ci_run_lines(text) == ["go test ./..."]


def test_allowed_to_fail_jobs_do_not_count():
    text = (
        "name: ci\njobs:\n"
        "  main:\n    runs-on: x\n    steps:\n      - run: mix credo --strict\n      - run: |\n          mix format\n          mix compile\n"
        "  next:\n    runs-on: x\n    continue-on-error: true\n    steps:\n      - run: mix test --warnings-as-errors\n"
    )
    assert ci_run_lines(text) == ["mix credo --strict", "mix format", "mix compile"]


def test_every_gate_suite_is_decided():
    assert set(suite_names()) == set(IN_CI) | set(NOT_IN_CI)
    assert not set(IN_CI) & set(NOT_IN_CI)


def test_mapped_suites_are_in_ci():
    runs = ci_run_lines()
    assert [name for name, text in IN_CI.items() if not any(covers(run, text) for run in runs)] == []


def test_windows_job_runs_vet_and_tests_on_windows():
    """No local suite covers it (the gate runs on Linux): the go-windows job is the only run of the code behind
    the Windows build tags, with the same Go pin as the other jobs (test_toolchain_pins)."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    blocks = dict(job_blocks(text))
    block = blocks["go-windows"]
    assert any(re.match(r"^\s+runs-on:\s*windows-latest\s*$", ln) for ln in block)
    assert any(re.match(r"^\s+timeout-minutes:\s*40\s*$", ln) for ln in block)
    assert any(re.match(r"^\s+contents:\s*read\s*$", ln) for ln in block)
    runs = run_lines(block)
    assert "go vet ./..." in runs and "go list ./... | grep ${{ matrix.select }} | xargs go test -timeout 30m" in runs


def test_windows_parts_hold_each_package_once():
    """The parts of go-windows select packages with grep; one that no part or two parts select shows here."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    block = dict(job_blocks(text))["go-windows"]
    selects = [m.groups() for ln in block if (m := re.match(r"^\s+select: (-v?E) '(.*)'$", ln))]
    assert len(selects) == 3
    parts = [m[1] for ln in block if (m := re.match(r"^\s+- part: (.*)$", ln))]
    vet = [m[1] for ln in block if (m := re.search(r"matrix\.part == '(.*?)'", ln))]
    assert len(vet) == 1 and vet[0] in parts, "the step of go vet names no part, so it runs nowhere"
    files = subprocess.run(["git", "ls-files", "*.go"], cwd=ROOT, capture_output=True, text=True, check=True).stdout
    folders = {"/" + str(Path(name).parent) for name in files.splitlines()}
    assert len(folders) > 50
    for folder in folders:
        held = [bool(re.search(pattern, folder)) == (flag == "-E") for flag, pattern in selects]
        assert held.count(True) == 1, folder


def test_setup_scripts_job_runs_on_three_host_families():
    """install.sh and install.ps1 are tested on Linux, macOS and Windows: only the matrix reaches the platform
    branches (shasum on macOS, Git Bash and PROCESSOR_ARCHITECTURE on Windows)."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    block = dict(job_blocks(text))["setup-scripts"]
    assert any(re.search(r"os:\s*\[ubuntu-26\.04,\s*macos-26,\s*windows-latest\]", ln) for ln in block)
    assert any(re.match(r"^\s+timeout-minutes:\s*15\s*$", ln) for ln in block)
    assert any(re.match(r"^\s+contents:\s*read\s*$", ln) for ln in block)
    runs = run_lines(block)
    assert "bash scripts/test/install-sh-test.sh" in runs
    assert "pwsh -File scripts/test/install-ps1-test.ps1" in runs


def test_setup_scripts_job_lints_powershell_on_linux_and_windows():
    """The PSScriptAnalyzer step runs in the setup-scripts matrix on ubuntu-26.04 and windows-latest (not macos-26),
    under bash, with the command of the gate suite."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    block = dict(job_blocks(text))["setup-scripts"]
    i = [n for n, ln in enumerate(block) if re.match(r"^\s+- name:\s*PSScriptAnalyzer\s*$", ln)]
    assert len(i) == 1
    step = block[i[0] : i[0] + 4]
    assert any(re.match(r"^\s+if:\s*\$\{\{ !cancelled\(\) && matrix\.os != 'macos-26' \}\}\s*$", ln) for ln in step)
    assert any(re.match(r"^\s+shell:\s*bash\s*$", ln) for ln in step)
    assert any(covers(run, IN_CI["powershell: PSScriptAnalyzer"]) for run in run_lines(step))


def test_macos_and_windows_jobs_skip_pushes_to_a_private_repo():
    """A private repo pays for its minutes (macOS and Windows at a multiple of Linux): there the jobs on those
    runners start only by hand. The public repo runs them on every push. A run by hand with `only=windows` leaves
    every other job out."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    want = "${{ !github.event.repository.private || github.event_name == 'workflow_dispatch' }}"
    costly, conditions = set(), {}
    for name, block in job_blocks(text):
        if any(re.match(r"^\s+(runs-on|os):.*(macos|windows)-", ln) for ln in block):
            costly.add(name)
        for ln in block:
            m = re.match(r"^    if:\s*(.*)$", ln)
            if m:
                conditions[name] = m.group(1)
    assert costly == {"setup-scripts", "go-windows"}
    assert {name: conditions.pop(name, None) for name in costly} == dict.fromkeys(costly, want)
    rest = {name for name, _ in job_blocks(text)} - costly
    assert conditions == dict.fromkeys(rest, "${{ inputs.only != 'windows' }}")


def test_a_run_by_hand_can_ask_for_the_windows_jobs_only():
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    m = re.search(r"^  workflow_dispatch:\n((?:    .*\n)+)", text, re.M)
    assert m, "workflow_dispatch has no inputs"
    assert re.search(r"^      only:$", m[1], re.M)
    assert re.search(r"^        type: choice$", m[1], re.M)
    assert re.search(r"^        default: all$", m[1], re.M)
    assert re.search(r"^        options: \[all, windows\]$", m[1], re.M)


def test_a_release_branch_starts_the_ci():
    """scripts/public-release waits for a green run on `release/v<VERSION>` of the public repo before it tags."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    assert re.search(r'^  push:\n    branches: \[main, "release/\*\*"\]$', text, re.M)
    assert 'ci_branch="release/$tag"' in (ROOT / "scripts/public-release").read_text(encoding="utf-8")


# the steps a check needs; they come first and stop the job when they fail
SETUP_STEPS = (
    "uses: actions/checkout@",
    "uses: erlef/setup-beam@",
    "uses: actions/setup-go@",
    "name: Build the buenzli binary",
    "name: Git identity",
    "run: mix deps.get",
    "run: python3 -m venv .venv",
)


def steps_of(block):
    """The steps of a job as text, one string per `      - ` entry."""
    steps = []
    for line in block:
        if re.match(r"^      - ", line):
            steps.append([])
        if steps and not line.lstrip().startswith("#"):
            steps[-1].append(line)
    return ["\n".join(step) for step in steps]


def test_a_failed_check_does_not_hide_the_next_ones():
    """One run reports every failure: each step after the setup steps runs whatever the steps before it did
    (`!cancelled()`), and no matrix leg stops the others."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    stopping = []
    for name, block in job_blocks(text):
        steps = steps_of(block)
        setup = 0
        while setup < len(steps) and any(steps[setup].lstrip(" -").startswith(s) for s in SETUP_STEPS):
            setup += 1
        assert 0 < setup < len(steps), name
        stopping += [(name, s.strip()) for s in steps[setup:] if not re.search(r"(?m)^\s+(- )?if:.*!cancelled\(\)", s)]
        if any(ln.strip() == "matrix:" for ln in block):
            assert any(ln.strip() == "fail-fast: false" for ln in block), name
    assert stopping == []

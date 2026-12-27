"""The toolchain pins: .tool-versions, the Mix floor and the CI versions agree."""

import re
import tomllib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def pins():
    out = {}
    for line in (ROOT / ".tool-versions").read_text().splitlines():
        if line.strip():
            name, version = line.split()
            out[name] = version
    return out


def pinned_elixir():
    return tuple(int(p) for p in pins()["elixir"].split("-")[0].split("."))


def mix_floor():
    text = (ROOT / "stacks/elixir/checks/mix.exs").read_text()
    m = re.search(r'elixir:\s*"~>\s*(\d+)\.(\d+)"', text)
    return int(m.group(1)), int(m.group(2))


def ci_pairs(exclude_job=None):
    """Every (otp-version, elixir-version) pair of ci.yml outside `exclude_job`."""
    jobs = {}
    current = None
    in_jobs = False
    for line in (ROOT / ".github/workflows/ci.yml").read_text().splitlines():
        if re.match(r"^jobs:\s*$", line):
            in_jobs = True
        elif in_jobs and (m := re.match(r"^  ([\w-]+):\s*$", line)):
            current = m.group(1)
            jobs[current] = []
        elif current:
            jobs[current].append(line)
    pairs = set()
    for name, lines in jobs.items():
        if name == exclude_job:
            continue
        otp = elixir = None
        for line in lines:
            if m := re.search(r'otp-version:\s*"?([\w.]+)"?', line):
                otp = m.group(1)
            if m := re.search(r'elixir-version:\s*"?([\w.]+)"?', line):
                elixir = m.group(1)
                if otp:
                    pairs.add((otp, elixir))
                    otp = elixir = None
    return pairs


def test_tool_versions_has_exactly_erlang_elixir_and_go():
    assert pins() == {"erlang": "29.2", "elixir": "1.20.5-otp-29", "go": "1.27.5"}


def test_mix_floor_accepts_the_pinned_elixir():
    # `elixir: "~> 1.20"` in stacks/elixir/checks/mix.exs; the pinned minor is >= that floor
    assert mix_floor() == (1, 20) and pinned_elixir()[:2] >= (1, 20)


def test_ci_main_jobs_use_the_pins():
    # every otp-version / elixir-version pair in ci.yml outside the job named `elixir-next`
    assert ci_pairs(exclude_job="elixir-next") == {("29.2", "1.20.5")}


def test_every_ci_otp_version_is_the_erlang_pin():
    # elixir-next included: only its Elixir is a pre-release, its OTP is the pin (security releases reach it)
    text = (ROOT / ".github/workflows/ci.yml").read_text()
    versions = set(re.findall(r'otp-version:\s*"?([\w.]+)"?', text))
    assert versions == {pins()["erlang"]}


def test_ci_go_version_is_the_pin():
    # go-version of the go-checks job is the toolchain pin, not go.mod's floor
    text = (ROOT / ".github/workflows/ci.yml").read_text()
    versions = set(re.findall(r'go-version:\s*"?([\d.]+)"?', text))
    assert versions == {pins()["go"]}


def test_every_setup_go_version_is_the_go_pin():
    """setup-go does not read the `go` key of .tool-versions, so each workflow names the version; it must be the
    pin (scripts/build-binary refuses any other Go, so a drift fails the first release)."""
    pin = pins()["go"]
    seen = 0
    for wf in sorted((ROOT / ".github/workflows").glob("*.y*ml")):
        text = wf.read_text()
        assert not re.search(r"^\s+go-version-file:", text, re.M), (
            f"{wf.name}: go-version-file does not read the go pin"
        )
        lines = text.splitlines()
        for i, line in enumerate(lines):
            if "uses: actions/setup-go@" not in line:
                continue
            step = []
            for nxt in lines[i + 1 :]:
                if re.match(r"\s+- ", nxt):
                    break
                step.append(nxt)
            m = re.search(r'^\s+go-version:\s*"?([\w.]+)"?', "\n".join(step), re.M)
            assert m, f"{wf.name}:{i + 1}: a setup-go step without go-version"
            assert m.group(1) == pin, f"{wf.name}:{i + 1}: setup-go {m.group(1)} != .tool-versions go {pin}"
            seen += 1
    assert seen >= 7


def requirement_pins(filename="requirements-dev.txt"):
    """name -> version of every `name==version` requirement; `--hash` continuation lines are skipped."""
    out = {}
    for line in (ROOT / filename).read_text().splitlines():
        m = re.match(r"^([A-Za-z0-9._-]+)==(\S+?)(?:\s*;[^\\]*)?\s*\\?$", line)
        if m:
            out[m.group(1).lower()] = m.group(2)
    return out


def toolchain_rows():
    rows = {}
    for line in (ROOT / "harnesses/toolchains.txt").read_text().splitlines():
        if line.strip() and not line.startswith("#"):
            parts = line.split()
            rows[parts[0]] = parts[1:]
    return rows


def test_lint_tools_are_pinned_exactly():
    pins = requirement_pins()
    assert re.fullmatch(r"\d+\.\d+\.\d+", pins["ruff"]) and re.fullmatch(r"\d+\.\d+\.\d+", pins["pip-audit"])
    assert "pytest" in pins


def test_container_rows_are_tag_and_digest():
    rows = toolchain_rows()
    for name in ("actionlint", "shellcheck"):
        image, digest = rows[name]
        assert re.fullmatch(r"docker\.io/[\w./-]+:v?\d+\.\d+\.\d+", image), name
        assert re.fullmatch(r"sha256:[0-9a-f]{64}", digest), name


def test_cargo_deny_row_is_pinned_by_hash():
    """What scripts/pinned-cargo-deny downloads."""
    version, digest = toolchain_rows()["cargo-deny"]
    assert re.fullmatch(r"\d+\.\d+\.\d+", version) and re.fullmatch(r"sha256:[0-9a-f]{64}", digest)


def test_kotlin_and_jdk_rows_are_pinned_by_hash():
    """What stacks/android/test/structure_test.sh downloads and runs."""
    rows = toolchain_rows()
    assert re.fullmatch(r"\d+\.\d+\.\d+", rows["kotlin"][0]) and re.fullmatch(r"sha256:[0-9a-f]{64}", rows["kotlin"][1])
    image, digest = rows["jdk"]
    assert re.fullmatch(r"docker\.io/library/eclipse-temurin:[\d.]+_\d+-jdk", image)
    assert re.fullmatch(r"sha256:[0-9a-f]{64}", digest)


def test_psscriptanalyzer_row_is_a_version():
    assert re.fullmatch(r"\d+\.\d+\.\d+", toolchain_rows()["psscriptanalyzer"][0])
    assert len(toolchain_rows()["psscriptanalyzer"]) == 1


def test_rust_row_is_a_version():
    assert re.fullmatch(r"\d+\.\d+\.\d+", toolchain_rows()["rust"][0])
    assert len(toolchain_rows()["rust"]) == 1


def test_ci_rust_version_is_the_row():
    """The rust-checks job installs and selects the toolchain of the rust row, no other."""
    text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    version = toolchain_rows()["rust"][0]
    assert re.findall(r"rustup toolchain install (\S+)", text) == [version]
    assert re.findall(r'RUSTUP_TOOLCHAIN:\s*"?([\w.-]+)"?', text) == [version]


def test_config_files_exist_with_their_pins():
    assert 'target-version = "py312"' in (ROOT / "ruff.toml").read_text()
    assert "external-sources=true" in (ROOT / ".shellcheckrc").read_text()
    assert "'5.1', '7.0'" in (ROOT / "harnesses/PSScriptAnalyzerSettings.psd1").read_text()


def test_pssa_settings_name_the_gates_severities():
    """The settings file alone (an editor, a quick local run) keeps parse errors, as the gate's -Severity does (M8)."""
    gate = re.search(r"-Severity ([\w, ]+)\)", (ROOT / "scripts/lint-powershell.ps1").read_text()).group(1)
    settings = re.search(r"Severity\s*=\s*@\(([^)]*)\)", (ROOT / "harnesses/PSScriptAnalyzerSettings.psd1").read_text())
    assert sorted(re.findall(r"'(\w+)'", settings.group(1))) == sorted(s.strip() for s in gate.split(","))


# golang.org/x/vuln v1.11.0 is the latest release (https://proxy.golang.org/golang.org/x/vuln/@latest, read 2026-12-22).
GOVULNCHECK = "v1.11.0"


def test_govulncheck_pin_form():
    assert re.fullmatch(r"v\d+\.\d+\.\d+", GOVULNCHECK)


def test_govulncheck_pinned_once_in_check_and_ci():
    """scripts/check and ci.yml run `go run golang.org/x/vuln/cmd/govulncheck@<GOVULNCHECK> ./...`, no other version."""
    line = f"go run golang.org/x/vuln/cmd/govulncheck@{GOVULNCHECK} ./..."
    for rel in ("scripts/check", ".github/workflows/ci.yml"):
        text = (ROOT / rel).read_text(encoding="utf-8")
        assert line in text, rel
        assert set(re.findall(r"golang\.org/x/vuln/cmd/govulncheck@(v[\w.-]+)", text)) == {GOVULNCHECK}, rel


def test_staticcheck_setup_version_is_the_gate_pin():
    """The go.staticcheck_tool setup item proposes the staticcheck version scripts/check and ci.yml run."""
    stack = tomllib.loads((ROOT / "stacks/go/stack.toml").read_text(encoding="utf-8"))
    item = next(i for i in stack["setup"] if i["id"] == "staticcheck_tool")
    version = item["options"]["version"]
    assert re.fullmatch(r"v\d+\.\d+\.\d+", version)
    for rel in ("scripts/check", ".github/workflows/ci.yml"):
        text = (ROOT / rel).read_text(encoding="utf-8")
        assert set(re.findall(r"honnef\.co/go/tools/cmd/staticcheck@(v[\w.-]+)", text)) == {version}, rel


def test_every_locked_requirement_has_a_hash():
    blocks = re.split(r"\n(?=[A-Za-z0-9._-]+==)", (ROOT / "requirements-dev.txt").read_text())
    reqs = [b for b in blocks if re.match(r"[A-Za-z0-9._-]+==", b)]
    assert len(reqs) == len(requirement_pins())
    for block in reqs:
        assert re.search(r"--hash=sha256:[0-9a-f]{64}", block), block.splitlines()[0]


def test_direct_pins_of_the_in_file_equal_the_lock():
    direct = requirement_pins("requirements-dev.in")
    assert {"pytest", "ruff", "pip-audit"} <= set(direct)
    lock = requirement_pins()
    for name, version in direct.items():
        assert lock[name] == version, name


def test_installs_require_hashes():
    for path in ("scripts/check", ".github/workflows/ci.yml"):
        lines = [x for x in (ROOT / path).read_text().splitlines() if "pip install" in x and "requirements-dev" in x]
        assert lines, path
        for line in lines:
            assert "--require-hashes" in line, line

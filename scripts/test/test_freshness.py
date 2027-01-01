"""scripts/freshness.py and scripts/check-freshness: the pins, the verdicts, the exemptions, the lookups on recorded
answers, the lines and exit codes of the command. No network."""

import email.message
import importlib.machinery
import importlib.util
import io
import json
import re
import shutil
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import urllib.response
from datetime import UTC, date, datetime, timedelta, timezone
from pathlib import Path

import freshness
import pytest
from freshness import Advisory, Answer, Exemption, FreshnessError, LookupFailed, Pin, Release

ROOT = Path(__file__).resolve().parents[2]
TODAY = date(2026, 12, 22)
CI, RELEASE = ".github/workflows/ci.yml", ".github/workflows/release.yml"
LOCK = "stacks/elixir/checks/mix.lock"
RUFF = Pin("ruff", "python", "0.17.6", "requirements-dev.in")
OTP = Pin("erlang", "erlang", "29.1.3", ".tool-versions")


# the release lines of the four-part OTP versions: written out, those read as IPv4 addresses to the export scan
R28, R27, R26 = "28.5.0", "27.3.4", "26.2.5"


def released(version, days):
    noon = datetime(TODAY.year, TODAY.month, TODAY.day, 12, tzinfo=UTC)
    return Release(version, noon - timedelta(days=days))


def judge(pin, releases, advisories=(), exemptions=()):
    return freshness.judge(pin, list(releases), list(advisories), list(exemptions), TODAY)


@pytest.fixture
def repo(tmp_path):
    """A copy of the pin files and the exemption file of this repo."""
    files = {rel for kind in freshness.KINDS.values() for rel in kind.files}
    for rel in files | {freshness.EXEMPTIONS}:
        (tmp_path / rel).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy(ROOT / rel, tmp_path / rel)
    return tmp_path


def edit(root, rel, pattern, new):
    """Patterns, not versions: raising a pin must not break these tests."""
    text, count = re.subn(pattern, new, (root / rel).read_text(encoding="utf-8"), flags=re.M)
    assert count, f"{rel} does not match {pattern!r}"
    (root / rel).write_text(text, encoding="utf-8")


# --- pins


CRATE = [
    "[[package]]",
    'name = "libc"',
    'version = "0.2.1"',
    'source = "registry+https://github.com/rust-lang/crates.io-index"',
    "dependencies = [",
    ' "cc",',
    "]",
]


def read_cargo_lock(*lines):
    return list(freshness.KINDS["cargo-lock"].read("Cargo.lock", ["version = 4", "", *lines]))


def test_cargo_lock_names_the_crates_of_the_registry():
    own = ["[[package]]", 'name = "bans"', 'version = "0.0.0"', "dependencies = [", ' "libc",', "]", ""]
    assert read_cargo_lock(*own, *CRATE) == [(10, "libc", "0.2.1")]


@pytest.mark.parametrize(
    "source",
    ["git+https://github.com/x/y#0123", "registry+https://example.test/index", "sparse+https://example.test/index/"],
)
def test_cargo_lock_with_another_source_is_an_error(source):
    lines = [f'source = "{source}"' if line.startswith("source") else line for line in CRATE]
    with pytest.raises(freshness.FreshnessError, match=r"Cargo\.lock:3"):
        read_cargo_lock(*lines)


def test_cargo_lock_that_is_no_toml_is_an_error():
    with pytest.raises(freshness.FreshnessError, match=r"Cargo\.lock"):
        read_cargo_lock("[[package]", 'name = "x"')


def read_go_mod(*lines):
    return list(freshness.KINDS["go-mod"].read("go.mod", ["module example.com/own", "", "go 1.24", "", *lines]))


def test_go_mod_names_the_direct_requirements():
    lines = [
        "require example.com/one v1.6.0",
        "require example.com/two v0.7.0 // indirect",
        "// a comment",
        "require (",
        "\texample.com/Three/v2 v2.1.0 // why",
        "\texample.com/four v0.1.0 // indirect; why",
        "\texample.com/five v3.0.0+incompatible",
        ")",
        "require example.com/six v1.0.0",
    ]
    assert read_go_mod(*lines) == [
        (5, "example.com/one", "v1.6.0"),
        (9, "example.com/Three/v2", "v2.1.0"),
        (11, "example.com/five", "v3.0.0+incompatible"),
        (13, "example.com/six", "v1.0.0"),
    ]


@pytest.mark.parametrize(
    "line",
    [
        "require example.com/one",
        'require "example.com/one" v1.6.0',
        "replace example.com/one => example.com/fork v1.6.1",
        "toolchain go1.27.5",
        "\texample.com/one v1.6.0",
        "exclude (",
    ],
)
def test_go_mod_with_another_line_is_an_error(line):
    with pytest.raises(freshness.FreshnessError, match=r"go\.mod:6"):
        read_go_mod("require example.com/one v1.6.0", line)


def test_reads_every_pin_of_the_repo():
    pins = freshness.read_pins(ROOT)
    assert {p.kind for p in pins} == set(freshness.KINDS)
    names = {kind: {p.name for p in pins if p.kind == kind} for kind in freshness.KINDS}
    assert names["erlang"] | names["elixir"] | names["go"] == {"erlang", "elixir", "go"}
    assert names["elixir-next"] == {"elixir-next"}
    assert {"actions/checkout", "erlef/setup-beam", "actions/attest"} <= names["action"]
    assert names["container"] == {"actionlint", "shellcheck", "jdk"} and names["psscriptanalyzer"] == {
        "psscriptanalyzer"
    }
    assert names["rust"] == {"rust"} and names["kotlin"] == {"kotlin"}
    assert names["cargo-deny"] == {"cargo-deny"}
    assert {"pytest", "ruff", "pip-audit"} <= names["python"]
    assert names["go-tool"] == {"honnef.co/go/tools", "golang.org/x/vuln"}
    assert names["go-mod"] == {"github.com/BurntSushi/toml", "github.com/google/go-cmp", "go.yaml.in/yaml/v4"}
    assert {"credo", "phoenix", "phoenix_live_view"} <= names["hex-lock"]
    assert {"reqwest", "tokio"} <= names["cargo-lock"] and "bans" not in names["cargo-lock"]
    assert "latest" not in {p.version for p in pins if p.kind == "runner"}
    # one pin per name and version, naming every file that holds it
    assert len({(p.kind, p.name, p.version) for p in pins}) == len(pins)
    checkout = next(p for p in pins if p.name == "actions/checkout")
    assert checkout.where == f"{CI}, {RELEASE}"


def test_reads_runs_on_and_the_matrix(repo):
    edit(repo, CI, r"runs-on: ubuntu-\S+", "runs-on: ubuntu-24.04")
    edit(repo, RELEASE, r"runs-on: .*", 'runs-on: "ubuntu-24.04" # why')
    edit(repo, CI, r"os: \[.*\]", "os: [ubuntu-24.04, macos-15, windows-2025]")
    runners = {(p.name, p.version) for p in freshness.read_pins(repo) if p.kind == "runner"}
    assert runners == {("ubuntu", "24.04"), ("macos", "15"), ("windows", "2025")}


def test_elixir_next_is_the_version_of_its_own_job(repo):
    edit(repo, CI, r"elixir-version: .*", 'elixir-version: "1.98.0"')
    edit(repo, CI, r"(^  elixir-next:\n(?:.*\n)*?\s+elixir-version: ).*", r'\1"1.99.0-rc.0" # why')
    found = [p.version for p in freshness.read_pins(repo) if p.kind == "elixir-next"]
    assert found == ["1.99.0-rc.0"]


@pytest.mark.parametrize(
    ("rel", "old", "new", "says"),
    [
        (".tool-versions", r"^go .*", "go 1.27.5\nnode 24.1.0", "node"),
        (".tool-versions", r"^go .*", "go latest", "latest"),
        (".tool-versions", r"^erlang .*", "erlang 29.2 28.5", "28.5"),
        ("requirements-dev.in", r"^ruff==", "ruff>=", "ruff>="),
        ("harnesses/toolchains.txt", r"^psscriptanalyzer .*", "other 1.0.0", "other"),
        ("harnesses/toolchains.txt", r"^rust .*", "rustc 1.100.1", "rustc"),
        ("harnesses/toolchains.txt", r"^kotlin (\S+) .*", r"kotlin \1", "kotlin"),
        ("harnesses/toolchains.txt", r" sha256:", " md5:", "actionlint"),
        ("harnesses/toolchains.txt", r"^(actionlint .*)\w$", r"\1", "actionlint"),
        (CI, r"(uses: actions/checkout@\w+) # v.*", r"\1 # main", "actions/checkout"),
        (CI, r"uses: actions/checkout@\w+", "uses: actions/checkout@v7", "actions/checkout"),
        (CI, r"- uses: (actions/checkout@\w+) .*", r"- { uses: \1 }", "actions/checkout"),
        (CI, r"uses: (actions/checkout@\w+)\w #", r"uses: \1 #", "actions/checkout"),
        (CI, r"uses: actions/checkout@", "uses: actions/checkout/sub@", "actions/checkout/sub"),
        (CI, r"os: \[.*\]", "os: [ubuntu-24.04, self-hosted]", "self-hosted"),
        (CI, r"os: \[.*\]", "include: [{ os: macos-14 }]", "macos-14"),
        (CI, r"os: \[.*\]", "include:\n          - {name: x, os: macos-14}", "macos-14"),
        (CI, r"runs-on: windows-latest", '"runs-on": windows-2022', "windows-2022"),
        (CI, r"runs-on: windows-latest", "runs-on : windows-2022", "windows-2022"),
        (CI, r"runs-on: \$\{\{ matrix.os \}\}", "runs-on: ${{ inputs.os }}", "inputs.os"),
        (CI, r'elixir-version: "1.21.*"', "elixir-version: main", "main"),
        # a second version in another form, after one that was read
        (CI, r'^( +)elixir-version: "1.21.*', r'\g<0>\n\1x: { elixir-version: "1.22.0" }', "1.22.0"),
        ("scripts/check", r"cmd/staticcheck@\S+", "cmd/staticcheck@latest", "latest"),
        ("scripts/check", r"go run honnef", "go run -tags x honnef", "honnef.co"),
        ("scripts/check", r"go run golang", "go  run golang", "golang.org"),
        ("scripts/check", r"go run honnef", "go -C dir run honnef", "honnef.co"),
        ("scripts/check", r"go run honnef", "go install honnef", "honnef.co"),
        ("scripts/check", r"go run (honnef\S+)", r'go run "\1"', "honnef.co"),
        ("scripts/check", r"go run honnef", "go \\\\\n run honnef", "honnef.co"),
        ("scripts/check", r"go run honnef\S+", "go run \\\\\n example.com/tool@v1.0", "go run"),
        ("scripts/check", r"go run honnef\S+", "go install \\\\\n example.com/tool@v1.0", "go install"),
        ("scripts/check", r"go run honnef\S+", "go install example.com/tool@v1.0.0", "example.com/tool"),
        ("scripts/check", r"go run honnef\S+", "go run example.com/tool@v1.0.0", "example.com/tool"),
        ("go.mod", r"^require (\S+/toml) .*", r"require \1 latest", "toml"),
        ("go.mod", r"^require (\S+/toml) .*", r"require \1 v1.6.1-0.20260101000000-0123456789ab", "toml"),
        (LOCK, r'"bunt": \{:hex,', '"bunt": {:git,', "bunt"),
    ],
)
def test_unknown_pin_line_is_an_error(repo, rel, old, new, says):
    edit(repo, rel, old, new)
    with pytest.raises(FreshnessError) as err:
        freshness.read_pins(repo)
    assert f"{rel}:" in str(err.value) and says in str(err.value)


@pytest.mark.parametrize("rel", sorted({rel for kind in freshness.KINDS.values() for rel in kind.files}))
def test_a_file_without_a_pin_is_an_error(repo, rel):
    (repo / rel).write_text("# nothing here\n", encoding="utf-8")
    with pytest.raises(FreshnessError, match="no .* pin") as err:
        freshness.read_pins(repo)
    assert rel in str(err.value)
    (repo / rel).unlink()
    with pytest.raises(FreshnessError) as err:
        freshness.read_pins(repo)
    assert rel in str(err.value)


def test_a_pin_file_that_is_no_utf8_is_an_error(repo):
    (repo / "requirements-dev.in").write_bytes(b"ruff==0.17.8 # \xff\n")
    with pytest.raises(FreshnessError, match=r"requirements-dev\.in: .*UTF-8"):
        freshness.read_pins(repo)


# --- versions


@pytest.mark.parametrize(
    ("older", "newer"),
    [
        ("29.9", "29.10"),
        ("1.20.4", "1.20.5-otp-29"),
        ("v1.9.0", "1.10.0"),
        ("OTP-29.1.3", "29.2"),
        ("go1.27.5", "go1.28rc1"),
        ("30.0-rc1", "30.0"),
        ("1.21.0-rc.0", "1.21.0-rc.1"),
        ("1.0.0-beta.2", "1.0.0-rc.1"),
        ("9.2.0", "9.2.0.post1"),
        ("2.0.0.dev3", "2.0.0a1"),
        ("2.0.0a2", "2.0.0b1"),
        ("2.0.0-alpha.2", "2.0.0-beta.1"),
        ("2.0.0b2", "2.0.0rc1"),
        ("2.0.0rc2", "2.0.0"),
        ("0.10.0-pre.4", "0.10.0"),
    ],
)
def test_versions_compare_by_number(older, newer):
    assert freshness.parse_version(older) < freshness.parse_version(newer)


def test_an_image_tag_and_a_release_tag_of_the_jdk_are_one_version():
    parse = freshness.parse_version
    assert parse("25.0.5.1_2-jdk") == parse("jdk-25.0.5.1+2") > parse("jdk-25.0.5+8")


def test_the_build_of_a_crate_orders_no_version():
    parse = freshness.parse_version
    assert parse("0.11.1+wasi-snapshot-preview1") == parse("0.11.1") and parse("0.11.1+") is None


def test_equal_versions():
    parse = freshness.parse_version
    assert parse("1.20.5-otp-29") == parse("v1.20.5") and parse("29.2") == parse("OTP-29.2.0")


# --- judging


@pytest.mark.parametrize(("days", "state"), [(2, "newer"), (14, "newer"), (15, "outdated")])
def test_older_than_14_days_is_outdated(days, state):
    verdict = judge(RUFF, [released("0.17.6", 40), released("0.17.8", days)])
    assert verdict.state == state and "0.17.8" in verdict.text


def test_the_pin_itself_and_older_releases_are_fresh():
    assert judge(RUFF, [released("0.17.6", 40), released("0.17.5", 60)]).state == "fresh"


@pytest.mark.parametrize(("days", "state"), [(14, "newer"), (15, "outdated")])
def test_a_rust_row_is_judged_by_age(days, state):
    pin = Pin("rust", "rust", "1.100.1", "harnesses/toolchains.txt")
    assert judge(pin, [released("1.100.1", 40)]).state == "fresh"
    assert judge(pin, [released("1.100.1", 40), released("1.101.0", days)]).state == state


def test_newest_is_young_but_an_older_newer_one_is_not():
    verdict = judge(RUFF, [released("0.17.9", 1), released("0.17.8", 5), released("0.17.7", 20)])
    assert verdict.state == "outdated"
    # the newest one that is at least 3 days old is proposed, not the one of yesterday
    assert "0.17.8" in verdict.text and "0.17.9" not in verdict.text


@pytest.mark.parametrize(("days", "waits"), [(2, True), (3, False)])
def test_a_release_younger_than_3_days_is_not_proposed(days, waits):
    verdict = judge(RUFF, [released("0.17.8", days)])
    assert verdict.state == "newer" and ("wait" in verdict.text) == waits


def test_the_newest_version_is_named():
    waits = judge(RUFF, [released("0.17.7", 2), released("0.17.8", 1)])
    assert waits.state == "newer" and "0.17.8" in waits.text and "0.17.7" not in waits.text
    ripe = judge(RUFF, [released("0.17.7", 9), released("0.17.8", 5)])
    assert ripe.state == "newer" and "0.17.8" in ripe.text and "0.17.7" not in ripe.text


@pytest.mark.parametrize(
    ("published", "state", "day"),
    [
        (datetime(2026, 12, 8, 1, tzinfo=timezone(timedelta(hours=2))), "outdated", "2026-12-07"),
        (datetime(2026, 12, 7, 23, tzinfo=timezone(timedelta(hours=-2))), "newer", "2026-12-08"),
    ],
)
def test_the_age_counts_utc_days(published, state, day):
    verdict = judge(RUFF, [Release("0.17.8", published)])
    assert verdict.state == state and day in verdict.text


def test_a_pin_that_is_no_version_is_an_error():
    with pytest.raises(FreshnessError, match="'main' is not a version"):
        judge(Pin("ruff", "python", "main", "requirements-dev.in"), [released("0.17.8", 20)])


def test_security_is_red_at_once():
    advisories = [Advisory("GHSA-aaaa", "29.2"), Advisory("GHSA-bbbb", "29.1.4")]
    verdict = judge(OTP, [released("29.1.4", 1), released("29.2", 0)], advisories)
    assert verdict.state == "security"
    # the version that fixes all of them, and every id
    assert "move to 29.2" in verdict.text and "GHSA-aaaa" in verdict.text and "GHSA-bbbb" in verdict.text


def test_security_is_red_without_a_release_list():
    pin = Pin("phoenix", "hex-lock", "1.8.17", LOCK)
    assert judge(pin, [], [Advisory("EEF-1", "1.8.18")]).state == "security"
    assert judge(OTP, [], [Advisory("GHSA-aaaa", "29.2")]).state == "security"


def test_an_advisory_whose_fix_is_no_newer_version_is_an_error():
    for fixed in ("abc123", "29.1.3", "29.0"):
        with pytest.raises(FreshnessError, match="GHSA-aaaa"):
            judge(OTP, [released("29.1.3", 40)], [Advisory("GHSA-aaaa", fixed)])


def test_release_without_a_date_is_outdated():
    verdict = judge(Pin("ubuntu", "runner", "24.04", CI), [Release("26.04", None)])
    assert verdict.state == "outdated" and "26.04" in verdict.text


@pytest.mark.parametrize("stage", ["-rc1", "rc1", ".dev3", "a1", "-alpha.1", "b1", "-beta.2"])
def test_pre_release_never_makes_a_stable_pin_outdated(stage):
    # GitHub lists OTP-29.0-rc1 with `prerelease: false`: only the version text says it
    verdict = judge(OTP, [released(f"OTP-30.0{stage}", 90), released("OTP-29.1.3", 40)])
    assert verdict.state == "fresh"


def test_a_newer_pre_release_counts_for_elixir_next():
    releases = [released("v1.21.0-rc.0", 60), released("v1.21.0-rc.1", 20)]
    assert judge(Pin("elixir-next", "elixir-next", "1.21.0-rc.0", CI), releases).state == "outdated"
    assert judge(Pin("elixir", "elixir", "1.20.5-otp-29", ".tool-versions"), releases).state == "fresh"


def test_a_tag_that_is_no_version_is_ignored():
    pin = Pin("elixir", "elixir", "1.20.5-otp-29", ".tool-versions")
    tags = [released("main-latest", 90), released("v1.21-latest", 90)]
    assert judge(pin, [*tags, released("v1.20.5", 40)]).state == "fresh"
    assert judge(pin, tags).state == "unknown"
    assert judge(pin, []).state == "unknown"


def test_a_lock_pin_has_no_age_limit():
    assert judge(Pin("phoenix", "hex-lock", "1.8.19", LOCK), []).state == "fresh"


def test_an_advisory_without_a_fix_is_a_note():
    verdict = judge(OTP, [released("29.1.3", 40)], [Advisory("GHSA-cccc", None)])
    assert verdict.state == "fresh"
    assert len(verdict.notes) == 1 and "GHSA-cccc" in verdict.notes[0] and "no newer version" in verdict.notes[0]
    # it stays beside a red verdict and beside a failed lookup
    red = judge(OTP, [], [Advisory("GHSA-cccc", None), Advisory("GHSA-aaaa", "29.2")])
    assert red.state == "security" and red.notes == verdict.notes and "GHSA-cccc" not in red.text
    assert judge(OTP, [], [Advisory("GHSA-cccc", None)]).notes == verdict.notes


# --- exemptions


def exemptions(root, text):
    path = root / freshness.EXEMPTIONS
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")
    pins = [Pin("ubuntu", "runner", "24.04", CI), RUFF]
    return freshness.read_exemptions(root, pins, TODAY)


GOOD = "ubuntu 24.04 until 2026-12-22 question 2: no local proof"


def test_exemption_of_today_still_holds(tmp_path):
    found = exemptions(tmp_path, f"# why\n\n{GOOD}\n")
    assert found == [Exemption("ubuntu", "24.04", TODAY, 2, "no local proof", 3)]


@pytest.mark.parametrize(
    ("row", "says"),
    [
        ("ruff 0.17.6 until 2026-12-21 question 3: later", "expired"),
        ("ruff 0.17.5 until 2027-01-31 question 3: later", "no pin"),
        ("node 24.1.0 until 2027-01-31 question 3: later", "no pin"),
        ("ubuntu 24.04 until 2027-01-31 question 3: again", "twice"),
        ("ruff 0.17.6 until 2027-01-31: later", "form"),
        ("ruff 0.17.6 until 2027-01-31 question 0: later", "form"),
        ("ruff 0.17.6 until 2027-01-31 question 3:", "form"),
        ("ruff 0.17.6 until 2027-02-30 question 3: later", "date"),
    ],
)
def test_exemption_rows(tmp_path, row, says):
    with pytest.raises(FreshnessError, match=says) as err:
        exemptions(tmp_path, f"# why\n{GOOD}\n{row}\n")
    assert str(err.value).startswith(f"{freshness.EXEMPTIONS}:3:")


def test_a_missing_exemption_file_is_an_error(tmp_path):
    with pytest.raises(FreshnessError, match="toolchain-exemptions"):
        freshness.read_exemptions(tmp_path, [RUFF], TODAY)


def test_the_repo_exemptions_are_readable():
    # judged on a day inside their term: the gate, not this test, turns red when one expires
    pins = freshness.read_pins(ROOT)
    for e in freshness.read_exemptions(ROOT, pins, TODAY):
        assert e.question > 0 and e.reason


def exemption(pin):
    return Exemption(pin.name, pin.version, date(2027, 2, 28), 2, "no local proof", 3)


def test_exempt_outdated_names_the_term_and_the_question():
    verdict = judge(RUFF, [released("0.17.8", 20)], exemptions=[exemption(RUFF)])
    assert verdict.state == "exempt" and not verdict.text.startswith("SECURITY")
    for part in ("0.17.8", "2027-02-28", "question 2", "no local proof"):
        assert part in verdict.text


def naming(pin, *ids):
    """An exemption whose reason names these advisories."""
    return Exemption(pin.name, pin.version, date(2027, 2, 28), 2, f"no local proof of {', '.join(ids)}", 3)


def test_an_age_exemption_does_not_cover_a_new_advisory():
    verdict = judge(OTP, [released("29.2", 1)], [Advisory("GHSA-aaaa", "29.2")], [exemption(OTP)])
    assert verdict.state == "security" and "GHSA-aaaa" in verdict.text and "does not name" in verdict.text


@pytest.mark.parametrize("named", [("GHSA-aaaa",), ("GHSA-aaaa", "GHSA-bbbb-2"), ("GHSA-aaaa", "xGHSA-bbbb")])
def test_every_reported_advisory_must_be_named(named):
    advisories = [Advisory("GHSA-aaaa", "29.2"), Advisory("GHSA-bbbb", "29.2")]
    verdict = judge(OTP, [], advisories, [naming(OTP, *named)])
    assert verdict.state == "security" and "does not name GHSA-bbbb" in verdict.text
    assert judge(OTP, [], advisories, [naming(OTP, *named, "GHSA-bbbb")]).state == "exempt"


def test_exempt_security_says_so():
    verdict = judge(OTP, [released("29.2", 1)], [Advisory("GHSA-aaaa", "29.2")], [naming(OTP, "GHSA-aaaa")])
    assert verdict.state == "exempt"
    assert verdict.text.startswith("SECURITY") and "GHSA-aaaa" in verdict.text


def test_an_exempt_verdict_keeps_the_advisory_without_a_fix():
    unfixed = Advisory("GHSA-cccc", None)
    outdated = judge(OTP, [released("29.2", 20)], [unfixed], [exemption(OTP)])
    security = judge(OTP, [], [unfixed, Advisory("GHSA-aaaa", "29.2")], [naming(OTP, "GHSA-aaaa")])
    for verdict in (outdated, security):
        assert verdict.state == "exempt"
        assert len(verdict.notes) == 1 and "GHSA-cccc" in verdict.notes[0]


def test_an_exemption_leaves_a_newer_verdict_alone():
    assert judge(RUFF, [released("0.17.8", 5)], exemptions=[exemption(RUFF)]).state == "newer"


def test_an_exemption_covers_one_name_at_one_version_and_no_failed_lookup():
    moved = Pin("ruff", "python", "0.17.7", "requirements-dev.in")
    assert judge(moved, [released("0.17.8", 20)], exemptions=[exemption(RUFF)]).state == "outdated"
    other = Pin("pytest", "python", RUFF.version, "requirements-dev.in")
    assert judge(other, [released("0.17.8", 20)], exemptions=[exemption(RUFF)]).state == "outdated"
    assert judge(RUFF, [], exemptions=[exemption(RUFF)]).state == "unknown"


# --- lookups: answers cut down from the ones the sources gave on 2026-12-22

GITHUB = "https://api.github.com"
OSV = "https://api.osv.dev/v1/query"
PROXY = "https://proxy.golang.org"
README = "https://raw.githubusercontent.com/actions/runner-images/main/README.md"
ELIXIR_NEXT = Pin("elixir-next", "elixir-next", "1.21.0-rc.0", CI)
CHECKOUT = Pin("actions/checkout", "action", "v7.0.1", CI)
UBUNTU = Pin("ubuntu", "runner", "24.04", CI)
PHOENIX = Pin("phoenix", "hex-lock", "1.8.17", LOCK)
GO = Pin("go", "go", "1.27.4", ".tool-versions")
VULN = Pin("golang.org/x/vuln", "go-tool", "v1.10.0", "scripts/check")

README_TEXT = """
| Image | Architecture | YAML Label | Included Software |
| Ubuntu 26.04<br>![Badge](https://img.example/ubuntu26.json) | x64 | `ubuntu-latest` or `ubuntu-26.04` | [ubuntu-26.04] |
| Ubuntu 24.04<br>![Badge](https://img.example/ubuntu24.json) | x64 | `ubuntu-24.04` | [ubuntu-24.04] |
| macOS 26 | x64 | `macos-latest-large`, `macos-26-intel`, `macos-26-large` | [macOS-26] |
| macOS 26 Arm64 | arm64 | `macos-latest`, `macos-26` or `macos-26-xlarge` | [macOS-26-arm64] |
| Windows Server 2025 | x64 | `windows-latest`, `windows-2025`, or `windows-2025-vs2026` | [windows-2025-vs2026] |

- In general the `-latest` label is used for the latest OS image version that is GA. `ubuntu-latest`
"""


def at(text):
    return datetime.fromisoformat(text)


def github_release(tag, published, **more):
    return {"tag_name": tag, "published_at": published, "prerelease": False, "draft": False, **more}


def row(package, holds, patched):
    return {
        "package": {"ecosystem": "", "name": package},
        "vulnerable_version_range": holds,
        "patched_versions": patched,
    }


def advisory(ghsa, *rows, **more):
    return {"ghsa_id": ghsa, "withdrawn_at": None, "vulnerabilities": [row(*r) for r in rows], **more}


def action_advisory(ghsa, *rows, **more):
    """As the global database gives it: one patched version per row, or null."""
    vulnerabilities = [
        {
            "package": {"ecosystem": "actions", "name": name},
            "vulnerable_version_range": holds,
            "first_patched_version": patched,
        }
        for name, holds, patched in rows
    ]
    return {"ghsa_id": ghsa, "withdrawn_at": None, "vulnerabilities": vulnerabilities, **more}


def osv(ident, ecosystem, name, *events, **more):
    """PyPI ranges are ECOSYSTEM, the others SEMVER; a GIT range stands beside them or in an entry of its own."""
    kind = "ECOSYSTEM" if ecosystem == "PyPI" else "SEMVER"
    git = {"type": "GIT", "events": [{"introduced": "41bfcf31"}, {"fixed": "073d1f83"}]}
    ranges = [git, *({"type": kind, "events": list(e)} for e in events)]
    affected = {"package": {"ecosystem": ecosystem, "name": name}, "ranges": ranges}
    return {"id": ident, "affected": [{"ranges": [git]}, affected], **more}


def releases_url(repo, count=100):
    return f"{GITHUB}/repos/{repo}/releases?per_page={count}"


def advisories_url(repo):
    return f"{GITHUB}/repos/{repo}/security-advisories?per_page=100"


def affects_url(action, version):
    return f"{GITHUB}/advisories?ecosystem=actions&affects={action}@{version}&per_page=100"


def osv_key(ecosystem, name, version):
    return json.dumps({"package": {"ecosystem": ecosystem, "name": name}, "version": version})


def pypi_file(name, uploaded, yanked=False):
    return {"filename": name, "upload-time": uploaded, "yanked": yanked}


def recorded(answers):
    """A fetch that knows only these answers: {url, or OSV body: Answer, text or JSON value}."""

    def fetch(url, body=None):
        assert body is None or url == OSV
        answer = answers[url if body is None else json.dumps(body)]
        if isinstance(answer, Exception):
            raise answer
        if isinstance(answer, Answer):
            return answer
        return Answer(answer if isinstance(answer, str) else json.dumps(answer), None)

    return fetch


ANSWERS = {
    releases_url("erlang/otp"): Answer(
        json.dumps([github_release("OTP-29.2", "2026-12-09T12:10:48Z"), github_release("OTP-29.3", None, draft=True)]),
        f"{GITHUB}/repositories/1/releases?page=2",
    ),
    f"{GITHUB}/repositories/1/releases?page=2": [github_release("OTP-29.1.3", "2026-11-24T12:17:43Z")],
    advisories_url("erlang/otp"): [advisory("GHSA-a", ("OTP", ">= 17.0", f"29.2, {R28}.10"), ("ssl", ">= 1", "2"))],
    releases_url("elixir-lang/elixir"): [
        github_release("main-latest", "2024-09-17T07:21:04Z"),
        github_release("v1.21.0-rc.0", "2026-11-30T15:38:42Z", prerelease=True),
    ],
    advisories_url("elixir-lang/elixir"): [
        advisory("GHSA-e", ("elixir", ">= 1.20.0 and < 1.20.6", "1.20.6")),
        advisory("GHSA-m", ("mix", ">= 1.21.0-rc.0", ">= 1.21.0-rc.1")),
        advisory("GHSA-w", ("mix", ">= 1.0", "1.22.0"), withdrawn_at="2026-12-01T00:00:00Z"),
    ],
    "https://go.dev/dl/?mode=json&include=all": [
        {"version": "go1.28rc1", "stable": False},
        {"version": "go1.27.5", "stable": True},
        {"version": "go1.27.4", "stable": True},
        {"version": "go1.27.3", "stable": True},
    ],
    f"{PROXY}/golang.org/toolchain/@v/v0.0.1-go1.27.5.linux-amd64.info": {"Time": "2026-12-04T21:51:27Z"},
    f"{PROXY}/golang.org/toolchain/@v/v0.0.1-go1.27.4.linux-amd64.info": {"Time": "2026-11-04T21:51:27Z"},
    osv_key("Go", "stdlib", "1.27.4"): {
        "vulns": [
            osv(
                "GO-1",
                "Go",
                "stdlib",
                [{"introduced": "0"}, {"fixed": "1.26.9"}, {"introduced": "1.27.0-0"}, {"fixed": "1.27.5"}],
            )
        ]
    },
    osv_key("Go", "toolchain", "1.27.4"): {"vulns": [osv("GO-2", "Go", "toolchain", [{"introduced": "1.27.0-rc.3"}])]},
    f"{PROXY}/golang.org/x/vuln/@v/list": "v1.9.0\nv1.11.0\nv1.10.0\nv1.12.0-0.dev\n",
    f"{PROXY}/golang.org/x/vuln/@v/v1.11.0.info": {"Version": "v1.11.0", "Time": "2026-12-10T15:22:26Z"},
    f"{PROXY}/golang.org/x/vuln/@v/v1.10.0.info": {"Version": "v1.10.0", "Time": "2026-10-10T15:22:26Z"},
    osv_key("Go", "golang.org/x/vuln", "1.10.0"): {},
    "https://pypi.org/simple/pygments/": {
        "files": [
            pypi_file("Pygments-0.5-py2.3.egg", "2006-10-30T00:00:00Z"),
            pypi_file("pygments-2.20.0.tar.gz", "2026-12-02T00:00:00Z"),
            pypi_file("pygments-2.20.0-py3-none-any.whl", "2026-12-01T00:00:00Z"),
            pypi_file("pygments-2.20.0-cp314-cp314-win32.whl", "2026-12-05T00:00:00Z"),
            pypi_file("pygments-2.21.0-py3-none-any.whl", "2026-12-03T00:00:00Z", yanked="broken"),
        ]
    },
    osv_key("PyPI", "pygments", "2.19.0"): {
        "vulns": [osv("GHSA-p", "PyPI", "pygments", [{"introduced": "0"}, {"fixed": "2.20.0"}])]
    },
    osv_key("Hex", "phoenix", "1.8.17"): {
        "vulns": [
            osv(
                "EEF-1",
                "Hex",
                "phoenix",
                [{"introduced": "1.7.0-rc.0"}, {"fixed": "1.7.26"}],
                [{"introduced": "1.8.0-rc.0"}, {"fixed": "1.8.18"}],
            ),
            osv("EEF-2", "Hex", "phoenix", [{"introduced": "0"}], withdrawn="2026-12-01T00:00:00Z"),
        ]
    },
    releases_url("actions/checkout"): [github_release("v7.0.1", "2026-07-20T15:10:05Z")],
    affects_url("actions/checkout", "7.0.1"): [
        action_advisory(
            "GHSA-c",
            ("Actions/Checkout", "<= 7.0.7", "7.1.1"),
            ("actions/checkout", ">= 7.0.3, < 7.0.8", "7.0.8"),
            ("other/action", "<= 8", "7.0.9"),
        ),
        action_advisory("GHSA-n", ("actions/checkout", "<= 7.0.1", None)),
        action_advisory("GHSA-w", ("actions/checkout", "<= 7.0.7", "7.1.1"), withdrawn_at="2026-12-01T00:00:00Z"),
    ],
    releases_url("koalaman/shellcheck"): [
        github_release("stable", "2026-01-01T00:00:00Z"),
        github_release("v0.12.0", "2026-08-01T00:00:00Z"),
    ],
    advisories_url("koalaman/shellcheck"): [advisory("GHSA-s", ("any name", "< 0.13", "0.13.0"))],
    releases_url("rust-lang/rust"): [github_release("1.100.1", "2026-11-27T19:31:41Z")],
    advisories_url("rust-lang/rust"): [advisory("GHSA-r", ("std", "< 1.101.0", "1.101.0"))],
    releases_url("adoptium/temurin25-binaries", 5): [github_release("jdk-25.0.5.1+2", "2026-11-18T19:34:09Z")],
    advisories_url("adoptium/temurin25-binaries"): [],
    releases_url("JetBrains/kotlin", 20): [github_release("v2.5.0", "2026-12-02T11:33:06Z")],
    advisories_url("JetBrains/kotlin"): [advisory("GHSA-k", ("any name", "< 2.5.10", "2.5.10"))],
    releases_url("EmbarkStudios/cargo-deny"): [github_release("0.22.3", "2026-12-01T00:00:00Z")],
    advisories_url("EmbarkStudios/cargo-deny"): [],
    releases_url("PowerShell/PSScriptAnalyzer"): [github_release("1.25.0", "2026-03-20T19:39:32Z")],
    advisories_url("PowerShell/PSScriptAnalyzer"): [],
    README: README_TEXT,
}


@pytest.mark.parametrize(
    ("pin", "releases", "advisories"),
    [
        (
            OTP,
            [Release("OTP-29.2", at("2026-12-09T12:10:48Z")), Release("OTP-29.1.3", at("2026-11-24T12:17:43Z"))],
            [("GHSA-a", "29.2")],
        ),
        (
            Pin("elixir", "elixir", "1.20.5-otp-29", ".tool-versions"),
            [Release("main-latest", at("2024-09-17T07:21:04Z")), Release("v1.21.0-rc.0", at("2026-11-30T15:38:42Z"))],
            [("GHSA-e", "1.20.6")],
        ),
        (
            ELIXIR_NEXT,
            [Release("main-latest", at("2024-09-17T07:21:04Z")), Release("v1.21.0-rc.0", at("2026-11-30T15:38:42Z"))],
            [("GHSA-m", "1.21.0-rc.1")],
        ),
        (
            GO,
            [Release("go1.27.5", at("2026-12-04T21:51:27Z")), Release("go1.27.4", at("2026-11-04T21:51:27Z"))],
            [("GO-1", "1.27.5"), ("GO-2", None)],
        ),
        (VULN, [Release("v1.11.0", at("2026-12-10T15:22:26Z")), Release("v1.10.0", at("2026-10-10T15:22:26Z"))], []),
        (
            Pin("Pygments", "python", "2.19.0", "requirements-dev.in"),
            [Release("0.5", at("2006-10-30T00:00:00Z")), Release("2.20.0", at("2026-12-01T00:00:00Z"))],
            [("GHSA-p", "2.20.0")],
        ),
        (PHOENIX, [], [("EEF-1", "1.8.18")]),
        (CHECKOUT, [Release("v7.0.1", at("2026-07-20T15:10:05Z"))], [("GHSA-c", "7.1.1"), ("GHSA-n", None)]),
        (
            Pin("shellcheck", "container", "v0.12.0", "harnesses/toolchains.txt"),
            [Release("stable", at("2026-01-01T00:00:00Z")), Release("v0.12.0", at("2026-08-01T00:00:00Z"))],
            [("GHSA-s", "0.13.0")],
        ),
        (
            Pin("psscriptanalyzer", "psscriptanalyzer", "1.25.0", "harnesses/toolchains.txt"),
            [Release("1.25.0", at("2026-03-20T19:39:32Z"))],
            [],
        ),
        (
            Pin("rust", "rust", "1.100.1", "harnesses/toolchains.txt"),
            [Release("1.100.1", at("2026-11-27T19:31:41Z"))],
            [("GHSA-r", "1.101.0")],
        ),
        (
            Pin("jdk", "container", "25.0.5.1_2-jdk", "harnesses/toolchains.txt"),
            [Release("jdk-25.0.5.1+2", at("2026-11-18T19:34:09Z"))],
            [],
        ),
        (
            Pin("kotlin", "kotlin", "2.5.0", "harnesses/toolchains.txt"),
            [Release("v2.5.0", at("2026-12-02T11:33:06Z"))],
            [("GHSA-k", "2.5.10")],
        ),
        (
            Pin("cargo-deny", "cargo-deny", "0.22.3", "harnesses/toolchains.txt"),
            [Release("0.22.3", at("2026-12-01T00:00:00Z"))],
            [],
        ),
        (UBUNTU, [Release("26.04", None)], []),
        (Pin("macos", "runner", "15", CI), [Release("26", None)], []),
        (Pin("windows", "runner", "2022", CI), [Release("2025", None)], []),
    ],
    ids=lambda x: x.kind if isinstance(x, Pin) else "",
)
def test_lookup_per_kind(pin, releases, advisories):
    found_releases, found_advisories = freshness.lookup(pin, recorded(ANSWERS))
    assert found_releases == releases
    assert [(a.id, a.fixed) for a in found_advisories] == advisories


def test_every_kind_names_its_sources():
    for kind, spec in freshness.KINDS.items():
        releases = spec.releases.name if spec.releases else "none"
        advisories = spec.advisories.name if spec.advisories else "none"
        assert f"- {kind}: {releases}; {advisories}\n" in freshness.__doc__
        assert spec.releases or spec.advisories
    assert [k for k, spec in freshness.KINDS.items() if not spec.advisories] == ["runner"]
    assert [k for k, spec in freshness.KINDS.items() if not spec.releases] == ["hex-lock", "cargo-lock"]


ROWS = {
    "GHSA-c27v-55x7-wfvf": [("OTP", ">= 17.0", f"29.2, {R28}.10, {R27}.21"), ("public_key", ">= 0.22", "1.21.10")],
    "GHSA-7mff-v332-665j": [("OTP", ">= 17.0", f"29.0.3, {R28}.9, {R27}.14"), ("ssl", ">= 5.3.4", "11.7.3")],
    "GHSA-28jg-mw9x-hpm5": [("OTP", ">= 17.0", f"28.4.3, {R27}.11, {R26}.20"), ("ssh", ">= 3.0.1", "5.5.2")],
    "GHSA-2vvw-vjfq-f59r": [
        ("OTP", f">= {R26}.3", ""),
        ("OTP", ">= 27.1", f"{R27}.21, {R28}.10, 29.2"),
        ("erts", ">= 14.2.5.3", ""),
    ],
    "GHSA-2h93-86rm-vw2c": [
        ("OTP", ">= 29.0.4", "29.2"),
        ("OTP", f">= {R28}.4", f"{R28}.10"),
        ("OTP", f">= {R27}.15", f" {R27}.21"),
        ("ssl", ">=11.7.4", "11.8"),
    ],
    "ssl holds, OTP does not": [("ssl", ">= 5.3.4", "99.0"), ("OTP", ">= 17.0, < 29.0", "29.0")],
    "only ssl": [("ssl", ">= 5.3.4", "11.7.3")],
    "one list": [("elixir", ">= 1.15.0", "1.18.6, 1.19.7, 1.20.6")],
    "GHSA-w2h8-8x3g-278p": [("elixir", ">= 0.9.3 and < 1.20.1", ">= 1.20.1")],
    "GHSA-96q6-xhwp-fc8q": [("mix", ">= 1.20.0-rc.4, < 1.20.5", "1.20.5")],
    "no fix": [("OTP", ">=17.0", None)],
    "two of one line": [("OTP", ">= 17.0", f"28.4.3, {R28}.10")],
    "a newer line": [("OTP", ">= 17.0", "30.1, 29.2, 27.3")],
    "at most": [("OTP", "<= 29.1.3", "29.2")],
    "exactly": [("OTP", "= 29.1.3", "29.2")],
    "above": [("OTP", "> 29.1.3", "29.2")],
    "below": [("OTP", "< 29.1.3", "29.2")],
    "two fixes": [("OTP", ">= 17.0", f"{R28}.10, {R28}.9")],
    "fixed in a .0": [("elixir", ">= 1.0", "2.0.0, 2.1.0")],
    "fixed after a .0": [("elixir", ">= 1.0", "2.0.0, 2.0.1")],
}


@pytest.mark.parametrize(
    ("ghsa", "version", "expected"),
    [
        ("GHSA-c27v-55x7-wfvf", "29.1.3", "29.2"),
        ("GHSA-c27v-55x7-wfvf", "29.2", "not affected"),
        ("GHSA-7mff-v332-665j", "29.1.3", "not affected"),
        ("GHSA-28jg-mw9x-hpm5", "29.2", "not affected"),
        ("GHSA-28jg-mw9x-hpm5", "28.4.2", "28.4.3"),
        ("GHSA-2vvw-vjfq-f59r", "29.1.3", "29.2"),
        ("GHSA-2vvw-vjfq-f59r", "29.2", "not affected"),
        ("GHSA-2vvw-vjfq-f59r", f"{R26}.21", None),
        ("GHSA-2h93-86rm-vw2c", f"{R28}.5", f"{R28}.10"),
        ("ssl holds, OTP does not", "29.2", "not affected"),
        ("only ssl", "29.2", None),
        ("one list", "1.20.5-otp-29", "1.20.6"),
        ("one list", "1.19.7", "not affected"),
        ("GHSA-w2h8-8x3g-278p", "1.20.5", "not affected"),
        ("GHSA-w2h8-8x3g-278p", "1.19.6", "1.20.1"),
        ("GHSA-96q6-xhwp-fc8q", "1.20.0-rc.4", "1.20.5"),
        ("GHSA-96q6-xhwp-fc8q", "1.20.0-rc.3", "not affected"),
        ("GHSA-96q6-xhwp-fc8q", "1.20.5", "not affected"),
        ("no fix", "29.2", None),
        # a fix below and one above on the same line do not say which branch the pin is on: red, never cleared
        ("two of one line", "28.4.4", f"{R28}.10"),
        ("two of one line", f"{R28}.10", "not affected"),
        # no fix on the pin's own line: the smallest one above it
        ("a newer line", "28.5", "29.2"),
        ("a newer line", "29.2", "not affected"),
        # each operator at its bound and beside it
        ("at most", "29.1.3", "29.2"),
        ("at most", "29.1.4", "not affected"),
        ("exactly", "29.1.3", "29.2"),
        ("exactly", "29.1.4", "not affected"),
        ("above", "29.1.3", "not affected"),
        ("above", "29.1.4", "29.2"),
        ("below", "29.1.3", "not affected"),
        ("below", "29.1.2", "29.2"),
        # the smallest fix by number, not by text
        ("two fixes", f"{R28}.5", f"{R28}.9"),
        # `2.0` and `2.0.1` are one release line
        ("fixed in a .0", "2.0.1", "not affected"),
        ("fixed after a .0", "2.0", "2.0.1"),
    ],
)
def test_advisory_ranges(ghsa, version, expected):
    kind = "erlang" if ROWS[ghsa][-1][0] in ("OTP", "ssl", "erts", "ssh", "public_key") else "elixir"
    found = freshness.advisories_for(Pin(kind, kind, version, ".tool-versions"), [advisory(ghsa, *ROWS[ghsa])])
    assert [(a.id, a.fixed) for a in found] == ([] if expected == "not affected" else [(ghsa, expected)])


@pytest.mark.parametrize(
    ("kind", "version", "patched", "expected"),
    [
        # the line of Elixir is the minor version: fixed on the pin's own line
        ("elixir-next", "1.21.0-rc.1", "1.21.0-rc.1, 1.22.0", []),
        # the line of a tool is the major version, and every package name counts
        ("container", "v0.12.0", "0.12.0, 0.13.0", ["0.13.0"]),
        ("psscriptanalyzer", "1.25.0", "1.25.0, 1.26.0", ["1.26.0"]),
        ("kotlin", "2.5.0", "2.4.30, 2.5.10", ["2.5.10"]),
        ("cargo-deny", "0.22.3", "0.22.4, 0.23.0", ["0.22.4"]),
        # the line of Rust is the minor version, and every package name counts (`std`, `rustc`)
        ("rust", "1.100.1", "1.100.1, 1.101.0", []),
        ("rust", "1.100.1", "1.101.0", ["1.101.0"]),
        # a patch release is on the same line: fixed below the pin, a newer minor changes nothing
        ("rust", "1.100.1", "1.100.0, 1.101.0", []),
    ],
)
def test_the_release_line_per_kind(kind, version, patched, expected):
    name = "elixir" if kind == "elixir-next" else "any name"
    rows = [advisory("GHSA-x", (name, ">= 0.1", patched))]
    assert [a.fixed for a in freshness.advisories_for(Pin(kind, kind, version, CI), rows)] == expected


def test_an_advisory_without_a_counting_row_is_a_note_that_says_so():
    found = freshness.advisories_for(OTP, [advisory("GHSA-ssl", ("ssl", ">= 1", "2")), advisory("GHSA-none")])
    notes = judge(OTP, [released("29.1.3", 40)], found).notes
    assert [n.split()[0] for n in notes] == ["GHSA-ssl", "GHSA-none"] and all(
        "OTP" in n and "read it" in n for n in notes
    )


@pytest.mark.parametrize(
    ("holds", "patched"),
    [
        ("from 17.0", "29.2"),
        ("", "29.2"),
        (None, "29.2"),
        (">= 17.0 or < 3", "29.2"),
        (">= 17.0,", "29.2"),
        ("~> 29.0", "29.2"),
        (">= 1abc", "29.2"),
        # also when the bound before it does not hold
        (">= 30.0, < main", "30.1"),
        (">= 17.0", "29.2 or later"),
        (">= 17.0", f"{R28}.10,"),
        (">= 17.0", "< 29.2"),
        (">= 17.0", "main"),
    ],
)
def test_unknown_range_is_a_failed_lookup(holds, patched):
    answers = {**ANSWERS, advisories_url("erlang/otp"): [advisory("GHSA-odd", ("OTP", holds, patched))]}
    with pytest.raises(LookupFailed, match="GHSA-odd"):
        freshness.lookup(OTP, recorded(answers))


@pytest.mark.parametrize(
    ("events", "version", "expected"),
    [
        ([{"introduced": "0"}, {"last_affected": "1.8.17"}], "1.8.17", None),
        (
            [{"introduced": "0"}, {"last_affected": "1.8.17"}, {"introduced": "1.9"}, {"fixed": "1.9.2"}],
            "1.8.17",
            "1.9.2",
        ),
        # the order of the events does not count
        (
            [{"introduced": "1.8.0"}, {"introduced": "0"}, {"fixed": "1.7.26"}, {"fixed": "1.8.18"}],
            "1.8.17",
            "1.8.18",
        ),
        # a range holds the version that introduced the problem
        ([{"introduced": "1.8.17"}, {"fixed": "1.8.18"}], "1.8.17", "1.8.18"),
        # fixed and introduced again in one version
        (
            [{"introduced": "0"}, {"fixed": "1.8.0"}, {"introduced": "1.8.0"}, {"fixed": "1.8.18"}],
            "1.8.17",
            "1.8.18",
        ),
        # a range that ended below the pin names no fix, also when it holds one version only or has no start
        (
            [{"introduced": "0"}, {"last_affected": "1.8.16"}, {"introduced": "1.9"}, {"fixed": "1.9.2"}],
            "1.8.17",
            None,
        ),
        (
            [{"introduced": "1.8.16"}, {"last_affected": "1.8.16"}, {"introduced": "1.9"}, {"fixed": "1.9.2"}],
            "1.8.17",
            None,
        ),
        ([{"last_affected": "1.8.17"}, {"introduced": "1.9"}, {"fixed": "1.9.2"}], "1.8.17", None),
        # `-0` is below every pre-release
        ([{"introduced": "1.9.0-0"}, {"fixed": "1.9.2"}], "1.9.0-rc.1", "1.9.2"),
        (
            [{"introduced": "0"}, {"last_affected": "1.9.0-0"}, {"introduced": "2.0"}, {"fixed": "2.0.1"}],
            "1.9.0-dev",
            None,
        ),
        # the source says that the version is affected: a range that does not hold it is a note, never "not affected"
        ([{"introduced": "0"}, {"fixed": "1.8.17"}], "1.8.17", None),
        ([{"introduced": "1.9"}, {"fixed": "1.9.2"}], "1.8.17", None),
    ],
)
def test_structured_ranges(events, version, expected):
    pin = Pin("phoenix", "hex-lock", version, LOCK)
    answers = {osv_key("Hex", "phoenix", version): {"vulns": [osv("EEF-1", "Hex", "phoenix", events)]}}
    assert [(a.id, a.fixed) for a in freshness.lookup(pin, recorded(answers))[1]] == [("EEF-1", expected)]


@pytest.mark.parametrize(
    "answer",
    [
        "no json",
        "[" * 200_000,
        [],
        {"message": "try later"},
        {"vulns": None},
        {"vulns": [{"affected": []}]},
        {"vulns": ["EEF-1"]},
        {"vulns": [osv("EEF-1", "Hex", "phoenix", [{"introduced": "0"}, {"fixed": "main"}])]},
        {"vulns": [osv("EEF-1", "Hex", "phoenix", [{"introduced": "0"}, {"limit": "2.0"}])]},
    ],
)
def test_an_unknown_answer_is_a_failed_lookup(answer):
    with pytest.raises(LookupFailed, match="OSV"):
        freshness.lookup(PHOENIX, recorded({osv_key("Hex", "phoenix", "1.8.17"): answer}))


@pytest.mark.parametrize(
    ("pin", "url", "answer"),
    [
        (OTP, releases_url("erlang/otp"), {"message": "moved"}),
        (OTP, releases_url("erlang/otp"), [{"tag_name": "OTP-29.2"}]),
        (OTP, releases_url("erlang/otp"), LookupFailed("HTTP 500")),
        (OTP, advisories_url("erlang/otp"), LookupFailed("HTTP 500")),
        (UBUNTU, README, README_TEXT.replace("`ubuntu-latest` or", "")),
        (UBUNTU, README, README_TEXT.replace("`ubuntu-26.04`", "`ubuntu-next`")),
        (UBUNTU, README, README_TEXT.replace("| `ubuntu-24.04`", "| `ubuntu-latest`, `ubuntu-24.04`")),
        (VULN, f"{PROXY}/golang.org/x/vuln/@v/v1.11.0.info", {"Version": "v1.11.0"}),
        (VULN, f"{PROXY}/golang.org/x/vuln/@v/v1.11.0.info", {"Time": "2026-12-10T15:22:26"}),
        (
            Pin("Pygments", "python", "2.19.0", "requirements-dev.in"),
            "https://pypi.org/simple/pygments/",
            {"files": [pypi_file("pygments-2.20.0.rpm", "2026-12-02T00:00:00Z")]},
        ),
        (Pin("hadolint", "container", "v2.0", "harnesses/toolchains.txt"), README, ""),
    ],
)
def test_no_error_ends_as_an_empty_answer(pin, url, answer):
    with pytest.raises(LookupFailed):
        freshness.lookup(pin, recorded({**ANSWERS, url: answer}))


@pytest.mark.parametrize("url", [releases_url("erlang/otp"), advisories_url("erlang/otp")])
def test_an_empty_object_is_no_empty_list(url):
    with pytest.raises(LookupFailed, match="not a list"):
        freshness.lookup(OTP, recorded({**ANSWERS, url: {}}))


def test_a_published_release_without_a_date_is_kept():
    answers = {**ANSWERS, releases_url("erlang/otp"): [github_release("OTP-29.2", None)]}
    assert freshness.lookup(OTP, recorded(answers))[0] == [Release("OTP-29.2", None)]


def test_a_requirement_of_go_mod_is_looked_up_as_a_module():
    base = f"{PROXY}/example.com/one/@v"
    answers = {
        f"{base}/list": "v1.0.0\nv1.1.0\n",
        f"{base}/v1.0.0.info": {"Time": "2026-10-10T15:22:26Z"},
        f"{base}/v1.1.0.info": {"Time": "2026-12-10T15:22:26Z"},
        osv_key("Go", "example.com/one", "1.0.0"): {
            "vulns": [osv("GO-1", "Go", "example.com/one", [{"introduced": "0"}, {"fixed": "1.1.0"}])]
        },
    }
    releases, advisories = freshness.lookup(Pin("example.com/one", "go-mod", "v1.0.0", "go.mod"), recorded(answers))
    assert [r.version for r in releases] == ["v1.0.0", "v1.1.0"]
    assert [(a.id, a.fixed) for a in advisories] == [("GO-1", "1.1.0")]


def test_upper_case_letters_of_a_module_are_escaped_for_the_proxy():
    base = f"{PROXY}/example.com/!some!one/tool/@v"
    answers = {
        f"{base}/list": "v1.0.0\n",
        f"{base}/v1.0.0.info": {"Time": "2026-12-10T15:22:26Z"},
        osv_key("Go", "example.com/SomeOne/tool", "1.0.0"): {},
    }
    pin = Pin("example.com/SomeOne/tool", "go-tool", "v1.0.0", "scripts/check")
    assert freshness.lookup(pin, recorded(answers)) == ([Release("v1.0.0", at("2026-12-10T15:22:26Z"))], [])


@pytest.mark.parametrize("name", ["Foo_Bar", "foo.bar", "foo-_.bar"])
def test_a_python_name_is_normalized(name):
    answers = {
        "https://pypi.org/simple/foo-bar/": {"files": [pypi_file("foo_bar-1.0.tar.gz", "2026-12-01T00:00:00Z")]},
        osv_key("PyPI", "foo-bar", "1.0"): {"vulns": [osv("GHSA-f", "PyPI", "foo-bar", [{"introduced": "0"}])]},
    }
    found = freshness.lookup(Pin(name, "python", "1.0", "requirements-dev.in"), recorded(answers))
    assert found == ([Release("1.0", at("2026-12-01T00:00:00Z"))], [Advisory("GHSA-f", None)])


def test_too_many_newer_versions_are_a_failed_lookup():
    def fetch(url, body=None):
        listed = "\n".join(f"v1.10.{n}" for n in range(99))
        return Answer(listed if url.endswith("/list") else '{"Time": "2026-12-10T15:22:26Z"}', None)

    with pytest.raises(LookupFailed, match="raise the pin"):
        freshness.lookup(VULN, fetch)


def test_the_fix_of_another_package_does_not_count():
    vuln = osv("EEF-1", "Hex", "phoenix", [{"introduced": "0"}, {"fixed": "1.8.19"}])
    vuln["affected"] += osv("EEF-1", "Hex", "plug", [{"introduced": "0"}, {"fixed": "1.8.18"}])["affected"]
    answers = {osv_key("Hex", "phoenix", "1.8.17"): {"vulns": [vuln]}}
    assert freshness.lookup(PHOENIX, recorded(answers))[1] == [Advisory("EEF-1", "1.8.19")]


def test_osv_pages_are_followed():
    first = {"package": {"ecosystem": "Hex", "name": "phoenix"}, "version": "1.8.17"}
    hit = osv("EEF-1", "Hex", "phoenix", [{"introduced": "0"}, {"fixed": "1.8.18"}])
    answers = {json.dumps(first): {"next_page_token": "x"}, json.dumps({**first, "page_token": "x"}): {"vulns": [hit]}}
    assert [a.id for a in freshness.lookup(PHOENIX, recorded(answers))[1]] == ["EEF-1"]
    with pytest.raises(LookupFailed, match="pages"):
        freshness.lookup(PHOENIX, lambda url, body=None: Answer('{"next_page_token": "x"}', None))


def test_github_pages_end_at_a_cap_and_stay_on_the_host():
    url = releases_url("erlang/otp")
    page = json.dumps([github_release("OTP-29.2", "2026-12-09T12:10:48Z")])
    with pytest.raises(LookupFailed, match="pages"):
        freshness.lookup(OTP, lambda u, body=None: Answer(page, url))
    for other in ("https://evil.example/x", "http://api.github.com/x", "https://api.github.com@evil.example/x"):
        with pytest.raises(LookupFailed, match="next page"):
            freshness.lookup(OTP, recorded({**ANSWERS, url: Answer(page, other), other: page}))


def test_lookup_all_keeps_the_order_and_a_failure_to_its_pin():
    broken = {**ANSWERS, osv_key("Hex", "phoenix", "1.8.17"): LookupFailed("HTTP 500")}
    first, second, third = freshness.lookup_all([UBUNTU, PHOENIX, CHECKOUT], recorded(broken))
    assert first == ([Release("26.04", None)], []) and third[0][0].version == "v7.0.1"
    assert isinstance(second, LookupFailed) and "HTTP 500" in str(second)


def test_at_most_8_lookups_at_a_time():
    lock, running, most = threading.Lock(), 0, 0

    def fetch(url, body=None):
        nonlocal running, most
        with lock:
            running += 1
            most = max(most, running)
        time.sleep(0.02)
        with lock:
            running -= 1
        return Answer(README_TEXT, None)

    assert len(freshness.lookup_all([UBUNTU] * 24, fetch)) == 24
    assert 1 < most <= 8


# --- fetch: the opener's https handler is replaced, the rest is the real urllib


class Wire(urllib.request.HTTPSHandler):
    """Answers each https request from a list of (status, headers, body) or errors, and keeps the requests."""

    def __init__(self, *answers):
        super().__init__()
        self.answers, self.requests = list(answers), []

    def https_open(self, req):
        self.requests.append(req)
        answer = self.answers.pop(0)
        if isinstance(answer, Exception):
            raise answer
        status, headers, body = answer
        message = email.message.Message()
        for key, value in headers.items():
            message[key] = value
        stream = body if isinstance(body, io.BytesIO) else io.BytesIO(body)
        response = urllib.response.addinfourl(stream, message, req.full_url, status)
        response.msg = "x"
        return response


def sent_token(req):
    return req.get_header("Authorization")


@pytest.fixture
def wire(monkeypatch):
    def start(*answers, token="s3cret"):
        monkeypatch.setattr(freshness, "github_token", lambda: token)
        handler = Wire(*answers)
        monkeypatch.setattr(freshness, "OPENER", freshness.build_opener(handler))
        return handler

    return start


def test_token_goes_only_to_the_github_api(wire):
    handler = wire((302, {"Location": "https://elsewhere.example/x"}, b""), (200, {}, b"moved"))
    assert freshness.fetch(f"{GITHUB}/a").text == "moved"
    assert [(r.host, sent_token(r)) for r in handler.requests] == [
        ("api.github.com", "Bearer s3cret"),
        ("elsewhere.example", None),
    ]
    for url in (
        "https://pypi.org/x",
        "https://raw.githubusercontent.com/x",
        "https://api.github.com@evil.example/x",
        "https://api.github.com:444/x",
        "https://api.github.com.evil.example/x",
    ):
        handler = wire((200, {}, b"ok"))
        freshness.fetch(url)
        assert sent_token(handler.requests[0]) is None, url


def test_the_token_is_never_in_an_error(wire):
    for answer in ((403, {}, b"s3cret"), urllib.error.URLError("s3cret"), ValueError("Invalid header value s3cret")):
        wire(answer, answer)
        with pytest.raises(LookupFailed) as err:
            freshness.fetch(f"{GITHUB}/a")
        assert "s3cret" not in str(err.value) and err.value.__cause__ is None and "a" in str(err.value)


def token_with(monkeypatch, tmp_path, environ, gh):
    """github_token() with this environment and a `gh` that runs these shell commands (None: no `gh`)."""
    for name in ("GH_TOKEN", "GITHUB_TOKEN"):
        monkeypatch.delenv(name, raising=False)
    for name, value in environ.items():
        monkeypatch.setenv(name, value)
    if gh:
        (tmp_path / "gh").write_text(f"#!/bin/sh\n{gh}\n", encoding="utf-8")
        (tmp_path / "gh").chmod(0o755)
    monkeypatch.setenv("PATH", str(tmp_path))
    freshness.github_token.cache_clear()
    try:
        return freshness.github_token()
    finally:
        freshness.github_token.cache_clear()


@pytest.mark.parametrize(
    ("environ", "gh", "expected"),
    [
        ({"GH_TOKEN": "one", "GITHUB_TOKEN": "two"}, "echo three", "one"),
        ({"GITHUB_TOKEN": "two"}, "echo three", "two"),
        ({}, "echo three", "three"),
        ({}, "echo no-login; exit 1", None),
        ({}, None, None),
        ({"GH_TOKEN": "a\nHost: b"}, "echo three", None),
    ],
)
def test_where_the_token_comes_from(monkeypatch, tmp_path, environ, gh, expected):
    assert token_with(monkeypatch, tmp_path, environ, gh) == expected


def test_a_gh_that_hangs_gives_no_token(monkeypatch, tmp_path):
    monkeypatch.setattr(freshness, "TIMEOUT", 0.1)
    # the output of `sleep` goes elsewhere: it would hold the pipe open after the script is stopped
    assert token_with(monkeypatch, tmp_path, {}, "/bin/sleep 2 >/dev/null 2>&1; echo late") is None


def test_only_https(wire):
    handler = wire((302, {"Location": "http://pypi.org/x"}, b""), (302, {"Location": "http://pypi.org/x"}, b""))
    for url in ("https://pypi.org/x", "http://pypi.org/x", "file:///etc/hostname"):
        with pytest.raises(LookupFailed, match="https"):
            freshness.fetch(url)
    assert {r.full_url for r in handler.requests} == {"https://pypi.org/x"}


MIB = 1024**2
PYPI = "https://pypi.org/simple/ruff/"


class Counted(io.BytesIO):
    """A body that counts the bytes read from it."""

    count = 0

    def read1(self, size=-1):
        chunk = super().read1(size)
        self.count += len(chunk)
        return chunk


@pytest.mark.parametrize("size", [5 * MIB + 1, 16 * MIB])
def test_pypi_answer_over_5_mib_is_read(wire, size):
    wire((200, {}, b"x" * size))
    assert len(freshness.fetch(PYPI).text) == size


def test_pypi_answer_over_16_mib_fails(wire):
    wire((200, {}, b"x" * (16 * MIB + 1)))
    with pytest.raises(LookupFailed, match="over 16 MiB"):
        freshness.fetch(PYPI)


@pytest.mark.parametrize(
    "url",
    [
        f"{GITHUB}/a",
        f"{PROXY}/x/@v/list",
        OSV,
        "https://pypi.org.evil.example/x",
        "https://files.pythonhosted.org/x",
    ],
)
def test_other_source_keeps_its_cap(wire, url):
    wire((200, {}, b"x" * (5 * MIB)))
    assert len(freshness.fetch(url).text) == 5 * MIB
    wire((200, {}, b"x" * (5 * MIB + 1)))
    with pytest.raises(LookupFailed, match="over 5 MiB"):
        freshness.fetch(url)


@pytest.mark.parametrize(("url", "cap"), [(PYPI, 16 * MIB), (f"{PROXY}/x/@v/list", 5 * MIB)])
def test_the_reader_stops_at_the_cap(wire, url, cap):
    body = Counted(b"x" * (cap + 4 * MIB))
    wire((200, {}, body))
    with pytest.raises(LookupFailed, match="MiB"):
        freshness.fetch(url)
    assert cap < body.count <= cap + 65536


def test_a_cut_answer_is_a_failed_lookup(wire):
    # a list cut in the middle would look like one without the newest versions
    cut = (200, {"Content-Length": "9"}, b"v1.0\n")
    wire(cut, cut)
    with pytest.raises(LookupFailed, match="IncompleteRead"):
        freshness.fetch(f"{PROXY}/x/@v/list")


def test_a_slow_answer_is_a_failed_lookup(wire, monkeypatch):
    wire((200, {}, b"x"), (200, {}, b"x"))
    monkeypatch.setattr(freshness, "TIMEOUT", -1)
    with pytest.raises(LookupFailed, match="TimeoutError"):
        freshness.fetch("https://pypi.org/x")


def test_two_tries_and_no_more(wire):
    handler = wire(
        (503, {}, b""),
        (200, {"Link": '<https://api.github.com/p2>; rel="next", <https://api.github.com/p9>; rel="last"'}, b"ok"),
    )
    assert freshness.fetch(f"{GITHUB}/a") == Answer("ok", "https://api.github.com/p2") and len(handler.requests) == 2
    handler = wire(TimeoutError(), TimeoutError(), (200, {}, b"late"))
    with pytest.raises(LookupFailed, match="TimeoutError"):
        freshness.fetch("https://pypi.org/x")
    assert len(handler.requests) == 2
    # an answer of the server about the request itself does not change on a second try
    handler = wire((404, {}, b""), (200, {}, b"ok"))
    with pytest.raises(LookupFailed, match="HTTP 404"):
        freshness.fetch("https://pypi.org/x")
    assert len(handler.requests) == 1


def test_a_body_is_posted_as_json(wire):
    handler = wire((200, {}, b"{}"))
    freshness.fetch(OSV, {"version": "1"})
    request = handler.requests[0]
    assert request.get_method() == "POST" and json.loads(request.data) == {"version": "1"}
    assert request.get_header("Content-type") == "application/json"


@pytest.mark.parametrize(
    ("url", "accept"),
    [("https://pypi.org/simple/x/", "application/vnd.pypi.simple.v1+json"), (f"{GITHUB}/a", "*/*")],
)
def test_accept_header_and_socket_timeout(wire, url, accept):
    handler = wire((200, {}, b"{}"))
    freshness.fetch(url)
    request = handler.requests[0]
    assert request.get_header("Accept") == accept and request.timeout == freshness.TIMEOUT


# --- the command


def load_command():
    loader = importlib.machinery.SourceFileLoader("check_freshness", str(ROOT / "scripts/check-freshness"))
    module = importlib.util.module_from_spec(importlib.util.spec_from_loader(loader.name, loader))
    loader.exec_module(module)
    return module


COMMAND = load_command()
README_DOWN = {**ANSWERS, README: LookupFailed("HTTP 500")}
NOT_FIXED = {**ANSWERS, advisories_url("erlang/otp"): [advisory("GHSA-n", ("OTP", ">= 17.0", ""))]}


@pytest.fixture
def small(tmp_path, monkeypatch):
    """A repo with two kinds of pins: OTP 29.2 (fresh by ANSWERS) and the runner images ubuntu 24.04 (behind, exempt)
    and ubuntu 26.04."""
    monkeypatch.setattr(freshness, "KINDS", {k: freshness.KINDS[k] for k in ("erlang", "runner")})
    exempt = "ubuntu 24.04 until 2027-02-28 question 2: no local proof\n"
    files = {
        ".tool-versions": "erlang 29.2\n",
        CI: "    runs-on: ubuntu-24.04\n",
        RELEASE: "    runs-on: ubuntu-26.04\n",
        freshness.EXEMPTIONS: exempt,
    }
    for rel, text in files.items():
        (tmp_path / rel).parent.mkdir(parents=True, exist_ok=True)
        (tmp_path / rel).write_text(text, encoding="utf-8")
    return tmp_path


def command(capsys, root, *args, answers=ANSWERS):
    """(exit code, stdout lines, stderr) of the command on ROOT."""
    code = COMMAND.main([*args, str(root)], recorded(answers), TODAY)
    out, err = capsys.readouterr()
    return code, out.splitlines(), err


def starting(lines, prefix):
    return [line for line in lines if line.startswith(f"{prefix} ")]


CONFIRMED = ("--release", "--confirm-exemption", "ubuntu")


def test_the_report_names_what_is_not_fresh_and_the_kinds_without_a_source(capsys, small):
    code, lines, _ = command(capsys, small)
    assert code == 0
    assert len(lines) == 3, lines  # nothing about the two fresh pins
    assert lines[0].startswith("EXEMPT ubuntu 24.04 (runner, .github/workflows/ci.yml): ") and "question 2" in lines[0]
    assert lines[1] == "NOTE no advisory source for the kinds: runner"
    assert lines[2] == "freshness: 3 pins, 0 red, 1 exempt, 0 skipped"


def test_a_red_pin_is_exit_1(capsys, small):
    edit(small, ".tool-versions", "29.2", "29.1.3")
    code, lines, _ = command(capsys, small)
    assert code == 1
    assert len(starting(lines, "RED")) == 1 and "GHSA-a" in starting(lines, "RED")[0]
    edit(small, freshness.EXEMPTIONS, "^ubuntu.*\n", "")
    code, lines, _ = command(capsys, small)
    assert code == 1 and [line.split()[1] for line in starting(lines, "RED")] == ["erlang", "ubuntu"]


def test_a_newer_version_is_a_note(capsys, small):
    young = {**ANSWERS, releases_url("erlang/otp"): [github_release("OTP-29.3", "2026-12-15T12:00:00Z")]}
    code, lines, _ = command(capsys, small, answers=young)
    assert code == 0 and "29.3" in starting(lines, "NOTE")[0]


def test_failed_lookup_is_skip_in_the_gate_and_red_at_the_release(capsys, small):
    code, lines, _ = command(capsys, small, answers=README_DOWN)
    assert code == 0
    assert len(starting(lines, "SKIP")) == 2 and all("HTTP 500" in line for line in starting(lines, "SKIP"))
    assert lines[-1] == "freshness: 3 pins, 0 red, 0 exempt, 2 skipped"
    code, lines, _ = command(capsys, small, *CONFIRMED, answers=README_DOWN)
    assert code == 1 and not starting(lines, "SKIP")
    assert len(starting(lines, "RED")) == 2 and all("HTTP 500" in line for line in starting(lines, "RED"))


OTP_VULNERABLE = "29.1.3"
OTP_RELEASES_DOWN = {**ANSWERS, releases_url("erlang/otp"): LookupFailed("HTTP 502")}
OTP_ADVISORIES_DOWN = {**ANSWERS, advisories_url("erlang/otp"): LookupFailed("HTTP 503")}
MODES = [(), CONFIRMED]


def of(lines, prefix, pin):
    return [line for line in starting(lines, prefix) if line.startswith(f"{prefix} {pin} ")]


@pytest.mark.parametrize("args", MODES, ids=["gate", "release"])
def test_a_security_problem_is_red_when_the_releases_failed(capsys, small, args):
    edit(small, ".tool-versions", "29.2", OTP_VULNERABLE)
    code, lines, _ = command(capsys, small, *args, answers=OTP_RELEASES_DOWN)
    red = of(lines, "RED", "erlang 29.1.3")
    assert code == 1 and "known security problem" in red[0]
    failed = of(lines, "RED" if args else "SKIP", "erlang 29.1.3")
    assert any("HTTP 502" in line for line in failed)


@pytest.mark.parametrize("args", MODES, ids=["gate", "release"])
def test_an_outdated_pin_is_red_when_the_advisories_failed(capsys, small, args):
    edit(small, ".tool-versions", "29.2", "29.0")
    code, lines, _ = command(capsys, small, *args, answers=OTP_ADVISORIES_DOWN)
    red = of(lines, "RED", "erlang 29.0")
    assert code == 1 and "out for too long" in red[0]
    failed = of(lines, "RED" if args else "SKIP", "erlang 29.0")
    assert any("HTTP 503" in line for line in failed)


@pytest.mark.parametrize(
    ("down", "says"),
    [(OTP_RELEASES_DOWN, "HTTP 502"), (OTP_ADVISORIES_DOWN, "HTTP 503")],
    ids=["releases", "advisories"],
)
def test_one_failed_source_without_a_red_is_skip_in_the_gate_and_red_at_the_release(capsys, small, down, says):
    code, lines, _ = command(capsys, small, answers=down)
    skip = of(lines, "SKIP", "erlang 29.2")
    assert code == 0 and len(skip) == 1 and says in skip[0]
    code, lines, _ = command(capsys, small, *CONFIRMED, answers=down)
    red = of(lines, "RED", "erlang 29.2")
    assert code == 1 and len(red) == 1 and says in red[0]


def test_an_advisory_without_a_fix_stays_a_note_when_the_releases_failed(capsys, small):
    answers = {**NOT_FIXED, releases_url("erlang/otp"): LookupFailed("HTTP 502")}
    code, lines, _ = command(capsys, small, answers=answers)
    assert code == 0 and of(lines, "SKIP", "erlang 29.2")
    assert any("GHSA-n" in line for line in of(lines, "NOTE", "erlang 29.2"))


def test_a_release_list_without_a_version_is_a_failed_lookup(capsys, small):
    answers = {**ANSWERS, releases_url("erlang/otp"): [github_release("main-latest", "2026-12-01T00:00:00Z")]}
    code, lines, _ = command(capsys, small, answers=answers)
    assert code == 0 and "erlang 29.2" in starting(lines, "SKIP")[0]
    code, lines, _ = command(capsys, small, *CONFIRMED, answers=answers)
    assert code == 1 and "erlang 29.2" in starting(lines, "RED")[0]


def test_release_needs_each_exemption_confirmed(capsys, small):
    code, lines, _ = command(capsys, small, "--release")
    assert code == 1
    assert len(starting(lines, "RED")) == 1 and "--confirm-exemption ubuntu" in starting(lines, "RED")[0]
    # the line says what a confirmation lets through, and the pin is not counted as exempt too
    assert "26.04" in starting(lines, "RED")[0] and "question 2" in starting(lines, "RED")[0]
    assert not starting(lines, "EXEMPT") and lines[-1] == "freshness: 3 pins, 1 red, 0 exempt, 0 skipped"
    code, lines, _ = command(capsys, small, *CONFIRMED)
    assert code == 0 and starting(lines, "EXEMPT") and not starting(lines, "RED")
    # one confirmation does not cover another name
    edit(small, freshness.EXEMPTIONS, r"\Z", "erlang 29.2 until 2027-02-28 question 3: later\n")
    code, lines, _ = command(capsys, small, *CONFIRMED)
    assert code == 1 and "--confirm-exemption erlang" in starting(lines, "RED")[0]


def test_an_unconfirmed_security_exemption_names_the_advisory(capsys, small):
    edit(small, ".tool-versions", "29.2", "29.1.3")
    edit(small, freshness.EXEMPTIONS, r"\Z", "erlang 29.1.3 until 2027-02-28 question 3: later, GHSA-a\n")
    code, lines, _ = command(capsys, small, *CONFIRMED)
    red = starting(lines, "RED")
    assert code == 1 and len(red) == 1 and red[0].startswith("RED erlang 29.1.3 ")
    for part in ("SECURITY", "GHSA-a", "question 3", "--confirm-exemption erlang"):
        assert part in red[0]


def test_an_exemption_that_is_not_needed_is_a_note_and_still_needs_its_confirmation(capsys, small):
    edit(small, freshness.EXEMPTIONS, "24.04", "26.04")
    edit(small, CI, "24.04", "26.04")
    code, lines, _ = command(capsys, small)
    assert code == 0 and not starting(lines, "EXEMPT") and "remove its line" in starting(lines, "NOTE")[0]
    assert command(capsys, small, "--release")[0] == 1
    assert command(capsys, small, *CONFIRMED)[0] == 0


def test_an_exemption_of_a_pin_within_the_14_days_is_not_needed(capsys, small):
    edit(small, freshness.EXEMPTIONS, r"\Z", "erlang 29.2 until 2027-02-28 question 3: later\n")
    young = {**ANSWERS, releases_url("erlang/otp"): [github_release("OTP-29.3", "2026-12-15T12:00:00Z")]}
    code, lines, _ = command(capsys, small, answers=young)
    notes = [line for line in starting(lines, "NOTE") if line.startswith("NOTE erlang 29.2 ")]
    assert code == 0 and len(notes) == 2
    assert "29.3" in notes[0] and "the exemption is not needed" in notes[1]


def test_an_advisory_without_a_fix_is_a_note_with_exit_0(capsys, small):
    for args in ((), CONFIRMED):
        code, lines, _ = command(capsys, small, *args, answers=NOT_FIXED)
        assert code == 0 and not starting(lines, "RED")
        assert starting(lines, "NOTE")[0].startswith("NOTE erlang 29.2 ") and "GHSA-n" in starting(lines, "NOTE")[0]


@pytest.mark.parametrize(
    ("args", "says"),
    [
        (("--confirm-exemption", "ubuntu"), "--release"),
        (("--confirm-exemption",), "--confirm-exemption"),
        (("--relaese",), "--relaese"),
        (("--rel",), "--rel"),
    ],
)
def test_usage_is_exit_2(args, says):
    # as a process: argparse ends it, before any pin or lookup
    run = subprocess.run(
        [sys.executable, str(ROOT / "scripts/check-freshness"), *args], capture_output=True, text=True, timeout=30
    )
    assert run.returncode == 2 and says in run.stderr and not run.stdout


def test_a_confirmation_without_an_exemption_is_exit_2_before_any_lookup(capsys, small):
    for args in (("--release", "--confirm-exemption", "macos"), (*CONFIRMED, "--confirm-exemption", "macos")):
        code, lines, err = command(capsys, small, *args, answers={})
        assert code == 2 and lines == [] and err.rstrip().endswith("without an exemption: macos")


@pytest.mark.parametrize(
    ("rel", "text"),
    [(".tool-versions", "node 24.1.0\n"), (freshness.EXEMPTIONS, "ubuntu 24.04 until 2026-12-21 question 2: late\n")],
)
def test_an_unreadable_pin_or_exemption_file_is_exit_2(capsys, small, rel, text):
    (small / rel).write_text(text, encoding="utf-8")
    code, lines, err = command(capsys, small)
    assert code == 2 and lines == [] and f"{rel}:1:" in err

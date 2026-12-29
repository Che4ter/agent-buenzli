"""How old the pinned tools are: read the pins, look up releases and advisories, judge, read the exemptions.

A pin with a known security problem that a newer version fixes is red at once; any other pin is red when a newer
stable version has been out for more than MAX_AGE_DAYS. A version younger than MIN_AGE_DAYS is not proposed (the time
in which a malicious release is usually found), except as the fix of an advisory. KINDS names the kinds of pins, the
files that hold them and where their releases and advisories are read:

- erlang: GitHub releases of erlang/otp; GitHub security advisories of erlang/otp
- elixir: GitHub releases of elixir-lang/elixir; GitHub security advisories of elixir-lang/elixir
- go: go.dev/dl with dates from the Go proxy; OSV (Go: stdlib and toolchain)
- elixir-next: GitHub releases of elixir-lang/elixir; GitHub security advisories of elixir-lang/elixir
- action: GitHub releases of the action; GitHub advisory database (actions)
- runner: README of actions/runner-images; none
- container: GitHub releases of the tool; GitHub security advisories of the tool
- psscriptanalyzer: GitHub releases of the tool; GitHub security advisories of the tool
- rust: GitHub releases of rust-lang/rust; GitHub security advisories of rust-lang/rust
- kotlin: GitHub releases of the tool; GitHub security advisories of the tool
- cargo-deny: GitHub releases of the tool; GitHub security advisories of the tool
- python: PyPI index; OSV (PyPI)
- go-tool: Go proxy; OSV (Go)
- go-mod: Go proxy; OSV (Go)
- hex-lock: none; OSV (Hex)
- cargo-lock: none; OSV (crates.io)

The advisories of rust-lang/cargo count cargo's own crate versions (0.97.0), not the pin's, and are not read.

The two sources of a pin are read on their own: when one fails, a red verdict of the other still holds.

A line or a file that cannot be read as a pin raises FreshnessError naming it, and an answer that cannot be read raises
LookupFailed: what is not known never counts as fresh. Only `fetch` uses the network; it is a parameter of the lookups.
The date is a parameter of the judging.
"""

import functools
import http.client
import json
import os
import re
import subprocess
import time
import tomllib
import urllib.error
import urllib.request
from collections.abc import Callable, Iterator
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, replace
from datetime import UTC, date, datetime
from pathlib import Path
from typing import NamedTuple
from urllib.parse import urlsplit

MAX_AGE_DAYS = 14
MIN_AGE_DAYS = 3

CI = ".github/workflows/ci.yml"
RELEASE = ".github/workflows/release.yml"
TOOL_VERSIONS = ".tool-versions"
TOOLCHAINS = "harnesses/toolchains.txt"
EXEMPTIONS = "harnesses/toolchain-exemptions.txt"
BANS_LOCK = "stacks/rust/hooks/lintsetup/testdata/bans/Cargo.lock"  # of the crates that `rust: ban paths` compiles


class FreshnessError(Exception):
    """A pin, an exemption or an advisory cannot be judged; the message names the file and line, or the pin."""


class LookupFailed(Exception):
    """The releases or advisories of a pin could not be read; the message says why. `releases` and `advisories` hold
    what the source that did answer said."""

    def __init__(self, message: str, releases=(), advisories=()):
        super().__init__(message)
        self.releases = list(releases)
        self.advisories = list(advisories)


@dataclass(frozen=True)
class Pin:
    name: str
    kind: str  # a key of KINDS
    version: str  # as the file writes it
    where: str  # the files that hold it, joined with ", "


@dataclass(frozen=True)
class Release:
    version: str  # the version or the release tag
    published: datetime | None  # with a time zone; None: the source names no date


@dataclass(frozen=True)
class Advisory:
    """An advisory that affects the pin."""

    id: str
    fixed: str | None  # the newer version that fixes it; None: there is none
    why: str = ""  # with fixed None: what to say in place of "no newer version fixes it"


@dataclass(frozen=True)
class Exemption:
    name: str
    version: str
    until: date  # the last day it holds
    question: int
    reason: str
    line: int


@dataclass(frozen=True)
class Verdict:
    pin: Pin
    state: str  # fresh | newer | outdated | security | exempt | unknown
    text: str
    notes: tuple[str, ...]
    failed: str = ""  # a red or exempt verdict from one source, when the other could not be read: why


# --- versions

FINAL, POST = 4, 5
STAGES = {"dev": 0, "a": 1, "alpha": 1, "b": 2, "beta": 2, "pre": 3, "rc": 3, "post": POST}
VERSION = re.compile(
    r"(?:v|OTP-|go|jdk-)?(\d{1,9}(?:\.\d{1,9})*)(?:[-.]?(dev|alpha|beta|a|b|pre|rc|post)[-.]?(\d{0,9}))?"
    # `25.0.5.1_2-jdk` is the image tag of the release `jdk-25.0.5.1+2`; `0.11.1+wasi` is a crate's
    r"(?:-otp-\d+)?(?:\+[\w.-]+|_\d+(?:-jdk)?)?",
    re.ASCII,
)


class Version(NamedTuple):
    """Compares by number: the numbers without trailing zeros, then the stage, then the stage's number."""

    numbers: tuple[int, ...]
    stage: int
    serial: int

    @property
    def prerelease(self) -> bool:
        return self.stage < FINAL


def parse_version(text: str) -> Version | None:
    """The version a pin or a release tag names, or None when it names none (`main-latest`, `v1.21-latest`)."""
    m = VERSION.fullmatch(text)
    if not m:
        return None
    numbers = [int(n) for n in m[1].split(".")]
    while len(numbers) > 1 and numbers[-1] == 0:
        numbers.pop()
    return Version(tuple(numbers), STAGES[m[2]] if m[2] else FINAL, int(m[3] or 0))


# --- pins


def _read_lines(root, rel):
    try:
        return (Path(root) / rel).read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeDecodeError) as err:
        raise FreshnessError(f"{rel}: cannot be read as UTF-8 text ({type(err).__name__})") from None


def _rows(lines):
    """(line number, line) of every line that is neither blank nor a `#` comment."""
    for n, line in enumerate(lines, 1):
        if line.strip() and not line.lstrip().startswith("#"):
            yield n, line


def _unknown(rel, n, line):
    return FreshnessError(f"{rel}:{n}: not a pin this script knows: {line.strip()}")


# A reader yields (line number, name, version) for each pin of its kind in one file.
Found = Iterator[tuple[int, str, str]]


def _tool_versions(tool) -> Callable[[str, list[str]], Found]:
    def read(rel, lines):
        for n, line in _rows(lines):
            fields = line.split()
            if len(fields) != 2 or fields[0] not in ("erlang", "elixir", "go"):
                raise _unknown(rel, n, line)
            if fields[0] == tool:
                yield n, tool, fields[1]

    return read


def _yaml_pair(rel, n, line, keys):
    """(key, rest of the line) of `key: ...` or `- key: ...`, None without one of the keys (a regex alternation).

    A key in another YAML form (`- { key: ... }`, `"key": ...`, `key : ...`) is an error: its pin would be missed.
    """
    m = re.match(rf"\s*(?:- )?({keys}):(.*)", line)
    if m:
        return m[1], m[2].strip()
    if re.search(rf"(?<![\w.-])(?:{keys})[\"']?\s*:", line):
        raise _unknown(rel, n, line)
    return None


def _elixir_next(rel, lines) -> Found:
    inside = False
    for n, line in _rows(lines):
        if re.match(r" {0,2}\S", line):
            inside = line.rstrip() == "  elixir-next:"
        elif inside and (pair := _yaml_pair(rel, n, line, "elixir-version")):
            yield n, "elixir-next", pair[1].split("#")[0].strip().strip("\"'")


def _actions(rel, lines) -> Found:
    for n, line in _rows(lines):
        pair = _yaml_pair(rel, n, line, "uses")
        if not pair or pair[1].startswith("./"):
            continue
        action = re.fullmatch(r"([\w.-]+/[\w.-]+)@[0-9a-f]{40} # (v\S+)", pair[1])
        if not action:
            raise _unknown(rel, n, line)
        yield n, action[1], action[2]


def _runners(rel, lines) -> Found:
    for n, line in _rows(lines):
        pair = _yaml_pair(rel, n, line, "runs-on|os")
        if not pair:
            continue
        value = re.sub(r"\s#.*", "", pair[1]).strip()
        if pair[0] == "runs-on" and value == "${{ matrix.os }}":
            continue  # the `os` list of the matrix holds the labels
        labels = value[1:-1].split(",") if value.startswith("[") and value.endswith("]") else [value]
        for label in (x.strip().strip("\"'") for x in labels):
            image = re.fullmatch(r"(ubuntu|macos|windows)-(latest|\d+(?:\.\d+)*)", label)
            if not image:
                raise _unknown(rel, n, line)
            if image[2] != "latest":
                yield n, image[1], image[2]


def _toolchains(kind) -> Callable[[str, list[str]], Found]:
    """The rows of one kind: `container` takes the image rows, any other kind the `<kind> <version>` row."""

    def read(rel, lines):
        for n, line in _rows(lines):
            image = re.fullmatch(r"([\w-]+) [\w./-]+:([\w.-]+) sha256:[0-9a-f]{64}", line.rstrip())
            module = re.fullmatch(r"(psscriptanalyzer|rust) (\S+)", line.rstrip())
            hashed = re.fullmatch(r"(kotlin|cargo-deny) (\S+) sha256:[0-9a-f]{64}", line.rstrip())
            row = image or module or hashed
            if not row:
                raise _unknown(rel, n, line)
            if kind == ("container" if image else row[1]):
                yield n, row[1], row[2]

    return read


def _requirements(rel, lines) -> Found:
    for n, line in _rows(lines):
        m = re.fullmatch(r"([A-Za-z0-9._-]+)==(\S+)", line.strip())
        if not m:
            raise _unknown(rel, n, line)
        yield n, m[1], m[2]


def _go_tools(rel, lines) -> Found:
    for n, line in _rows(lines):
        # the name is the module (the part before /cmd/), which has the release list
        found = re.findall(r"\bgo run ([\w.~/-]+?)/cmd/[\w./-]+@([^\s\"';|&]+)", line)
        starts_tool = re.search(r"\bgo\b.*\b(?:run|install)\b", line)
        # the tool of a continued command is on a line that says no `go`, so it cannot be read
        if starts_tool and line.rstrip().endswith("\\"):
            raise _unknown(rel, n, line)
        if starts_tool or re.search(r"/cmd/\S*@", line):
            # every `@` but the one of `$@` belongs to a tool that was read; a flag or another form is an error
            if len(re.findall(r"(?<!\$)@", line)) != len(found):
                raise _unknown(rel, n, line)
        for module, version in found:
            yield n, module, version


def _go_mod(rel, lines) -> Found:
    """The direct requirements. Of the other lines only `module` and `go` (the language version, no tool) are known:
    a `replace` or a `toolchain` line would change what is built."""
    inside = False
    for n, line in _rows(lines):
        text, _, comment = (part.strip() for part in line.partition("//"))
        if not text or not inside and re.fullmatch(r"(?:module|go) \S+", text):
            continue
        if text == (")" if inside else "require ("):
            inside = not inside
            continue
        m = re.fullmatch(rf"{'' if inside else 'require '}([\w.~/-]+) (\S+)", text)
        if not m:
            raise _unknown(rel, n, line)
        if not re.match(r"indirect(?:;|$)", comment):  # as the go command reads the comment
            yield n, m[1], m[2]


def _mix_lock(rel, lines) -> Found:
    for n, line in _rows(lines):
        if line.strip() in ("%{", "}"):
            continue
        m = re.match(r'\s*"\w+": \{:hex, :(\w+), "([^"]+)", ', line)
        if not m:
            raise _unknown(rel, n, line[:80])
        yield n, m[1], m[2]


CRATES_IO = "registry+https://github.com/rust-lang/crates.io-index"  # as cargo writes it in every lock file


def _cargo_lock(rel, lines) -> Found:
    """The crates of the registry; the package without a source is the fixture's own."""
    text = "\n".join(lines)
    try:
        packages = tomllib.loads(text).get("package", [])
    except tomllib.TOMLDecodeError as err:
        raise FreshnessError(f"{rel}: {err}") from None
    starts = [n for n, line in enumerate(lines, 1) if line.strip() == "[[package]]"]
    for n, package in zip(starts, packages, strict=True):
        source = package.get("source")
        if source is None:
            continue
        if source != CRATES_IO:
            raise _unknown(rel, n, f"{package['name']} from {source}")
        yield n, package["name"], package["version"]


# --- fetch

TIMEOUT = 15  # seconds, for one try
TRIES = 2
MAX_BYTES = 5 * 1024 * 1024  # one answer; a host of MAX_BYTES_BY_HOST has its own cap
MAX_BYTES_BY_HOST = {"pypi.org": 16 * 1024 * 1024}  # (policy) a package index grows with every release
MAX_PAGES = 10
MAX_DATES = 20  # the Go proxy gives one date per request
AT_A_TIME = 8

GITHUB_API = "api.github.com"
# PyPI's index is HTML without this header (https://docs.pypi.org/api/index-api/, read 2026-12-22)
ACCEPT = {"pypi.org": "application/vnd.pypi.simple.v1+json"}


@dataclass(frozen=True)
class Answer:
    text: str
    next_url: str | None  # the next page, from the Link header


Fetch = Callable[..., Answer]  # fetch(url, body=None); raises LookupFailed


@functools.cache
def github_token() -> str | None:
    """GH_TOKEN, GITHUB_TOKEN or the login of `gh`; None without one, and for a value that is no header text."""
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if not token:
        cmd = ["gh", "auth", "token", "--hostname", "github.com"]
        try:
            run = subprocess.run(cmd, capture_output=True, text=True, timeout=TIMEOUT, check=False)
        except (OSError, subprocess.TimeoutExpired):
            return None
        token = run.stdout.strip() if run.returncode == 0 else ""
    return token if re.fullmatch(r"[!-~]+", token) else None


class _HttpsRedirects(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if urlsplit(newurl).scheme != "https":
            raise LookupFailed(f"{req.full_url}: a redirect that is not https")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def build_opener(*handlers) -> urllib.request.OpenerDirector:
    return urllib.request.build_opener(_HttpsRedirects, *handlers)


OPENER = build_opener()


def _request(url, body) -> Answer:
    parts = urlsplit(url)
    headers = {"Accept": ACCEPT.get(parts.netloc, "*/*")}
    if body is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, None if body is None else json.dumps(body).encode(), headers)
    if parts.netloc == GITHUB_API and (token := github_token()):
        req.add_unredirected_header("Authorization", f"Bearer {token}")  # a redirect does not carry it along
    cap = MAX_BYTES_BY_HOST.get(parts.netloc, MAX_BYTES)
    deadline = time.monotonic() + TIMEOUT  # the socket's own timeout starts again with every packet
    with OPENER.open(req, timeout=TIMEOUT) as resp:
        data = bytearray()
        while chunk := resp.read1(65536):
            data += chunk
            if len(data) > cap:
                raise LookupFailed(f"{url}: the answer is over {cap // 1024**2} MiB")
            if time.monotonic() > deadline:
                raise TimeoutError
        length = resp.headers.get("Content-Length")
        if length is not None and int(length) != len(data):
            raise http.client.IncompleteRead(bytes(data))
        link = re.search(r'<([^>]+)>;\s*rel="next"', resp.headers.get("Link") or "")
    return Answer(data.decode("utf-8"), link[1] if link else None)


def fetch(url: str, body: object = None) -> Answer:
    """GET, or POST of `body` as JSON, over https with bounds on time and size. Errors never quote headers."""
    if urlsplit(url).scheme != "https":
        raise LookupFailed(f"{url}: not https")
    why = ""
    for _ in range(TRIES):
        try:
            return _request(url, body)
        except urllib.error.HTTPError as err:
            err.close()
            why = f"HTTP {err.code}"
            if err.code in (403, 429) and urlsplit(url).netloc == GITHUB_API:
                why += " (GitHub's rate limit is higher with GH_TOKEN or a `gh` login)"
            if err.code < 500:
                break
        except (OSError, http.client.HTTPException, ValueError) as err:
            cause = getattr(err, "reason", None)
            why = type(cause if isinstance(cause, Exception) else err).__name__
    raise LookupFailed(f"{url}: {why}")


# --- releases


def _time(text) -> datetime:
    when = datetime.fromisoformat(text)
    if when.tzinfo is None:
        raise LookupFailed(f"{text!r} has no time zone")
    return when


def _github_pages(fetch: Fetch, path, pages=MAX_PAGES) -> list:
    """All pages, and an error when there are more than MAX_PAGES; with `pages=1` the first one only."""
    url, out = f"https://{GITHUB_API}/{path}", []
    for _ in range(pages):
        answer = fetch(url)
        page = json.loads(answer.text)
        if not isinstance(page, list):
            raise LookupFailed(f"{url}: not a list")
        out += page
        if answer.next_url is None or pages == 1:
            return out
        url = answer.next_url
        if urlsplit(url)[:2] != ("https", GITHUB_API):
            raise LookupFailed(f"the next page is not on {GITHUB_API}")
    raise LookupFailed(f"more than {MAX_PAGES} pages")


TOOL_REPOS = {
    "actionlint": "rhysd/actionlint",
    "shellcheck": "koalaman/shellcheck",
    "psscriptanalyzer": "PowerShell/PSScriptAnalyzer",
    "jdk": "adoptium/temurin25-binaries",
    "kotlin": "JetBrains/kotlin",
    "cargo-deny": "EmbarkStudios/cargo-deny",
}


# Repositories whose full release list is too big to read (hundreds of files per release): only the newest so many are
# read, one answer below MAX_BYTES. The judging asks for newer versions only, never for the pin itself.
NEWEST_ONLY = {"adoptium/temurin25-binaries": 5, "JetBrains/kotlin": 20}


def _tool_repo(pin):
    if pin.name not in TOOL_REPOS:
        raise LookupFailed(f"no repository known for {pin.name}; add it to TOOL_REPOS")
    return TOOL_REPOS[pin.name]


def _github_releases(repo_of) -> Callable[[Pin, Fetch], list[Release]]:
    def read(pin, fetch):
        repo = repo_of(pin)
        count = NEWEST_ONLY.get(repo)
        found = _github_pages(fetch, f"repos/{repo}/releases?per_page={count or 100}", pages=1 if count else MAX_PAGES)
        return [
            Release(r["tag_name"], _time(r["published_at"]) if r["published_at"] else None)
            for r in found
            if not r["draft"]
        ]

    return read


def _go_proxy_dates(pin, fetch, versions, info_url) -> list[Release]:
    """The pin and the newer versions that count, with their dates; the older ones change no verdict."""
    pinned = parse_version(pin.version)
    wanted = [v for v in versions if (p := parse_version(v)) and (p == pinned or p > pinned and not p.prerelease)]
    if len(wanted) > MAX_DATES:
        raise LookupFailed(f"more than {MAX_DATES} versions since {pin.version}; raise the pin")
    return [Release(v, _time(json.loads(fetch(info_url(v)).text)["Time"])) for v in wanted]


def _go_releases(pin, fetch):
    # without include=all the list holds only the newest version of each line, so an older newer one would be missed
    found = json.loads(fetch("https://go.dev/dl/?mode=json&include=all").text)
    url = "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-{}.linux-amd64.info"
    return _go_proxy_dates(pin, fetch, [r["version"] for r in found], url.format)


def _go_module_releases(pin, fetch):
    # the proxy writes an upper-case letter as `!` and the lower-case one (https://go.dev/ref/mod#goproxy-protocol)
    module = re.sub("[A-Z]", lambda m: f"!{m[0].lower()}", pin.name)
    base = f"https://proxy.golang.org/{module}/@v"
    return _go_proxy_dates(pin, fetch, fetch(f"{base}/list").text.split(), lambda v: f"{base}/{v}.info")


def _pypi_name(name):
    return re.sub(r"[-_.]+", "-", name).lower()


def _pypi_releases(pin, fetch):
    """The date of a version is the one of its first file; a version whose files are all yanked is left out."""
    dates: dict[str, datetime] = {}
    for f in json.loads(fetch(f"https://pypi.org/simple/{_pypi_name(pin.name)}/").text)["files"]:
        m = re.fullmatch(r"[^-]+-([^-]+)(?:-.+)?\.(?:whl|egg)|.+-([^-]+)\.(?:tar\.gz|zip)", f["filename"])
        if not m:
            raise LookupFailed(f"a file name in an unknown form: {f['filename']!r}")
        if not f.get("yanked"):
            version, uploaded = m[1] or m[2], _time(f["upload-time"])
            dates[version] = min(uploaded, dates.get(version, uploaded))
    return [Release(v, when) for v, when in dates.items()]


def _latest_runner(pin, fetch):
    """The version whose row of the README's image table holds the label `<os>-latest`; the source names no date."""
    text = fetch("https://raw.githubusercontent.com/actions/runner-images/main/README.md").text
    rows = [line for line in text.splitlines() if line.startswith("|") and f"`{pin.name}-latest`" in line]
    found = {v for line in rows for v in re.findall(rf"`{pin.name}-(\d+(?:\.\d+)*)`", line)}
    if len(found) != 1:
        raise LookupFailed(f"the README names {len(found)} versions for {pin.name}-latest")
    return [Release(found.pop(), None)]


# --- advisories


def _bound(text) -> Version:
    """A version in a range; `1.27.0-0` is the lowest pre-release of 1.27.0, as in the Go vulnerability database."""
    lowest = text.endswith("-0")
    version = parse_version(text.removesuffix("-0"))
    if version is None:
        raise LookupFailed(f"{text[:80]!r} is not a version")
    return version._replace(stage=-1) if lowest else version


def _smallest_above(pinned, fixes) -> str | None:
    return min((f for f in fixes if _bound(f) > pinned), key=_bound, default=None)


COMPARE: dict[str, Callable[[Version, Version], bool]] = {
    ">=": lambda pin, bound: pin >= bound,
    "<=": lambda pin, bound: pin <= bound,
    ">": lambda pin, bound: pin > bound,
    "<": lambda pin, bound: pin < bound,
    "=": lambda pin, bound: pin == bound,
}


def _holds(text, pinned) -> bool:
    """Whether a hand-written range (`>= 17.0`, `>= 1.19.0 and < 1.19.7`) holds the pin."""
    parts = [re.fullmatch(r"(>=|<=|>|<|=)\s*(\S+)", part.strip()) for part in re.split(r",|\band\b", text or "")]
    if not all(parts):
        raise LookupFailed(f"a range in an unknown form: {str(text)[:80]!r}")
    # a list, not a generator: a bound that is no version fails also after one that does not hold
    return all([COMPARE[p[1]](pinned, _bound(p[2])) for p in parts])


def _patched(text) -> list[str]:
    """The versions of a hand-written list (`29.2, 28.4.3`, `>= 1.20.1`); empty when it names none."""
    if not (text or "").strip():
        return []
    versions = [re.sub(r"^>=\s*", "", part.strip()) for part in text.split(",")]
    for version in versions:
        _bound(version)
    return versions


# The packages whose rows are numbered like the pin (None: every package), and how many numbers name a release line.
COUNTING: dict[str, tuple[tuple[str, ...] | None, int]] = {
    "erlang": (("OTP",), 1),
    "elixir": (("elixir", "mix"), 2),
    "elixir-next": (("elixir", "mix"), 2),
    "container": (None, 1),
    "psscriptanalyzer": (None, 1),
    "kotlin": (None, 1),
    "cargo-deny": (None, 2),  # below 1.0 the minor version names the line
    "rust": (None, 2),  # the rows name `std` and `rustc`, both numbered like the toolchain
}


def _hand_written(rows, pinned, depth) -> tuple[bool, str | None]:
    """(affected, fixed) of the counting rows of one advisory.

    The patched versions of all rows that hold the pin are read together, because one advisory splits a release line
    over several rows. A range is often open (`>= 17.0`) also when the newest line came after the fix, so the patched
    versions decide: first those of the pin's own release line, then the newer ones.
    """
    held = [r for r in rows if _holds(r["vulnerable_version_range"], pinned)]
    if not held:
        return False, None
    patched = [v for r in held for v in _patched(r["patched_versions"])]
    if not patched:
        return True, None

    def line(version):
        return (version.numbers + (0,) * depth)[:depth]

    own = [v for v in patched if line(_bound(v)) == line(pinned)]
    fixed = _smallest_above(pinned, own or patched)
    # nothing above the pin: fixed on its own line, or its line is newer than every patched one
    return fixed is not None, fixed


def advisories_for(pin: Pin, rows: list) -> list[Advisory]:
    """The ones that affect the pin, of a repository's own security advisories (ranges written by hand)."""
    packages, depth = COUNTING[pin.kind]
    pinned = parse_version(pin.version)
    out = []
    for adv in rows:
        ident = adv["ghsa_id"]
        if adv["withdrawn_at"]:
            continue
        counting = [r for r in adv["vulnerabilities"] if packages is None or r["package"]["name"] in packages]
        if not counting:
            names = " or ".join(f"`{p}`" for p in packages or ("package",))
            out.append(Advisory(ident, None, f"names no {names} row, read it"))
            continue
        try:
            affected, fixed = _hand_written(counting, pinned, depth)
        except LookupFailed as err:
            raise LookupFailed(f"{ident}: {err}") from None
        if affected:
            out.append(Advisory(ident, fixed))
    return out


def _repo_advisories(repo_of) -> Callable[[Pin, Fetch], list[Advisory]]:
    def read(pin, fetch):
        return advisories_for(pin, _github_pages(fetch, f"repos/{repo_of(pin)}/security-advisories?per_page=100"))

    return read


def _action_advisories(pin, fetch):
    """The database has matched the version, so an advisory without a range that holds it stays, without a fix."""
    pinned = parse_version(pin.version)
    affects = f"{pin.name}@{pin.version.removeprefix('v')}"
    out = []
    for adv in _github_pages(fetch, f"advisories?ecosystem=actions&affects={affects}&per_page=100"):
        if adv["withdrawn_at"]:
            continue
        rows = [r for r in adv["vulnerabilities"] if r["package"]["name"].lower() == pin.name.lower()]
        held = [r for r in rows if _holds(r["vulnerable_version_range"], pinned)]
        fixes = [r["first_patched_version"] for r in held if r["first_patched_version"]]
        out.append(Advisory(adv["ghsa_id"], _smallest_above(pinned, fixes)))
    return out


def _osv_fixes(events, pinned) -> list[str]:
    """The fixed versions of one OSV range when it holds the pin, else none."""
    order = {"fixed": 0, "introduced": 1, "last_affected": 2}  # at the same version
    marks = sorted((_bound(v), order[k], k, v) for event in events for k, v in event.items())
    inside = False
    for version, _, what, _ in marks:
        if version <= pinned:
            inside = what == "introduced" or (what == "last_affected" and inside and version == pinned)
    return [v for _, _, what, v in marks if what == "fixed"] if inside else []


def _osv_advisories(ecosystem, names_of=lambda pin: (pin.name,)) -> Callable[[Pin, Fetch], list[Advisory]]:
    """OSV has matched the version, so an advisory without a range that holds it stays, without a fix."""

    def vulns(query, fetch):
        for _ in range(MAX_PAGES):
            page = json.loads(fetch("https://api.osv.dev/v1/query", query).text)
            if not isinstance(page, dict) or page.keys() - {"vulns", "next_page_token"}:
                raise LookupFailed("an answer in an unknown form")
            yield from page.get("vulns", [])
            if not page.get("next_page_token"):
                return
            query = {**query, "page_token": page["next_page_token"]}
        raise LookupFailed(f"more than {MAX_PAGES} pages")

    def read(pin, fetch):
        pinned = parse_version(pin.version)
        out = []
        for name in names_of(pin):
            package = {"ecosystem": ecosystem, "name": name}
            for vuln in vulns({"package": package, "version": pin.version.removeprefix("v")}, fetch):
                if vuln.get("withdrawn"):
                    continue
                rows = [a for a in vuln["affected"] if (a.get("package") or {}).get("name") == name]
                ranges = [r for a in rows for r in a.get("ranges", []) if r["type"] in ("SEMVER", "ECOSYSTEM")]
                fixes = [f for r in ranges for f in _osv_fixes(r["events"], pinned)]
                out.append(Advisory(vuln["id"], _smallest_above(pinned, fixes)))
        return out

    return read


# --- kinds


@dataclass(frozen=True)
class Source:
    name: str  # as the module doc writes it
    read: Callable[[Pin, Fetch], list]


@dataclass(frozen=True)
class Kind:
    files: tuple[str, ...]
    read: Callable[[str, list[str]], Found]
    releases: Source | None  # None: no age limit, judged by advisories only
    advisories: Source | None  # None: there is no source, and the report says so
    prereleases: bool = False  # a newer pre-release counts as newer


def _github(repo, repo_of) -> tuple[Source, Source]:
    return (
        Source(f"GitHub releases of {repo}", _github_releases(repo_of)),
        Source(f"GitHub security advisories of {repo}", _repo_advisories(repo_of)),
    )


OTP_SOURCES = _github("erlang/otp", lambda pin: "erlang/otp")
ELIXIR_SOURCES = _github("elixir-lang/elixir", lambda pin: "elixir-lang/elixir")
TOOL_SOURCES = _github("the tool", _tool_repo)
RUST_SOURCES = _github("rust-lang/rust", lambda pin: "rust-lang/rust")

KINDS: dict[str, Kind] = {
    "erlang": Kind((TOOL_VERSIONS,), _tool_versions("erlang"), *OTP_SOURCES),
    "elixir": Kind((TOOL_VERSIONS,), _tool_versions("elixir"), *ELIXIR_SOURCES),
    "go": Kind(
        (TOOL_VERSIONS,),
        _tool_versions("go"),
        Source("go.dev/dl with dates from the Go proxy", _go_releases),
        Source("OSV (Go: stdlib and toolchain)", _osv_advisories("Go", lambda pin: ("stdlib", "toolchain"))),
    ),
    "elixir-next": Kind((CI,), _elixir_next, *ELIXIR_SOURCES, prereleases=True),
    "action": Kind(
        (CI, RELEASE),
        _actions,
        Source("GitHub releases of the action", _github_releases(lambda pin: pin.name)),
        Source("GitHub advisory database (actions)", _action_advisories),
    ),
    "runner": Kind((CI, RELEASE), _runners, Source("README of actions/runner-images", _latest_runner), None),
    "container": Kind((TOOLCHAINS,), _toolchains("container"), *TOOL_SOURCES),
    "psscriptanalyzer": Kind((TOOLCHAINS,), _toolchains("psscriptanalyzer"), *TOOL_SOURCES),
    "rust": Kind((TOOLCHAINS,), _toolchains("rust"), *RUST_SOURCES),
    "kotlin": Kind((TOOLCHAINS,), _toolchains("kotlin"), *TOOL_SOURCES),
    "cargo-deny": Kind((TOOLCHAINS,), _toolchains("cargo-deny"), *TOOL_SOURCES),
    "python": Kind(
        ("requirements-dev.in",),
        _requirements,
        Source("PyPI index", _pypi_releases),
        Source("OSV (PyPI)", _osv_advisories("PyPI", lambda pin: (_pypi_name(pin.name),))),
    ),
    "go-tool": Kind(
        ("scripts/check",),
        _go_tools,
        Source("Go proxy", _go_module_releases),
        Source("OSV (Go)", _osv_advisories("Go")),
    ),
    "go-mod": Kind(
        ("go.mod",),
        _go_mod,
        Source("Go proxy", _go_module_releases),
        Source("OSV (Go)", _osv_advisories("Go")),
    ),
    "hex-lock": Kind(("stacks/elixir/checks/mix.lock",), _mix_lock, None, Source("OSV (Hex)", _osv_advisories("Hex"))),
    "cargo-lock": Kind((BANS_LOCK,), _cargo_lock, None, Source("OSV (crates.io)", _osv_advisories("crates.io"))),
}


def read_pins(root) -> list[Pin]:
    """Every pin of the repo, one per kind, name and version; a file without a pin of its kind is an error."""
    files: dict[tuple[str, str, str], list[str]] = {}
    for kind, spec in KINDS.items():
        for rel in spec.files:
            found = list(spec.read(rel, _read_lines(root, rel)))
            if not found:
                raise FreshnessError(f"{rel}: holds no {kind} pin")
            for n, name, version in found:
                if parse_version(version) is None:
                    raise FreshnessError(f"{rel}:{n}: {name}: {version!r} is not a version")
                where = files.setdefault((kind, name, version), [])
                if rel not in where:
                    where.append(rel)
    return [Pin(name, kind, version, ", ".join(where)) for (kind, name, version), where in files.items()]


# --- lookups


def _read_source(source, pin, fetch) -> list:
    if source is None:
        return []
    try:
        return source.read(pin, fetch)
    except LookupFailed as err:
        raise LookupFailed(f"{source.name}: {err}") from None
    except (AttributeError, KeyError, RecursionError, TypeError, ValueError) as err:
        raise LookupFailed(f"{source.name}: an answer in an unknown form ({type(err).__name__})") from err


def lookup(pin: Pin, fetch: Fetch = fetch) -> tuple[list[Release], list[Advisory]]:
    """The releases of the pin's tool and the advisories that affect the pin, for `judge`; raises LookupFailed, which
    holds what was read, when a source fails."""
    spec = KINDS[pin.kind]
    read, failed = [], []
    for source in (spec.releases, spec.advisories):
        try:
            read.append(_read_source(source, pin, fetch))
        except LookupFailed as err:
            read.append([])
            failed.append(str(err))
    releases, advisories = read
    if failed:
        raise LookupFailed("; ".join(failed), releases, advisories)
    return releases, advisories


def lookup_all(pins: list[Pin], fetch: Fetch = fetch) -> list[tuple[list[Release], list[Advisory]] | LookupFailed]:
    """`lookup` of every pin, in the order of the pins; a failure stands in the place of its pin."""

    def one(pin):
        try:
            return lookup(pin, fetch)
        except LookupFailed as err:
            return err

    with ThreadPoolExecutor(AT_A_TIME) as pool:
        return list(pool.map(one, pins))


# --- exemptions


def read_exemptions(root, pins: list[Pin], today: date) -> list[Exemption]:
    """The lines of EXEMPTIONS; one that is malformed, expired, repeated or without a pin raises FreshnessError."""
    pinned = {(p.name, p.version) for p in pins}
    out: dict[tuple[str, str], Exemption] = {}
    for n, line in _rows(_read_lines(root, EXEMPTIONS)):
        at = f"{EXEMPTIONS}:{n}:"
        m = re.fullmatch(r"(\S+) (\S+) until (\d{4}-\d\d-\d\d) question ([1-9]\d{0,5}): (\S.*)", line.strip(), re.ASCII)
        if not m:
            raise FreshnessError(f"{at} not in the form `<name> <version> until <YYYY-MM-DD> question <n>: <reason>`")
        try:
            until = date.fromisoformat(m[3])
        except ValueError:
            raise FreshnessError(f"{at} {m[3]} is not a date") from None
        key = (m[1], m[2])
        if key in out:
            raise FreshnessError(f"{at} {m[1]} {m[2]} is exempted twice (line {out[key].line})")
        if key not in pinned:
            raise FreshnessError(f"{at} no pin {m[1]} {m[2]}; remove the line")
        if until < today:
            raise FreshnessError(f"{at} the exemption of {m[1]} {m[2]} expired on {until}")
        out[key] = Exemption(m[1], m[2], until, int(m[4]), m[5], n)
    return list(out.values())


# --- judging


def _fix(pin, advisory, pinned):
    """The parsed fixing version; FreshnessError when it is not a version above the pin."""
    version = parse_version(advisory.fixed)
    if version is None or version <= pinned:
        raise FreshnessError(f"{pin.name} {pin.version}: {advisory.id} names no newer version as its fix")
    return version


def _judge_age(pin, releases, pinned, today):
    """(state, text) by the release list alone."""
    kind = KINDS[pin.kind]
    if kind.releases is None:
        return "fresh", "no age limit"
    versions = [(v, r) for r in releases if (v := parse_version(r.version))]
    if not versions:
        return "unknown", "the release list names no version"
    newer = sorted(
        ((v, r) for v, r in versions if v > pinned and (kind.prereleases or not v.prerelease)), key=lambda x: x[0]
    )
    if not newer:
        return "fresh", "no newer version"

    def age(release):
        return None if release.published is None else (today - release.published.astimezone(UTC).date()).days

    def named(release):
        day = "no date" if release.published is None else release.published.astimezone(UTC).date()
        return f"{release.version} ({day})"

    ripe = [r for _, r in newer if age(r) is None or age(r) >= MIN_AGE_DAYS]
    if not ripe:
        return "newer", f"{named(newer[-1][1])} is newer; wait until it is {MIN_AGE_DAYS} days old"
    if any(age(r) is None or age(r) > MAX_AGE_DAYS for r in ripe):
        return (
            "outdated",
            f"a newer version has been out for too long (limit {MAX_AGE_DAYS} days): move to {named(ripe[-1])}",
        )
    return "newer", f"{named(ripe[-1])} is newer"


def _names(reason, ident):
    """Whether the reason holds the advisory id as a word of its own."""
    return re.search(rf"(?<![\w-]){re.escape(ident)}(?![\w-])", reason) is not None


def judge(
    pin: Pin, releases: list[Release], advisories: list[Advisory], exemptions: list[Exemption], today: date
) -> Verdict:
    """The verdict on one pin. `advisories` are the ones that affect it; `exemptions` come from read_exemptions.

    An exemption covers a security problem only when its reason names every advisory that has a fix.
    """
    pinned = parse_version(pin.version)
    if pinned is None:
        raise FreshnessError(f"{pin.where}: {pin.name}: {pin.version!r} is not a version")
    notes = tuple(
        f"{a.id} {a.why or f'affects {pin.version}, no newer version fixes it'}" for a in advisories if a.fixed is None
    )
    fixes = [(_fix(pin, a, pinned), a) for a in advisories if a.fixed is not None]
    if fixes:
        target = max(fixes, key=lambda x: x[0])[1].fixed
        ids = ", ".join(f"{a.id} fixed in {a.fixed}" for _, a in fixes)
        state, text = "security", f"known security problem: move to {target} ({ids})"
    else:
        state, text = _judge_age(pin, releases, pinned, today)
    if state in ("security", "outdated"):
        for e in exemptions:
            if (e.name, e.version) == (pin.name, pin.version):
                if unnamed := [a.id for _, a in fixes if not _names(e.reason, a.id)]:
                    text = f"{text}; the exemption (line {e.line}) does not name {', '.join(unnamed)}"
                    break
                prefix = "SECURITY: " if state == "security" else ""
                text = f"{prefix}{text}; exempt until {e.until}, question {e.question}: {e.reason}"
                return Verdict(pin, "exempt", text, notes)
    return Verdict(pin, state, text, notes)


def judge_found(
    pin: Pin,
    found: tuple[list[Release], list[Advisory]] | LookupFailed,
    exemptions: list[Exemption],
    today: date,
) -> Verdict:
    """`judge` of one entry of lookup_all. A failed source leaves the pin unknown, unless what the other one said is
    red or exempt already."""
    if not isinstance(found, LookupFailed):
        return judge(pin, *found, exemptions, today)
    partial = judge(pin, found.releases, found.advisories, exemptions, today)
    if partial.state in ("security", "outdated", "exempt"):
        return replace(partial, failed=str(found))
    return Verdict(pin, "unknown", str(found), partial.notes)

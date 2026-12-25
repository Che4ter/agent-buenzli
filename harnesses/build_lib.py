"""The one builder of the harness packages: reads `core/stack.toml` and `stacks/<stack>/stack.toml`,
merges them into the ONE plugin `agent-buenzli` (PLUGIN; core hooks first, then each stack in
stack.toml order) and returns the file map of its Claude Code tree (`harnesses/claude/build OUT`) or
of its Codex package (`harnesses/codex/build OUT`). The tree is built into a folder, never committed.
The hand-kept manifest is `harnesses/<harness>/manifests/agent-buenzli/plugin.json` (a Codex-only
skill folder: `manifests/agent-buenzli/skills/`). Stdlib only (`tomllib`, Python >= 3.11).

stack.toml (paths relative to the file's folder; `core/stack.toml` is the stack "core"):

    name = "elixir"                      # the folder name ("core" for core/stack.toml)
    detect = "elixir.mix_root"           # the Go stack detector (core/go/cmd/buenzli/main.go, wire:
                                         # Wiring.StackDetectors) that tells at run time whether the stack is
                                         # present; namespace = the stack's folder name. Without it the
                                         # stack is always on; core never has one (always on).
    markers = ["mix.exs"]                # the files the detector looks for: documentation and
                                         # `buenzli explain` only, the detector decides; required with
                                         # `detect`, file names without a folder part
    skills = ["skills/adopt"]            # folders, shipped as skills/<folder name>/
    [bundle]                             # <file in the tree's hooks/ folder> = <source file>
    "elixir-digest.md" = "rules/digest.md"
    [[hooks]]
    name = "credo_changed"               # unique per file; letters, digits, '_'
    call = "elixir.credo_changed"        # a Go handler name "<namespace>.<name>", wired in
                                         # core/go/cmd/buenzli/main.go; the namespace is "core"
                                         # or the stack's own folder name
    events = ["post_edit", "post_shell"] # neutral events (harnesses/hook-events.json)
    harnesses = ["claude", "codex"]      # default both
    shell = true                         # post_shell gets the files the call changed; the build
    suffixes = [".ex", ".exs"]           #   registers pre_shell for the snapshot
    sources = ["startup", "clear"]       # session_start only; dispatch filters by them
    timeout = 90                         # seconds, both harnesses
    status = "Checking edited Elixir lines"   # Codex statusMessage
    context_limit = 16000                # Codex additionalContextLimit (context events only)
    guidance = true                      # its output (a setup message, not rule text) comes first in
                                         # the merged context, so the output budget cuts rules first;
                                         # context events only; dispatch.json "guidance": true
    options = { ... }                    # copied into dispatch.json
    [[setup]]                            # one item of the setup check (nothing for the user to set up by hand)
    id = "package"                       # full id "<stack>.<id>" (core: "core.<id>"); the grammar
                                         # is the handler-name grammar `callPattern` of
                                         # core/go/dispatch/dispatch.go: ^[a-z][a-z0-9]*\\.[a-z][a-z0-9_]*$
    detect = "elixir.package"            # a Go setup detector (built into core/go/setup for core,
                                         # else wired in core/go/cmd/buenzli/main.go); namespace core or this
                                         # stack; required
    scope = "project"                    # "project" | "machine"
    optional = false                     # true: listed under "Optional:" after the others
    requires = ["config"]                # short ids of this stack or full ids that must not be
                                         # missing first; each names an item of the plugin
    harnesses = ["claude", "codex"]      # default both
    message = "..."                      # placeholders {buenzli} {root} and the names in
                                         # options.vars (the detector fills them)
    fix = "..."                          # or both fix_claude and fix_codex, never mixed
    options = { vars = ["x"], ... }      # becomes setup.Probe.Options
The items of every file merge, core first, into `options.setup_items` of the hook whose call is
`core.setup_check` (per harness: items of that harness, `fix` chosen, `requires` as full ids,
`stack` the file's stack); items without such a hook are refused, and so is a hook that sets
`options.setup_items` itself. `{{` and `}}` in `message` and `fix` are a literal brace; the vars
`root` and `buenzli` are refused (they are always filled). The items of the detectors in
UPDATE_DETECTORS get `options.update_claude`/`update_codex` copied from the fixes of
`core.rule_header`; a hand-written copy is refused.

Stacks at run time (ADR 0006): every `dispatch.json` carries `"stack"` per hook (the stack's
folder name; "core" for core/stack.toml) and a top-level `"stacks"`: one `{"name", "detect",
"markers"}` per non-core stack in stack.toml order (core is never listed, a stack without `detect`
has no `detect`/`markers` there), the same list in every tree so that the core digest, which lives in
the core tree, sees the stacks too. The binary runs a hook of a stack only where the stack's detector
finds a root (core/go/dispatch/dispatch.go); a hook without `stack` counts as core and a file without
`stacks` means core only. The core digest entry's options get `bundle_stacks`, the sorted names of
the stacks that bundle a digest, next to `bundle_markers`.

A bad file (unknown key, event, harness or source; a Python-style call; a path that is absolute,
holds '..' or a symlink, or a source that is missing) raises BuildError; the CLIs print it and
exit 2. A tree or package also holds `src/` (`source_files`: the Go source of the binary and the files its `//go:embed` lines name, a pure function of the checkout). It holds no Python: `bin/buenzli` (the POSIX sh launcher, copied from
`harnesses/launcher/buenzli`, executable), `hooks/dispatch.json` and `hooks/hooks.json` (and for
Claude Code `hooks/settings.snippet.json`), the bundled files and the skills. The binary
`bin/buenzli-<goos>-<goarch>[.exe]` is never part of the generated tree (no binary in git);
`scripts/build-local` adds the host binary. Generated hook commands call the launcher behind a
guard (no launcher file: exit 0, so a tree without its binary never fails a session); Codex adds a
`commandWindows` that calls the Windows binary directly (a `.cmd` stub fails under Codex on Windows, verified in CI). One
registration per (neutral event, harness): the harness event and tool matcher come from `harnesses/hook-events.json`, the session_start matcher is the union of
the entries' sources, the timeout the SUM of the timeouts the entries on that event declare (a shell hook's also
on its pre_shell snapshot; the dispatch runs them one after the other in one process and caps none
of them itself, so the harness must wait for all), the Codex statusMessage the `status` of the slowest
entry on that event (the longest wait; the first on a tie)
(none on the snapshot), the Codex limit 0 when an entry asks for the full text, else the largest.
A Codex `dispatch.json` carries `context_limits` (neutral event -> that limit in tokens, 0 = no
cap), which the binary reads for its output budget.
"""

import json
import os
import re
import shutil
import tomllib
from collections.abc import Mapping
from dataclasses import dataclass, field, replace
from pathlib import Path

_HERE = Path(__file__).resolve().parent

# The event tables come from harnesses/hook-events.json (one source for the Go binary and this builder).
_TABLES = json.loads((_HERE / "hook-events.json").read_text(encoding="utf-8"))
EVENTS = tuple(_TABLES["events"])
HARNESSES = tuple(_TABLES["harnesses"])
SESSION_SOURCES = tuple(_TABLES["session_sources"])
CONTEXT_EVENTS = tuple(_TABLES["context_events"])
HARNESS_EVENTS = {
    kind: {h: (e["event"], e["matcher"]) for h, e in hs.items()} for kind, hs in _TABLES["harness_events"].items()
}

NAME_RE = re.compile(r"[a-z][a-z0-9_]*")
HOOK_NAME_RE = re.compile(r"[A-Za-z_][A-Za-z0-9_]*")
FILE_RE = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_.-]*")
PLUGIN = "agent-buenzli"  # the one plugin (and marketplace) name; Names contract
# A call names a Go handler: <namespace>.<name> (core/go/dispatch/dispatch.go, callPattern).
CALL_RE = re.compile(r"([a-z][a-z0-9]*)\.([a-z][a-z0-9_]*)")
LAUNCHER = "harnesses/launcher/buenzli"
TOP_KEYS = {"name", "detect", "markers", "skills", "bundle", "hooks", "setup"}
HOOK_KEYS = {
    "name",
    "call",
    "events",
    "harnesses",
    "shell",
    "suffixes",
    "sources",
    "timeout",
    "status",
    "context_limit",
    "guidance",
    "options",
}
SETUP_KEYS = {
    "id",
    "detect",
    "scope",
    "optional",
    "requires",
    "harnesses",
    "message",
    "fix",
    "fix_claude",
    "fix_codex",
    "options",
}
SETUP_CALL = "core.setup_check"
# Item ids and detector names share the handler-name grammar: `callPattern` in
# core/go/dispatch/dispatch.go, ^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$ (INPUT-02: CALL_RE is that
# pattern; the tests carry its accepted and refused names).
# `{{` and `}}` are a literal brace; core/go/setup `expand` scans with the same expression, left to
# right, so a text reads the same in both (group 1 is set only for a placeholder).
PLACEHOLDER_RE = re.compile(r"\{\{|\}\}|\{([^{}]*)\}")
RESERVED_VARS = ("buenzli", "root")  # `expand` resolves these first: a var of that name is shadowed
# The detectors whose items carry the plugin update texts (options.update_claude/update_codex),
# copied from the fixes of UPDATE_SOURCE: written once, never by hand.
UPDATE_DETECTORS = ("core.rules_ref", "elixir.version")
UPDATE_SOURCE = "core.rule_header"  # a detector name, like UPDATE_DETECTORS
VAR_RE = re.compile(r"[a-z_]+")
GENERATED = {"hooks.json", "settings.snippet.json", "dispatch.json"}
BUNDLED_CALL = "core.digest_bundled"
DIGEST_CALL = "core.digest"
# The hook command (Git Bash runs the sh launcher, verified in CI): guard against a missing launcher,
# then exec it with the harness and the neutral event.
GUARD = 'f="{root}/bin/buenzli"; [ -x "$f" ] || exit 0; exec "$f" hook {harness} {kind}'
# Codex on Windows runs `commandWindows` through PowerShell: the Windows binary is called directly
# (a missing file leaves $? true, so Codex's own exit suffix exits 0).
WINDOWS_GUARD = (
    '$f = "$env:PLUGIN_ROOT\\bin\\buenzli-windows-$($env:PROCESSOR_ARCHITECTURE.ToLower()).exe"; '
    "if (Test-Path -LiteralPath $f) {{ & $f hook codex {kind} }}"
)
CLAUDE_ROOT = "${CLAUDE_PLUGIN_ROOT}"
CODEX_ROOT = "${PLUGIN_ROOT}"
SNIPPET_ROOT = "<plugin folder>"  # hand registration points at a scripts/build-local output
CODEX_PACKAGE_DIRS = (".codex-plugin", "assets", "bin", "hooks", "skills", "src")  # the folders a Codex package holds
CLAUDE_PACKAGE_DIRS = (".claude-plugin", "assets", "bin", "hooks", "skills", "src")  # the folders a Claude tree holds
# src/ of a tree (ADR 0007): what the binary is built from, so anyone can rebuild and compare it.
SRC_FIXED = (
    "go.mod",
    "go.sum",
    ".tool-versions",
    "VERSION",
    "scripts/build-binary",
    "scripts/build-binaries",
    "scripts/verify-binaries",
)
SRC_ENTRY = "core/go/cmd/buenzli"  # the main package; its imports inside the module are the rest
INSTALL_SOURCE = "harnesses/install-source.json"  # where the public install source is, and its pin
PLACEHOLDER_SHA = "0" * 40  # install-source.json before the first publish
CATALOGUE_DESCRIPTION = (
    "agent-buenzli: the stickler for your coding agents. One plugin, a "
    "language-free core, rules for Elixir, Android, Go and Rust, and the hooks of each detected stack."
)
PLUGIN_DESCRIPTION = (
    "Language-free rule delivery and the hooks of each detected stack (Elixir: "
    "Credo on changed lines, setup check, skills; Go: gofmt, go vet and staticcheck; "
    "Rust: rustfmt and Clippy; Android: rules only, no hooks)."
)


class BuildError(Exception):
    """A stack.toml or a source the build refuses; the message names the file."""


@dataclass(frozen=True)
class Hook:
    name: str
    call: str
    events: tuple[str, ...]
    harnesses: tuple[str, ...] = HARNESSES
    shell: bool = False
    suffixes: tuple[str, ...] = ()
    sources: tuple[str, ...] | None = None
    timeout: int | None = None
    status: str | None = None
    context_limit: int | None = None
    guidance: bool = False
    options: Mapping[str, object] = field(default_factory=dict)
    stack: str = ""  # the stack that declares it ("core" for core/stack.toml)


@dataclass(frozen=True)
class SetupItem:
    """One [[setup]] item; `requires` as full ids, `fix` per harness (claude, codex)."""

    id: str  # full id "<stack>.<name>"
    stack: str
    detect: str
    scope: str
    optional: bool
    requires: tuple[str, ...]
    harnesses: tuple[str, ...]
    message: str
    fix: tuple[str, str]
    options: Mapping[str, object] = field(default_factory=dict)


@dataclass(frozen=True)
class StackDef:
    """One entry of dispatch.json's top-level `stacks`."""

    name: str
    detect: str | None = None
    markers: tuple[str, ...] = ()


@dataclass(frozen=True)
class Stack:
    """One stack.toml, or (merge) the whole plugin: name PLUGIN, every hook, skill and bundle file."""

    name: str
    base: Path  # the folder of stack.toml
    detect: str | None = None  # the Go stack detector; None = always on (core always)
    markers: tuple[str, ...] = ()
    defs: tuple[StackDef, ...] = ()  # every non-core stack, for dispatch.json `stacks` (read_all)
    skills: tuple[Path, ...] = ()  # absolute folders
    bundle: Mapping[str, Path] = field(default_factory=dict)  # tree hooks/ name -> source file
    hooks: tuple[Hook, ...] = ()
    setup: tuple[SetupItem, ...] = ()


@dataclass(frozen=True)
class TreeFile:
    data: bytes
    executable: bool = False


@dataclass(frozen=True)
class Registration:
    """One hook registration of a harness: a neutral event and its harness event."""

    kind: str
    event: str
    matcher: str | None
    timeout: int | None
    status: str | None
    context_limit: int | None


def _fail(where, message):
    raise BuildError(f"{where}: {message}")


def _source(base: Path, rel: object, where: str, folder: bool = False) -> Path:
    """`rel` below `base`: relative, no '..', no empty part, no symlink on the way, existing."""
    if not isinstance(rel, str) or not rel:
        _fail(where, "a path must be a non-empty string")
    parts = rel.split("/")
    if rel.startswith("/") or ".." in parts or "" in parts or "." in parts:
        _fail(where, f"bad path '{rel}' (absolute, '..', '.' or an empty part)")
    path = base
    for part in parts:
        path = path / part
        if path.is_symlink():
            _fail(where, f"'{rel}' goes through a symlink")
    if folder and not path.is_dir():
        _fail(where, f"missing folder '{rel}'")
    if not folder and not path.is_file():
        _fail(where, f"missing file '{rel}'")
    return path


def _names(value, allowed, where, what):
    if not isinstance(value, list) or not value or not all(isinstance(v, str) for v in value):
        _fail(where, f"{what} must be a non-empty list of names")
    unknown = [v for v in value if v not in allowed]
    if unknown:
        _fail(where, f"unknown {what}: {', '.join(unknown)}")
    if len(set(value)) != len(value):
        _fail(where, f"{what} repeats a name")
    return tuple(value)


def _int(value, where, what, minimum):
    if isinstance(value, bool) or not isinstance(value, int) or value < minimum:
        _fail(where, f"{what} must be an integer >= {minimum}")
    return value


def _hook(raw, stack_name: str, base: Path, repo: Path, where: str) -> Hook:
    if not isinstance(raw, dict):
        _fail(where, "a [[hooks]] entry must be a table")
    unknown = sorted(set(raw) - HOOK_KEYS)
    if unknown:
        _fail(where, f"unknown key {', '.join(unknown)}")
    name, call = raw.get("name"), raw.get("call")
    if not isinstance(name, str) or not HOOK_NAME_RE.fullmatch(name):
        _fail(where, "name must be letters, digits and '_'")
    where = f"{where} (hook {name})"
    if not isinstance(call, str):
        _fail(where, "call is missing")
    found = CALL_RE.fullmatch(call)
    if not found:
        _fail(where, "call must be a Go handler name like core.digest or elixir.credo_changed")
    if found[1] not in ("core", stack_name):
        _fail(where, f"call must be in the namespace 'core' or '{stack_name}'")
    events = _names(raw.get("events"), EVENTS, where, "events")
    harnesses = _names(raw.get("harnesses", list(HARNESSES)), HARNESSES, where, "harnesses")
    for kind in events:
        for harness in harnesses:
            if harness not in HARNESS_EVENTS[kind]:
                _fail(where, f"{harness} has no event for {kind}")
    shell = raw.get("shell", False)
    if not isinstance(shell, bool):
        _fail(where, "shell must be true or false")
    suffixes = raw.get("suffixes", [])
    if suffixes:
        if not isinstance(suffixes, list) or not all(
            isinstance(s, str) and s.startswith(".") and len(s) > 1 for s in suffixes
        ):
            _fail(where, "suffixes must be a list like ['.ex']")
    if shell and ("post_shell" not in events or not suffixes):
        _fail(where, "a shell hook needs post_shell in its events and suffixes")
    sources = None
    if "sources" in raw:
        if "session_start" not in events:
            _fail(where, "sources apply to session_start only")
        sources = _names(raw["sources"], SESSION_SOURCES, where, "sources")
    timeout = _int(raw["timeout"], where, "timeout", 1) if "timeout" in raw else None
    status = raw.get("status")
    if status is not None and (not isinstance(status, str) or not status):
        _fail(where, "status must be a non-empty string")
    limit = None
    if "context_limit" in raw:
        limit = _int(raw["context_limit"], where, "context_limit", 0)
        if not set(events) & set(CONTEXT_EVENTS):
            _fail(where, "context_limit needs an event that takes context")
    guidance = raw.get("guidance", False)
    if not isinstance(guidance, bool):
        _fail(where, "guidance must be true or false")
    if guidance and not set(events) & set(CONTEXT_EVENTS):
        _fail(where, "guidance needs an event that takes context")
    options = raw.get("options", {})
    if not isinstance(options, dict):
        _fail(where, "options must be a table")
    return Hook(
        name=name,
        call=call,
        events=events,
        harnesses=harnesses,
        shell=shell,
        suffixes=tuple(suffixes),
        sources=sources,
        timeout=timeout,
        status=status,
        context_limit=limit,
        guidance=guidance,
        options=dict(options),
        stack=stack_name,
    )


def _setup(raw, stack_name: str, where: str) -> SetupItem:
    if not isinstance(raw, dict):
        _fail(where, "a [[setup]] entry must be a table")
    unknown = sorted(set(raw) - SETUP_KEYS)
    if unknown:
        _fail(where, f"unknown key {', '.join(unknown)}")
    short = raw.get("id")
    if not isinstance(short, str) or not NAME_RE.fullmatch(short):
        _fail(where, "id must be a name like package (letters, digits and '_')")
    full = f"{stack_name}.{short}"
    if not CALL_RE.fullmatch(full):
        _fail(where, f"bad id '{full}'")
    where = f"{where} (setup {full})"
    detect = raw.get("detect")
    found = CALL_RE.fullmatch(detect) if isinstance(detect, str) else None
    if not found:
        _fail(where, "detect must be a detector name like elixir.package")
    if found[1] not in ("core", stack_name):
        _fail(where, f"detect must be in the namespace 'core' or '{stack_name}'")
    scope = raw.get("scope")
    if scope not in ("project", "machine"):
        _fail(where, "scope must be 'project' or 'machine'")
    optional = raw.get("optional", False)
    if not isinstance(optional, bool):
        _fail(where, "optional must be true or false")
    requires = raw.get("requires", [])
    if not isinstance(requires, list) or not all(isinstance(r, str) for r in requires):
        _fail(where, "requires must be a list of ids")
    full_requires = []
    for need in requires:
        need_full = need if "." in need else f"{stack_name}.{need}"
        if not CALL_RE.fullmatch(need_full):
            _fail(where, f"bad id in requires: '{need}'")
        if need_full == full:
            _fail(where, "requires names the item itself")
        full_requires.append(need_full)
    if len(set(full_requires)) != len(full_requires):
        _fail(where, "requires repeats an id")
    harnesses = _names(raw.get("harnesses", list(HARNESSES)), HARNESSES, where, "harnesses")
    options = raw.get("options", {})
    if not isinstance(options, dict):
        _fail(where, "options must be a table")
    names = options.get("vars", [])
    if not isinstance(names, list) or not all(isinstance(v, str) and VAR_RE.fullmatch(v) for v in names):
        _fail(where, "options.vars must be a list of names like [a-z_]+")
    message = raw.get("message")
    if not isinstance(message, str) or not message:
        _fail(where, "message must be a non-empty string")
    if "fix" in raw and ("fix_claude" in raw or "fix_codex" in raw):
        _fail(where, "fix excludes fix_claude and fix_codex")
    if "fix" in raw:
        fixes = (raw["fix"], raw["fix"])
    elif "fix_claude" in raw and "fix_codex" in raw:
        fixes = (raw["fix_claude"], raw["fix_codex"])
    else:
        _fail(where, "needs fix, or both fix_claude and fix_codex")
    if not all(isinstance(f, str) and f for f in fixes):
        _fail(where, "fix must be a non-empty string")
    for name in names:
        if name in RESERVED_VARS:
            _fail(where, f"options.vars names {name}, which {{{name}}} always fills")
    if detect in UPDATE_DETECTORS:
        for key in ("update_claude", "update_codex"):
            if key in options:
                _fail(where, f"options.{key} is written by the builder from the fixes of {UPDATE_SOURCE}; remove it")
    allowed = {"buenzli", "root", *names}
    for text in (message, *fixes):
        for found in PLACEHOLDER_RE.finditer(text):
            placeholder = found[1]
            if placeholder is not None and placeholder not in allowed:
                _fail(where, f"unknown placeholder {{{placeholder}}} (allowed: {', '.join(sorted(allowed))})")
    return SetupItem(
        id=full,
        stack=stack_name,
        detect=detect,
        scope=scope,
        optional=optional,
        requires=tuple(full_requires),
        harnesses=harnesses,
        message=message,
        fix=fixes,
        options=dict(options),
    )


def _detect(doc: dict, name: str, where: str) -> tuple[str | None, tuple[str, ...]]:
    """`detect` and `markers` of a stack.toml, validated (both or neither; never for core)."""
    has_detect, has_markers = "detect" in doc, "markers" in doc
    if name == "core" and (has_detect or has_markers):
        _fail(where, "core has no detector (it is always on)")
    if has_markers and not has_detect:
        _fail(where, "markers need detect")
    if not has_detect:
        return None, ()
    detect = doc["detect"]
    found = CALL_RE.fullmatch(detect) if isinstance(detect, str) else None
    if not found:
        _fail(where, "detect must be a detector name like elixir.mix_root")
    if found[1] != name:
        _fail(where, f"detect must be in the namespace '{name}'")
    if not has_markers:
        _fail(where, "detect needs markers")
    markers = doc["markers"]
    if not isinstance(markers, list) or not markers or not all(isinstance(m, str) and m for m in markers):
        _fail(where, "markers must be a non-empty list of file names")
    for marker in markers:
        if not FILE_RE.fullmatch(marker):
            _fail(where, f"bad marker '{marker}' (a file name, no folder part)")
    if len(set(markers)) != len(markers):
        _fail(where, "markers repeats a name")
    return detect, tuple(markers)


def read_stack(path: Path, repo: Path) -> Stack:
    """One stack.toml, validated (BuildError on any problem)."""
    path = Path(path)
    where = str(path.relative_to(repo)) if path.is_relative_to(repo) else str(path)
    if path.is_symlink() or not path.is_file():
        _fail(where, "missing, or a symlink")
    try:
        with open(path, "rb") as handle:
            doc = tomllib.load(handle)
    except (OSError, tomllib.TOMLDecodeError) as error:
        _fail(where, f"not readable TOML ({error})")
    unknown = sorted(set(doc) - TOP_KEYS)
    if unknown:
        _fail(where, f"unknown key {', '.join(unknown)}")
    base = path.parent
    name = doc.get("name")
    expected = "core" if base == repo / "core" else base.name
    if name != expected or not NAME_RE.fullmatch(name):
        _fail(where, f"name must be '{expected}'")
    detect, markers = _detect(doc, name, where)
    skills = doc.get("skills", [])
    if not isinstance(skills, list):
        _fail(where, "skills must be a list of folders")
    skill_paths = tuple(_source(base, rel, where, folder=True) for rel in skills)
    if len({p.name for p in skill_paths}) != len(skill_paths):
        _fail(where, "two skills share a folder name")
    bundle = doc.get("bundle", {})
    if not isinstance(bundle, dict):
        _fail(where, "bundle must be a table")
    bundled = {}
    for key, rel in bundle.items():
        if not FILE_RE.fullmatch(key) or key in GENERATED:
            _fail(where, f"bad bundle name '{key}'")
        bundled[key] = _source(base, rel, where)
    raw_hooks = doc.get("hooks", [])
    if not isinstance(raw_hooks, list):
        _fail(where, "hooks must be [[hooks]] tables")
    hooks = tuple(_hook(raw, name, base, repo, f"{where} hooks[{i}]") for i, raw in enumerate(raw_hooks))
    if len({hook.name for hook in hooks}) != len(hooks):
        _fail(where, "two hooks share a name")
    for hook in hooks:
        if hook.call == BUNDLED_CALL:
            file, marker = hook.options.get("file"), hook.options.get("marker")
            if file not in bundled or not isinstance(marker, str) or not FILE_RE.fullmatch(marker):
                _fail(where, f"hook {hook.name}: options.file must name a [bundle] file and options.marker a file name")
    raw_setup = doc.get("setup", [])
    if not isinstance(raw_setup, list):
        _fail(where, "setup must be [[setup]] tables")
    setup = tuple(_setup(raw, name, f"{where} setup[{i}]") for i, raw in enumerate(raw_setup))
    ids = [item.id for item in setup]
    dupes = sorted({i for i in ids if ids.count(i) > 1})
    if dupes:
        _fail(where, f"two setup items share the id {', '.join(dupes)}")
    own = () if name == "core" else (StackDef(name, detect, markers),)
    return Stack(
        name=name,
        base=base,
        detect=detect,
        markers=markers,
        defs=own,
        skills=skill_paths,
        bundle=bundled,
        hooks=hooks,
        setup=setup,
    )


def read_all(repo: Path) -> list[Stack]:
    """core/stack.toml and every stacks/<stack>/stack.toml (sorted), with the core digest's
    options.bundle_markers set to the sorted union of every stack's bundled-digest marker and
    options.bundle_stacks to the sorted names of the stacks that bundle a digest; every stack gets
    the list of all non-core stacks (`defs`) for dispatch.json."""
    repo = Path(repo)
    paths = [repo / "core" / "stack.toml"]
    paths += sorted((repo / "stacks").glob("*/stack.toml"))
    stacks = [read_stack(path, repo) for path in paths]
    markers = sorted({hook.options["marker"] for stack in stacks for hook in stack.hooks if hook.call == BUNDLED_CALL})
    bundling = sorted({stack.name for stack in stacks for hook in stack.hooks if hook.call == BUNDLED_CALL})
    defs = tuple(d for stack in stacks for d in stack.defs)
    filled = []
    for stack in stacks:
        hooks = tuple(
            replace(hook, options={**hook.options, "bundle_markers": markers, "bundle_stacks": bundling})
            if hook.call == DIGEST_CALL
            else hook
            for hook in stack.hooks
        )
        filled.append(replace(stack, hooks=hooks, defs=defs))
    return _derive_updates(filled)


def _derive_updates(stacks: list[Stack]) -> list[Stack]:
    """options.update_claude/update_codex of the UPDATE_DETECTORS items = the fixes of UPDATE_SOURCE
    (the vars list stays first)."""
    source = [item for stack in stacks for item in stack.setup if item.detect == UPDATE_SOURCE]
    if not source:
        if any(item.detect in UPDATE_DETECTORS for stack in stacks for item in stack.setup):
            raise BuildError(f"setup items of {', '.join(UPDATE_DETECTORS)} need an item with detect {UPDATE_SOURCE}")
        return stacks
    if len(source) != 1:
        raise BuildError(
            f"setup items {', '.join(item.id for item in source)}: the plugin needs exactly one "
            f"item with detect {UPDATE_SOURCE} (its fixes are the update texts)"
        )
    claude, codex = source[0].fix
    texts = {"update_claude": claude, "update_codex": codex}
    return [
        replace(
            stack,
            setup=tuple(
                replace(item, options={**item.options, **texts}) if item.detect in UPDATE_DETECTORS else item
                for item in stack.setup
            ),
        )
        for stack in stacks
    ]


def _check_setup(stacks: list[Stack]) -> None:
    """The items of all stacks together: every `requires` names an item of the plugin, and items
    need the `core.setup_check` hook that carries them."""
    for stack in stacks:
        for hook in stack.hooks:
            if "setup_items" in hook.options:
                raise BuildError(
                    f"hook {hook.name}: options.setup_items is written by the "
                    f"builder from the [[setup]] items; remove it"
                )
    items = [item for stack in stacks for item in stack.setup]
    known = {item.id for item in items}
    for item in items:
        for need in item.requires:
            if need not in known:
                raise BuildError(f"setup item {item.id}: requires {need}, which is no item")
    if items and not any(hook.call == SETUP_CALL for stack in stacks for hook in stack.hooks):
        raise BuildError(f"setup items need a hook with call {SETUP_CALL}")


def merge(stacks: list[Stack], repo: Path) -> Stack:
    """The one plugin: the hooks of every stack in the given order (core first, then each stack in
    stack.toml order), their skills and bundled files; a name two stacks share is refused."""
    hooks, skills, bundle, defs, setup = [], [], {}, (), []
    for stack in stacks:
        hooks += stack.hooks
        setup += stack.setup
        skills += stack.skills
        defs = stack.defs  # read_all gives every stack the full list of non-core stacks
        for name, source in stack.bundle.items():
            if name in bundle:
                raise BuildError(f"two stacks bundle hooks/{name} ({stack.name} and another)")
            bundle[name] = source
    for what, names in (
        ("hook", [h.name for h in hooks]),
        ("skill", [p.name for p in skills]),
        ("setup item", [i.id for i in setup]),
    ):
        dupes = sorted({n for n in names if names.count(n) > 1})
        if dupes:
            raise BuildError(f"two stacks share the {what} name {', '.join(dupes)}")
    _check_setup(stacks)
    return Stack(
        name=PLUGIN,
        base=Path(repo),
        defs=defs,
        skills=tuple(skills),
        bundle=bundle,
        hooks=tuple(hooks),
        setup=tuple(setup),
    )


def read_plugin(repo: Path) -> Stack:
    """core/stack.toml and every stacks/<stack>/stack.toml merged into the plugin `agent-buenzli`."""
    return merge(read_all(repo), repo)


def _on(stack: Stack, harness: str) -> list[Hook]:
    return [hook for hook in stack.hooks if harness in hook.harnesses]


def registrations(stack: Stack, harness: str) -> list[Registration]:
    """The hook registrations of a plugin for one harness, in EVENTS order."""
    hooks = _on(stack, harness)
    out = []
    for kind in EVENTS:
        if harness not in HARNESS_EVENTS[kind]:
            continue
        on = [hook for hook in hooks if kind in hook.events]
        # a shell hook needs the snapshot before the call: dispatch takes it on pre_shell
        timed = on + ([hook for hook in hooks if hook.shell] if kind == "pre_shell" else [])
        if not timed:
            continue
        event, matcher = HARNESS_EVENTS[kind][harness]
        if kind == "session_start":
            matcher = None
            if all(hook.sources is not None for hook in on):
                union = {source for hook in on for source in hook.sources}
                matcher = "|".join(s for s in SESSION_SOURCES if s in union)
        timeouts = [hook.timeout for hook in timed if hook.timeout is not None]
        # the status names the check: a pre_shell snapshot taken for a shell hook shows none; with
        # several entries it is the slowest one's (the longest wait), the first on a tie
        slowest = sorted((hook for hook in on if hook.status), key=lambda hook: -(hook.timeout or 0))
        statuses = [hook.status for hook in slowest]
        limits = [hook.context_limit for hook in on if hook.context_limit is not None]
        limit = None
        if harness == "codex" and kind in CONTEXT_EVENTS and limits:
            limit = 0 if 0 in limits else max(limits)  # 0 = the full text
        out.append(
            Registration(
                kind=kind,
                event=event,
                matcher=matcher,
                timeout=sum(timeouts) if timeouts else None,
                status=statuses[0] if statuses and harness == "codex" else None,
                context_limit=limit,
            )
        )
    return out


def command(harness: str, root: str, kind: str) -> str:
    return GUARD.format(root=root, harness=harness, kind=kind)


def command_windows(kind: str) -> str:
    """The Codex `commandWindows` of one neutral event."""
    return WINDOWS_GUARD.format(kind=kind)


def hooks_json(stack: Stack, harness: str, root: str) -> dict:
    """hooks/hooks.json of a plugin for one harness; Codex handlers add `statusMessage` and
    `additionalContextLimit` (the registrations carry them for Codex only)."""
    events: dict[str, list] = {}
    for reg in registrations(stack, harness):
        handler = {"type": "command", "command": command(harness, root, reg.kind)}
        if harness == "codex":
            handler["commandWindows"] = command_windows(reg.kind)
        if reg.timeout is not None:
            handler["timeout"] = reg.timeout
        if reg.status is not None:
            handler["statusMessage"] = reg.status
        if reg.context_limit is not None:
            handler["additionalContextLimit"] = reg.context_limit
        group = {"matcher": reg.matcher} if reg.matcher else {}
        group["hooks"] = [handler]
        events.setdefault(reg.event, []).append(group)
    return {"hooks": events}


def claude_hooks_json(stack: Stack, root: str = CLAUDE_ROOT) -> dict:
    """hooks/hooks.json of a Claude Code tree; `root` "<plugin folder>" gives the
    hand-registration snippet."""
    return hooks_json(stack, "claude", root)


def codex_hooks_json(stack: Stack) -> dict:
    """hooks/hooks.json of a Codex package."""
    return hooks_json(stack, "codex", CODEX_ROOT)


def dispatch_doc(stack: Stack, harness: str) -> dict:
    """hooks/dispatch.json: the plugin's entries for one harness, in stack.toml order, each tagged with
    its stack, and the list of stacks the binary detects at run time."""
    hooks = []
    for hook in _on(stack, harness):
        entry = {"name": hook.name, "call": hook.call, "stack": hook.stack, "events": list(hook.events)}
        if hook.shell:
            entry["shell"] = True
        if hook.suffixes:
            entry["suffixes"] = list(hook.suffixes)
        if hook.sources is not None:
            entry["sources"] = list(hook.sources)
        if hook.guidance:
            entry["guidance"] = True
        options = dict(hook.options)
        if hook.call == SETUP_CALL:
            options["setup_items"] = [
                {
                    "id": item.id,
                    "stack": item.stack,
                    "detect": item.detect,
                    "scope": item.scope,
                    "optional": item.optional,
                    "requires": list(item.requires),
                    "message": item.message,
                    "fix": item.fix[HARNESSES.index(harness)],
                    "options": dict(item.options),
                }
                for item in stack.setup
                if harness in item.harnesses
            ]
        if options:
            entry["options"] = options
        hooks.append(entry)
    stacks = []
    for d in stack.defs:
        item = {"name": d.name}
        if d.detect:
            item.update(detect=d.detect, markers=list(d.markers))
        stacks.append(item)
    doc = {"plugin": PLUGIN, "harness": harness, "stacks": stacks, "hooks": hooks}
    if harness == "codex":
        # the output budget the binary applies per event (tokens, 0 = no cap): the registrations' limits
        limits = {reg.kind: reg.context_limit for reg in registrations(stack, harness) if reg.context_limit is not None}
        if limits:
            doc["context_limits"] = limits
    return doc


def _file(path: Path) -> TreeFile:
    return TreeFile(path.read_bytes(), bool(path.stat().st_mode & 0o111))


def _folder(path: Path) -> dict[str, TreeFile]:
    """Every file below `path` (relative names); a symlink is refused. Python caches (`__pycache__/`,
    `*.pyc`, `*.pyo`, left by a local test run) are never copied."""
    out = {}
    for base, dirs, names in os.walk(path):
        for name in dirs + names:
            if os.path.islink(os.path.join(base, name)):
                raise BuildError(f"source holds a symlink: {os.path.join(base, name)}")
        dirs[:] = sorted(d for d in dirs if d != "__pycache__")
        for name in sorted(n for n in names if not n.endswith((".pyc", ".pyo"))):
            full = Path(base) / name
            out[full.relative_to(path).as_posix()] = _file(full)
    return out


def _json(doc: dict) -> TreeFile:
    return TreeFile((json.dumps(doc, indent=2, ensure_ascii=False) + "\n").encode("utf-8"))


def _add(files: dict[str, TreeFile], rel: str, item: TreeFile, plugin: str) -> None:
    """One file of the tree; a second, different file on the same path, or a file where another
    path needs a folder (`hooks/demo` beside `hooks/demo/x.py`), is refused."""
    if rel in files and files[rel] != item:
        raise BuildError(f"two sources write {plugin}/{rel}")
    parents = {"/".join(rel.split("/")[:i]) for i in range(1, rel.count("/") + 1)}
    if parents & set(files) or any(other.startswith(rel + "/") for other in files):
        raise BuildError(f"two sources write {plugin}/{rel} (a file and a folder)")
    files[rel] = item


def _go_sources(folder: Path) -> list[Path]:
    """The Go files of one package folder that a release build can link: every `.go` file but tests
    and the `goldentest` ones (all GOOS/GOARCH variants stay, the six release targets need them)."""
    out = []
    for path in sorted(folder.glob("*.go")):
        if path.name.endswith("_test.go") or path.is_symlink():
            continue
        head = path.read_text(encoding="utf-8").split("\npackage ", 1)[0]
        if re.search(r"^//go:build goldentest\s*$", head, re.M):
            continue
        out.append(path)
    return out


def source_files(repo: Path) -> dict[str, TreeFile]:
    """relpath (below the tree's `src/`) -> file: `SRC_FIXED` and every package of this module that
    `SRC_ENTRY` imports, transitively (no tests, no fixtures, nothing vendored: the build fetches
    github.com/BurntSushi/toml through the module proxy, checked by go.sum). A pure function of the
    checkout (sorted, no timestamps), so every tree carries the same bytes."""
    repo = Path(repo)
    gomod = repo / "go.mod"
    if gomod.is_symlink() or not gomod.is_file():
        raise BuildError(f"missing {gomod}")
    found = re.search(r"^module\s+(\S+)\s*$", gomod.read_text(encoding="utf-8"), re.M)
    if not found:
        raise BuildError("go.mod has no module line")
    module = found[1]
    imports = re.compile(r'^\s*(?:import\s+)?(?:[A-Za-z_.]\w*\s+)?"' + re.escape(module) + r'/([^"]+)"', re.M)
    files = {}
    for rel in SRC_FIXED:
        files[rel] = _file(_source(repo, rel, "src"))
    todo, done = [SRC_ENTRY], set()
    while todo:
        package = todo.pop()
        if package in done:
            continue
        done.add(package)
        folder = _source(repo, package, f"src package {package}", folder=True)
        sources = _go_sources(folder)
        if not sources:
            raise BuildError(f"imported package {package} has no Go files")
        for path in sources:
            files[f"{package}/{path.name}"] = _file(path)
            text = path.read_text(encoding="utf-8")
            todo += [m[1] for m in imports.finditer(text)]
            for embedded in _embedded(folder, text):
                files[f"{package}/{embedded.name}"] = _file(embedded)
    return files


_EMBED = re.compile(r"^\s*//go:embed\s+(.+)$")
_VAR_SPEC = re.compile(r"^[A-Za-z_]\w*(\s*,\s*[A-Za-z_]\w*)*\s+\S")


def _embed_lines(text: str) -> list[str]:
    """The patterns of the `//go:embed` lines that stand by declaration, as Go reads them: only
    blank lines and `//` comments may sit between a directive and its declaration, which is a
    `var ` line or, inside a `var ( … )` block, a variable spec line (the directive indented). A
    mention in a doc comment (no declaration after it) is not an embed."""
    out: list[str] = []
    pending: list[str] = []
    in_block = False
    for raw in text.splitlines():
        line = raw.strip()
        found = _EMBED.match(raw)
        if found:
            pending.append(found[1])
        elif line.startswith("//") or not line:
            continue
        else:
            if line.startswith("var ") and not re.match(r"var\s*\(", line):
                out += pending
            elif in_block and line != ")" and _VAR_SPEC.match(line):
                out += pending
            if re.match(r"var\s*\($", line):
                in_block = True
            elif in_block and line.startswith(")"):
                in_block = False
            pending = []
    return out


def _embedded(folder: Path, text: str) -> list[Path]:
    """The files the `//go:embed` lines of one Go file name (file globs in the package folder only;
    the build fails without them). A pattern that matches no regular file is refused, as Go does."""
    out = []
    for line in _embed_lines(text):
        for pattern in line.split():
            pattern = pattern.strip('"`')
            if "/" in pattern:
                raise BuildError(f"{folder}: //go:embed {pattern}: only file globs of the package folder")
            found = [p for p in sorted(folder.glob(pattern)) if p.is_file() and not p.is_symlink()]
            if not found:
                raise BuildError(f"{folder}: //go:embed {pattern} matches no file")
            out += found
    return out


def _with_source(files: dict[str, TreeFile], repo: Path) -> None:
    for rel, item in source_files(repo).items():
        _add(files, f"src/{rel}", item, PLUGIN)


def _hook_files(stack: Stack, repo: Path, harness: str) -> dict[str, TreeFile]:
    """bin/buenzli (the launcher), hooks/dispatch.json and the bundled files; nothing when the
    plugin has no hook for the harness."""
    files: dict[str, TreeFile] = {}
    if not _on(stack, harness):
        return files
    launcher = repo / LAUNCHER
    if launcher.is_symlink() or not launcher.is_file():
        raise BuildError(f"missing launcher: {launcher}")
    _add(files, "bin/buenzli", TreeFile(launcher.read_bytes(), True), PLUGIN)
    for name, source in stack.bundle.items():
        _add(files, f"hooks/{name}", _file(source), PLUGIN)
    _add(files, "hooks/dispatch.json", _json(dispatch_doc(stack, harness)), PLUGIN)
    return files


def _manifest_files(repo: Path, harness: str, plugin: str) -> dict[str, TreeFile]:
    """The manifest and the images it names under ./assets/ (Claude: `icon`; Codex:
    `interface.composerIcon` and `interface.logo`), each copied from docs/assets/buenzli/<name>
    into assets/<name> of the tree. A non-string, a path outside ./assets/, a nested path or a
    missing source is refused with a message naming the manifest."""
    path = repo / "harnesses" / harness / "manifests" / plugin / "plugin.json"
    if path.is_symlink() or not path.is_file():
        raise BuildError(f"missing manifest {path}")
    manifest = _file(path)
    try:
        doc = json.loads(manifest.data)
    except (json.JSONDecodeError, UnicodeDecodeError) as error:
        _fail(path, f"invalid JSON: {error}")
    if not isinstance(doc, dict):
        _fail(path, "expected a JSON object")
    if harness == "claude":
        holder, keys = doc, ("icon",)
    else:
        holder, keys = doc.get("interface", {}), ("composerIcon", "logo")
        if not isinstance(holder, dict):
            _fail(path, "interface must be an object")
    files = {f".{harness}-plugin/plugin.json": manifest}
    prefix = "./assets/"
    for key in keys:
        if key not in holder:
            continue
        value = holder[key]
        if not isinstance(value, str) or not value.startswith(prefix):
            _fail(path, f"{key} must be an image path under {prefix}")
        name = value.removeprefix(prefix)
        if not FILE_RE.fullmatch(name):
            _fail(path, f"{key} must name a file directly under {prefix}")
        files[f"assets/{name}"] = _file(_source(repo, f"docs/assets/buenzli/{name}", str(path)))
    return files


def _skills(stack: Stack) -> dict[str, TreeFile]:
    files = {}
    for folder in stack.skills:
        for rel, item in _folder(folder).items():
            files[f"skills/{folder.name}/{rel}"] = item
    return files


def claude_tree(stack: Stack, repo: Path) -> dict[str, TreeFile]:
    """relpath -> file of the Claude Code plugin tree (built into OUT/agent-buenzli/), from the merged
    plugin of `read_plugin`: the manifest, assets/ (the image its `icon` names), bin/, hooks/, skills/ and src/."""
    repo = Path(repo)
    files = _manifest_files(repo, "claude", PLUGIN)
    hook_files = _hook_files(stack, repo, "claude")
    if hook_files:
        hook_files["hooks/hooks.json"] = _json(claude_hooks_json(stack))
        hook_files["hooks/settings.snippet.json"] = _json(claude_hooks_json(stack, SNIPPET_ROOT))
    for rel, item in {**hook_files, **_skills(stack)}.items():
        _add(files, rel, item, PLUGIN)
    _with_source(files, repo)
    return files


def codex_tree(stack: Stack, repo: Path) -> dict[str, TreeFile]:
    """relpath -> file of the Codex package of `stack`: .codex-plugin/plugin.json, assets/ (the
    images the manifest names), bin/buenzli, hooks/ (hooks.json, dispatch.json, bundled files) and skills/ (the stack's, and the Codex-only folders of harnesses/codex/manifests/<plugin>/skills/)."""
    repo = Path(repo)
    files = _manifest_files(repo, "codex", PLUGIN)
    hook_files = _hook_files(stack, repo, "codex")
    if hook_files:
        hook_files["hooks/hooks.json"] = _json(codex_hooks_json(stack))
    only = repo / "harnesses" / "codex" / "manifests" / PLUGIN / "skills"
    skills = _skills(stack)
    if only.is_dir():
        if only.is_symlink():
            raise BuildError(f"{only} is a symlink")
        for folder in sorted(p for p in only.iterdir() if p.is_dir()):
            for rel, item in _folder(folder).items():
                _add(skills, f"skills/{folder.name}/{rel}", item, PLUGIN)
    for rel, item in {**hook_files, **skills}.items():
        _add(files, rel, item, PLUGIN)
    _with_source(files, repo)
    return files


def actual_files(tree: Path) -> set:
    out = set()
    for base, _dirs, names in os.walk(tree):
        for name in names:
            out.add(Path(base, name).relative_to(tree).as_posix())
    return out


def write_tree(tree: Path, files: Mapping[str, TreeFile]) -> None:
    """The tree from scratch: a file no longer generated does not linger."""
    shutil.rmtree(tree, ignore_errors=True)
    for rel, item in sorted(files.items()):
        dest = tree / rel
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(item.data)
        os.chmod(dest, 0o755 if item.executable else 0o644)


def foreign(out: Path, package_dirs, hidden=()) -> list:
    """The entries of `out` that are not an earlier build: only the plugin folder PLUGIN (holding
    only `package_dirs`) and the `hidden` top-level folders (the catalogue's) may exist."""
    found = []
    if not out.is_dir() or out.is_symlink():
        return [str(out)] if out.exists() or out.is_symlink() else []
    for entry in sorted(out.iterdir()):
        if entry.name in hidden and entry.is_dir() and not entry.is_symlink():
            continue
        if entry.name != PLUGIN or entry.is_symlink() or not entry.is_dir():
            found.append(entry.name)
            continue
        found += [
            f"{entry.name}/{inner.name}"
            for inner in sorted(entry.iterdir())
            if inner.name not in package_dirs or inner.is_symlink()
        ]
    return found


def write_json(path: Path, doc: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(_json(doc).data)


def read_install_source(repo: Path) -> dict:
    """harnesses/install-source.json: `repo` (https URL of the public install source), `path` (the
    Claude plugin folder in it), `ref` and `sha` (the pinned install-source commit; PLACEHOLDER_SHA
    until the first publish) and `renames` (old plugin name -> PLUGIN: the 0.4 plugins this one
    replaces, written as the public catalogue's `renames`, ADR 0007)."""
    path = Path(repo) / INSTALL_SOURCE
    try:
        doc = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as error:
        raise BuildError(f"{INSTALL_SOURCE}: not readable JSON ({error})") from None
    if (
        not isinstance(doc, dict)
        or set(doc) != {"repo", "path", "ref", "sha", "renames"}
        or not all(isinstance(doc[k], str) and doc[k] for k in ("repo", "path", "ref", "sha"))
    ):
        raise BuildError(f"{INSTALL_SOURCE}: must hold the strings repo, path, ref and sha and the object renames")
    renames = doc["renames"]
    if (
        not isinstance(renames, dict)
        or not renames
        or any(not isinstance(k, str) or not k or v != PLUGIN for k, v in renames.items())
    ):
        raise BuildError(f"{INSTALL_SOURCE}: renames must map each retired plugin name to {PLUGIN}")
    if not re.fullmatch(r"[0-9a-f]{40}", doc["sha"]):
        raise BuildError(f"{INSTALL_SOURCE}: sha must be a full lowercase 40-character commit")
    return doc


def claude_catalogue(source, renames=None) -> dict:
    """The Claude Code marketplace file `.claude-plugin/marketplace.json`: one plugin entry whose
    `source` is a local path ("./agent-buenzli", the build-local catalogue) or the git-subdir
    source of the public install source (`public_source`). `renames` (the public catalogue only)
    is the top-level key that makes `marketplace update` retire the old plugins (ADR 0007)."""
    doc = {"name": PLUGIN, "owner": {"name": "Che4ter"}, "metadata": {"description": CATALOGUE_DESCRIPTION}}
    if renames:
        doc["renames"] = dict(renames)
    doc["plugins"] = [{"name": PLUGIN, "source": source, "description": PLUGIN_DESCRIPTION}]
    return doc


def public_source(install: dict) -> dict:
    """The pinned `git-subdir` source of the install source (ADR 0007, its own repository)."""
    return {
        "source": "git-subdir",
        "url": install["repo"],
        "path": install["path"],
        "ref": install["ref"],
        "sha": install["sha"],
    }


def public_claude_catalogue(install: dict, allow_placeholder: bool = False) -> dict:
    """The public catalogue; the placeholder pin is refused unless `allow_placeholder` (the
    committed catalogue before the first publish, tests, build-local)."""
    if install["sha"] == PLACEHOLDER_SHA and not allow_placeholder:
        raise BuildError(
            f"{INSTALL_SOURCE}: sha is still the placeholder; publish the install "
            "source first (or pass --allow-placeholder for a local catalogue)"
        )
    return claude_catalogue(public_source(install), install["renames"])


def codex_catalogue(path: str = "./" + PLUGIN) -> dict:
    """The Codex marketplace file `.agents/plugins/marketplace.json`: `path` is the plugin folder
    relative to the marketplace root ("./codex/agent-buenzli" in the install source)."""
    return {
        "name": PLUGIN,
        "interface": {"displayName": PLUGIN},
        "plugins": [
            {
                "name": PLUGIN,
                "source": {"source": "local", "path": path},
                "policy": {"installation": "AVAILABLE", "authentication": "ON_INSTALL"},
                "category": "Coding",
            }
        ],
    }


# The six release binaries (scripts/build-binaries), sorted, and the release version form: one definition for
# scripts/build-release-zip, scripts/publish-install-source and their tests. SUMS_RE below accepts exactly these.
RELEASE_ASSETS = [
    "buenzli-darwin-amd64",
    "buenzli-darwin-arm64",
    "buenzli-linux-amd64",
    "buenzli-linux-arm64",
    "buenzli-windows-amd64.exe",
    "buenzli-windows-arm64.exe",
]
VERSION_RE = re.compile(r"^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$")

# SHA256SUMS grammar, one definition for the Python readers (core/process/public-release.md, "Release assets and
# SHA256SUMS"; line format = the --check input of GNU coreutils sha256sum(1)). Only "\n" ends a line, so never
# str.splitlines(). Completeness (which assets must be listed) is the caller's rule.
SUMS_RE = re.compile(
    r"([0-9a-f]{64})( \*|  )(buenzli-(?:(?:linux|darwin)-(?:amd64|arm64)|windows-(?:amd64|arm64)\.exe))"
)


class SumsError(ValueError):
    """A SHA256SUMS file that breaks the grammar; the message names the line (INPUT-02)."""


def parse_sha256sums(data: bytes, what: str) -> dict[str, str]:
    """asset name -> digest. 64 lowercase hex, two spaces or ' *', an asset name; one trailing CR stripped; the
    final newline optional; an empty line, a duplicate, an unknown name or any other line raises SumsError
    naming the line; a NUL byte anywhere raises SumsError "contains a NUL byte". An empty file is valid."""
    if b"\x00" in data:
        raise SumsError(f"{what}: contains a NUL byte")
    try:
        text = data.decode("utf-8")
    except UnicodeDecodeError:
        raise SumsError(f"{what}: not UTF-8") from None
    lines = text.split("\n")
    if lines[-1] == "":
        lines.pop()
    sums: dict[str, str] = {}
    for n, line in enumerate(lines, 1):
        if line.endswith("\r"):
            line = line[:-1]
        m = SUMS_RE.fullmatch(line)
        if not m:
            raise SumsError(f"{what}: line {n} is not '<64 lowercase hex digits>  <release asset name>'")
        if m.group(3) in sums:
            raise SumsError(f"{what}: line {n} repeats {m.group(3)}")
        sums[m.group(3)] = m.group(1)
    return sums

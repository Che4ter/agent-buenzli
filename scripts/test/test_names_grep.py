"""Acceptance grep (spec I6 and the extended name grep): no old Elixir name is left in the tree, and
no retired plugin name (0.5.0: one plugin `agent-buenzli`, Names contract).

The exclusions are frozen history (every MOVED.md and CHANGELOG.md), the migration script and
its fixtures (which must name the old names), the export manifest (it lists the fixture
paths), the private evidence folder, and for the retired plugin names also `core/go/oldplugins/`,
the golden fixtures that must put an old plugin into a state file, and the catalogue
`renames` (its source `harnesses/install-source.json` and the written `.claude-plugin/marketplace.json`).
This file builds the patterns from parts, so it needs
no exclusion. Untracked, non-ignored files are searched too.
Stdlib only plus pytest.
"""

import subprocess
from pathlib import Path

import held_back

ROOT = Path(__file__).resolve().parents[2]

EXCLUDES = [
    ":(exclude,glob)**/MOVED.md",
    ":(exclude,glob)**/CHANGELOG.md",
    ":(exclude)export/manifest.txt",
    ":(exclude)evidence",
]

_P = "Phoenix" + "Guard" + "rails"
_G = "GUARDRAILS" + "_"
_H = "CREDO_HOOK" + "_"
OLD_NAMES = "|".join([_P, "phoenix_" + "guardrails", r"mix guard" + r"rails\.", _G, _H])
_g = "guard" + "rails"
_G2 = "Guard" + "rails"
EXTENDED = (
    r"(?<![A-Za-z])" + _G2 + r"\b|" + _g + r"\.(rules_sync|credo_baseline|ratchets|gen|sync_usage_rules)"
    r"|" + _g + r"_baseline|" + _g + r"_(gen|rules_sync)|lib/buenzli" + "_elixir"
)


_CORE = "buenzli-" + "core"
_ELIXIR = "buenzli-" + "elixir"
# the names of the two retired plugins; `agent-buenzli-elixir` (the Codex skill) is not one
OLD_PLUGINS = r"(?<!agent-)(" + _CORE + "|" + _ELIXIR + r")\b"
PLUGIN_EXCLUDES = [
    # the package that reads the old plugins' install state
    ":(exclude,glob)core/go/oldplugins/**",
    # its golden cases write state files that name the old plugins (no other golden case may)
    ":(exclude,glob)harnesses/test/fixtures/golden/oldplugins/**",
    # the catalogue key `renames` maps the old names to agent-buenzli: its source and its output
    ":(exclude)harnesses/install-source.json",
    ":(exclude).claude-plugin/marketplace.json",
]


def grep(flag, pattern, extra=()):
    proc = subprocess.run(
        ["git", "grep", "--untracked", "--exclude-standard", "-n", flag, pattern, "--", ".", *EXCLUDES, *extra],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    assert proc.returncode in (0, 1), proc.stderr
    return proc.stdout


def held():
    # the held-back folders (scripts/held_back.py: only while the pin is the placeholder) are byte copies
    # of an older public tree, which may still carry the old names
    return held_back.exclude_pathspecs(held_back.held_back_folders(ROOT))


def test_no_old_names_i6():
    assert grep("-E", OLD_NAMES, held()) == ""


def test_no_old_names_extended():
    assert grep("-P", EXTENDED, held()) == ""


def test_no_retired_plugin_names():
    assert grep("-P", OLD_PLUGINS, [*PLUGIN_EXCLUDES, *held()]) == ""


_S = "stick" + "ler"


def test_no_stickler_paths():
    # the artwork is `buenzli-*` in `docs/assets/buenzli/`; the tagline and the README sentence keep the word
    # scripts/denylist-scan keeps the old paths allowed: public history holds them (the rc.8 export)
    assert grep("-IE", _S + "-|assets/" + _S, [":(exclude)scripts/denylist-scan"]) == ""


# The old form of an Elixir project's buenzli.toml, a list of all rule files (ADR 0015): only the package
# that converts it knows it, with the tests that need such a file.
OLD_LIST = r"elixir\." + r"files\b"
LIST_EXCLUDES = [
    ":(exclude)core/go/elixirlist",
    ":(exclude,glob)core/go/**/*_test.go",
    ":(exclude,glob)core/go/fetchrules/testdata/**",
    ":(exclude,glob)stacks/elixir/hooks/**/*_test.go",
    ":(exclude,glob)stacks/elixir/checks/test/**",
    ":(exclude)stacks/elixir/test/refresh_test.sh",
    ":(exclude,glob)docs/decisions/**",
]


def test_only_the_conversion_knows_the_old_list():
    assert not grep("-P", OLD_LIST, LIST_EXCLUDES)

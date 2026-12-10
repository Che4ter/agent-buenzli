"""The Claude manifests against the documented fields (INPUT-01: an unknown key is reported by name).

`claude plugin validate` needs the CLI and a login, so CI cannot run it; this test is its
stand-in in the pytest job. Sources, read 2026-12-08:
  https://code.claude.com/docs/en/plugins-reference        (plugin.json fields; `name` is the only required key)
  https://code.claude.com/docs/en/plugin-marketplaces      (marketplace.json: `name`, `owner`, `plugins` required)
  https://code.claude.com/docs/en/plugins/marketplace-reference.md  (top-level and plugin-entry fields)
It covers `.claude-plugin/marketplace.json` (the committed public catalogue), the local catalogue and tree
of a build into a temp folder (trees are built, never committed) and every Claude `plugin.json`: the
hand-kept manifests under harnesses/claude/manifests/. Required keys are present, every listed key has its
JSON type, `name` is kebab-case, `version` equals VERSION, and a key the reference does not list fails
with `<file>: unknown key <key>`.
"""

import json
import re
import subprocess
import sys
from pathlib import Path

import held_back
import pytest

ROOT = Path(__file__).resolve().parents[2]
VERSION = (ROOT / "VERSION").read_text().strip()
KEBAB = re.compile(r"^[a-z0-9]+(-[a-z0-9]+)*$")

STR, OBJ, ARR, BOOL = str, dict, list, bool
PATHLIKE = (str, list, dict)

PLUGIN_FIELDS = {
    "$schema": STR,
    "name": STR,
    "displayName": STR,
    "version": STR,
    "description": STR,
    "author": OBJ,
    "homepage": STR,
    "repository": STR,
    "license": STR,
    "keywords": ARR,
    "metadata": OBJ,
    "icon": STR,
    "documentationUrl": STR,
    "supportUrl": STR,
    "privacyPolicyUrl": STR,
    "termsOfServiceUrl": STR,
    "defaultEnabled": BOOL,
    "engines": OBJ,
    "dependencies": ARR,
    "network": OBJ,
    "userConfig": OBJ,
    "types": STR,
    "channels": ARR,
    "skills": (str, list),
    "commands": PATHLIKE,
    "agents": (str, list),
    "hooks": (str, dict, list),
    "mcpServers": (str, dict, list),
    "lspServers": (str, dict, list),
    "outputStyles": (str, list),
    "workflows": (str, list),
    "experimental": OBJ,
}
AUTHOR_FIELDS = {"name": STR, "email": STR, "url": STR}

MARKETPLACE_FIELDS = {
    "$schema": STR,
    "name": STR,
    "owner": OBJ,
    "plugins": ARR,
    "description": STR,
    "version": STR,
    "metadata": OBJ,
    "forceRemoveDeletedPlugins": BOOL,
    "allowCrossMarketplaceDependenciesOn": ARR,
    "renames": OBJ,
}
MARKETPLACE_METADATA = {"description": STR, "version": STR, "pluginRoot": STR}
ENTRY_FIELDS = {
    "name": STR,
    "source": (str, dict),
    "category": STR,
    "tags": ARR,
    "strict": BOOL,
    "relevance": OBJ,
    "headers": OBJ,
    "headersHelper": STR,
    **{
        k: v
        for k, v in PLUGIN_FIELDS.items()
        if k not in {"$schema", "icon", "documentationUrl", "supportUrl", "privacyPolicyUrl", "termsOfServiceUrl"}
    },
}


def check_object(label, obj, fields, required=()):
    """Problems of `obj` against `fields` (key -> type or tuple of types)."""
    problems = []
    if not isinstance(obj, dict):
        return [f"{label}: expected an object"]
    for key in required:
        if key not in obj:
            problems.append(f"{label}: missing key {key}")
    for key, value in obj.items():
        if key not in fields:
            problems.append(f"{label}: unknown key {key}")
        elif not isinstance(value, fields[key]) or (fields[key] is not BOOL and isinstance(value, bool)):
            problems.append(f"{label}: key {key} has the wrong type")
    return problems


def check_plugin(label, doc):
    problems = check_object(label, doc, PLUGIN_FIELDS, required=("name",))
    if problems:
        return problems
    if not KEBAB.match(doc["name"]):
        problems.append(f"{label}: name {doc['name']!r} is not kebab-case")
    if doc.get("version") != VERSION:
        problems.append(f"{label}: version {doc.get('version')!r} is not VERSION {VERSION}")
    if "author" in doc:
        problems += check_object(f"{label} author", doc["author"], AUTHOR_FIELDS, required=("name",))
    return problems


def check_marketplace(label, doc):
    problems = check_object(label, doc, MARKETPLACE_FIELDS, required=("name", "owner", "plugins"))
    if problems:
        return problems
    problems += check_object(f"{label} owner", doc["owner"], AUTHOR_FIELDS, required=("name",))
    if "metadata" in doc:
        problems += check_object(f"{label} metadata", doc["metadata"], MARKETPLACE_METADATA)
    for i, entry in enumerate(doc["plugins"]):
        problems += check_object(f"{label} plugins[{i}]", entry, ENTRY_FIELDS, required=("name", "source"))
        if isinstance(entry, dict) and isinstance(entry.get("name"), str) and not KEBAB.match(entry["name"]):
            problems.append(f"{label} plugins[{i}]: name {entry['name']!r} is not kebab-case")
    return problems


def plugin_files():
    return sorted((ROOT / "harnesses/claude/manifests").glob("*/plugin.json"))


def rel(path):
    return str(path.relative_to(ROOT))


@pytest.fixture(scope="module")
def built(tmp_path_factory):
    out = tmp_path_factory.mktemp("claude") / "out"
    result = subprocess.run(
        [sys.executable, str(ROOT / "harnesses/claude/build"), str(out)], capture_output=True, text=True, timeout=60
    )
    assert result.returncode == 0, result.stderr
    return out


def test_the_one_claude_plugin_manifest_is_found():
    assert [rel(p) for p in plugin_files()] == ["harnesses/claude/manifests/agent-buenzli/plugin.json"]


@pytest.mark.parametrize("path", plugin_files(), ids=rel)
def test_plugin_manifest_matches_the_reference(path):
    assert check_plugin(rel(path), json.loads(path.read_text())) == []


def test_built_plugin_manifest_matches_the_reference(built):
    path = built / "agent-buenzli/.claude-plugin/plugin.json"
    assert check_plugin("built plugin.json", json.loads(path.read_text())) == []


def test_marketplace_matches_the_reference():
    path = ROOT / ".claude-plugin/marketplace.json"
    assert check_marketplace(rel(path), json.loads(path.read_text())) == []


def test_built_local_catalogue_matches_the_reference(built):
    path = built / ".claude-plugin/marketplace.json"
    assert check_marketplace("built marketplace.json", json.loads(path.read_text())) == []


GIT_SUBDIR_KEYS = {"source", "url", "path", "ref", "sha"}


PLACEHOLDER = "0" * 40


def problems_of_public_catalogue(doc, pin, root):
    """Problems of a root catalogue `doc` against install-source.json `pin`, for the two legal states.
    Pinned (a real sha): the one git-subdir entry equals the pin. Placeholder pin (before the first install-source
    publish): either the generated placeholder catalogue (private repo), or the 0.4 catalogue that the export holds
    back (public repo until the pin export): no `agent-buenzli` entry, no `renames`, and every local source folder
    exists below `root` (the export keeps them), so a 0.4 user's install and update stay possible."""
    problems = []
    names = [e.get("name") for e in doc["plugins"]]
    if pin["sha"] == PLACEHOLDER and "agent-buenzli" not in names:
        if "renames" in doc:
            problems.append("held-back catalogue has renames")
        for e in doc["plugins"]:
            src = e["source"]
            if not (isinstance(src, str) and src.startswith("./")):
                problems.append(f"held-back catalogue: {e['name']} has no local source")
            elif not (root / src[2:]).is_dir():
                problems.append(f"held-back catalogue: {src} is not a folder of this tree")
        return problems
    if len(doc["plugins"]) != 1:
        return problems + [f"expected one plugin entry, found {len(doc['plugins'])}"]
    [entry] = doc["plugins"]
    if entry["name"] != "agent-buenzli" or doc["name"] != "agent-buenzli":
        problems.append("the catalogue is not agent-buenzli")
    source = entry["source"]
    if not isinstance(source, dict) or set(source) != GIT_SUBDIR_KEYS or source["source"] != "git-subdir":
        return problems + ["the source is not a git-subdir"]
    if (source["url"], source["path"], source["ref"], source["sha"]) != (
        pin["repo"],
        pin["path"],
        pin["ref"],
        pin["sha"],
    ):
        problems.append("the source differs from install-source.json")
    if pin["sha"] != PLACEHOLDER and not re.fullmatch(r"[0-9a-f]{40}", source["sha"]):
        problems.append("sha is not a commit id")
    if not (source["url"].startswith("https://") and source["url"].endswith(".git")):
        problems.append("url is not an https .git url")
    return problems


def test_public_catalogue_pins_the_install_source():
    """The pinned git-subdir form of p2-install-source.md ("Decision"), from install-source.json, or while the pin is
    the placeholder the held-back 0.4 catalogue of the public export (both states pass; see the function)."""
    doc = json.loads((ROOT / ".claude-plugin/marketplace.json").read_text())
    pin = json.loads((ROOT / "harnesses/install-source.json").read_text())
    assert problems_of_public_catalogue(doc, pin, ROOT) == []


def test_generated_catalogue_equals_the_committed_one_unless_held_back(tmp_path):
    """The committed catalogue is what `build --catalogue` writes (placeholder or pinned); the held-back 0.4
    catalogue of the public export is the one other legal content and is checked above."""
    committed = json.loads((ROOT / ".claude-plugin/marketplace.json").read_text())
    if held_back.is_held_back(ROOT):
        pytest.skip("the held-back 0.4 catalogue (public export before the pin export)")
    out = tmp_path / "marketplace.json"
    r = subprocess.run(
        [
            sys.executable,
            str(ROOT / "harnesses/claude/build"),
            "--root",
            str(ROOT),
            "--catalogue",
            "--allow-placeholder",
            str(out),
        ],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert r.returncode == 0, r.stderr
    assert json.loads(out.read_text()) == committed


def test_both_states_of_the_public_catalogue_are_accepted_and_a_mixture_is_not(tmp_path):
    (tmp_path / "old-a").mkdir()
    held = {"name": "m", "owner": {"name": "o"}, "plugins": [{"name": "old-a", "source": "./old-a"}]}
    placeholder = {"repo": "https://x.invalid/r.git", "path": "p", "ref": "main", "sha": PLACEHOLDER}
    entry = {
        "name": "agent-buenzli",
        "source": {"source": "git-subdir", "url": placeholder["repo"], "path": "p", "ref": "main", "sha": PLACEHOLDER},
    }
    generated = {"name": "agent-buenzli", "owner": {"name": "o"}, "renames": {"a": "agent-buenzli"}, "plugins": [entry]}
    pinned_pin = {**placeholder, "sha": "1" * 40}
    pinned = {**generated, "plugins": [{**entry, "source": {**entry["source"], "sha": "1" * 40}}]}
    assert problems_of_public_catalogue(held, placeholder, tmp_path) == []  # held back, placeholder pin
    assert problems_of_public_catalogue(generated, placeholder, tmp_path) == []  # private repo, placeholder pin
    assert problems_of_public_catalogue(pinned, pinned_pin, tmp_path) == []  # after the pin export
    assert problems_of_public_catalogue(held, pinned_pin, tmp_path)  # a pin but the old catalogue
    assert problems_of_public_catalogue({**generated, "plugins": [entry, entry]}, placeholder, tmp_path) == [
        "expected one plugin entry, found 2"
    ]
    assert problems_of_public_catalogue({**held, "renames": {"a": "b"}}, placeholder, tmp_path)
    (tmp_path / "old-a").rmdir()
    assert problems_of_public_catalogue(held, placeholder, tmp_path)  # points at a deleted folder


def test_marketplace_entries_name_the_plugins_they_point_to(built):
    doc = json.loads((built / ".claude-plugin/marketplace.json").read_text())
    for entry in doc["plugins"]:
        manifest = json.loads((built / entry["source"] / ".claude-plugin/plugin.json").read_text())
        assert manifest["name"] == entry["name"]

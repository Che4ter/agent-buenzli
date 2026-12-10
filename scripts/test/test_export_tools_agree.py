"""scripts/denylist-scan and scripts/export-stage each keep their own copy of the private-name grammar.

Both are standalone maintainer tools: the scan must run with nothing beside it, so the shared parts are not moved
into a module. This test pins that the two copies agree, so a change to one (a new separator, another list path)
fails here until the other follows: the rewrite and the scan must agree about what a private name is."""

import importlib.machinery
import importlib.util
import re
from pathlib import Path

import pytest

SCRIPTS = Path(__file__).resolve().parents[1]


def load(name):
    loader = importlib.machinery.SourceFileLoader(name.replace("-", "_"), str(SCRIPTS / name))
    spec = importlib.util.spec_from_loader(loader.name, loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


SCAN, STAGE = load("denylist-scan"), load("export-stage")


def test_same_repo_list_and_name_line():
    assert SCAN.REPO_LIST == STAGE.REPO_LIST
    assert SCAN.PRIVATE_REPO_LINE.pattern == STAGE.PRIVATE_REPO_LINE.pattern


@pytest.mark.parametrize("name", ["acme-vault", "acme_vault", "a-b_c", "plain"])
def test_same_name_pattern(name):
    assert SCAN.name_rx(name) == STAGE.name_rx(name)
    for spelled in (name, name.replace("-", "_"), name.replace("-", "").replace("_", "")):
        assert re.fullmatch(SCAN.name_rx(name), spelled)


@pytest.mark.parametrize("rel", ["", "/a/b", "x"])
def test_same_home_shortening(monkeypatch, tmp_path, rel):
    monkeypatch.setenv("HOME", str(tmp_path))
    path = str(tmp_path) + rel
    assert SCAN.tilde(path) == STAGE.shown(path)
    assert SCAN.tilde("/elsewhere/x") == STAGE.shown("/elsewhere/x") == "/elsewhere/x"


def test_same_private_names_from_one_repo_list(tmp_path):
    listing = tmp_path / SCAN.REPO_LIST
    listing.parent.mkdir(parents=True)
    listing.write_text(
        "# private-repo: acme-vault\n#private-repo:   other_name  \n# private-repo: two words\n"
        "#  private-repo:third\nacme-vault\n# a comment\n",
        encoding="utf-8",
    )
    names = SCAN.private_names(str(tmp_path))
    assert names == STAGE.private_names(str(tmp_path)) == ["acme-vault", "other_name", "third"]


def test_both_refuse_a_repo_list_without_a_name(tmp_path):
    listing = tmp_path / SCAN.REPO_LIST
    listing.parent.mkdir(parents=True)
    listing.write_text("just-a-pattern\n", encoding="utf-8")
    with pytest.raises(SCAN.SetupError):
        SCAN.private_names(str(tmp_path))
    with pytest.raises(STAGE.Refused):
        STAGE.private_names(str(tmp_path))


# The marker word is split here: this file is exported, and a whole marker in it would stop the export.
WORD = "private"


@pytest.mark.parametrize(
    "text,line",
    [
        ("intro\n\ufeff## X (" + WORD + ")\n", 2),  # a BOM before a private heading's hashes
        ("intro\n" + WORD + "\ufeff:begin\n", 2),  # a BOM inside a bare marker
        ("intro\n## X (" + WORD + ")\n", 2),  # the controls: the same cases without a BOM
        ("intro\n" + WORD + ":begin\n", 2),
        ("\ufeffintro\n## X\n", None),  # a BOM alone is no leftover
    ],
)
def test_leftover_sees_through_a_byte_order_mark(text, line):
    """leftover's own BOM strip (defence in depth behind strip_private, which no stage test reaches) (M1)."""
    assert STAGE.leftover("x.md", text) == line

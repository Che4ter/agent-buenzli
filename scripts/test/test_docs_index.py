"""The repo's own docs/: the documents this repo keeps. Stdlib only.

`buenzli docs check --root .` (a suite of scripts/check and a CI step) checks status lines, both
indexes, the decision numbers and every cited id; this test keeps only what it does not: that the
docs tree holds the index, the roadmap and both decision logs.
"""

import os

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))


def test_docs_tree_exists():
    for rel in (
        "docs/README.md",
        "docs/roadmap.md",
        "docs/product/decisions.md",
        "docs/decisions/README.md",
        "docs/decisions/adr-template.md",
    ):
        assert os.path.isfile(os.path.join(REPO, rel)), rel

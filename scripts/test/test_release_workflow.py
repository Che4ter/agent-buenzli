"""The release workflow (.github/workflows/release.yml, exported): who may run it, who may write, how its
actions are pinned. A text test (CI's actionlint stand-in for the policy, not the syntax)."""

import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
TEXT = (ROOT / ".github/workflows/release.yml").read_text()
JOBS = {
    m.group(1): m.group(0)
    for m in re.finditer(r"^  ([a-z-]+):\n(?:(?:    .*|)\n)*", TEXT.split("\njobs:\n", 1)[1], re.M)
}


def test_triggers_only_on_a_version_tag():
    assert re.search(r"^on:\n  push:\n    tags: \[\"v\*\"\]\n", TEXT, re.M)
    assert "branches" not in TEXT and "pull_request" not in TEXT and "workflow_dispatch" not in TEXT


def test_top_level_permissions_are_empty():
    assert re.search(r"^permissions: \{\}$", TEXT, re.M)


def test_both_jobs_run_only_in_the_public_repo():
    assert set(JOBS) == {"build", "draft-release"}
    for name, block in JOBS.items():
        assert "    if: github.repository == 'Che4ter/agent-buenzli'\n" in block, name


def test_only_the_draft_job_writes():
    assert "contents: read" in JOBS["build"] and "write" not in JOBS["build"]
    d = JOBS["draft-release"]
    assert re.findall(r"^      (\S+): write$", d, re.M) == ["contents", "id-token", "attestations"]
    assert "needs: build" in d


def test_every_action_is_pinned_by_sha_with_a_version_comment():
    uses = re.findall(r"^\s+- uses: (\S+)(.*)$", TEXT, re.M)
    assert len(uses) == 6
    for ref, rest in uses:
        assert re.fullmatch(r"[\w.-]+/[\w.-]+@[0-9a-f]{40}", ref), ref
        assert re.search(r"# v\d+\.\d+\.\d+$", rest), ref


def test_the_release_is_a_draft_and_nothing_pushes():
    assert "gh release create" in TEXT and "--draft" in TEXT
    assert not re.search(r"git (push|tag)|persist-credentials: true", TEXT)
    assert "persist-credentials: false" in TEXT


def test_the_binaries_and_the_zip_are_attested():
    assert "actions/attest@" in TEXT
    assert "assets/buenzli-*" in TEXT and "assets/agent-buenzli-*.zip" in TEXT


def test_the_committed_sums_are_the_uploaded_ones():
    assert (
        TEXT.index("scripts/verify-binaries --sums SHA256SUMS dist")
        < TEXT.index("cp SHA256SUMS dist/SHA256SUMS")
        < TEXT.index("scripts/build-release-zip")
    )


def test_a_tag_with_a_dash_is_drafted_as_a_prerelease():
    d = JOBS["draft-release"]
    assert re.search(r'^\s+case "\$TAG" in \*-\*\) pre=--prerelease ;; esac$', d, re.M)
    assert re.search(r"^\s+pre=$", d, re.M)
    create = re.search(r'gh release create "\$TAG".*? \$pre ', d).group(0)
    assert "--draft" in create and d.index("pre=--prerelease") < d.index("gh release create")


def test_the_notes_come_from_the_changelog_not_from_a_reminder():
    d = JOBS["draft-release"]
    assert "actions/checkout@" in d
    notes, create = d.split("- name: Create the draft release")
    assert "run: |" in notes and "GH_TOKEN" not in notes and "${{" not in notes.split("run: |", 1)[1]
    assert "${{" not in create.split("run: |", 1)[1] and "GH_TOKEN" in create
    assert re.search(r'scripts/release-notes "\$\{VERSION\}" --repo "\$GITHUB_REPOSITORY" > ', notes)
    assert re.search(r"--notes-file \S+", d)
    assert "--notes " not in d
    assert "publish-install-source" not in TEXT and "Draft:" not in TEXT

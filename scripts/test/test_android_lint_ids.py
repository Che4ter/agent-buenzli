"""Every Android Lint id a rule cites as its check still exists.

A withdrawn id is silent: a project that enables it gets no signal. The list is written from the
index of Google's lint checks, https://googlesamples.github.io/android-custom-lint-rules/checks/index.md.html
(read 2026-12-22, the ids added since 2026-12-27); the ids of its group "Withdrawn or Obsolete
Issues" are left out. A new id joins the list only after it is found in that index.
Stdlib only plus pytest.
"""

import re
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]

LIVE = frozenset(
    """
    AcceptsUserCertificates Aligned16KB BadHostnameVerifier BadPeriodicWorkRequestEnqueue
    ComposableNaming ConfigurationScreenWidthHeight CoroutineCreationDuringComposition
    DataExtractionRules DiscouragedPrivateApi ExportedContentProvider ExportedReceiver
    ExportedService ExtraTranslation FlowOperatorInvokedInComposition ForegroundServiceType
    FrequentlyChangingValue FullBackupContent GestureBackNavigation HardwareIds
    InsecureBaseConfiguration LockedOrientationActivity LogInfoDisclosure MissingPermission
    MissingResourcesProperties MissingTranslation NewApi NonResizeableActivity ObsoleteSdkInt
    OldTargetApi PackagedPrivateKey PluralsCandidate PrivateApi RememberInComposition SecretInSource
    SetJavaScriptEnabled SourceLockedOrientationActivity StateFlowValueCalledInComposition
    StringFormatInvalid TrustAllX509TrustManager UnrememberedMutableState UnsafeImplicitIntentLaunch
    UnspecifiedImmutableFlag UnspecifiedRegisterReceiverFlag UnusedMaterial3ScaffoldPaddingParameter
    UseTomlInstead WorldReadableFiles
    """.split()
)

CHECK_NOTE = re.compile(r"\*\(check: (.*?)\)\*")
LINT_ID = re.compile(r"[A-Z][A-Za-z0-9]+")


def note_ids(note):
    """The ids of the `lint` parts of one check note: the first word of each comma item, so a
    qualifier after it, such as `(opt-in)`, does not hide the id; lowercase items are prose."""
    for part in (part.strip() for part in note.split(";")):
        if not part.startswith("lint "):
            continue
        for item in part.removeprefix("lint ").split(","):
            words = item.split()
            if words and LINT_ID.fullmatch(words[0]):
                yield words[0]


def cited_ids():
    """(where, id) for every Lint id a check note cites."""
    paths = sorted((ROOT / "stacks" / "android").glob("*/*.md"))
    for path in paths:
        for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            for note in CHECK_NOTE.findall(line):
                for lint_id in note_ids(note):
                    yield f"{path.relative_to(ROOT)}:{number}", lint_id


@pytest.mark.parametrize(
    ("line", "want"),
    [
        ("*(check: lint AllowBackup (opt-in))*", ["AllowBackup"]),
        ("*(check: lint AllowBackup manifest side only)*", ["AllowBackup"]),
        ("*(check: detekt X; lint NewApi, OldTargetApi (opt-in))*", ["NewApi", "OldTargetApi"]),
        ("*(check: lint FrequentlyChangingValue, annotated APIs only)*", ["FrequentlyChangingValue"]),
    ],
)
def test_note_ids_keeps_an_id_with_words_after_it(line, want):
    (note,) = CHECK_NOTE.findall(line)
    assert list(note_ids(note)) == want


def test_lint_ids_are_live():
    cited = list(cited_ids())
    assert cited, "no lint id found: the check notes changed their form"
    dead = [f"{where}: {lint_id}" for where, lint_id in cited if lint_id not in LIVE]
    assert not dead, f"lint ids that are not in the index of live checks: {dead}"

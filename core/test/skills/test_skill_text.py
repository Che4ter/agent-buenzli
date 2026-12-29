"""The core skills docs-migrate and spec-upgrade (core/skills/README.md): the frontmatter, the commands they
name, the binding "Never" lines (core/skills/docs-migrate/SKILL.md), the answers they write into buenzli.toml, and that
the setup items of core/stack.toml send the agent to skills that exist. The text is generic: no paths
of a machine, no project letters, no file:line references (the denylist scan covers names too).
Stdlib + pytest."""

import re
import tomllib
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[3]
SKILLS = ROOT / "core" / "skills"
NAMES = ["docs-migrate", "spec-upgrade"]

# The "Never" list both skills carry verbatim, one line each (core/skills/docs-migrate/SKILL.md).
NEVER_SHARED = [
    '- Never rewrite, summarise, "improve" or translate decision text, product entries, spec bodies or plan bodies.',
    "- Never renumber a decision record, a product entry or a spec, never reuse a number, never close a gap.",
    "- Never delete a record, an entry, a spec or a plan (a withdrawn record becomes `rejected`).",
    "- Never work on the main branch: every change is a commit on the migration branch in its own worktree.",
    "- Never push.",
    "- Never merge.",
]
NEVER_OWN = {
    "docs-migrate": [
        "- Never change a decision's meaning while mapping its status: a partial supersession stays partial, an unmappable status goes to the owner list and the record stays `proposed`.",
        "- Never mark anything `accepted` that was not decided, never remove a `bulk-unchecked` or weak marker.",
        "- Never move a plan, spec or ledger file that a live workflow or tool reads.",
    ],
    "spec-upgrade": [
        "- Never set `approved` or write an approval: only the owner approves a spec (SPEC-09).",
        "- Never touch a spec whose status is shipped or history, except inserting its missing `history` status line above line 1 as the owner states it (step 5).",
        "- Never edit a section other than the status line and the flow section.",
    ],
}
COMMANDS = ["buenzli docs inventory", "buenzli docs check", "buenzli docs template"]


def text(name):
    return (SKILLS / name / "SKILL.md").read_text(encoding="utf-8")


def frontmatter(body):
    m = re.match(r"\A---\n(.*?)\n---\n", body, re.S)
    assert m, "no frontmatter"
    return dict(line.split(": ", 1) for line in m.group(1).splitlines() if ": " in line)


@pytest.mark.parametrize("name", NAMES)
def test_frontmatter_name_is_the_folder_and_a_description_is_given(name):
    fm = frontmatter(text(name))
    assert fm.get("name") == name
    assert len(fm.get("description", "")) > 40


@pytest.mark.parametrize("name", NAMES)
def test_names_the_docs_commands(name):
    body = text(name)
    for command in COMMANDS:
        assert command in body, f"{name}: {command}"


@pytest.mark.parametrize("name", NAMES)
def test_carries_the_never_list_verbatim(name):
    lines = text(name).splitlines()
    for line in NEVER_SHARED + NEVER_OWN[name]:
        assert line in lines, f"{name}: missing never line: {line}"


@pytest.mark.parametrize("name,table", [("docs-migrate", "docs"), ("spec-upgrade", "spec")])
def test_writes_the_answer_into_buenzli_toml(name, table):
    body = text(name)
    assert f"[{table}]" in body
    assert 'choice = "playbook"' in body and "format = 1" in body
    assert 'choice = "own"' in body  # a no is recorded too
    assert "buenzli setup decline" in body


def test_docs_migrate_steps_and_styles():
    body = text("docs-migrate")
    for n in range(9):
        assert re.search(rf"^## {n}\. ", body, re.M), f"step {n}"
    for style in ("`none`", "`own`", "`close`"):
        assert style in body
    assert "git worktree add" in body


def test_docs_migrate_guard_names_the_mix_task_for_elixir_projects():
    """Step 6: an Elixir project wires the guard as `mix buenzli.docs_check` (ExUnit or CI)."""
    migrate = text("docs-migrate")
    step6 = migrate[migrate.index("## 6. ") : migrate.index("## 7. ")]
    assert "buenzli docs check --root <git root>" in step6
    assert "mix buenzli.docs_check" in step6
    assert "ExUnit" in step6


def test_spec_upgrade_marks_the_drafted_table_and_names_spec_check():
    body = text("spec-upgrade")
    assert "drafted by the agent, unreviewed" in body
    assert "Screens, actors and data flow: not applicable: " in body
    assert "buenzli spec-check" in body and "--plan" in body
    assert "Flow: " in body and "SPEC-08" in body
    assert "git worktree add" in body


@pytest.mark.parametrize("name", NAMES)
def test_generic_text(name):
    body = text(name)
    # the home-path literal is split so the denylist scan does not match this file
    assert not re.search("(/ho" + "me/|/Us" + "ers/|[A-Z]:\\\\)", body), "a machine path"
    assert not re.search(r"\b[Pp]roject [AB]\b", body), "a project letter"
    assert not re.search(r"\b[\w/.-]+\.(ex|exs|go|kt|py|ts|js):\d+", body), "a file:line reference"


def test_the_stack_lists_the_skills_and_the_setup_items_name_them():
    doc = tomllib.loads((ROOT / "core" / "stack.toml").read_text(encoding="utf-8"))
    assert doc["skills"][: len(NAMES)] == [f"skills/{n}" for n in NAMES]
    fixes = {item["id"]: item.get("fix", "") for item in doc["setup"]}
    assert "agent-buenzli:docs-migrate" in fixes["docs"]
    assert "agent-buenzli:spec-upgrade" in fixes["spec_format"]
    for name in NAMES:
        assert (SKILLS / name / "SKILL.md").is_file()


def test_spec_upgrade_reads_spec_folders_as_the_folders_holding_specs():
    """spec_folders names folders such as docs/specs; a spec split into a folder is only in owner_list."""
    body = text("spec-upgrade")
    assert "`spec_folders` lists specs split" not in body
    assert "`spec_folders` list names the folders that hold specs" in body
    assert "appears in `owner_list`" in body


def test_specs_and_plans_are_picked_by_the_inventory_kind_not_by_folder_name():
    """I1: since M5 the inventory decides specs and plans by the [spec] globs; each docs entry carries
    that answer as `kind`, and both skills read it instead of a folder name."""
    upgrade = text("spec-upgrade")
    assert "the entries of its `docs` list with `kind` `spec`" in upgrade
    assert "the plans (the entries of its `docs` list with `kind` `plan`)" in upgrade
    migrate = text("docs-migrate")
    assert "Specs and plans are not touched here (the entries with `kind` `spec` or `plan`" in migrate
    for body in (upgrade, migrate):
        assert "directly in a `plans` folder" not in body
        assert "directly in a `specs` or `plans` folder" not in body
        assert "sit directly inside one of them" not in body


def test_a_spec_without_a_status_line_gets_one_inserted_with_the_owners_life_word():
    body = text("spec-upgrade")
    assert "insert the spec status line above line 1" in body
    assert "never replacing the title" in body
    assert "ask its life" in body
    # docs-migrate hands specs over instead of giving them a line without a life word
    handover = text("docs-migrate")
    assert "Specs and plans are not touched here" in handover and "left to `spec-upgrade`" in handover


def test_the_guard_is_green_after_docs_migrate_and_spec_upgrade_turns_specs_on():
    """docs check judges specs and plans only with [spec] choice = "playbook" (written by spec-upgrade)."""
    migrate = text("docs-migrate")
    assert "the specs left to `spec-upgrade`." not in migrate  # step 7 no longer accepts spec findings
    assert 'does not judge them until the project records `[spec] choice = "playbook"`' in migrate
    assert (
        migrate.count("keeps the wired guard red until the owner decides it")
        + migrate.count("keeps the guard red until the owner decides it")
        >= 2
    )  # steps 6 and 8
    upgrade = text("spec-upgrade")
    step5 = upgrade[upgrade.index("## 5. ") : upgrade.index("## 6. ")]
    assert step5.index('choice = "playbook"') < step5.index("buenzli docs check --root")
    assert "status_line" in step5 and "owner list" in step5


def test_record_renames_are_not_a_choice_and_the_map_extras_are_carried():
    """A kept file name would fail the guard's NNNN-<slug>.md name check (I1); the extras of the status map are carried (M31)."""
    migrate = text("docs-migrate")
    assert "keep them" not in migrate and "Ask two choices" not in migrate
    assert "so it is not a choice" in migrate
    step3 = migrate[migrate.index("## 3. ") : migrate.index("## 4. ")]
    assert "Only when the user chose" not in step3 and "docs/adr/" in step3
    step2 = migrate[migrate.index("## 2. ") : migrate.index("## 3. ")]
    for want in ("accepted-risk: true", '"Revisit if" trigger', "never invent one", "never copy that annotation text"):
        assert want in step2, want


def test_both_skills_give_the_decline_fallback_for_a_direct_request():
    assert "buenzli setup decline core.docs --root <git root>`)" in text("docs-migrate")
    assert "buenzli setup decline core.spec_format --root <git root>`)" in text("spec-upgrade")


M32 = (
    "If the branch `{b}` or its worktree already exists, stop and ask the owner: continue on it, "
    "or drop it first. Never reuse or delete it unasked."
)
ITEMS = {"docs-migrate": "core.docs", "spec-upgrade": "core.spec_format"}


@pytest.mark.parametrize("name", NAMES)
def test_stops_on_an_existing_branch_before_the_worktree(name):
    body = text(name)
    sentence = M32.format(b=name)
    assert sentence in body
    assert body.index(sentence) < body.index("git worktree add")


INVENTORY_STOP = (
    'An exit code other than 0 stops the skill (2 with "the inventory is incomplete" on stderr: '
    "the scan ran out of time or past its file cap): tell the user and plan nothing from that partial inventory."
)


@pytest.mark.parametrize("name", NAMES)
def test_stops_on_a_failed_inventory(name):
    # `buenzli docs inventory` exits 2 on a partial scan; both skills stop on it
    body = text(name)
    assert INVENTORY_STOP in body
    assert body.index("buenzli docs inventory") < body.index(INVENTORY_STOP)


@pytest.mark.parametrize("name", NAMES)
def test_hand_over_names_setup_reset(name):
    assert f"run `buenzli setup reset {ITEMS[name]} --root <git root>`" in text(name)


@pytest.mark.parametrize("name", ["docs-migrate", "spec-upgrade", "rules-migrate"])
def test_every_setup_reset_says_how_a_terminal_reaches_the_plugins_record(name):
    """Without `--data-dir` a command typed in a terminal leaves the plugin's decline store as it was."""
    lines = [line for line in text(name).splitlines() if "buenzli setup reset" in line]
    assert lines, name
    for line in lines:
        assert line.count("buenzli setup reset") == line.count(TERMINAL_RESET_NOTE), line


TERMINAL_RESET_NOTE = (
    " (typed in a terminal, add `--data-dir <plugin data folder>`; without it the command says that the "
    "plugin's record stays)"
)


def test_status_map_wording_uses_the_bare_word():
    assert "`status` through the status map, from the bare word the inventory printed" in text("docs-migrate")


# rules-migrate: the hand-copy offer's skill. Its own "Never" list, the commands, the rulings
# of what it removes, and the stops.
RM = "rules-migrate"
RM_NEVER = [
    "- Never push.",
    "- Never merge.",
    "- Never work on the main branch: every change is a commit on the branch `buenzli/rules-migrate` in its own worktree.",
    "- Never remove or change a line whose verdict is `own`, `foreign`, `unknown`, `unreadable` or `retired`, or any line outside a rule item (headings, prose, front matter); a `foreign` row that the owner called the same rule counts as `edited` here and in every step; deleting a file that step 2 leaves empty or holding only playbook lines (its `rest` is `playbook`) and dropping one of two blank lines that step 2 puts next to each other are no such changes either.",
    "- Never remove or change anything before the owner's yes on the comparison table.",
    "- Never overwrite a hand-written rule file: the generators refuse it, and a refusal stops the skill.",
]
RM_COMMANDS = [
    "buenzli rules compare --root <root> --json",
    "git worktree add",
    "buenzli fetch-rules --init --root <root>",
    "buenzli fetch-rules --root <root>",
    "mix deps.get",
    "mix buenzli.rules_sync",
    "buenzli explain codex post_edit",
    "buenzli setup decline core.hand_copy --root <root>",
    "buenzli setup reset core.hand_copy --root <root>",
]


def test_rules_migrate_frontmatter():
    fm = frontmatter(text(RM))
    assert fm.get("name") == RM
    assert fm.get("description", "").startswith(
        "Use when the user said yes to the agent-buenzli hand-copy offer (setup item core.hand_copy), "
        "or asks to switch hand-copied playbook rules to managed rules"
    )


def test_rules_migrate_carries_its_never_list_verbatim():
    lines = text(RM).splitlines()
    for line in RM_NEVER:
        assert line in lines, f"missing never line: {line}"


def test_rules_migrate_names_its_commands_and_steps():
    body = text(RM)
    for command in RM_COMMANDS:
        assert command in body, command
    for n in range(6):
        assert re.search(rf"^## {n}\. ", body, re.M), f"step {n}"


def test_rules_migrate_previews_before_the_question():
    step0 = _step(text(RM), 0)
    preview = (SKILLS / RM / "preview.md").read_text(encoding="utf-8")
    assert "read [preview.md](preview.md) beside this file and show the owner every point of it" in step0
    for needle in [
        "**Planned generated files:**",
        "**Collisions:**",
        "**Kept ids that also appear upstream:**",
        "**Delivery for one path:**",
        "buenzli explain codex post_edit < <payload file>",
        "The preview changes nothing in the project (in Codex it writes only the payload file, a temporary file outside it);"
        " steps 3 and 4 check the real files again.",
        "write the payload of step 4 for that path to a temp file outside the project",
    ]:
        assert needle in preview, needle
    assert step0.index("### Preview before the question") < step0.index("Ask one question for the whole table")


def test_rules_migrate_stops_on_an_existing_branch_and_a_failed_compare():
    body = text(RM)
    sentence = M32.format(b="buenzli/rules-migrate")
    assert sentence in body
    assert body.index(sentence) < body.index("git worktree add")
    assert "exit code other than 0 stops the skill" in body
    assert body.index("buenzli rules compare") < body.index("git worktree add")


def test_rules_migrate_removes_only_approved_items_by_their_extent():
    body = text(RM)
    for want in (
        "lines `no`..`end`",
        "bottom-up",
        "`covered`",
        "`edited`",
        "`foreign`",
        "`retired`",
        "`unknown`",
        "`own`",
        "`unreadable`",
        "`see`",
        "`generated_name`",
        "`project-<name>`",
        "front matter alone counts as empty",
    ):
        assert want in body, want


def test_rules_migrate_stops_on_the_generator_refusal_and_names_the_elixir_items():
    body = text(RM)
    assert "has no GENERATED header (a hand-written file)" in body
    for item in ("`elixir.package`", "`elixir.config`", "`elixir.rules`"):
        assert item in body, item
    # three commits, named
    for n in (1, 2, 3):
        assert f"commit {n}" in body


def test_rules_migrate_generic_text():
    body = text(RM)
    assert not re.search("(/ho" + "me/|/Us" + "ers/|[A-Z]:\\\\)", body), "a machine path"
    assert not re.search(r"\b[Pp]roject [AB]\b", body), "a project letter"
    assert not re.search(r"\b[\w/.-]+\.(ex|exs|go|kt|py|ts|js):\d+", body), "a file:line reference"


def test_the_hand_copy_item_names_rules_migrate():
    doc = tomllib.loads((ROOT / "core" / "stack.toml").read_text(encoding="utf-8"))
    assert "skills/rules-migrate" in doc["skills"]
    fixes = {item["id"]: item.get("fix", "") for item in doc["setup"]}
    assert "agent-buenzli:rules-migrate" in fixes["hand_copy"]
    assert (SKILLS / RM / "SKILL.md").is_file()


def test_rules_migrate_deletes_a_heading_only_file():
    body = text(RM)
    assert "Nothing left but Markdown headings, blank lines and front matter" in body
    assert "so does a file with only headings" in body


def test_rules_migrate_pins_the_approved_ref_and_names_the_duplicates():
    body = text(RM)
    step3 = body[body.index("## 3. ") : body.index("## 4. ")]
    assert "set `ref` in the new `buenzli.toml` to the `ref` of the compare report the owner approved" in step3
    assert "`repo` to its `repo`" in step3
    # I2: the folder BUENZLI_CHECKOUT read never reaches the committed config
    assert "never write `checkout`, or any other local path, into `buenzli.toml`" in step3
    assert "step 3 pins the project to the same `ref` and `repo`" in body
    assert "a project with no remote, or no `origin/HEAD`, is normal" in body
    assert "`android-testing.md` becomes `project-android-testing.md`" in body
    assert "every kept id that also appears in the generated files" in body
    # step 0 does not pass --ref by default
    assert "buenzli rules compare --root <root> --json\n" in body


def _step(body, n):
    return body[body.index(f"## {n}. ") : body.index(f"## {n + 1}. ")]


def test_rules_migrate_names_the_report_fields_it_reads():
    body = text(RM)
    assert "`root`, `repo`, `checkout`, `ref`, `sha`, `stacks`, `rows`, `files` and `generated_ids`" in body


def test_rules_migrate_configures_the_source_of_every_removed_row():
    # C1: a removed row's playbook file must be one the generator writes with the new config
    step3 = _step(text(RM), 3)
    for want in (
        "every removed row's `playbook_file`",
        "`stacks/<s>/modules/<x>.md` needs `<x>` in `[modules] <s>`",
        "`stacks/<s>/rules/<x>.md` needs `<s>` in `stacks`",
        "core-only row",
        "`[[elixir.files]]` entry whose `sources` name it",
        "Tell the owner the modules and files this adds before commit 2.",
    ):
        assert want in step3, want


def test_rules_migrate_checks_every_removed_id_after_generating():
    # C1: after generating, every removed id must be in generated_ids, else stop before commit 3
    step4 = _step(text(RM), 4)
    sentence = (
        "Then run `buenzli rules compare --root <root> --json` once more: every id removed in step 2 "
        "must be in its `generated_ids`."
    )
    assert sentence in step4
    assert "do not commit" in step4
    assert "each missing id with its `playbook_file`" in step4
    assert step4.index("mix buenzli.rules_sync") < step4.index(sentence) < step4.index("`rules-migrate: commit 3")


def test_rules_migrate_stops_when_the_project_name_exists():
    step2 = _step(text(RM), 2)
    assert "If `project-<name>` already exists in that folder, stop and ask the owner" in step2
    assert "never `git mv -f`" in step2


# rules-migrate: second compare failing, the modules entry, removal order, a kept retired id


def test_rules_migrate_step4_names_compare_exit_2():
    step4 = _step(text(RM), 4)
    sentence = (
        "If that compare exits non-zero, stop and do not commit: "
        "show the owner the error; the owner can drop the branch."
    )
    assert sentence in step4
    assert step4.index("once more: every id removed") < step4.index(sentence) < step4.index("`rules-migrate: commit 3")


def test_rules_migrate_step3_shows_modules_entry_form():
    step3 = _step(text(RM), 3)
    assert '[modules]\n<s> = ["<x>"]' in step3
    assert "the generated name is `<s>-<x>.md` (in an Elixir project `<x>.md`)" in step3


def test_rules_migrate_step2_order_bottom_up_then_delete():
    step2 = _step(text(RM), 2)
    sentence = (
        "Do every removal of a file first, then decide from what is left whether the file is deleted, renamed or kept."
    )
    assert sentence in step2
    assert step2.index("bottom-up") < step2.index(sentence) < step2.index("Nothing left but Markdown headings")


def test_rules_migrate_handover_names_kept_retired_duplicate():
    body = text(RM)
    step5 = body[body.index("## 5. ") :]
    assert "a kept `retired` id whose successor from `see` the generated files carry" in step5


def test_rules_migrate_file_is_a_path_under_the_rules_folder():
    step0 = _step(text(RM), 0)
    assert "`file` (its path under `.claude/rules`, a subfolder included: `playbook/ecto.md`;" in step0


def test_rules_migrate_deletes_a_file_whose_rest_is_playbook_text():
    body = text(RM)
    assert "and the counts `covered`, `edited`, `foreign`, `retired`, `unknown`, `own` and `other_lines`" in body
    assert "`rest`: what the file keeps once every `covered` and `edited` item is removed" in _step(body, 0)
    step2 = _step(body, 2)
    sentence = (
        "- Its `rest` is `none` or `playbook` (or would be without the removed `foreign` rows) and every one of its rows "
        "was removed: delete it (`git rm`); "
        "the playbook lines left in it (the playbook's source comment and notes) are text the generated file carries."
    )
    assert sentence in step2
    assert step2.index(sentence) < step2.index("Nothing left but Markdown headings")


# rules-migrate on a real project: the Elixir commit 2, own files at generated names, the globs


def test_rules_migrate_elixir_commit2_is_the_dependency_only():
    step3 = _step(text(RM), 3)
    assert (
        "Commit 2 holds the dependency line in `mix.exs` and `mix.lock` (run `mix deps.get`), never the Credo "
        "config or the baseline of the adopt skill: those follow after the merge, as the setup items offer them."
    ) in step3


def test_rules_migrate_checks_generated_names_before_commit2():
    step3 = _step(text(RM), 3)
    sentence = (
        "Before commit 2, list every name the new config generates and check `.claude/rules` for a file without a "
        "GENERATED header at that name (an own file, which compare does not list):"
    )
    assert sentence in step3
    assert "`git mv` it to `project-<name>`" in step3[step3.index(sentence) :]
    assert step3.index(sentence) < step3.index("`rules-migrate: commit 2, buenzli.toml`")


def test_rules_migrate_takes_paths_from_the_hand_copy():
    step3 = _step(text(RM), 3)
    assert (
        "the entry's `paths` are the globs of the hand copy's front matter when it had one (the project's own "
        "choice), else those of `buenzli.toml.example`"
    ) in step3


FETCH = (
    "Then run `git fetch origin` (a project without a remote skips it and branches from the local ma"
    "in branch) and compare the local `<main>` with `origin/<main>` (`git rev-list --left-right --co"
    "unt <main>...origin/<main>`): when the local branch has no commits the remote lacks, the base i"
    "s `origin/<main>`; when it has, tell the owner and branch from the tip the owner chooses. Never"
    " pull, push or reset the main branch yourself."
)


@pytest.mark.parametrize("name", ["docs-migrate", "spec-upgrade", "rules-migrate"])
def test_fetches_and_compares_main_before_the_worktree(name):
    body = text(name)
    assert FETCH in body
    assert body.index(FETCH) < body.index("git worktree add")
    assert f"-b {'buenzli/' if name == 'rules-migrate' else ''}{name} <base>" in body
    assert "<main branch>" not in body
    if name != "rules-migrate":
        # the fetch runs only after the owner's yes
        assert body.index("On a yes: find the main branch") < body.index(FETCH)


def test_spec_upgrade_commits_the_status_line_with_the_flow_section_per_spec():
    """spec-check --staged refuses a status line without a flow section, so no status-only commit."""
    body = text("spec-upgrade")
    assert "## 1. Status lines (one commit for all open specs)" not in body
    step1 = body[body.index("## 1. ") : body.index("## 2. ")]
    step2 = body[body.index("## 2. ") : body.index("## 3. ")]
    assert "no commit of its own" in step1 and "buenzli spec-check --staged" in step1
    assert "one commit per spec: its status line and its flow section together" in step2
    assert "status line and flow section" in step2


def test_the_files_of_a_folder_spec_need_a_status_line_and_an_index_needs_links():
    """The files of a folder spec need a status line, and an index needs its links."""
    assert "need a status line" in text("spec-upgrade")
    migrate = text("docs-migrate")
    assert "a backticked path does not count" in migrate
    step4 = migrate[migrate.index("## 4. ") : migrate.index("## 5. ")]
    assert "Markdown link" in step4


def test_spec_upgrade_names_the_section_of_a_project_without_a_ui():
    """With `[spec] ui = false` spec-check asks for SPEC-10, so the skill writes that section, not the flow one."""
    body = text("spec-upgrade")
    assert "`## Structure and boundaries`" in body
    assert "`Structure and boundaries: not applicable: <reason>`" in body
    assert "step 4 writes no `Flow:` lines" in body
    assert "the pre-commit gate at its end is still offered" in body


# find-faults: the brief that was tried (it finds more with nothing added), the step from the faults to their cause, and
# the hand-over that promises nothing about the rest.
FIND_FAULTS_BRIEF = (
    "Find faults that `<user>` can meet today: something wrong shown, something lost, something shown to a person "
    "who may not see it, something that does not work or says something untrue. Not style, not structure, not missing "
    "tests, and no security review beyond that."
)
FIND_FAULTS_CAUSE_FIELDS = [
    "Missing decision",
    "Faults it explains",
    "Places that decide it today",
    "What would make these faults impossible",
    "Against it",
]


def test_find_faults_has_frontmatter_and_generic_text():
    test_frontmatter_name_is_the_folder_and_a_description_is_given("find-faults")
    test_generic_text("find-faults")
    assert frontmatter(text("find-faults"))["description"].startswith("Use when ")


def test_find_faults_carries_the_tried_brief():
    body = text("find-faults")
    step2 = body[body.index("## 2. ") : body.index("## 3. ")]
    assert FIND_FAULTS_BRIEF in step2
    assert "open the code on both sides of each fault" in step2
    for slot in ("`<area>`", "`<commit>`", "`<user>`", "`<wanted>`"):
        assert slot in step2, slot
    assert "nothing added" in step2


def test_find_faults_and_the_process_ask_the_tried_question_about_limits():
    question = (
        "> Which limit, deadline or condition of the domain is written in more than one place, and do the places "
        "still agree? Search for them; give file and line, the difference, and what a user would see."
    )
    assert question in text("find-faults")
    assert question in (ROOT / "core/process/working-with-agents.md").read_text(encoding="utf-8")


def test_find_faults_asks_for_the_cause_before_the_hand_over():
    body = text("find-faults")
    step3 = body[body.index("## 3. ") : body.index("## 4. ")]
    for field in FIND_FAULTS_CAUSE_FIELDS:
        assert f"- **{field}:**" in step3, field
    assert "can the next change to this area make the same mistake again?" in step3
    assert '"no common cause" is a good result' in step3


def test_find_faults_promises_nothing_about_the_rest_and_changes_nothing():
    body = text("find-faults")
    step4 = body[body.index("## 4. ") :]
    assert '"This is what was found; it does not say that the rest is fine."' in step4
    assert "Before the yes: no edit, no commit, no issue" in step4


@pytest.mark.parametrize("name", sorted(p.parent.name for p in SKILLS.glob("*/SKILL.md")))
def test_a_skill_stays_whole_when_a_session_is_compacted(name):
    """Claude Code cuts a skill above about 20,000 characters then, from its end."""
    assert len(text(name)) < 20_000, "move a part into a file of its own beside SKILL.md"

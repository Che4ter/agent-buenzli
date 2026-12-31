"""What a developer does by hand in fresh_app_test.sh, one step a call: fresh_app.py <step> <args>.

The texts come from the documentation of the checkout and from the output of the generators, never
from here: a step fails when they no longer hold what it looks for.
"""

import json
import re
import sys
from pathlib import Path

LIVE_TESTS = Path("test/shop_web/live/note_live")
FIXTURE = "Shop.NotesFixtures.note_fixture(scope)"


def edit(path, *pairs):
    """Replaces each pair in the file at path; a text that is not there ends the run."""
    text = Path(path).read_text(encoding="utf-8")
    for old, new in pairs:
        if old not in text:
            sys.exit(f"{path} does not hold {old!r}")
        text = text.replace(old, new)
    Path(path).write_text(text, encoding="utf-8")


def found(pattern, text, what):
    match = re.search(pattern, text, re.DOTALL | re.MULTILINE)
    if not match:
        sys.exit(f"not found: {what}")
    return match[1]


def dependency(readme, url, tag):
    """The two dependencies of the package README's "Install", with this playbook's URL and tag."""
    block = found(r"```elixir\n# mix\.exs\n(.*?)```", Path(readme).read_text(encoding="utf-8"), "the dependency")
    block = re.sub(r'git: "[^"]*"', f'git: "{url}"', block).replace("v<version>", tag)
    # `depth: 1` needs a server that offers it; a file:// clone of a small repo has no use for it
    block = block.replace(", depth: 1", "")
    text = Path("mix.exs").read_text(encoding="utf-8")
    Path("mix.exs").write_text(
        re.sub(r"(defp deps do\n    \[\n)", lambda m: m[1] + block.rstrip() + ",\n", text, count=1), encoding="utf-8"
    )


def routes():
    """The routes `mix phx.gen.live` prints and those of the generated views, behind the login."""
    first = "UserLive.Settings, :edit\n"
    edit(
        "lib/shop_web/router.ex",
        (
            first,
            first
            + """      live "/notes", NoteLive.Index, :index
      live "/notes/new", NoteLive.Form, :new
      live "/notes/:id", NoteLive.Show, :show
      live "/notes/:id/edit", NoteLive.Form, :edit
      live "/board", NoteLive.Board
      live "/desk", NoteLive.Desk
      live "/change/:id", NoteLive.Change
""",
        ),
    )


def printed(output):
    """What the generators print to be done: the shared helper, the version column and its use."""
    text = Path(output).read_text(encoding="utf-8")
    helper = found(r"with --helper:\n\n(    defmodule .*?^    end\n)", text, "the shared helper")
    Path("lib/shop/messages.ex").write_text(re.sub(r"(?m)^    ", "", helper), encoding="utf-8")
    column = found(r"^ +(add :lock_version.*?)\n", text, "the migration of the version")
    field = found(r"^ +(field :lock_version.*?)\n", text, "the field of the version")
    lock = found(r"^ +(\|> optimistic_lock.*?)\n", text, "the lock of the changeset")
    update = found(r"Repo\.update\(changeset, (.*?)\)\n", text, "the option of the update")
    Path("priv/repo/migrations/20300101000000_add_version.exs").write_text(
        "defmodule Shop.Repo.Migrations.AddVersion do\n  use Ecto.Migration\n\n  def change do\n"
        f"    alter table(:notes) do\n      {column}\n    end\n  end\nend\n",
        encoding="utf-8",
    )
    edit(
        "lib/shop/notes/note.ex",
        ("field :title, :string\n", f"field :title, :string\n    {field}\n"),
        ("[:title]", "[:title, :lock_version]"),
        ("|> put_change(", f"{lock}\n    |> put_change("),
    )
    edit("lib/shop/notes.ex", ("|> Repo.update() do", f"|> Repo.update({update}) do"))
    edit(
        "config/config.exs",
        (
            "import Config\n",
            "import Config\n\n"
            + found(r"^ +(config :elixir, :time_zone_database, Tz\.\S+)", text, "the time zone database")
            + "\n",
        ),
    )
    edit("mix.exs", ("      {:phoenix, ", '      {:tz, "~> 0.28"},\n      {:phoenix, '))


def generated_tests():
    """Fills the skipped tests of the generated views in, as their placeholders ask."""
    skip = ("  @tag :skip\n", "")
    row = ('Notes.get_note!(scope, "replace-with-the-id")', FIXTURE)
    edit(LIVE_TESTS / "board_test.exs", skip, ("/replace-with-the-route", "/board"))
    edit(
        LIVE_TESTS / "desk_test.exs",
        skip,
        row,
        ("/replace-with-the-route", "/desk"),
        ('{"replace-with-an-id", "replace-with-another-id"}', f"{{{FIXTURE}.id, {FIXTURE}.id}}"),
        ('text of the first", %{conn: conn}', 'text of the first", %{conn: conn, scope: scope}'),
    )
    edit(
        LIVE_TESTS / "change_test.exs",
        skip,
        row,
        ('on the field", %{conn: conn} do', f'on the field", %{{conn: conn, scope: scope}} do\n    note = {FIXTURE}'),
        ('"/replace-with-the-route"', '"/change/#{note.id}"'),
    )


def documented_tests(document):
    """The project tests of TEST_SUPPORT.md that every project can take over."""
    text = Path(document).read_text(encoding="utf-8")
    Path("test/quality").mkdir(parents=True)
    for name in ("Ratchets", "ReferenceModules"):
        block = found(rf"```elixir\n(defmodule MyApp\.Quality\.{name}Test do.*?)```", text, f"the test {name}")
        block = block.replace("MyApp", "Shop").replace("my_app", "shop")
        block = block.replace("note_live/index.ex", "note_live/board.ex").replace(
            "shop/notes.ex", "shop/notes/archive.ex"
        )
        Path(f"test/quality/{name.lower()}_test.exs").write_text(block, encoding="utf-8")


def umbrella_paths():
    """The paths of the example config as an umbrella has them (adopt, steps 2 and 4)."""
    both = '"apps/shop/{0}/", "apps/shop_web/{0}/"'
    edit(
        "config/.credo.exs",
        ('"lib/shop_web/', '"apps/shop_web/lib/shop_web/'),
        ('"lib/shop/', '"apps/shop/lib/shop/'),
        ('"lib/"', both.format("lib")),
        ('"test/"', both.format("test")),
        ('"priv/repo/"', '"apps/shop/priv/repo/"'),
    )


def findings(report):
    """`<check> <file>` of each finding of a `mix credo --format json` report."""
    text = Path(report).read_text(encoding="utf-8")
    for line in sorted({f"{i['check']} {i['filename']}" for i in json.loads(text[text.index("{") :])["issues"]}):
        print(line)


STEPS = (dependency, routes, printed, generated_tests, documented_tests, umbrella_paths, findings)

if __name__ == "__main__":
    {step.__name__: step for step in STEPS}[sys.argv[1]](*sys.argv[2:])

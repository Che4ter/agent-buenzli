defmodule Buenzli.Credo.Common.EmbeddedPatternsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ControllerTemplates

  @moduletag :tmp_dir

  @templates ~w(a.html b.html c.html index.html show.html how.html f.html [x.html {a.html ].html
                a,b.html a-b.html ^.html ü.html ö.html x*.html parts/a.html parts/b.html parts/deep/a.html
                parts/deep/er/c.html partsa/a.html)

  # Phoenix finds the templates of `embed_templates` with `Path.wildcard/1`, so that is the oracle.
  @patterns [
    "*",
    "*.html",
    "parts/*",
    "{parts,partsa}/*",
    "**/a.html",
    "**/*",
    "parts/**/*",
    "parts/**",
    "p**/a*",
    "?.html",
    "[a-c]*",
    "[c-a]*",
    "[^a]*",
    "[]x]*",
    "[ü]*",
    "[ä-ü].html",
    "[x*",
    "[z-a]*",
    "{a,[b}*",
    "{a,[b,c]}*",
    "{index,[s]how,[e,f]}*",
    "a\\,b*",
    "x\\**",
    "./parts/*",
    "parts/../a*",
    "../here/a*",
    "a,b*",
    "a}*",
    ""
  ]

  defp globs(dir, pattern) do
    {:ok, ast} =
      Code.string_to_quoted(
        "defmodule A do\n  embed_templates #{inspect(pattern)}\nend",
        emit_warnings: false
      )

    [%{body: body}] = Calls.modules(ast, Aliases.aliases(ast))
    ControllerTemplates.globs(Path.join(dir, "a.ex"), Calls.own_body(body))
  end

  test "globs/2 matches the files that Path.wildcard/1 finds", %{tmp_dir: tmp} do
    dir = Path.join(tmp, "here")

    files =
      for name <- @templates do
        path = Path.join(dir, name <> ".heex")
        File.mkdir_p!(Path.dirname(path))
        File.write!(path, "")
        path
      end

    for pattern <- @patterns do
      found =
        for path <- Path.wildcard(Path.join(dir, pattern <> ".heex")),
            into: MapSet.new(),
            do: Path.expand(path)

      globs = globs(dir, pattern)

      assert Enum.filter(files, &ControllerTemplates.embeds?(globs, &1)) ==
               Enum.filter(files, &MapSet.member?(found, &1)),
             "pattern #{inspect(pattern)}"
    end
  end

  test "globs/2 reads a wildcard character in the name of the module's folder as written",
       %{tmp_dir: tmp} do
    globs = globs(Path.join(tmp, "a*[b]"), "parts/*")
    assert ControllerTemplates.embeds?(globs, Path.join(tmp, "a*[b]/parts/x.html.heex"))
    refute ControllerTemplates.embeds?(globs, Path.join(tmp, "axb/parts/x.html.heex"))
    refute ControllerTemplates.embeds?(globs, Path.join(tmp, "a-sibling[b]/parts/x.html.heex"))
  end

  # Path.wildcard/1 raises on these, so such a module does not compile; the check must not end the run.
  test "globs/2 of a pattern that is none does not raise", %{tmp_dir: dir} do
    for pattern <- [
          "{parts/a,b}*",
          "{a",
          "{a,b",
          "{a,{b,c}}*",
          "{",
          "a\\",
          "(",
          "[",
          "{{{{",
          "*{*"
        ] do
      assert [_] = globs(dir, pattern), inspect(pattern)
    end
  end

  test "embeds?/2 of a path that is no UTF-8", %{tmp_dir: dir} do
    refute ControllerTemplates.embeds?(globs(dir, "*"), Path.join(dir, <<255, ".html.heex">>))
  end
end

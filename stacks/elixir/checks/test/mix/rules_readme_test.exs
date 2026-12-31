defmodule Buenzli.RulesReadmeTest do
  @moduledoc """
  The README tables of the stack's `rules/` and `modules/` name each file with the globs of its
  frontmatter. What a project gets of them is tested in core/go/fetchrules (example_test.go).
  """
  use ExUnit.Case, async: true

  @stack_dir Path.expand("../../..", __DIR__)

  # `{file name, globs}` for each rule and module file of the playbook.
  defp playbook_files do
    for kind <- ["rules", "modules"],
        path <- Path.wildcard(Path.join([@stack_dir, kind, "*.md"])),
        Path.basename(path) != "README.md",
        do: {Path.basename(path), frontmatter_paths(path)}
  end

  defp frontmatter_paths(path) do
    case Regex.run(~r/\A---\n(.*?)\n---\n/s, File.read!(path)) do
      nil -> []
      [_, yaml] -> for [_, glob] <- Regex.scan(~r/^  - "([^"]*)"\s*$/m, yaml), do: glob
    end
  end

  # `{file name, globs}` of the "Loads on" column of a README table: the code spans outside
  # parentheses, up to the first ";". "always loaded" is no glob.
  defp readme_globs(readme) do
    for [_, name, cell] <-
          Regex.scan(~r/^\| `([\w-]+\.md)` \| (.*?) \|/m, File.read!(readme)),
        do: {name, cell_globs(cell)}
  end

  defp cell_globs("always loaded" <> _), do: []

  defp cell_globs(cell) do
    spans = cell |> String.replace(~r/\([^()]*\)/, "") |> String.split(";") |> hd()

    for [_, glob] <- Regex.scan(~r/`([^`]+)`/, spans), do: glob
  end

  test "the README tables name the globs of each source frontmatter" do
    listed =
      Enum.flat_map(["rules", "modules"], fn kind ->
        readme_globs(Path.join([@stack_dir, kind, "README.md"]))
      end)

    expected = for {name, globs} <- playbook_files(), do: {name, Enum.sort(globs)}

    assert length(expected) >= 20

    assert Enum.sort(for {name, globs} <- listed, do: {name, Enum.sort(globs)}) ==
             Enum.sort(expected)
  end

  # JS-15 is about `@source` paths, so its file has to load on the stylesheet it governs.
  test "the file with the stylesheet rule loads on the stylesheets" do
    assert "assets/css/**" in frontmatter_paths(Path.join(@stack_dir, "rules/assets-js.md"))
  end
end

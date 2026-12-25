defmodule Buenzli.BuenzliTomlExampleTest do
  @moduledoc """
  `buenzli.toml.example` names every rule file and module of the playbook with the
  globs of its source frontmatter (`my_app` written as `demo_app`), and `fetch-rules
  --elixir-config`, the only TOML reader, accepts it as it is.
  """
  use ExUnit.Case, async: true

  alias Buenzli.RulesSync
  alias Buenzli.RulesSync.Config

  @moduletag :tmp_dir

  @stack_dir Path.expand("../../..", __DIR__)
  @example Path.expand("../../buenzli.toml.example", __DIR__)
  @playbook Path.expand("../../../../..", __DIR__)

  # The decoded config of the example, read by the one TOML reader (`fetch-rules --elixir-config`
  # through `Config.load/3`) as a consumer's file would be.
  defp example_config(root) do
    File.cp!(@example, Path.join(root, "buenzli.toml"))
    assert {:ok, config} = Config.load(System.get_env("BUENZLI_BIN"), root, @playbook)
    config
  end

  defp example_files(root), do: Keyword.fetch!(example_config(root), :files)

  # `{output name, source path, globs}` for each rule and module file of the playbook.
  defp playbook_files do
    for kind <- ["rules", "modules"],
        path <- Path.wildcard(Path.join([@stack_dir, kind, "*.md"])),
        Path.basename(path) != "README.md" do
      {Path.basename(path), "stacks/elixir/#{kind}/#{Path.basename(path)}",
       frontmatter_paths(path)}
    end
  end

  defp frontmatter_paths(path) do
    case Regex.run(~r/\A---\n(.*?)\n---\n/s, File.read!(path)) do
      nil -> []
      [_, yaml] -> for [_, glob] <- Regex.scan(~r/^  - "([^"]*)"\s*$/m, yaml), do: glob
    end
  end

  test "lists every rule file and module, once, with its source path", %{tmp_dir: root} do
    listed = for {name, spec} <- example_files(root), do: {name, Keyword.fetch!(spec, :sources)}

    expected = for {name, source, _} <- playbook_files(), do: {name, [source]}

    assert length(expected) >= 20
    assert Enum.sort(listed) == Enum.sort(expected)
  end

  test "each entry carries the globs of its source frontmatter", %{tmp_dir: root} do
    by_name = Map.new(example_files(root))

    for {name, _source, globs} <- playbook_files() do
      expected = Enum.map(globs, &String.replace(&1, "my_app", "demo_app"))

      assert Keyword.get(Map.fetch!(by_name, name), :paths, []) == expected,
             "#{name}: paths differ from the frontmatter of its source"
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

    expected = for {name, _source, globs} <- playbook_files(), do: {name, Enum.sort(globs)}

    assert Enum.sort(for {name, globs} <- listed, do: {name, Enum.sort(globs)}) ==
             Enum.sort(expected)
  end

  # JS-15 is about `@source` paths, so its file has to load on the stylesheet it governs.
  test "the file with the stylesheet rule loads on the stylesheets" do
    assert "assets/css/**" in frontmatter_paths(Path.join(@stack_dir, "rules/assets-js.md"))
  end

  test "the example builds with the documented dependency layout (subdir only, full checkout)", %{
    tmp_dir: root
  } do
    File.write!(
      Path.join(root, "mix.lock"),
      ~s(%{"buenzli_elixir": {:git, "file:///x", "#{String.duplicate("c", 40)}", []},}\n)
    )

    deps_paths = [buenzli_elixir: Path.join(@stack_dir, "checks")]

    assert {:ok, files} =
             RulesSync.build(
               root: root,
               config: [files: example_files(root)],
               deps_paths: deps_paths,
               edits: []
             )

    assert map_size(files) == length(playbook_files()) + 1
    assert Map.has_key?(files, ".claude/rules/digest.md")
  end
end

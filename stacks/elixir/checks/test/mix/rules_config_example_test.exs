defmodule PhoenixGuardrails.RulesConfigExampleTest do
  @moduledoc """
  `rules.config.exs.example` names every rule file and module of the playbook with the
  globs of its source frontmatter, and the `rules_sync` task accepts it as it is.
  """
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.RulesSync

  @moduletag :tmp_dir

  @stack_dir Path.expand("../../..", __DIR__)
  @example Path.expand("../../rules.config.exs.example", __DIR__)

  defp example_files do
    {config, _} = Code.eval_file(@example)
    Keyword.fetch!(config, :files)
  end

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

  test "lists every rule file and module, once, with its source path" do
    listed = for {name, spec} <- example_files(), do: {name, Keyword.fetch!(spec, :sources)}

    expected = for {name, source, _} <- playbook_files(), do: {name, [source]}

    assert length(expected) >= 20
    assert Enum.sort(listed) == Enum.sort(expected)
  end

  test "each entry carries the globs of its source frontmatter" do
    by_name = Map.new(example_files())

    for {name, _source, globs} <- playbook_files() do
      assert Keyword.get(Map.fetch!(by_name, name), :paths, []) == globs,
             "#{name}: paths differ from the frontmatter of its source"
    end
  end

  test "the example builds with the documented sparse dependency layout", %{tmp_dir: root} do
    File.write!(
      Path.join(root, "mix.lock"),
      ~s(%{"phoenix_guardrails": {:git, "file:///x", "#{String.duplicate("c", 40)}", []},}\n)
    )

    deps_paths = [phoenix_guardrails: Path.join(@stack_dir, "checks")]

    assert {:ok, files} =
             RulesSync.build(
               root: root,
               config: [files: example_files()],
               deps_paths: deps_paths,
               edits: []
             )

    assert map_size(files) == length(playbook_files()) + 1
    assert Map.has_key?(files, ".claude/rules/digest.md")
  end
end

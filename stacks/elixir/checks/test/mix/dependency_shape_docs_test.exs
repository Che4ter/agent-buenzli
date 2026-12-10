defmodule Buenzli.DependencyShapeDocsTest do
  @moduledoc """
  The Elixir floor and the documented dependency shape (a `subdir:` git dependency, no
  `sparse:`, so the checkout holds `core/`) match the code and the adopt skill.
  """
  use ExUnit.Case, async: true

  @floor "~> 1.20"
  @checks_dir Path.expand("../..", __DIR__)
  @stack_dir Path.expand("..", @checks_dir)

  defp read!(path), do: File.read!(path)

  test "mix.exs requires the Elixir floor the README and the adopt skill state" do
    assert Mix.Project.config()[:elixir] == @floor
    assert read!(Path.join(@checks_dir, "mix.exs")) =~ ~s(elixir: "#{@floor}")
    assert read!(Path.join(@checks_dir, "README.md")) =~ "Elixir `#{@floor}`"
    assert read!(Path.join(@stack_dir, "skills/adopt/SKILL.md")) =~ @floor
  end

  test "the README dependency is a subdir git dependency without sparse" do
    readme = read!(Path.join(@checks_dir, "README.md"))
    [_, snippet] = Regex.run(~r/\{:buenzli_elixir,(.*?)runtime: false\}/s, readme)

    assert snippet =~ ~s(subdir: "stacks/elixir/checks")
    refute snippet =~ "sparse:"
  end

  test "the example config and the adopt skill give no sparse dependency" do
    for path <- [
          Path.join(@checks_dir, "buenzli.toml.example"),
          Path.join(@stack_dir, "skills/adopt/SKILL.md")
        ] do
      text = read!(path)
      refute text =~ ~r/\bsparse:\s*"/, "#{path} still shows a sparse: dependency"
    end
  end
end

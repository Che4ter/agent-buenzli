defmodule Buenzli.RulesSync.GeneratorsCompareTest do
  # The two generators (`mix buenzli.rules_sync` and `buenzli fetch-rules`) stay separate
  # code. This test renders one synthetic rule through both and pins how their output differs.
  use ExUnit.Case, async: true

  alias Buenzli.RulesSync
  alias Buenzli.RulesSync.Config
  alias Buenzli.TomlFixture

  @moduletag :tmp_dir

  @fixture Path.expand("../fixtures/generators_compare", __DIR__)
  @golden Path.join(@fixture, "differences.txt")

  @toml """
  stacks = ["elixir"]
  core = true
  otp_app = "demo_app"
  """

  test "one rule rendered by both generators differs only as the golden says", %{tmp_dir: root} do
    playbook = Path.join(root, "deps/buenzli_elixir")

    sha =
      TomlFixture.checkout!(
        playbook,
        TomlFixture.tree(Path.join(@fixture, "core")) |> under("core")
      )

    TomlFixture.lock!(root, sha)
    TomlFixture.write_toml!(root, @toml)

    assert {:ok, {out, status}} =
             Config.fetch_rules(
               System.get_env("BUENZLI_BIN"),
               root,
               playbook,
               ["--checkout", playbook, "--sha", sha],
               stderr_to_stdout: true
             )

    assert status == 0, out
    by_fetch_rules = File.read!(Path.join(root, ".claude/rules/core-demo.md"))

    config = [
      files: [
        {"demo.md", sources: ["core/rules/core-demo.md"], paths: ["lib/demo_app/**", "test/**"]}
      ]
    ]

    assert {:ok, files} = RulesSync.build(root: root, config: config, deps_paths: [], edits: [])
    by_mix = Map.fetch!(files, ".claude/rules/demo.md")

    assert diff(strip_header(by_fetch_rules), strip_header(by_mix)) == File.read!(@golden),
           "the generators drifted apart: update the golden only with a reason in the CHANGELOG"
  end

  defp under(files, dir), do: Map.new(files, fn {rel, text} -> {Path.join(dir, rel), text} end)

  defp strip_header(text) do
    String.replace(text, ~r/<!-- GENERATED v\d+ by [^\n]*\n(?:[^\n]*\n)*?-->\n/, "",
      global: false
    )
  end

  # One line per difference: `- ` only in the fetch-rules output, `+ ` only in the mix output.
  defp diff(fetch_rules, mix) do
    fetch_rules
    |> String.split("\n")
    |> List.myers_difference(String.split(mix, "\n"))
    |> Enum.flat_map(fn
      {:eq, _} -> []
      {:del, lines} -> Enum.map(lines, &"- #{inspect(&1)}\n")
      {:ins, lines} -> Enum.map(lines, &"+ #{inspect(&1)}\n")
    end)
    |> Enum.join()
  end
end

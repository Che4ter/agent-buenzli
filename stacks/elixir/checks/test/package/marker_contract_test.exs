defmodule PhoenixGuardrails.Package.MarkerContractTest do
  # The marker contract (CLAUDE.md, "Marker grammar"): checks read `<name>-ok:`
  # markers only through `PhoenixGuardrails.Credo.Common.marked?/3` (or
  # `marked_between?/4`), so the grammar lives in one place.
  use ExUnit.Case, async: true

  # Every module of the package (checks, ratchets, generators, tasks), not only the
  # Credo checks: a ratchet or task that reads a marker follows the same grammar.
  @lib Path.expand("../../lib", __DIR__)
  @markers Path.join(@lib, "phoenix_guardrails/credo/common/markers.ex")

  test "no module other than Common.Markers compiles its own -ok: marker pattern" do
    offenders =
      for file <- Path.wildcard(Path.join(@lib, "**/*.ex")),
          file != @markers,
          pattern <- marker_patterns(file),
          do: "#{Path.relative_to(file, @lib)}: #{inspect(pattern)}"

    assert offenders == [], "use Common.marked?/3 instead of: #{Enum.join(offenders, "; ")}"
  end

  # Regex literals (`~r`) and `Regex.compile/1,2` arguments whose text names a marker.
  defp marker_patterns(file) do
    {:ok, ast} = file |> File.read!() |> Code.string_to_quoted()

    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:sigil_r, _, [{:<<>>, _, parts}, _]} = node, acc ->
          {node, collect(parts, acc)}

        {{:., _, [{:__aliases__, _, [:Regex]}, fun]}, _, [arg | _]} = node, acc
        when fun in [:compile, :compile!] ->
          {node, collect([arg], acc)}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp collect(parts, acc) do
    text = parts |> Enum.filter(&is_binary/1) |> Enum.join()
    if String.contains?(text, "-ok"), do: [text | acc], else: acc
  end
end

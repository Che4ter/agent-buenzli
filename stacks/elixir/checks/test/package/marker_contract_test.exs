defmodule Buenzli.Package.MarkerContractTest do
  # The marker contract (CLAUDE.md, "Marker grammar"): checks read `<name>-ok:`
  # markers only through `Buenzli.Credo.Common.marked?/3` (or
  # `marked_between?/4`), so the grammar lives in one place.
  use ExUnit.Case, async: true

  # Every module of the package (checks, ratchets, generators, tasks), not only the
  # Credo checks: a ratchet or task that reads a marker follows the same grammar.
  @lib Path.expand("../../lib", __DIR__)
  @markers Path.join(@lib, "buenzli/credo/common/markers.ex")

  test "the excluded module is where the grammar lives" do
    assert File.regular?(@markers)
  end

  test "no module other than Common.Markers compiles its own -ok: marker pattern" do
    offenders =
      for file <- Path.wildcard(Path.join(@lib, "**/*.ex")),
          file != @markers,
          pattern <- marker_patterns(file),
          do: "#{Path.relative_to(file, @lib)}: #{inspect(pattern)}"

    assert offenders == [], "use Common.marked?/3 instead of: #{Enum.join(offenders, "; ")}"
  end

  test "a check with marker_aliases: passes them at every marker read" do
    files =
      for file <- Path.wildcard(Path.join(@lib, "buenzli/credo/*.ex")),
          source = File.read!(file),
          source =~ "marker_aliases:",
          do: {Path.relative_to(file, @lib), Code.string_to_quoted!(source)}

    assert files != []

    offenders =
      for {file, ast} <- files, {line, args} <- marker_reads(ast), not aliases?(args) do
        "#{file}:#{line}"
      end

    assert offenders == [], "pass aliases: here: #{Enum.join(offenders, ", ")}"
  end

  defp marker_reads(ast) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {{:., _, [_module, fun]}, meta, args} = node, acc
        when fun in [:marked?, :marked_between?] ->
          {node, [{meta[:line], args} | acc]}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp aliases?(args) do
    opts = List.last(args)
    Keyword.keyword?(opts) and Keyword.has_key?(opts, :aliases)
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

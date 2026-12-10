defmodule Buenzli.Credo.Common.Anchors do
  @moduledoc false

  # Where `mix format` keeps a comment that sits inside a multi-line expression.
  #
  # The formatter keeps a comment in place only before an element that has a comment
  # slot: an expression of a block, a call argument (`with`, `case`, `for` clauses too), a
  # list, keyword, map or tuple item, a `->` clause and its body, a pipe stage and the
  # parts of `when`. A comment anywhere else (inside a binary operator chain such as `and`
  # or `==`, the right side of `=` or `<-`, a dot call) is moved above the innermost
  # element that holds it; a keyword pair's element starts at its key (`where:` on a line
  # of its own), a pipe stage at its `|>`. So the marker of a hit inside such an element can only sit above the
  # element: `anchor/2` names that line. Only lines that hold code of the element count:
  # the text of a string or a `~H` template is not code, a marker above a function never
  # reaches into its template.

  @slot_operators [:|>, :when, :->]
  @block_keys [:do, :else, :after, :rescue, :catch]

  @doc """
  The line above which the formatter puts a comment written on `line`, when that is not
  `line` itself; `nil` otherwise, and for source that does not parse. `lines` are the
  `{number, text}` lines of the whole file.
  """
  @spec anchor([{pos_integer(), String.t()}], pos_integer()) :: pos_integer() | nil
  def anchor(lines, line), do: lines |> anchors() |> Map.get(line)

  # A file without any comment needs no parse. Otherwise the map of the last file is
  # kept in the calling process: Credo runs checks concurrently, so each process that asks
  # about a file parses it once.
  defp anchors(lines) do
    # the full 32-bit hash range plus the line count, so two files rarely share a key
    key = {length(lines), :erlang.phash2(lines, 4_294_967_296)}

    case Process.get(__MODULE__) do
      {^key, map} ->
        map

      _other ->
        map = if marker_text?(lines), do: build(lines), else: %{}

        Process.put(__MODULE__, {key, map})
        map
    end
  end

  # Every marker (aliases included) is a comment: a file without `#` has none.
  defp marker_text?(lines),
    do: Enum.any?(lines, fn {_no, text} -> String.contains?(text, "#") end)

  defp build(lines) do
    source = Enum.map_join(lines, "\n", fn {_no, text} -> text end)

    case Code.string_to_quoted(source,
           token_metadata: true,
           columns: true,
           emit_warnings: false,
           # literals (atoms, strings, numbers, keyword keys, lists, 2-tuples) get positions
           literal_encoder: &{:ok, {:__block__, &2, [&1]}}
         ) do
      {:ok, ast} -> to_map(ast, Map.new(lines))
      _error -> %{}
    end
  end

  # Every element with a comment slot, as the list of code lines it holds.
  defp elements(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn node, acc -> {node, slot_children(node) ++ acc} end)

    acc
  end

  # The body of a `do`/`else`/`after`/`rescue`/`catch` block keeps its own comments. The
  # keyword form (`do: x, else:` with the value on the next line) is a keyword pair: the
  # formatter moves a comment before its value above the key, so the value has no slot.
  defp slot_children({{:__block__, meta, [key]}, body}) when key in @block_keys do
    if meta[:format] == :keyword, do: [], else: [body]
  end

  defp slot_children({key, body}) when key in @block_keys, do: [body]
  defp slot_children({:__block__, _meta, exprs}) when is_list(exprs), do: exprs
  defp slot_children({:->, _meta, [left, body]}) when is_list(left), do: [body | left]
  defp slot_children({op, _meta, args}) when op in @slot_operators and is_list(args), do: args
  defp slot_children({:%{}, _meta, pairs}) when is_list(pairs), do: pairs
  defp slot_children({:{}, _meta, items}) when is_list(items), do: items
  defp slot_children({:., _meta, _args}), do: []

  defp slot_children({name, _meta, args}) when is_atom(name) and is_list(args) do
    if operator?(name, length(args)), do: [], else: args
  end

  defp slot_children({{:., _, _}, _meta, args}) when is_list(args), do: args
  defp slot_children(list) when is_list(list), do: list
  defp slot_children(_node), do: []

  defp operator?(name, 1), do: Macro.operator?(name, 1)
  defp operator?(name, 2), do: Macro.operator?(name, 2)
  defp operator?(_name, _arity), do: false

  # Line => the first line of the innermost element that starts before the line's first
  # token and reaches the line, for each line that holds code and starts no element.
  defp to_map(ast, texts) do
    spans = for element <- elements(ast), span = span(element, texts), span != nil, do: span
    starts = MapSet.new(spans, fn {start, _last} -> start end)
    code = ast |> positions() |> MapSet.new(fn {line, _col} -> line end)

    spans
    |> Enum.reduce(%{}, &innermost(&1, &2, texts))
    |> Enum.filter(fn {line, _start} ->
      line in code and not MapSet.member?(starts, line_start(line, texts))
    end)
    |> Map.new(fn {line, {first, _col}} -> {line, first} end)
  end

  # Records `start` for each line of the span that begins after it.
  defp innermost({{first, _col} = start, last}, acc, texts) do
    first..last//1
    |> Enum.filter(&(start < line_start(&1, texts)))
    |> Enum.reduce(acc, fn line, acc -> Map.update(acc, line, start, &max(&1, start)) end)
  end

  # `{line, column}` (in characters, as the parser counts) of a line's first token; on a
  # line that opens with `|>`, of the stage after it.
  defp line_start(line, texts) do
    text = Map.get(texts, line, "")
    rest = String.trim_leading(text)

    rest =
      if String.starts_with?(rest, "|>"),
        do: String.trim_leading(String.slice(rest, 2..-1//1)),
        else: rest

    {line, String.length(text) - String.length(rest) + 1}
  end

  # `{start, last line}` of an element (a keyword pair starts at its key, which carries a
  # position like every literal).
  defp span(element, _texts) do
    case positions(element) do
      [] -> nil
      positions -> {Enum.min(positions), positions |> Enum.map(&elem(&1, 0)) |> Enum.max()}
    end
  end

  defp positions(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {_name, meta, _args} = node, acc when is_list(meta) -> {node, meta_positions(meta, acc)}
        node, acc -> {node, acc}
      end)

    acc
  end

  defp meta_positions(meta, acc) do
    [meta, meta[:closing], meta[:end]]
    |> Enum.filter(&(is_list(&1) and is_integer(&1[:line]) and is_integer(&1[:column])))
    |> Enum.reduce(acc, fn m, acc -> [{m[:line], m[:column]} | acc] end)
  end
end

defmodule PhoenixGuardrails.Credo.Common.Heex do
  @moduledoc false
  # HEEx text extraction: the ~H sigils of a source file, comment blanking, attribute masking.

  @doc """
  `{first_line, text}` per HEEx body of a source file: a whole `.heex` file, or each `~H`
  sigil of an `.ex` file. HEEx comments (`<%!-- … --%>`) are blanked out, byte offsets kept.
  """
  def heex_texts(%Credo.SourceFile{filename: filename} = source_file),
    do:
      heex_texts(
        filename,
        Credo.SourceFile.source(source_file),
        &Credo.SourceFile.ast/1,
        source_file
      )

  @doc false
  # `heex_texts/1` for a plain `filename` and `source` string (no Credo source file): the `.ex`
  # AST is parsed here, and a source that does not parse has no `~H` text.
  def heex_texts(filename, source) when is_binary(filename) and is_binary(source) do
    parse = fn _ ->
      case Code.string_to_quoted(source, columns: false) do
        {:ok, ast} -> ast
        _ -> nil
      end
    end

    heex_texts(filename, source, parse, nil)
  end

  defp heex_texts(filename, source, ast_fun, ast_arg) do
    texts =
      if String.ends_with?(filename, ".heex") do
        [{1, source}]
      else
        {_ast, acc} = ast_fun.(ast_arg) |> Macro.prewalk([], &collect_sigil/2)
        Enum.reverse(acc)
      end

    Enum.map(texts, fn {first, text} ->
      {first, text |> blank_heex_comments() |> blank_html_comments()}
    end)
  end

  @doc """
  `<%!-- … --%>` is not rendered: its text is blanked (byte offsets and newlines kept), so a
  tag or attribute written inside it is never scanned. Markers are read from the source lines,
  not from this text. For a check that reads a `~H` sigil itself instead of `heex_texts/1`.
  """
  def blank_heex_comments(text) do
    Regex.replace(~r/<%!--.*?--%>/s, text, fn comment ->
      for(<<byte <- comment>>, into: "", do: blank(byte))
    end)
  end

  @doc """
  `<!-- … -->` is sent to the browser but never acts: its text is blanked (byte offsets and
  newlines kept), so a commented-out tag is not scanned.
  """
  def blank_html_comments(text) do
    Regex.replace(~r/<!--.*?-->/s, text, fn comment ->
      for(<<byte <- comment>>, into: "", do: blank(byte))
    end)
  end

  defp collect_sigil({:sigil_H, meta, [{:<<>>, _, parts}, _]} = node, acc) do
    {node, [{first_line(meta), sigil_text(parts)} | acc]}
  end

  defp collect_sigil(node, acc), do: {node, acc}

  @doc false
  # The line a sigil's text starts on: a heredoc sigil (`"""` or `'''`) starts it on the line
  # below the sigil.
  def first_line(meta),
    do: (meta[:line] || 1) + if(meta[:delimiter] in [~s("""), "'''"], do: 1, else: 0)

  @doc false
  # The text of a sigil's parts. A part that is not a binary (an interpolation of a lowercase
  # sigil) is replaced by blanks of its printed code, newlines kept, so the lines after it
  # hold; the width is not reproduced (`Macro.to_string/1` is not the source text). `~H` has
  # no Elixir interpolation, so for HEEx every part is a binary and this is not reached.
  def sigil_text(parts), do: Enum.map_join(parts, "", &sigil_part/1)

  defp sigil_part(part) when is_binary(part), do: part

  defp sigil_part(part),
    do: for(<<byte <- Macro.to_string(part)>>, into: "", do: blank(byte))

  @doc """
  The attribute list of the tag whose name ends at byte offset `from` of a HEEx `text`, up
  to its closing `>`, with the content of quotes and braces blanked out (same byte offsets,
  newlines kept), so a scan for an attribute name does not match inside a value.
  """
  @spec heex_masked_attrs(String.t(), non_neg_integer()) :: String.t()
  def heex_masked_attrs(text, from) do
    rest = binary_part(text, from, byte_size(text) - from)
    mask_attrs(rest, nil, 0, [])
  end

  defp mask_attrs(<<>>, _quote, _depth, acc), do: join_masked(acc)
  defp mask_attrs(<<?>, _::binary>>, nil, 0, acc), do: join_masked(acc)

  defp mask_attrs(<<c, rest::binary>>, nil, 0, acc) when c in [?", ?'],
    do: mask_attrs(rest, c, 0, [<<c>> | acc])

  defp mask_attrs(<<c, rest::binary>>, q, depth, acc) when is_integer(q) and c == q,
    do: mask_attrs(rest, nil, depth, [<<c>> | acc])

  defp mask_attrs(<<?{, rest::binary>>, nil, depth, acc),
    do: mask_attrs(rest, nil, depth + 1, [" " | acc])

  defp mask_attrs(<<?}, rest::binary>>, nil, depth, acc) when depth > 0,
    do: mask_attrs(rest, nil, depth - 1, [" " | acc])

  defp mask_attrs(<<c, rest::binary>>, q, depth, acc) when q != nil or depth > 0,
    do: mask_attrs(rest, q, depth, [blank(c) | acc])

  defp mask_attrs(<<c, rest::binary>>, q, depth, acc),
    do: mask_attrs(rest, q, depth, [<<c>> | acc])

  defp join_masked(acc), do: acc |> Enum.reverse() |> IO.iodata_to_binary()

  defp blank(?\n), do: "\n"
  defp blank(_), do: " "

  @doc "Source line of byte offset `pos` in a HEEx `text` that starts at line `first`."
  def heex_line_at(first, text, pos),
    do: first + length(String.split(binary_part(text, 0, pos), "\n")) - 1
end

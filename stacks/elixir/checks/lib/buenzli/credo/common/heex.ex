defmodule Buenzli.Credo.Common.Heex do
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
      # `string_to_quoted` raises on text that is not UTF-8.
      with true <- String.valid?(source),
           {:ok, ast} <- Code.string_to_quoted(source, columns: false) do
        ast
      else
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
        ast_arg |> ast_fun.() |> sigil_texts()
      end

    Enum.map(texts, fn {first, text} ->
      {first, blank_comments(text)}
    end)
  end

  @doc false
  # `{first_line, text}` per `~H` sigil of an AST, comments kept.
  def sigil_texts(ast) do
    {_ast, acc} = Macro.prewalk(ast, [], &collect_sigil/2)
    Enum.reverse(acc)
  end

  @doc "`blank_heex_comments/1`, then `blank_html_comments/1`."
  def blank_comments(text), do: text |> blank_heex_comments() |> blank_html_comments()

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
  def heex_masked_attrs(text, from),
    do: text |> mask_attrs(from, byte_size(text), []) |> Enum.reverse() |> IO.iodata_to_binary()

  defp mask_attrs(_text, pos, stop, acc) when pos >= stop, do: acc

  defp mask_attrs(text, pos, stop, acc) do
    case :binary.at(text, pos) do
      ?> ->
        acc

      q when q in [?", ?'] ->
        close = find(text, <<q>>, pos + 1, stop)

        mask_attrs(text, close + 1, stop, [
          slice(text, close, close + 1),
          blanks(text, pos + 1, close),
          <<q>> | acc
        ])

      ?{ ->
        {_code_end, next} = code_end(text, pos + 1, :brace, stop)
        mask_attrs(text, next, stop, [blanks(text, pos, next) | acc])

      c ->
        mask_attrs(text, pos + 1, stop, [<<c>> | acc])
    end
  end

  defp blanks(text, from, to),
    do: for(<<byte <- slice(text, from, to)>>, into: "", do: blank(byte))

  @doc """
  Byte offset of the `>` that closes the opening tag at offset `at` (its `<`) of `text`, the size
  of `text` for an unclosed tag. A `>` in a quoted value or in an expression closes nothing.
  """
  @spec tag_end(String.t(), non_neg_integer()) :: non_neg_integer()
  def tag_end(text, at), do: at + byte_size(heex_masked_attrs(text, at))

  @doc """
  `{start, stop}`, the byte offsets of the body of the `name` element whose name ends at
  `from`: after its opening tag, up to its closing tag (same-named elements inside are
  counted). `nil` for a self-closing or unclosed tag.
  """
  @spec element_body(String.t(), String.t(), non_neg_integer()) ::
          {non_neg_integer(), non_neg_integer()} | nil
  def element_body(text, name, from) do
    masked = heex_masked_attrs(text, from)
    start = from + byte_size(masked) + 1

    if start <= byte_size(text) and not String.ends_with?(masked, "/") do
      name = Regex.escape(name)

      ~r/<#{name}(?![\w.:-])|<\/#{name}\s*>/
      |> Regex.scan(text, return: :index, offset: start)
      |> Enum.reduce_while(1, &depth_step(text, start, &1, &2))
      |> case do
        {_, _} = body -> body
        _unclosed -> nil
      end
    end
  end

  defp depth_step(text, start, [{at, len}], depth) do
    cond do
      binary_part(text, at + 1, 1) != "/" ->
        self_closing? = String.ends_with?(heex_masked_attrs(text, at + len), "/")
        {:cont, if(self_closing?, do: depth, else: depth + 1)}

      depth == 1 ->
        {:halt, {start, at}}

      true ->
        {:cont, depth - 1}
    end
  end

  @doc """
  The Elixir expressions of a HEEx `text` (comments already blanked by `heex_texts/1`):
  `{offset, kind, code}` per body interpolation `{...}` (`:body`), EEx tag `<%= ... %>` or
  `<% ... %>` (`:eex`, the `=` dropped, `<%# %>` left out) and attribute value
  `name={...}` (`:attr`, spaces around `=` allowed), with `offset` the byte offset of its
  opening `{` or `<%`, in source order. Not code: quoted attribute values, bare `{...}`
  attribute parts (spreads), `{...}` in the body of a tag with `phx-no-curly-interpolation`
  and everything but EEx tags in `<script>` and `<style>` bodies. Inside an expression,
  strings, charlists, char literals (`?{`) and sigils (every delimiter, heredocs included)
  are skipped when looking for its end, and a `#` comment runs to its line end (or to `%>`
  in an EEx tag). Comments (`<%!-- --%>`, `<%# %>`, `<!-- -->`), text and unquoted
  attribute values are never code. Total: any input yields a list.

  With `spreads: true` the bare `{...}` attribute parts are listed too, as `:spread`
  (`<div {@rest}>`): code that reads assigns, though it is no attribute value.
  """
  @spec heex_expressions(String.t(), keyword()) :: [
          {non_neg_integer(), :body | :eex | :attr | :spread, String.t()}
        ]
  def heex_expressions(text, opts \\ []) when is_binary(text) do
    expressions = text |> scan(0, :normal, byte_size(text), []) |> Enum.reverse()

    if Keyword.get(opts, :spreads, false),
      do: expressions,
      else: Enum.reject(expressions, &match?({_, :spread, _}, &1))
  end

  @doc """
  The AST of one `heex_expressions/2` entry, `nil` when its code does not parse. An EEx tag
  that opens a block (`<%= if ok? do %>`) parses once closed with `end`. `line` is the file's
  line of the expression (`heex_line_at/3`), which its nodes carry: an alias lookup
  (`Calls.call_of/2`, `Aliases.full_name/3`) goes by line.
  """
  @spec expression_ast(:body | :eex | :attr | :spread, String.t(), pos_integer()) ::
          Macro.t() | nil
  def expression_ast(kind, code, line \\ 1) do
    case parse(code, line) do
      nil when kind == :eex -> parse(code <> "\nend", line)
      ast -> ast
    end
  end

  # Parser warnings (an empty `fn f ->` clause once closed) would reach the consumer's Credo
  # output, once per check that parses the expression.
  defp parse(code, line) do
    case Code.string_to_quoted(code, line: line, emit_warnings: false) do
      {:ok, ast} -> ast
      {:error, _} -> nil
    end
  end

  # Modes: :normal (tags, `{...}` and EEx), :no_curly (tags and EEx), :raw (EEx only).
  defp scan(_text, pos, _mode, stop, acc) when pos >= stop, do: acc

  defp scan(text, pos, mode, stop, acc) do
    case comment_close(text, pos, stop) do
      # Comments are text, never code: an apostrophe in one opens no charlist.
      {close, open_len} ->
        scan(text, after_match(text, close, pos + open_len, stop), mode, stop, acc)

      nil ->
        scan_code(text, pos, mode, stop, acc)
    end
  end

  defp comment_close(text, pos, stop) do
    cond do
      at?(text, pos, stop, "<%!--") -> {"--%>", 5}
      at?(text, pos, stop, "<%#") -> {"%>", 3}
      at?(text, pos, stop, "<!--") -> {"-->", 4}
      true -> nil
    end
  end

  defp scan_code(text, pos, mode, stop, acc) do
    cond do
      at?(text, pos, stop, "<%") ->
        eex_tag(text, pos, mode, stop, acc)

      mode == :normal and :binary.at(text, pos) == ?{ ->
        {code_end, next} = code_end(text, pos + 1, :brace, stop)
        scan(text, next, mode, stop, [{pos, :body, slice(text, pos + 1, code_end)} | acc])

      mode != :raw and tag_start?(text, pos, stop) ->
        tag(text, pos, mode, stop, acc)

      true ->
        scan(text, pos + 1, mode, stop, acc)
    end
  end

  defp eex_tag(text, pos, mode, stop, acc) do
    {code_end, next} = code_end(text, pos + 2, :eex, stop)
    code = text |> slice(pos + 2, code_end) |> String.trim_leading()
    code = String.trim_leading(code, "=")
    scan(text, next, mode, stop, [{pos, :eex, code} | acc])
  end

  defp tag_start?(text, pos, stop) do
    pos + 1 < stop and :binary.at(text, pos) == ?< and tag_name_start?(:binary.at(text, pos + 1))
  end

  defp tag_name_start?(c), do: c in ?a..?z or c in ?A..?Z or c in [?., ?:]

  defp tag(text, pos, mode, stop, acc) do
    [name] = Regex.run(~r/\A<([\w.:-]+)/, slice(text, pos, stop), capture: :all_but_first)
    {acc, body, flags} = attrs(text, pos + 1 + byte_size(name), stop, acc, MapSet.new())

    body_mode =
      cond do
        :self_closing in flags -> nil
        String.downcase(name) in ["script", "style"] -> :raw
        :no_curly in flags and mode == :normal -> :no_curly
        true -> nil
      end

    if body_mode do
      close = find(text, "</" <> name, body, stop)
      acc = scan(text, body, body_mode, close, acc)
      scan(text, close, mode, stop, acc)
    else
      scan(text, body, mode, stop, acc)
    end
  end

  # One tag's attribute list from `pos` through its `>`: `{acc, offset after the tag, flags}`.
  defp attrs(_text, pos, stop, acc, flags) when pos >= stop, do: {acc, stop, flags}

  defp attrs(text, pos, stop, acc, flags) do
    case :binary.at(text, pos) do
      ?> ->
        {acc, pos + 1, flags}

      ?/ ->
        if at?(text, pos, stop, "/>"),
          do: {acc, pos + 2, MapSet.put(flags, :self_closing)},
          else: attrs(text, pos + 1, stop, acc, flags)

      ?= ->
        attr_value(text, skip_space(text, pos + 1, stop), stop, acc, flags)

      ?{ ->
        {code_end, next} = code_end(text, pos + 1, :brace, stop)
        attrs(text, next, stop, [{pos, :spread, slice(text, pos + 1, code_end)} | acc], flags)

      _ ->
        attr_name(text, pos, stop, acc, flags)
    end
  end

  # The value after `=`: an expression, a quoted string or an unquoted word (both static
  # text: an apostrophe in an unquoted value opens nothing).
  defp attr_value(_text, value, stop, acc, flags) when value >= stop, do: {acc, stop, flags}

  defp attr_value(text, value, stop, acc, flags) do
    case :binary.at(text, value) do
      ?{ ->
        {code_end, next} = code_end(text, value + 1, :brace, stop)
        attrs(text, next, stop, [{value, :attr, slice(text, value + 1, code_end)} | acc], flags)

      q when q in [?", ?'] ->
        attrs(text, after_match(text, <<q>>, value + 1, stop), stop, acc, flags)

      _ ->
        [word] = Regex.run(~r/\A[^\s>]*/, slice(text, value, stop))
        attrs(text, value + byte_size(word), stop, acc, flags)
    end
  end

  defp attr_name(text, pos, stop, acc, flags) do
    case Regex.run(~r/\A[^\s=>\/"'{}]+/, slice(text, pos, stop)) do
      [attr] ->
        flags =
          if attr == "phx-no-curly-interpolation",
            do: MapSet.put(flags, :no_curly),
            else: flags

        attrs(text, pos + byte_size(attr), stop, acc, flags)

      nil ->
        attrs(text, pos + 1, stop, acc, flags)
    end
  end

  # The end of the code that starts at `pos`: `{end of the code, offset after its
  # terminator}` (`}` at depth 0 for :brace, `%>` for :eex; `{stop, stop}` unterminated).
  defp code_end(text, pos, kind, stop), do: code_end(text, pos, kind, stop, 1)

  defp code_end(_text, pos, _kind, stop, _depth) when pos >= stop, do: {stop, stop}

  defp code_end(text, pos, kind, stop, depth) do
    case {:binary.at(text, pos), kind} do
      {?%, :eex} ->
        if at?(text, pos, stop, "%>"),
          do: {pos, pos + 2},
          else: code_end(text, pos + 1, kind, stop, depth)

      {?}, :brace} when depth == 1 ->
        {pos, pos + 1}

      # A comment runs to the end of its line; in an EEx tag `%>` ends it first.
      {?#, _} ->
        line_end = find(text, "\n", pos, stop)
        comment_end = if kind == :eex, do: find(text, "%>", pos, line_end), else: line_end
        code_end(text, comment_end, kind, stop, depth)

      {c, _} ->
        {next, depth} = code_step(text, pos, c, stop, depth)
        code_end(text, next, kind, stop, depth)
    end
  end

  # One step inside code: `{next offset, brace depth}`, literals skipped whole.
  defp code_step(_text, pos, ?}, _stop, depth), do: {pos + 1, depth - 1}
  defp code_step(_text, pos, ?{, _stop, depth), do: {pos + 1, depth + 1}

  defp code_step(text, pos, q, stop, depth) when q in [?", ?'],
    do: {literal_end(text, pos, q, stop), depth}

  defp code_step(text, pos, ??, stop, depth), do: {char_literal_end(text, pos, stop), depth}
  defp code_step(text, pos, ?~, stop, depth), do: {sigil_end(text, pos, stop), depth}
  defp code_step(_text, pos, ?\\, _stop, depth), do: {pos + 2, depth}
  defp code_step(_text, pos, _c, _stop, depth), do: {pos + 1, depth}

  # A string or charlist opened at `pos` (a triple quote opens a heredoc): offset after it.
  defp literal_end(text, pos, q, stop) do
    triple = <<q, q, q>>

    if at?(text, pos, stop, triple),
      do: min(find(text, triple, pos + 3, stop) + 3, stop),
      else: closing(text, pos + 1, q, stop)
  end

  # `?x` is a char literal unless the `?` ends a name (`ok?(x)`): offset after it.
  defp char_literal_end(text, pos, stop) do
    cond do
      pos > 0 and name_byte?(:binary.at(text, pos - 1)) -> pos + 1
      at?(text, pos + 1, stop, "\\") -> min(pos + 3, stop)
      true -> min(pos + 2, stop)
    end
  end

  @pairs %{?( => ?), ?[ => ?], ?{ => ?}, ?< => ?>}
  @delimiters ~c"([{<\"'|/"

  # A sigil `~x...` or `~ABC...` at `pos`: offset after its closing delimiter (sigils do not
  # nest); a `~` that opens no sigil is one byte.
  defp sigil_end(text, pos, stop) do
    case Regex.run(~r/\A~(?:[a-z]|[A-Z][A-Z0-9]*)/, slice(text, pos, stop)) do
      [letters] -> sigil_body_end(text, pos, pos + byte_size(letters), stop)
      nil -> pos + 1
    end
  end

  defp sigil_body_end(_text, _pos, open, stop) when open >= stop, do: stop

  defp sigil_body_end(text, pos, open, stop) do
    delimiter = :binary.at(text, open)

    cond do
      delimiter in [?", ?'] ->
        literal_end(text, open, delimiter, stop)

      delimiter in @delimiters ->
        closing(text, open + 1, Map.get(@pairs, delimiter, delimiter), stop)

      true ->
        pos + 1
    end
  end

  # Offset after the first unescaped `q` from `pos` (`stop` when there is none).
  defp closing(_text, pos, _q, stop) when pos >= stop, do: stop

  defp closing(text, pos, q, stop) do
    case :binary.at(text, pos) do
      ?\\ -> closing(text, pos + 2, q, stop)
      ^q -> pos + 1
      _ -> closing(text, pos + 1, q, stop)
    end
  end

  defp skip_space(text, pos, stop) do
    if pos < stop and :binary.at(text, pos) in ~c" \t\r\n",
      do: skip_space(text, pos + 1, stop),
      else: pos
  end

  defp name_byte?(c), do: c in ?a..?z or c in ?A..?Z or c in ?0..?9 or c in [?_, ?!, ??]

  defp at?(text, pos, stop, prefix) do
    size = byte_size(prefix)
    pos >= 0 and pos + size <= stop and binary_part(text, pos, size) == prefix
  end

  defp find(text, pattern, from, stop) when from < stop do
    case :binary.match(text, pattern, scope: {from, stop - from}) do
      {at, _len} -> at
      :nomatch -> stop
    end
  end

  defp find(_text, _pattern, _from, stop), do: stop

  defp after_match(text, pattern, from, stop) do
    at = find(text, pattern, from, stop)
    min(at + byte_size(pattern), stop)
  end

  defp slice(text, from, to) when to > from, do: binary_part(text, from, to - from)
  defp slice(_text, _from, _to), do: ""

  defp blank(?\n), do: "\n"
  defp blank(_), do: " "

  @doc """
  Byte offset of the tag that holds each attribute value of `text`: `%{offset => tag
  offset}` for the `:attr` entries of `expressions` (`heex_expressions/1` of `text`). A
  HEEx marker for an attribute value goes above its tag's opening line, since no comment
  fits between the attributes of a multi-line tag. A `<` inside code opens no tag.
  """
  @spec attr_tag_offsets(String.t(), [{non_neg_integer(), atom(), String.t()}]) ::
          %{non_neg_integer() => non_neg_integer()}
  def attr_tag_offsets(text, expressions) do
    masked = mask_code(text, expressions)
    openers = Regex.scan(~r/<[.:A-Za-z]/, masked, return: :index)

    for {offset, :attr, _code} <- expressions, into: %{} do
      opener =
        openers
        |> Enum.take_while(fn [{idx, _len}] -> idx < offset end)
        |> List.last()

      {offset, if(opener, do: elem(hd(opener), 0), else: offset)}
    end
  end

  @doc """
  `%{line => tag line}` for every source line an attribute value of a `~H` template or
  `.heex` file spans (other than its tag's opening line): where a check reads the marker
  of a hit on that line besides the line itself (see `attr_tag_offsets/2`).
  """
  @spec attr_anchor_lines(Credo.SourceFile.t()) :: %{pos_integer() => pos_integer()}
  def attr_anchor_lines(source_file) do
    for {first, text} <- heex_texts(source_file),
        expressions = heex_expressions(text),
        {offset, tag} <- attr_tag_offsets(text, expressions),
        code = expression_code(expressions, offset),
        tag_line = heex_line_at(first, text, tag),
        line <-
          heex_line_at(first, text, offset)..heex_line_at(first, text, offset + byte_size(code)),
        line != tag_line,
        into: %{},
        do: {line, tag_line}
  end

  defp expression_code(expressions, offset),
    do: Enum.find_value(expressions, "", fn {o, _kind, code} -> o == offset && code end)

  # `text` with every expression's code blanked (byte for byte, newlines kept).
  defp mask_code(text, expressions) do
    Enum.reduce(expressions, text, fn {offset, _kind, code}, acc ->
      size = min(byte_size(code), byte_size(acc) - offset)
      blanked = code |> binary_part(0, size) |> String.replace(~r/[^\n]/u, " ") |> pad(size)

      binary_part(acc, 0, offset) <>
        blanked <> binary_part(acc, offset + size, byte_size(acc) - offset - size)
    end)
  end

  # Multi-byte characters blank to one space each: pad back to the byte size.
  defp pad(text, size), do: text <> :binary.copy(" ", max(size - byte_size(text), 0))

  @doc "Source line of byte offset `pos` in a HEEx `text` that starts at line `first`."
  def heex_line_at(first, text, pos),
    do: first + length(String.split(binary_part(text, 0, pos), "\n")) - 1
end

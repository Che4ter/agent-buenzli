defmodule PhoenixGuardrails.Credo.ForWithoutKey do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A HEEx comprehension over an assign (`:for={x <- @items}`) without `:key` makes
      LiveView diff by index: a prepend or removal re-sends every following row. Add
      `:key={x.id}` (or stream the list). Streams (`@streams.name`) never need a key.

      A list without a stable id key gets one first (an id field on the rows); an index is
      not a key. Known limit: only a `:for` whose source is an assign (`@name`) is checked.
      A comprehension over a local variable or a function call, and a `<%= for %>` block,
      are not (a call such as `Enum.with_index(@rows)` is still index-diffed unless it
      carries `:key`).

      Accepted without a marker: a stream (`@streams.name`, or `{dom_id, row} <- @rows`),
      a slot entry (`<:name :for>` or `:for={entry <- @name}` where the module declares
      `slot :name`, as the `table/1` and `list/1` of a generated `core_components.ex` do),
      a row that carries an `id=` directly inside a `phx-update="stream"` (or dynamic
      `phx-update={...}`) container (a stream row; `phx-update="ignore"` does not count), and
      `<.error :for={msg <- @errors}>` where the function declares `attr :errors, :list` (the
      validation messages of `input/1`, recomputed from the form field on every render, plain
      strings without identity or state).

      A list that is replaced as a whole and never patched carries
      `<%!-- for-key-ok: <reason> --%>` on the tag's line or in the comment block above it
      (the shared marker grammar, `PhoenixGuardrails.Credo.Common.marked?/4`; a marker
      trailing the previous line does not count, so it never exempts the next sibling). A
      list fixed at compile time may carry a `static-for: <reason>` comment (an alias of
      `for-key-ok`), the reason starting with one of a closed set: `declaration` (tabs,
      columns), `slot entries`, `fixed options` or `stream`. A list that changes at runtime takes `:key`, whatever its source.
      """
    ]

  alias Credo.IssueMeta
  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex
  alias PhoenixGuardrails.Credo.Common.Slots

  @for_start ~r/:for=\{/

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    marker_lines = Credo.SourceFile.lines(source_file)

    ctx = %{
      marker_lines: marker_lines,
      decls: Slots.declared_slots(source_file)
    }

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, ctx))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({:sigil_H, meta, [{:<<>>, _, [text]}, _]} = ast, issues, issue_meta, ctx)
       when is_binary(text) do
    # The heredoc body starts on the line after the opening delimiter.
    first_line = (meta[:line] || 1) + 1
    text = Heex.blank_heex_comments(text)
    decl = Slots.declarations_at(ctx.decls, meta[:line] || 1)

    found =
      text
      |> flagged_offsets(decl)
      |> Enum.map(fn {for_at, tag_at} ->
        {first_line + line_count_before(text, for_at),
         first_line + line_count_before(text, tag_at)}
      end)
      |> Enum.reject(fn {for_line, tag_line} ->
        Common.marked?(ctx.marker_lines, tag_line, ["for-key"], previous_line: false) or
          Common.marked?(ctx.marker_lines, for_line, ["for-key"], previous_line: false)
      end)
      |> Enum.map(fn {line_no, _tag_line} ->
        format_issue(issue_meta,
          message:
            "`:for` over an assign without `:key`: add `:key={row.id}` (give the rows a stable id), " <>
              "stream the list, or add `<%!-- for-key-ok: <reason> --%>` for a list replaced as a whole.",
          trigger: ":for",
          line_no: line_no
        )
      end)

    {ast, Enum.reverse(found, issues)}
  end

  defp walk(ast, issues, _issue_meta, _ctx), do: {ast, issues}

  # Byte offsets of each `:for={…}` over an assign whose tag has no `:key`.
  defp flagged_offsets(text, decl) do
    @for_start
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{start, _}] ->
      tag_at = tag_start(text, start)
      tag = tag_from(text, tag_at)
      expr = for_expression(text, start)

      if over_assign?(expr) and not slot_tag?(tag) and not String.contains?(tag, ":key=") and
           not Slots.slot_source?(expr, decl.slots) and
           not (stream_row?(tag) and stream_container?(enclosing_tag(text, tag_at))) and
           not error_list?(expr, tag, decl) do
        [{start, tag_at}]
      else
        []
      end
    end)
  end

  defp tag_start(text, pos), do: last_index(binary_part(text, 0, pos), "<") || 0

  # The opening tag from `at` to the next `>` outside braces.
  defp tag_from(text, at) do
    rest = binary_part(text, at, byte_size(text) - at)
    binary_part(rest, 0, tag_end(rest, 0, 0, byte_size(rest)))
  end

  # A row with its own DOM id is a stream row when its parent is a stream container.
  defp stream_row?(tag), do: Regex.match?(~r/\sid=/, tag)

  # `phx-update="stream"` or a dynamic `phx-update={...}` (`ignore`, `append` are not).
  defp stream_container?(nil), do: false
  defp stream_container?(tag), do: Regex.match?(~r/\sphx-update=("stream"|\{)/, tag)

  # `<.error :for={msg <- @errors}>`: the function declares `attr :errors, :list`.
  defp error_list?(expr, tag, decl) do
    Regex.match?(~r/\A<\.error[\s\/>]/, tag) and MapSet.member?(decl.attrs, {:errors, :list}) and
      Regex.match?(~r/<-\s*@errors\s*$/, expr)
  end

  @void ~w(area base br col embed hr img input link meta source track wbr)

  # The opening tag text of the nearest element still open at `at`, or nil.
  defp enclosing_tag(text, at) do
    head = binary_part(text, 0, at)

    case open_tags(head, []) do
      [{_name, tag} | _] -> tag
      [] -> nil
    end
  end

  defp open_tags("", stack), do: stack

  defp open_tags(<<"<%", rest::binary>>, stack), do: open_tags(skip_eex(rest), stack)

  defp open_tags(<<"<!--", rest::binary>>, stack), do: open_tags(skip_past(rest, "-->"), stack)

  defp open_tags(<<"</", rest::binary>>, stack) do
    {name, rest} = take_name(rest)
    open_tags(rest, pop_to(stack, name))
  end

  defp open_tags(<<"<", c, _::binary>> = all, stack)
       when c in ?a..?z or c in ?A..?Z or c in [?., ?:] do
    <<"<", rest::binary>> = all
    {name, _} = take_name(rest)
    len = tag_end(rest, 0, 0, byte_size(rest))
    tag = "<" <> binary_part(rest, 0, len)
    skip = min(len + 1, byte_size(rest))
    after_tag = binary_part(rest, skip, byte_size(rest) - skip)

    cond do
      String.ends_with?(tag, "/") or name in @void -> open_tags(after_tag, stack)
      # a raw-text element: its body is not markup (`if (a<b)`), so skip to its end tag
      name in ~w(script style) -> open_tags(skip_past(after_tag, "</" <> name <> ">"), stack)
      true -> open_tags(after_tag, [{name, tag} | stack])
    end
  end

  defp open_tags(<<_, rest::binary>>, stack), do: open_tags(rest, stack)

  defp skip_eex(rest), do: skip_past(rest, "%>")

  defp skip_past(rest, terminator) do
    case :binary.split(rest, terminator) do
      [_, after_it] -> after_it
      _ -> ""
    end
  end

  defp take_name(rest) do
    [name | _] = Regex.run(~r/\A[A-Za-z0-9_.:\-]*/, rest)
    {name, binary_part(rest, byte_size(name), byte_size(rest) - byte_size(name))}
  end

  defp pop_to(stack, name) do
    case Enum.find_index(stack, fn {n, _} -> n == name end) do
      nil -> stack
      i -> Enum.drop(stack, i + 1)
    end
  end

  # `<:slot :for={…}>` repeats a slot entry, not a row.
  defp slot_tag?(tag), do: String.starts_with?(tag, "<:")

  defp tag_end(_rest, i, _depth, size) when i >= size, do: size

  defp tag_end(rest, i, depth, size) do
    case :binary.at(rest, i) do
      ?{ -> tag_end(rest, i + 1, depth + 1, size)
      ?} -> tag_end(rest, i + 1, max(depth - 1, 0), size)
      ?> when depth == 0 -> i
      _ -> tag_end(rest, i + 1, depth, size)
    end
  end

  # The expression inside `:for={ … }`.
  defp for_expression(text, pos) do
    start = pos + byte_size(":for={")
    rest = binary_part(text, start, byte_size(text) - start)
    len = brace_end(rest, 0, 1, byte_size(rest))
    binary_part(rest, 0, len)
  end

  defp brace_end(_rest, i, _depth, size) when i >= size, do: size

  defp brace_end(rest, i, depth, size) do
    case :binary.at(rest, i) do
      ?{ -> brace_end(rest, i + 1, depth + 1, size)
      ?} when depth == 1 -> i
      ?} -> brace_end(rest, i + 1, depth - 1, size)
      _ -> brace_end(rest, i + 1, depth, size)
    end
  end

  defp over_assign?(expr) do
    case String.split(expr, "<-", parts: 2) do
      [_, source] ->
        source = String.trim(source)

        String.starts_with?(source, "@") and not String.starts_with?(source, "@streams") and
          not stream_pattern?(expr)

      _ ->
        false
    end
  end

  # A component iterating a stream it received as an attr (`{dom_id, row} <- @rows`):
  # the stream owns the row ids.
  defp stream_pattern?(expr), do: Regex.match?(~r/^\s*\{\s*dom_id\s*,/, expr)

  defp last_index(string, char) do
    case :binary.matches(string, char) do
      [] -> nil
      matches -> matches |> List.last() |> elem(0)
    end
  end

  defp line_count_before(text, offset) do
    text |> binary_part(0, offset) |> :binary.matches("\n") |> length()
  end
end

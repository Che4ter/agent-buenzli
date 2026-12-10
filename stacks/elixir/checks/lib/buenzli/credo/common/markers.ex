defmodule Buenzli.Credo.Common.Markers do
  @moduledoc false

  alias Buenzli.Credo.Common.Anchors
  alias Credo.Code.Charlists
  alias Credo.Code.Strings

  # Marker grammar: reads `# <kind>-ok: <reason>` markers (and HEEx comments) from source lines.

  # The one marker grammar (README.md, "Markers"):
  #
  #   # <name>-ok: <reason>          (HEEx: <%!-- <name>-ok: <reason> --%>)
  #
  # on the flagged line, or anywhere in the comment block directly above it, or above the
  # element `mix format` moves a comment to when the line sits inside it (Anchors). A
  # reason is required: a bare `# x-ok:` does not exempt. A marker counts only in a real
  # comment: the same text inside a string, a charlist or a heredoc does not. A name can have aliases:
  # the one below, and the legacy spellings a project lists in a check's `marker_aliases:`
  # param (passed as `marked?(..., aliases: [...])`; empty by default).
  @aliases %{
    # a `:for` over a list fixed at compile time (a closed set of reasons, ForWithoutKey)
    "for-key" => [{"static-for", ~S"(?:declaration|slot entries|fixed options|stream)\b"}]
  }

  @doc "The built-in accepted spellings of a marker name besides the canonical `<name>-ok:`."
  def marker_aliases, do: @aliases

  @doc """
  True when `line` or the comment block directly above it carries a reasoned marker
  for one of `markers` (see the grammar above). By default a marker trailing the
  previous code line counts too; `previous_line: false` drops that placement, for a
  check whose flagged lines can follow each other (a trailing marker would exempt
  the next site as well). `aliases: ["old-name"]` adds legacy spellings (`# old-name:
  <reason>`) for the markers of this call.
  """
  def marked?(lines, line, markers, opts \\ [])

  def marked?(lines, line, markers, opts) when is_integer(line) do
    previous? = Keyword.get(opts, :previous_line, true)
    extra = Keyword.get(opts, :aliases, [])

    # At the anchor only the comment block above it and its own line count: a marker trailing
    # the line before belongs to that line's element, not to the one the formatter moves to.
    any_marker?(lines, markers, extra, &texts_at(lines, line, previous?, &1)) or
      anchored?(
        lines,
        line,
        &any_marker?(lines, markers, extra, fn c? -> texts_at(lines, &1, false, c?) end)
      )
  end

  def marked?(_lines, _line, _markers, _opts), do: false

  @doc """
  True when any line between `from` and `to` (inclusive), or the comment block directly
  above `from`, carries a reasoned marker.
  """
  def marked_between?(lines, from, to, markers) when is_integer(from) and is_integer(to) do
    any_marker?(lines, markers, [], fn comment? ->
      for({no, _} = entry <- lines, no >= from - 1 and no <= to, do: entry) ++
        comment_block_above(lines, from, comment?)
    end) or
      anchored?(
        lines,
        from,
        &any_marker?(lines, markers, [], fn c? -> comment_block_above(lines, &1, c?) end)
      )
  end

  def marked_between?(_lines, _from, _to, _markers), do: false

  # A marker `mix format` moved above the element that holds `line` (`Anchors.anchor/2`).
  defp anchored?(lines, line, marked_at) do
    case Anchors.anchor(lines, line) do
      nil -> false
      anchor -> marked_at.(anchor)
    end
  end

  # `texts_fun.(comment?)` collects the candidate `{no, text}` lines, given the test for a
  # comment-only line. A cheap pass on the raw text rejects most calls; only a candidate hit is
  # checked against the source with strings, charlists and heredocs blanked, where a `#` or a
  # `<%!--` that is not a comment disappears. A HEEx comment lives in a `~H` sigil or a
  # `.heex` file, which that blanking leaves alone; one inside an Elixir string is blanked.
  defp any_marker?(lines, markers, extra, texts_fun) do
    raw = texts_fun.(&raw_comment?/2)

    cond do
      not hit?(raw, markers, extra, "(#|<%!--)") ->
        false

      # a `.heex` file is no Elixir: an apostrophe in its text would blank the lines below it
      hit?(raw, markers, extra, "<%!--") and not elixir_source?(lines) ->
        true

      true ->
        blanked = blanked_lines(lines)

        comment? = fn no, text ->
          raw_heex_comment?(blanked[no] || text) or hash_comment?(blanked[no])
        end

        real =
          for {no, _} = entry <- texts_fun.(comment?), do: {no, blanked[no] || elem(entry, 1)}

        hit?(real, markers, extra, "(#|<%!--)")
    end
  end

  defp elixir_source?(lines) do
    source = lines |> Enum.sort_by(&elem(&1, 0)) |> Enum.map_join("\n", &elem(&1, 1))
    match?({:ok, _ast}, Code.string_to_quoted(source))
  end

  defp hit?(texts, markers, extra, prefix) do
    Enum.any?(markers, fn m ->
      Enum.any?(texts, fn {_no, text} -> marker_text?(text, m, extra, prefix) end)
    end)
  end

  # The source with the content of strings, charlists, heredocs and sigils replaced by spaces
  # (comments kept), as `line number => text`. Falls back to the raw lines when the line
  # count changed.
  defp blanked_lines(lines) do
    sorted = Enum.sort_by(lines, &elem(&1, 0))
    source = Enum.map_join(sorted, "\n", &elem(&1, 1))

    blanked =
      source
      |> Charlists.replace_with_spaces(" ", "nofile")
      |> Strings.replace_with_spaces(" ", " ", "nofile", "")
      |> String.split("\n")

    if length(blanked) == length(sorted),
      do: sorted |> Enum.map(&elem(&1, 0)) |> Enum.zip(blanked) |> Map.new(),
      else: Map.new(sorted)
  end

  @doc """
  True when the comment block directly above `line` holds
  `# credo:disable-for-next-line <check>` and at least one other comment line that
  states a reason (the exemption convention of `Buenzli.Credo.CatchAllElse`).
  """
  def credo_disabled_with_reason?(lines, line, check) when is_integer(line) do
    block = for {_no, text} <- comment_block_above(lines, line, &raw_comment?/2), do: text
    disable = ~r/#\s*credo:disable-for-(next-line|this-file)\s+#{Regex.escape(check)}\b/

    Enum.any?(block, &Regex.match?(disable, &1)) and
      Enum.any?(block, fn text ->
        not Regex.match?(~r/credo:disable/, text) and Regex.match?(~r/#\s*\S.*\w{3}/, text)
      end)
  end

  def credo_disabled_with_reason?(_lines, _line, _check), do: false

  # The line itself, the line above (a marker may trail the previous code line,
  # unless `previous_line?` is false) and the comment block above.
  defp texts_at(lines, line, previous_line?, comment?) do
    nos = if previous_line?, do: [line - 1, line], else: [line]
    near = for {no, _} = entry <- lines, no in nos, do: entry
    near ++ comment_block_above(lines, line, comment?)
  end

  # The contiguous comment-only lines directly above `line` (nearest first), as `{no, text}`.
  defp comment_block_above(lines, line, comment?) do
    by_no = Map.new(lines)

    (line - 1)
    |> Stream.iterate(&(&1 - 1))
    |> Stream.map(&{&1, Map.get(by_no, &1)})
    |> Enum.take_while(fn {no, text} -> is_binary(text) and comment?.(no, text) end)
  end

  defp raw_comment?(_no, text), do: Regex.match?(~r/^\s*(#|<%!--)/, text)
  defp raw_heex_comment?(text), do: Regex.match?(~r/^\s*<%!--/, text)
  defp hash_comment?(text), do: is_binary(text) and Regex.match?(~r/^\s*#/, text)

  # A marker given as `"kind:category"` is the two-slot family (`# unsafe-ok: <category>:
  # <reason>`): the category must match (`"kind:*"`: any category) and a reason must follow it.
  defp marker_text?(text, marker, extra, prefix) do
    {kind, category} = split_marker(marker)
    # `unsafe` is always the two-slot family: `# unsafe-ok: sql:` with no reason after the
    # category must not pass as a one-slot marker whose reason is the category.
    category = if kind == "unsafe" and is_nil(category), do: "*", else: category

    Enum.any?([kind <> "-ok" | Map.get(@aliases, kind, [])] ++ extra_names(kind, extra), fn
      {name, reason} -> Regex.match?(alias_regex(name, reason, prefix), text)
      name -> Regex.match?(marker_regex(name, category, prefix), text)
    end)
  end

  # Legacy spellings from a check's `marker_aliases:` apply to a one-slot marker.
  defp extra_names(kind, extra), do: if(kind == "unsafe", do: [], else: extra)

  defp split_marker(marker) do
    case String.split(marker, ":", parts: 2) do
      [kind, category] -> {kind, category}
      [kind] -> {kind, nil}
    end
  end

  # An alias that restricts its reason to a pattern (`static-for:` takes a closed set).
  defp alias_regex(name, reason, prefix),
    do: Regex.compile!(prefix <> "[ \\t]*" <> Regex.escape(name) <> ":[ \\t]*" <> reason)

  defp marker_regex(name, nil, prefix),
    do: Regex.compile!(prefix <> "[ \\t]*" <> Regex.escape(name) <> ":[ \\t]*[^\\s-]")

  # `"kind:*"` accepts any category.
  defp marker_regex(name, category, prefix) do
    category = if category == "*", do: "[a-z][a-z-]*", else: Regex.escape(category)

    Regex.compile!(
      prefix <> "[ \\t]*" <> Regex.escape(name) <> ":[ \\t]*" <> category <> ":[ \\t]*[^\\s-]"
    )
  end
end

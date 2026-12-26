defmodule Buenzli.Credo.Common.Markers do
  @moduledoc false

  alias Buenzli.Credo.Common.Anchors
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.LineMemo
  alias Credo.Code.Charlists
  alias Credo.Code.Strings

  # Marker grammar: reads `# <kind>-ok: <reason>` markers (and HEEx comments) from source lines.

  # The one marker grammar (the package README, "Markers"):
  #
  #   # <name>-ok: <reason>          (HEEx: <%!-- <name>-ok: <reason> --%>)
  #
  # on the flagged line, or anywhere in the comment block directly above it, or above the
  # element `mix format` moves a comment to when the line sits inside it (Anchors). A
  # reason is required: a bare `# x-ok:` does not exempt. A marker counts only in a real
  # comment: the same text inside a string, a charlist or a heredoc does not. A HEEx comment
  # over several lines is one comment: the marker can open any of its lines, and its reason
  # can start on the next one. A name can have aliases:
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
    near = if previous?, do: [line - 1, line], else: [line]

    any_marker?(lines, markers, extra, near, line) or
      anchored?(lines, line, &any_marker?(lines, markers, extra, [&1], &1))
  end

  def marked?(_lines, _line, _markers, _opts), do: false

  @doc """
  True when any line between `from` and `to` (inclusive), or the comment block directly
  above `from`, carries a reasoned marker. `previous_line:` as in `marked?/4`.
  """
  def marked_between?(lines, from, to, markers, opts \\ [])

  def marked_between?(lines, from, to, markers, opts) when is_integer(from) and is_integer(to) do
    first = if Keyword.get(opts, :previous_line, true), do: from - 1, else: from

    any_marker?(lines, markers, [], first..to//1, from) or
      anchored?(lines, from, &any_marker?(lines, markers, [], [], &1))
  end

  def marked_between?(_lines, _from, _to, _markers, _opts), do: false

  # A marker `mix format` moved above the element that holds `line` (`Anchors.anchor/2`).
  defp anchored?(lines, line, marked_at) do
    case Anchors.anchor(lines, line) do
      nil -> false
      anchor -> marked_at.(anchor)
    end
  end

  # Reads the lines `near` and the comment block directly above `line`. A cheap pass on the raw
  # text rejects most calls: no candidate line names a marker. Only then is the file prepared
  # (`readings/1`), once per file and check run.
  defp any_marker?(lines, markers, extra, near, line) do
    raw = by_number(lines)
    maybe = heex_comment_lines(lines)
    candidates = Enum.concat(near, block_above(line, &(raw_comment?(raw[&1]) or &1 in maybe)))

    Enum.any?(candidates, &names_marker?(raw[&1], markers, extra)) and
      real_marker?(readings(lines), markers, extra, near, line)
  end

  defp real_marker?(%{texts: texts, comments: comments}, markers, extra, near, line) do
    near
    |> Enum.concat(block_above(line, &(&1 in comments)))
    |> Enum.flat_map(&Map.get(texts, &1, []))
    |> Enum.any?(fn {prefix, text} ->
      Enum.any?(markers, &marker_text?(text, &1, extra, prefix))
    end)
  end

  # The numbers of the contiguous comment-only lines directly above `line`, nearest first.
  defp block_above(line, comment?),
    do: (line - 1) |> Stream.iterate(&(&1 - 1)) |> Enum.take_while(comment?)

  defp by_number(lines), do: LineMemo.fetch(lines, :by_number, &Map.new/1)

  # Every line a HEEx comment may touch, read from the raw text (also a `<%!--` in a string or
  # a `#` comment): the lines `readings/1` calls comments are among them.
  defp heex_comment_lines(lines) do
    LineMemo.fetch(lines, :heex_comment_lines, fn lines ->
      for {start, comment} <- heex_comments([{1, source(lines)}]),
          {_text, no} <- Enum.with_index(comment, start),
          into: MapSet.new(),
          do: no
    end)
  end

  # `texts`: line number => the `{prefix, text}` pairs a marker is matched in. `comments`: the
  # numbers of the comment-only lines.
  #
  # In Elixir source the strings, charlists and heredocs are blanked first: a `#` or a `<%!--`
  # that is not a comment disappears. A HEEx comment lives in a `~H` sigil, which that blanking
  # leaves alone. In text that does not parse an apostrophe can blank the lines below it, so its
  # HEEx comments are read from the raw text. That it is a template is never guessed from that:
  # who reads one says so (`template/1`), and only then does a `#` count in EEx tags alone.
  defp readings(lines), do: LineMemo.fetch(lines, :readings, &build_readings/1)

  defp build_readings(lines) do
    source = source(lines)

    case Code.string_to_quoted(source, emit_warnings: false) do
      {:ok, ast} -> elixir_readings(lines, source, ast)
      _error -> unparsed_readings(lines, source)
    end
  end

  defp elixir_readings(lines, source, ast) do
    blanked = blanked_lines(lines, source)
    texts = Map.new(blanked, fn {no, text} -> {no, [{"(#|<%!--)", text}]} end)
    with_comments(texts, by_number(lines), {blanked, blanked}, Heex.sigil_texts(ast))
  end

  defp unparsed_readings(lines, source) do
    raw = by_number(lines)
    blanked = blanked_lines(lines, source)
    texts = Map.new(raw, fn {no, text} -> {no, [{"<%!--", text}, {"#", blanked[no]}]} end)
    with_comments(texts, raw, {raw, blanked}, [{1, source}])
  end

  defp template_readings(lines) do
    raw = by_number(lines)
    source = source(lines)
    code = eex_code(source)
    texts = Map.new(raw, fn {no, text} -> {no, [{"<%!--", text}, {"#", code[no]}]} end)
    # A line is a comment only when nothing of the page stands beside the tag.
    alone = Map.new(raw, fn {no, text} -> {no, if(tag_alone?(text), do: code[no], else: "")} end)
    with_comments(texts, raw, {raw, alone}, [{1, source}])
  end

  defp tag_alone?(text),
    do: text =~ ~r/^\s*#/ or String.trim(Regex.replace(~r/<%=?\s*#.*?%>/, text, "")) == ""

  # `plain` is read for lines that hold only HEEx comments, `hashes` for lines that hold a `#`.
  defp with_comments(texts, raw, {plain, hashes}, bodies) do
    multi = for {_start, [_, _ | _]} = comment <- heex_comments(bodies), do: comment

    %{
      texts: multi |> Enum.flat_map(&comment_texts/1) |> Enum.reduce(texts, &add_text/2),
      comments: comment_lines(raw, plain, hashes, multi)
    }
  end

  @doc """
  Says that `lines` are those of a template, for the reads of the calling process until it reads
  another file. Without it a `#` on the page is read as a comment.
  """
  def template(lines) do
    LineMemo.fetch(lines, :readings, &template_readings/1)
    :ok
  end

  # The code inside the EEx tags of a `.heex` file, as `line number => text`: only there does a
  # `#` open a comment, elsewhere it is text on the page.
  defp eex_code(source) do
    ~r/<%(?!!--).*?%>/s
    |> Regex.split(source, include_captures: true)
    |> Enum.map_join(fn part ->
      if String.starts_with?(part, "<%") and not String.starts_with?(part, "<%!--"),
        do: part |> String.replace_prefix("<%", "  ") |> String.replace_suffix("%>", "  "),
        else: String.replace(part, ~r/[^\n]/, " ")
    end)
    |> String.split("\n")
    |> Enum.with_index(1)
    |> Map.new(fn {text, no} -> {no, text} end)
  end

  defp add_text({no, text}, texts),
    do: Map.update(texts, no, [{"<%!--", text}], &[{"<%!--", text} | &1])

  defp source(lines), do: Enum.map_join(lines, "\n", &elem(&1, 1))

  # `{first line, lines of the comment's content}` per `<%!-- ... --%>` of the HEEx bodies.
  defp heex_comments(bodies) do
    for {first, text} <- bodies, comment <- heex_comments(first, text), do: comment
  end

  defp heex_comments(first, text) do
    {comments, _line} =
      ~r/<%!--.*?--%>/s
      |> Regex.split(text, include_captures: true)
      |> Enum.reduce({[], first}, fn part, {acc, line} ->
        lines = String.split(part, "\n")
        acc = if String.starts_with?(part, "<%!--"), do: [{line, content(part)} | acc], else: acc
        {acc, line + length(lines) - 1}
      end)

    comments
  end

  defp content(comment) do
    comment
    |> String.replace_prefix("<%!--", "")
    |> String.replace_suffix("--%>", "")
    |> String.split("\n")
  end

  # Each line of a comment over several lines as if a comment opened there, followed by the
  # next line with text (where the reason can start), unless that line is a marker itself: a
  # marker without a reason must not take the next marker for one.
  defp comment_texts({start, content}) do
    {texts, _next} =
      content
      |> Enum.with_index(start)
      |> Enum.reverse()
      |> Enum.map_reduce("", fn {text, no}, next ->
        text = String.trim(text)
        joined = if text =~ ~r/^(# *)?[a-z][a-z-]*-ok:/, do: "", else: text
        {{no, "<%!-- #{text} #{next}"}, if(text == "", do: next, else: joined)}
      end)

    texts
  end

  # A `#` line, or a line that holds HEEx comments and nothing else. A line that a comment
  # reaches from the line above counts only when that line does: a comment that trails code
  # belongs to that code.
  defp comment_lines(raw, plain, blanked, multi) do
    opens = for {start, content} <- multi, i <- 0..(length(content) - 2), do: start + i
    opens = MapSet.new(opens)

    raw
    |> Map.keys()
    |> Enum.sort()
    |> Enum.reduce(MapSet.new(), fn no, acc ->
      continues? = (no - 1) in opens
      open? = no in opens

      comment? =
        if continues? or open?,
          do:
            only_heex_comments?(raw[no], continues?, open?) and
              (not continues? or (no - 1) in acc),
          else: hash_comment?(blanked[no]) or only_heex_comments?(plain[no], false, false)

      if comment?, do: MapSet.put(acc, no), else: acc
    end)
  end

  # `continues?`: a comment is open at the start of the line, `open?`: at its end.
  defp only_heex_comments?(text, continues?, open?) do
    text = if(continues?, do: "<%!--", else: "") <> text <> if(open?, do: "--%>", else: "")
    text =~ "<%!--" and String.trim(Regex.replace(~r/<%!--.*?--%>/, text, "")) == ""
  end

  # The source with the content of strings, charlists, heredocs and sigils replaced by spaces
  # (comments kept), as `line number => text`. Falls back to the raw lines when the line
  # count changed.
  defp blanked_lines(lines, source) do
    blanked =
      source
      |> Charlists.replace_with_spaces(" ", "nofile")
      |> Strings.replace_with_spaces(" ", " ", "nofile", "")
      |> String.split("\n")

    if length(blanked) == length(lines),
      do: lines |> Enum.map(&elem(&1, 0)) |> Enum.zip(blanked) |> Map.new(),
      else: by_number(lines)
  end

  @doc """
  True when the comment block directly above `line` holds
  `# credo:disable-for-next-line <check>` and at least one other comment line that
  states a reason (the exemption convention of `Buenzli.Credo.CatchAllElse`).
  """
  def credo_disabled_with_reason?(lines, line, check) when is_integer(line) do
    raw = by_number(lines)
    block = line |> block_above(&raw_comment?(raw[&1])) |> Enum.map(&raw[&1])
    disable = ~r/#\s*credo:disable-for-(next-line|this-file)\s+#{Regex.escape(check)}\b/

    Enum.any?(block, &Regex.match?(disable, &1)) and
      Enum.any?(block, fn text ->
        not Regex.match?(~r/credo:disable/, text) and Regex.match?(~r/#\s*\S.*\w{3}/, text)
      end)
  end

  def credo_disabled_with_reason?(_lines, _line, _check), do: false

  defp raw_comment?(text), do: is_binary(text) and Regex.match?(~r/^\s*(#|<%!--|<%=?\s*#)/, text)
  defp hash_comment?(text), do: is_binary(text) and Regex.match?(~r/^\s*#/, text)

  # True when the text holds the name of one of the markers, whatever stands around it.
  defp names_marker?(nil, _markers, _extra), do: false

  defp names_marker?(text, markers, extra) do
    Enum.any?(markers, fn marker ->
      {kind, _category} = split_marker(marker)
      kind |> spellings(extra) |> Enum.any?(&String.contains?(text, spelling_name(&1) <> ":"))
    end)
  end

  defp spelling_name({name, _reason}), do: name
  defp spelling_name(name), do: name

  defp spellings(kind, extra),
    do: [kind <> "-ok" | Map.get(@aliases, kind, [])] ++ extra_names(kind, extra)

  # A marker given as `"kind:category"` is the two-slot family (`# unsafe-ok: <category>:
  # <reason>`): the category must match (`"kind:*"`: any category) and a reason must follow it.
  defp marker_text?(text, marker, extra, prefix) do
    {kind, category} = split_marker(marker)
    # `unsafe` is always the two-slot family: `# unsafe-ok: sql:` with no reason after the
    # category must not pass as a one-slot marker whose reason is the category.
    category = if kind == "unsafe" and is_nil(category), do: "*", else: category

    Enum.any?(spellings(kind, extra), fn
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

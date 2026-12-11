defmodule Buenzli.Credo.StreamResetPlacement do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      allowed_functions: [:mount, :handle_params, :update, :attach],
      allowed_name_parts: ["filter", "select", "screen", "reset", "open", "show"],
      reach_from: [],
      reach_depth: 3,
      reach_exempt_reasons: []
    ],
    explanations: [
      check: """
      `stream(..., reset: true)` re-sends the whole list. It belongs where the list's
      meaning changes: mount, handle_params, a filter, selection or screen change.
      On a tick, a broadcast or a toggle, re-insert the one changed row
      (`stream_insert/4`) or delete it (`stream_delete/3`).

      Flags `reset: true` in a `stream/4` call unless the enclosing function is in
      `allowed_functions:` or its name contains one of `allowed_name_parts:` (a filter,
      selection, screen change, or a panel or dialog that opens or shows a list).
      A literal `[]` as the rows (`stream(socket, :items, [], reset: true)`: clear the list, a
      first paint) is never reported; a variable that may be empty is.
      Marker: `# stream-reset-ok: <reason>` on the line or the line above.

      Opt-in (`reach_from:`, off by default; advisory until measured): with
      `reach_from: [:handle_info]` a marked reset is still reported when a `handle_info`
      clause reaches its function through local calls, up to `reach_depth:` hops: a
      broadcast or row ping that resets drops the pages the viewer has loaded (LV-12).
      A reset that a `handle_info` clause reaches (an unmarked one outside an allowed
      function, or a marked one whose reason is not exempt) gets a message that names
      PUB-06: a reset on a broadcast path re-sends the window on every message, so coalesce
      the burst first. With `reach_exempt_reasons: []` no marker keeps a reached reset
      silent: set `reach_exempt_reasons:` and mark it with one of them, or narrow
      `reach_from:`.
      A marker whose reason text starts with one of `reach_exempt_reasons:` (for example
      `"position unknown:"`, for a row whose position only the list sort can decide)
      keeps the reset exempt.
      """,
      params: [
        allowed_functions: "Functions where a reset is always fine.",
        allowed_name_parts: "Name fragments of functions where a reset is fine.",
        reach_from:
          "Function names (e.g. [:handle_info]) whose clauses make a marked reset reported when they reach it. [] = off.",
        reach_depth: "Local call hops followed from those clauses (default 3).",
        reach_exempt_reasons: "Marker reason prefixes that keep a reached reset exempt."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Writes
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    allowed = Params.get(params, :allowed_functions, __MODULE__)
    parts = Params.get(params, :allowed_name_parts, __MODULE__)
    reach = reach_config(params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)

    funs = Calls.functions(ast)
    aliases = Aliases.aliases(ast)
    reached = reached(funs, aliases, reach)

    from_info =
      reached(funs, aliases, %{reach | from: Enum.filter(reach.from, &(&1 == :handle_info))})

    issues =
      for {{name, _arity} = key, clauses} <- funs,
          clause <- clauses,
          {stream, rows, opts, line} <- Writes.stream_calls(clause.body),
          reset?(opts),
          rows != [],
          message =
            message(
              name,
              stream,
              path(key, reached, from_info),
              lines,
              line,
              {allowed, parts, reach}
            ),
          message != nil do
        Common.issue(issue_meta, __MODULE__, message, line, "reset")
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # :broadcast = a `handle_info` clause reaches the function; :reached = only another
  # `reach_from` function does; nil = none.
  defp path(key, reached, from_info) do
    cond do
      key in from_info -> :broadcast
      key in reached -> :reached
      true -> nil
    end
  end

  defp message(name, stream, path, lines, line, {allowed, parts, reach}) do
    marked? = Common.marked?(lines, line, ["stream-reset"])
    exempt? = fn -> exempt?(lines, line, reach.exempt) end

    case verdict(marked?, path, allowed?(name, allowed, parts), exempt?) do
      {:broadcast, kind} ->
        "stream(:#{stream}, reset: true) in #{name} is reached from handle_info: a reset on a " <>
          "broadcast path re-sends the window on every message; coalesce first (PUB-06), then " <>
          "re-insert or delete the changed rows so the pages the viewer loaded stay (LV-12) " <>
          "(or #{way_out(kind, reach.exempt)})."

      :plain ->
        "stream(:#{stream}, reset: true) in #{name}: re-insert or delete the changed row; " <>
          "reset only when a filter, screen or selection changes (or `# stream-reset-ok: <reason>`)."

      :reached ->
        "stream(:#{stream}, reset: true) in #{name} is reached from #{reach_names(reach)}: a ping " <>
          "must not drop the pages the viewer loaded; re-insert or delete the changed row " <>
          "(or #{way_out(:marked, reach.exempt)})."

      nil ->
        nil
    end
  end

  # verdict(marked?, path, allowed?, exempt?): which message a reset gets, nil for none.
  # An unmarked reset in an allowed function stays silent even on a broadcast path; a marked
  # one is judged by its reason only.
  defp verdict(false, :broadcast, false, _exempt?), do: {:broadcast, :unmarked}
  defp verdict(false, _path, false, _exempt?), do: :plain
  defp verdict(false, _path, true, _exempt?), do: nil

  defp verdict(true, :broadcast, _allowed?, exempt?),
    do: if(exempt?.(), do: nil, else: {:broadcast, :marked})

  defp verdict(true, :reached, _allowed?, exempt?), do: if(exempt?.(), do: nil, else: :reached)
  defp verdict(true, nil, _allowed?, _exempt?), do: nil

  # With no exempt reasons configured, no marker silences a reached reset: name the params.
  defp way_out(_kind, []),
    do: "set reach_exempt_reasons: and mark it with one of those reasons, or narrow reach_from:"

  defp way_out(:unmarked, _exempt),
    do: "`# stream-reset-ok: <reason>` with a reason from reach_exempt_reasons"

  defp way_out(:marked, _exempt), do: "give the marker a reason from reach_exempt_reasons"

  defp reach_names(%{from: from}), do: Enum.map_join(from, ", ", &"#{&1}")

  defp reach_config(params) do
    %{
      from: Params.get(params, :reach_from, __MODULE__),
      depth: Params.get(params, :reach_depth, __MODULE__),
      exempt: Params.get(params, :reach_exempt_reasons, __MODULE__)
    }
  end

  # A marked reset stays exempt when the marker's reason starts with one of the configured
  # strings. The reason is read by `Common.marked?/3`: each prefix is handed over as a
  # reason-restricted spelling of the marker (the way a legacy alias restricts its reason), and
  # the kind used here has no plain spelling, so only the restricted forms can match.
  defp exempt?(_lines, _line, []), do: false

  defp exempt?(lines, line, prefixes) do
    spellings = for prefix <- prefixes, do: {"stream-reset-ok", Regex.escape(prefix)}
    Common.marked?(lines, line, ["stream-reset-exempt"], aliases: spellings)
  end

  # The functions a `reach_from` function is or calls locally, `reach_depth` hops out.
  # `Calls.reached_calls/5` also lists the calls of the last level it follows, so it takes
  # one level less than the hop count.
  defp reached(funs, aliases, %{from: from, depth: hops}) do
    starts = for {{name, _arity} = key, _clauses} <- funs, name in from, do: key

    callees =
      for key <- starts,
          clause <- Map.fetch!(funs, key),
          {:local, name, arity, _line} <-
            Calls.reached_calls(clause.body, funs, aliases, max(hops - 1, 0)),
          do: {name, arity}

    MapSet.new(starts ++ callees)
  end

  defp allowed?(name, allowed, parts) do
    name in allowed or Enum.any?(parts, &String.contains?(Atom.to_string(name), &1))
  end

  defp reset?(opts) when is_list(opts), do: Keyword.get(opts, :reset) == true
  defp reset?(_), do: false
end

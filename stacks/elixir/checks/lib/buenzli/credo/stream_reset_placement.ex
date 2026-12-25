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

      Flags an unmarked `reset: true` in a `stream/4` call, unless the enclosing function is
      in `allowed_functions:` or its name contains one of `allowed_name_parts:` (a filter,
      selection, screen change, or a panel or dialog that opens or shows a list), in two
      cases only: a `handle_info` clause reaches it through local calls (a broadcast path,
      PUB-06, LV-12), or the rows are the old list plus one new item (the append shape:
      `[item | rest]` or `rest ++ [item]`, also inside `Enum.take/2`, where `rest` is read
      from the socket's assigns or a variable bound from them): add the one row with
      `stream_insert(socket, :name, item, at: 0, limit: n)`. A whole re-read of the list
      elsewhere (a filter, a cursor jump, a page load) is not reported.
      A literal `[]` as the rows (`stream(socket, :items, [], reset: true)`: clear the list, a
      first paint) is never reported; a variable that may be empty is.
      Marker: `# stream-reset-ok: <reason>` on the line or the line above; it silences the
      default report (with `reach_from:` off).

      Opt-in (`reach_from:`, off by default; advisory until measured): with
      `reach_from: [:handle_info]` a marked reset is still reported when a `handle_info`
      clause reaches its function through local calls, up to `reach_depth:` hops: a
      broadcast or row ping that resets drops the pages the viewer has loaded (LV-12).
      A reset that a `handle_info` clause reaches (an unmarked one outside an allowed
      function, or a marked one whose reason is not exempt) gets a message that names
      PUB-06: a reset on a broadcast path re-sends the window on every message, so coalesce
      the burst first. With `reach_from:` set, that message names `reach_exempt_reasons:`
      (with `[]` no marker keeps a reached reset silent: set `reach_exempt_reasons:` and mark
      it with one of them, or narrow `reach_from:`); in the default mode an unmarked reset
      on a `handle_info` path gets the broadcast text above, and a marker silences it.
      A marker whose reason text starts with one of `reach_exempt_reasons:` (for example
      `"position unknown:"`, for a row whose position only the list sort can decide)
      keeps the reset exempt.

      Advisory: not in the example config (no classified public hit for the default).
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

    # always computed: the `handle_info` path is the default report (PUB-06, LV-12)
    from_info = reached(funs, aliases, %{reach | from: [:handle_info]})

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
              {paths(key, reached, from_info, reach),
               append_shape?(rows, clause.body, line, aliases)},
              lines,
              line,
              {allowed, parts, reach}
            ),
          message != nil do
        Common.issue(issue_meta, __MODULE__, message, line, "reset")
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # {unmarked path, marked path}. :broadcast = a `handle_info` clause reaches the function;
  # :reached = only another `reach_from` function does; nil = none. An unmarked reset is
  # always judged against the `handle_info` clauses; a marked one only when `reach_from:`
  # names `:handle_info` (as before 0.5.0-rc.4, so no marker's site becomes a new hit).
  defp paths(key, reached, from_info, reach) do
    marked_info = if :handle_info in reach.from, do: from_info, else: MapSet.new()

    {path(key, reached, from_info), path(key, reached, marked_info)}
  end

  defp path(key, reached, from_info) do
    cond do
      key in from_info -> :broadcast
      key in reached -> :reached
      true -> nil
    end
  end

  defp message(name, stream, {{path, marked_path}, append?}, lines, line, {allowed, parts, reach}) do
    marked? = Common.marked?(lines, line, ["stream-reset"])
    exempt? = fn -> exempt?(lines, line, reach.exempt) end
    # a marked reset is judged only when `reach_from:` is set
    path = if marked?, do: if(reach.from == [], do: nil, else: marked_path), else: path

    case verdict(marked?, path, allowed?(name, allowed, parts), append?, exempt?) do
      {:broadcast, :unmarked} when reach.from == [] ->
        "stream(:#{stream}, reset: true) in #{name} is reached from handle_info: a reset on a " <>
          "broadcast path re-sends the window on every message; coalesce the burst and " <>
          "re-insert the changed rows (PUB-06, LV-12), or `# stream-reset-ok: <reason>` when " <>
          "the reset is deliberate (a coalesced flush of a one-page list)."

      {:broadcast, kind} ->
        "stream(:#{stream}, reset: true) in #{name} is reached from handle_info: a reset on a " <>
          "broadcast path re-sends the window on every message; coalesce first (PUB-06), then " <>
          "re-insert or delete the changed rows so the pages the viewer loaded stay (LV-12) " <>
          "(or #{way_out(kind, reach.exempt)})."

      :append ->
        "stream(:#{stream}, reset: true) in #{name} re-sends the whole list to add one row: " <>
          "add the one row with `stream_insert(socket, :name, item, at: 0, limit: n)` " <>
          "(LV-12), or `# stream-reset-ok: <reason>` when the reset is deliberate."

      {:reached, kind} ->
        "stream(:#{stream}, reset: true) in #{name} is reached from #{reach_names(reach)}: a ping " <>
          "must not drop the pages the viewer loaded; re-insert or delete the changed row " <>
          "(or #{way_out(kind, reach.exempt)})."

      nil ->
        nil
    end
  end

  # verdict(marked?, path, allowed?, append?, exempt?): which message a reset gets, nil for
  # none. An unmarked reset in an allowed function stays silent even on a broadcast path; a
  # marked one is judged by its reason only, and only when `reach_from:` is set. An unmarked
  # one outside an allowed function is reported when a `handle_info` clause reaches it, when
  # another `reach_from` function does, or when it is the append shape; a whole re-read
  # anywhere else is not (the generic report was 2 true of 14 on project A, 14 %; the
  # older 13 % of 15 figure is superseded).
  defp verdict(false, _path, true, _append?, _exempt?), do: nil
  defp verdict(false, :broadcast, false, _append?, _exempt?), do: {:broadcast, :unmarked}
  defp verdict(false, :reached, false, _append?, _exempt?), do: {:reached, :unmarked}
  defp verdict(false, nil, false, true, _exempt?), do: :append
  defp verdict(false, nil, false, false, _exempt?), do: nil

  defp verdict(true, :broadcast, _allowed?, _append?, exempt?),
    do: if(exempt?.(), do: nil, else: {:broadcast, :marked})

  defp verdict(true, :reached, _allowed?, _append?, exempt?),
    do: if(exempt?.(), do: nil, else: {:reached, :marked})

  defp verdict(true, nil, _allowed?, _append?, _exempt?), do: nil

  # The append shape: the rows are the old list plus one new item, `[item | rest]` or
  # `rest ++ [item]`, also inside `Enum.take/2` (pipes are resolved), with `rest` an assigns
  # read (`socket.assigns.key`, `assigns.key`, `socket.assigns[:key]`, `Map.get(assigns, :key)`)
  # or a variable bound directly to one earlier in the clause. A re-fetch that only takes the
  # assigns as an argument (`Items.list(socket.assigns.scope)`) is not the shape.
  defp append_shape?(rows, body, line, aliases) do
    bound = {assigns_bindings(body, line, aliases), aliases}

    with {_, _, [inner, _n]} <- rows,
         {"Enum", :take} <- Calls.target(rows, aliases) do
      append?(inner, bound)
    else
      _ -> append?(rows, bound)
    end
  end

  defp append?([{:|, _, [_item, rest]}], bound), do: from_assigns?(rest, bound)
  defp append?({:++, _, [rest, [_item]]}, bound), do: from_assigns?(rest, bound)
  defp append?(_other, _bound), do: false

  defp from_assigns?({name, _, ctx}, {bound, _aliases}) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(bound, name)

  defp from_assigns?(expr, {_bound, aliases}), do: assigns_read?(expr, aliases)

  defp assigns_read?({{:., _, [node, key]}, _, []}, _aliases) when is_atom(key),
    do: assigns_node?(node)

  # `socket.assigns[:key]` parses to `Access.get` with the bare module atom
  defp assigns_read?({{:., _, [Access, :get]}, _, [node, _key | _]}, _aliases),
    do: assigns_node?(node)

  defp assigns_read?({_, _, [node, _key | _]} = expr, aliases),
    do: Calls.target(expr, aliases) == {"Map", :get} and assigns_node?(node)

  defp assigns_read?(_expr, _aliases), do: false

  defp assigns_node?({{:., _, [_socket, :assigns]}, _, []}), do: true
  defp assigns_node?({:assigns, _, ctx}) when is_atom(ctx), do: true
  defp assigns_node?(_node), do: false

  # Variables bound straight to an assigns read by a `name = ...` before the stream call's
  # line; a later rebinding to anything else drops the name again.
  defp assigns_bindings(body, line, aliases) do
    {_, names} =
      Macro.prewalk(body, MapSet.new(), fn
        {:=, meta, [{name, _, ctx}, value]} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node, bind(acc, name, value, {(meta[:line] || 0) < line, aliases})}

        node, acc ->
          {node, acc}
      end)

    names
  end

  defp bind(acc, _name, _value, {false, _aliases}), do: acc

  defp bind(acc, name, value, {true, aliases}) do
    if assigns_read?(value, aliases), do: MapSet.put(acc, name), else: MapSet.delete(acc, name)
  end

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
          key <- Calls.reachable(funs, name, arity),
          do: key

    MapSet.new(starts ++ callees)
  end

  defp allowed?(name, allowed, parts) do
    name in allowed or Enum.any?(parts, &String.contains?(Atom.to_string(name), &1))
  end

  defp reset?(opts) when is_list(opts), do: Keyword.get(opts, :reset) == true
  defp reset?(_), do: false
end

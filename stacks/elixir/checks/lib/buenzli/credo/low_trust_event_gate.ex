defmodule Buenzli.Credo.LowTrustEventGate do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [depth: 4, optional_mounts: ["mount_current_*"]],
    explanations: [
      check: """
      A low-trust LiveView (a guest, an invite link) re-checks the actor on every event
      through a fail-closed `handle_event` hook that its `on_mount` attaches. A branch
      that continues without the hook (an invalid or expired link that still renders)
      leaves every `handle_event` of the view open. A delegated role (a signed-in account
      acting for someone) is not this check's case: `HelperWriteRecheck` covers it.

      Point `files:` only at the modules whose mounts serve nothing but a visitor without
      an account (a guest, an invite or share link, an app password), never at a regular
      mount (session auth, a registration toggle, the main auth hook): every `{:cont, _}`
      of such a mount without the hook is reported, and none of those reports is a
      finding. The check sees that a `handle_event` hook is attached, not what it checks.

      In each `on_mount/4` clause, every `{:cont, socket}` return must be on a path that
      calls `attach_hook(_, _, :handle_event, _)` (directly, in the returned expression, or
      in a local function on the path). `{:halt, _}` is fine.
      An optional-identity mount (`optional_mounts:`, the phx.gen.auth
      `mount_current_*` convention) only assigns who is there, for pages that serve
      visitors before any identity (a join page); it is not flagged. A module whose
      writes are re-checked per write instead (`HelperWriteRecheck`)
      is left out of the scope in the config.
      Marker: `# event-gate-ok: <reason>` on the on_mount line (a mount that only
      assigns and is always followed by a gated one).
      """,
      params: [
        depth: "How many local call levels to follow.",
        optional_mounts: "Name globs of on_mount names that only assign an optional identity."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Render
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    depth = Params.get(params, :depth, __MODULE__)
    optional = Params.get(params, :optional_mounts, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    c = %{funs: Calls.functions(ast), aliases: Aliases.aliases(ast), depth: depth}

    issues =
      for clause <- Map.get(c.funs, {:on_mount, 4}, []),
          not optional_mount?(clause, optional),
          not Common.marked?(lines, clause.line, ["event-gate"]),
          uncovered?(Calls.unpipe(clause.body), false, c, depth, MapSet.new()) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "on_mount(#{inspect(hd(clause.args))}) continues on a path without a fail-closed handle_event hook: " <>
            "attach_hook(socket, _, :handle_event, _) on every {:cont, _} branch.",
          clause.line,
          "on_mount"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp optional_mount?(%{args: [name | _]}, globs) when is_atom(name),
    do: Render.name_matches?(name, globs)

  defp optional_mount?(_clause, _globs), do: false

  defp uncovered?({:cont, x}, cov, c, _d, _s),
    do: not cov and not attach?(x, c, c.depth, MapSet.new())

  defp uncovered?({:halt, _}, _cov, _c, _d, _s), do: false
  defp uncovered?({:fn, _, _}, _cov, _c, _d, _s), do: false

  defp uncovered?({:__block__, _, stmts}, cov, c, d, s) do
    {result, _cov} =
      Enum.reduce(stmts, {false, cov}, fn stmt, {found, cov} ->
        {found or uncovered?(stmt, cov, c, d, s), cov or attach?(stmt, c, c.depth, MapSet.new())}
      end)

    result
  end

  defp uncovered?({:case, _, [subject, [do: clauses]]}, cov, c, d, s) do
    cov = cov or attach?(subject, c, c.depth, MapSet.new())
    Enum.any?(clauses, &uncovered?(&1, cov, c, d, s))
  end

  defp uncovered?({kind, _, [condition, kw]}, cov, c, d, s)
       when kind in [:if, :unless] and is_list(kw) do
    cov = cov or attach?(condition, c, c.depth, MapSet.new())
    uncovered?(kw[:do], cov, c, d, s) or uncovered?(kw[:else], cov, c, d, s)
  end

  defp uncovered?({:with, _, args}, cov, c, d, s) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)
    step_cov = cov or Enum.any?(steps, &attach?(&1, c, c.depth, MapSet.new()))

    case opts do
      [kw] when is_list(kw) ->
        uncovered?(kw[:do], step_cov, c, d, s) or
          Enum.any?(Keyword.get(kw, :else, []), &uncovered?(&1, cov, c, d, s))

      _ ->
        false
    end
  end

  defp uncovered?({:->, _, [_args, body]}, cov, c, d, s), do: uncovered?(body, cov, c, d, s)

  # A capture is a value, not a return.
  defp uncovered?({_, _, args} = node, cov, c, d, s) when is_list(args) do
    keys = if match?({:&, _, _}, node), do: [], else: followable(node, c, d, s)

    cond do
      attach_call?(node) ->
        false

      keys != [] ->
        cov = cov or attach?(args, c, c.depth, MapSet.new())
        s = MapSet.union(s, MapSet.new(keys))

        Enum.any?(clauses(keys, c), &uncovered?(Calls.unpipe(&1.body), cov, c, d - 1, s))

      true ->
        Enum.any?(args, &uncovered?(&1, cov, c, d, s))
    end
  end

  defp uncovered?(list, cov, c, d, s) when is_list(list),
    do: Enum.any?(list, &uncovered?(&1, cov, c, d, s))

  defp uncovered?({a, b}, cov, c, d, s),
    do: uncovered?(a, cov, c, d, s) or uncovered?(b, cov, c, d, s)

  defp uncovered?(_other, _cov, _c, _d, _s), do: false

  # attach_hook(socket, name, :handle_event, fun), local or remote, anywhere in `ast`,
  # following local functions.
  defp attach?(ast, c, d, s) do
    {_ast, found} =
      Macro.prewalk(Calls.unpipe(ast), false, fn
        _node, true ->
          {nil, true}

        node, false ->
          {node, attach_call?(node) or local_attach?(node, c, d, s)}
      end)

    found
  end

  defp local_attach?(node, c, d, s) do
    keys = followable(node, c, d, s)
    s = MapSet.union(s, MapSet.new(keys))
    Enum.any?(clauses(keys, c), &attach?(&1.body, c, d - 1, s))
  end

  # The functions of the file that the call `node` reaches and the walk has not entered.
  defp followable(_node, _c, 0, _s), do: []

  defp followable(node, c, _d, s) do
    case Calls.call_of(node, c.aliases) do
      {:local, name, arity, _line} ->
        c.funs |> Calls.reachable(name, arity) |> Enum.reject(&MapSet.member?(s, &1))

      _ ->
        []
    end
  end

  defp clauses(keys, c), do: Enum.flat_map(keys, &Map.fetch!(c.funs, &1))

  defp attach_call?({:attach_hook, _, [_, _, :handle_event, _]}), do: true
  defp attach_call?({{:., _, [_mod, :attach_hook]}, _, [_, _, :handle_event, _]}), do: true
  defp attach_call?(_), do: false
end

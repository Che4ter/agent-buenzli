defmodule PhoenixGuardrails.Credo.LowTrustEventGate do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [depth: 4, optional_mounts: ["mount_current_*"]],
    explanations: [
      check: """
      A low-trust LiveView (a guest, an invite link, a delegated role) re-checks the actor
      on every event through a fail-closed `handle_event` hook that its `on_mount`
      attaches. A branch that continues without the hook (an invalid or expired link
      that still renders) leaves every `handle_event` of the view open.

      Configure the files to the low-trust auth modules. In each `on_mount/4` clause,
      every `{:cont, socket}` return must be on a path that calls
      `attach_hook(_, _, :handle_event, _)` (directly, in the returned expression, or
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

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Calls
  alias PhoenixGuardrails.Credo.Common.Render
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    depth = Params.get(params, :depth, __MODULE__)
    optional = Params.get(params, :optional_mounts, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    c = %{funs: Calls.functions(ast), depth: depth}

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

  defp uncovered?({name, _, args} = node, cov, c, d, s) when is_atom(name) and is_list(args) do
    key = {name, length(args)}

    cond do
      attach_call?(node) ->
        false

      d > 0 and Map.has_key?(c.funs, key) and not MapSet.member?(s, key) ->
        cov = cov or attach?(args, c, c.depth, MapSet.new())
        s = MapSet.put(s, key)
        Enum.any?(Map.fetch!(c.funs, key), &uncovered?(Calls.unpipe(&1.body), cov, c, d - 1, s))

      true ->
        Enum.any?(args, &uncovered?(&1, cov, c, d, s))
    end
  end

  defp uncovered?({_, _, args} = node, cov, c, d, s) when is_list(args) do
    if attach_call?(node), do: false, else: Enum.any?(args, &uncovered?(&1, cov, c, d, s))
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
          cond do
            attach_call?(node) ->
              {node, true}

            match?({name, _, args} when is_atom(name) and is_list(args), node) ->
              {name, _, args} = node
              key = {name, length(args)}

              if d > 0 and Map.has_key?(c.funs, key) and not MapSet.member?(s, key) do
                s = MapSet.put(s, key)
                {node, Enum.any?(Map.fetch!(c.funs, key), &attach?(&1.body, c, d - 1, s))}
              else
                {node, false}
              end

            true ->
              {node, false}
          end
      end)

    found
  end

  defp attach_call?({:attach_hook, _, [_, _, :handle_event, _]}), do: true
  defp attach_call?({{:., _, [_mod, :attach_hook]}, _, [_, _, :handle_event, _]}), do: true
  defp attach_call?(_), do: false
end

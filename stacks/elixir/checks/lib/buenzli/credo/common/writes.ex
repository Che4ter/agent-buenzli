defmodule Buenzli.Credo.Common.Writes do
  @moduledoc false
  # Stream calls, assign writes and domain write counting for the event-handler checks.

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ProjectIndex

  @default_write_prefixes ~w(create update delete put set insert save reorder leave mark copy duplicate move add remove replace attach apply reply reopen close start end fire send schedule register deliver request join submit approve reject revoke rename merge issue ask accept dismiss find_or_create get_or_create)

  @doc """
  The default of the `write_prefixes:` param of OneWritePerEvent, BangInEvent,
  SwallowedChangesetError and CatchAllElse. HelperWriteRecheck keeps its own list (a security
  check with `claim` and `release`, without the broader verbs): widening what it covers is not a
  refactor, so it does not use this one.
  """
  # `resolve`, `open` and `pick` are left out on purpose: they name lookups (`File.open`,
  # `resolve_entity`, `pick/2` of a value) as often as writes. A project whose own verbs write adds
  # them through `write_prefixes:`. `accept`, `dismiss`, `find_or_create` and `get_or_create` are
  # in: they name a write and read as a lookup nowhere (`find` and `get` alone stay out; a prefix
  # ends at `_`, so the controller's `accepts/2` does not match `accept`). `copy` stays (rc.3
  # ruling: no hit on the public apps, one read misnamed `copy_*` in the field; a project
  # whose `copy_*` functions read drops it through `write_prefixes:`).
  def default_write_prefixes, do: @default_write_prefixes

  @doc "Calls of `stream/3,4` in the AST: `[{name_atom, rows_ast, opts_ast, line}]` (pipes resolved)."
  def stream_calls(ast) do
    {_ast, acc} =
      ast
      |> Calls.unpipe()
      |> Macro.prewalk([], fn
        {:stream, meta, [_socket, name, rows | rest]} = node, acc when is_atom(name) ->
          {node, [{name, rows, List.first(rest), meta[:line]} | acc]}

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(acc)
  end

  @doc """
  Assign writes in the AST: `[{key_atom, value_ast, line}]` for `assign/3`,
  `assign/2` with a keyword list or map literal, and `assign_new/3` (value = its fn).
  """
  def assign_writes(ast) do
    {_ast, acc} =
      ast
      |> Calls.unpipe()
      |> Macro.prewalk([], fn node, acc -> {node, assign_write(node) ++ acc} end)

    Enum.reverse(acc)
  end

  defp assign_write({fun, meta, [_socket, key, value]})
       when fun in [:assign, :assign_new] and is_atom(key),
       do: [{key, value, meta[:line]}]

  defp assign_write({:assign, meta, [_socket, kw]}) when is_list(kw) do
    for {k, v} <- kw, is_atom(k), do: {k, v, meta[:line]}
  end

  defp assign_write({:assign, meta, [_socket, {:%{}, _, kv}]}) do
    for {k, v} <- kv, is_atom(k), do: {k, v, meta[:line]}
  end

  defp assign_write(_), do: []

  @doc "`\"Mod.fun\"` when `ast` is a domain write call (see `OneWritePerEvent`), else nil."
  def write_call(ast, ctx) do
    case Calls.call_of(ast, ctx.aliases) do
      {:remote, mod, fun, _arity, _line} ->
        if domain_write?(mod, fun, ctx), do: "#{mod}.#{fun}", else: nil

      _ ->
        nil
    end
  end

  @doc """
  True when `mod.fun` is in the domain layer (`ctx.prefix`), named like a write (`ctx.writes`,
  see `write_name?/2`) and `mod` is not a schema module of the run (`ctx.schemas`, a schema
  index of `ProjectIndex.build_schemas/1` or its table; absent: none).
  """
  def domain_write?(mod, fun, ctx) when is_binary(mod) and is_atom(fun),
    do:
      String.starts_with?(mod <> ".", ctx.prefix) and write_name?(fun, ctx.writes) and
        not schema_module?(ctx, mod)

  def domain_write?(_mod, _fun, _ctx), do: false

  @doc """
  True when `fun` is one of `prefixes` or starts with one followed by `_`, and is not a
  changeset builder: a name ending in `_changeset` (`create_changeset`, `update_changeset!`)
  builds a changeset and writes nothing.
  """
  def write_name?(fun, prefixes) when is_atom(fun) do
    name = Atom.to_string(fun)

    not String.ends_with?(String.trim_trailing(name, "!"), "_changeset") and
      Enum.any?(prefixes, fn p -> name == p or String.starts_with?(name, p <> "_") end)
  end

  @doc "True when `mod` is a schema module in `ctx.schemas` (see `domain_write?/3`)."
  def schema_module?(ctx, mod), do: ProjectIndex.schema_module?(Map.get(ctx, :schemas, %{}), mod)

  @doc "The schema index the per-file run gets from `with_schema_index/5`, else an empty one."
  def schema_index(params), do: Keyword.get_lazy(params, :schema_index, &ProjectIndex.empty/0)

  @doc """
  Calls `fun` with the params for the per-file runs of a write check
  (`run_on_all_source_files/3`). When `build?` (the check is configured and uses the write
  scope) and the run has files, the schema index spans every file of the run, not only the
  ones the check's `files:` filter passes (the schemas sit outside the web scope), and the
  params carry only a handle to it (`ProjectIndex.with_table/2`, key `:schema_index`). With
  no schema module in the run, or `build?` false, `fun` gets the params unchanged. A one-file
  run (the Credo hook after an edit) indexes that file only.
  """
  def with_schema_index(exec, source_files, params, build?, fun) do
    schemas =
      if build? and source_files != [] do
        exec
        |> Credo.Execution.get_source_files()
        |> Kernel.++(source_files)
        |> ProjectIndex.build_schemas()
      else
        ProjectIndex.empty()
      end

    if schemas == %{},
      do: fun.(params),
      else: ProjectIndex.with_table(schemas, &fun.([{:schema_index, &1} | params]))
  end

  @doc "True when the write params of `check` are set (`context_prefix:` is no placeholder)."
  def configured?(params, check), do: Common.unconfigured(params, check, [:context_prefix]) == nil

  @doc """
  The largest number of domain writes on one execution path of `ast`:
  `{count, [names]}`. Branches count as their maximum; local functions are
  followed up to `depth` levels.
  """
  def max_writes(ast, ctx, depth, seen), do: ast |> Calls.unpipe() |> mw(ctx, depth, seen)

  defp mw({:case, _, [subject, [do: clauses]]}, c, d, s),
    do: add(mw(subject, c, d, s), branches(clauses, c, d, s))

  defp mw({kind, _, [condition, kw]}, c, d, s) when kind in [:if, :unless] and is_list(kw),
    do: add(mw(condition, c, d, s), best([mw(kw[:do], c, d, s), mw(kw[:else], c, d, s)]))

  defp mw({:cond, _, [[do: clauses]]}, c, d, s), do: branches(clauses, c, d, s)

  defp mw({:with, _, args}, c, d, s) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)

    case opts do
      [kw] when is_list(kw) ->
        steps
        |> Enum.map(&mw(&1, c, d, s))
        |> Enum.reduce({0, []}, &add/2)
        |> add(best([mw(kw[:do], c, d, s), branches(Keyword.get(kw, :else, []), c, d, s)]))

      _ ->
        args |> Enum.map(&mw(&1, c, d, s)) |> Enum.reduce({0, []}, &add/2)
    end
  end

  defp mw({:fn, _, clauses}, c, d, s), do: branches(clauses, c, d, s)

  # A capture of a write is one write (where it is invoked), not two: do not descend
  # into its `Mod.fun` node, which would count again.
  defp mw({:&, _, _} = node, c, _d, _s) do
    case write_call(node, c) do
      name when is_binary(name) -> {1, [name]}
      nil -> {0, []}
    end
  end

  defp mw({:->, _, [_args, body]}, c, d, s), do: mw(body, c, d, s)

  defp mw({_, _, args} = node, c, d, s) when is_list(args) do
    inner = args |> Enum.map(&mw(&1, c, d, s)) |> Enum.reduce({0, []}, &add/2)

    case {write_call(node, c), Calls.call_of(node, c.aliases)} do
      {name, _} when is_binary(name) ->
        add({1, [name]}, inner)

      {nil, {:local, fname, arity, _}} ->
        key = {fname, arity}

        if d > 0 and Map.has_key?(c.funs, key) and not MapSet.member?(s, key) do
          s2 = MapSet.put(s, key)

          callee =
            c.funs
            |> Map.fetch!(key)
            |> Enum.map(&mw(Calls.unpipe(&1.body), c, d - 1, s2))
            |> best()

          add(inner, callee)
        else
          inner
        end

      _ ->
        inner
    end
  end

  defp mw(list, c, d, s) when is_list(list),
    do: list |> Enum.map(&mw(&1, c, d, s)) |> Enum.reduce({0, []}, &add/2)

  defp mw({a, b}, c, d, s), do: add(mw(a, c, d, s), mw(b, c, d, s))
  defp mw(_other, _c, _d, _s), do: {0, []}

  defp branches(clauses, c, d, s) when is_list(clauses),
    do: clauses |> Enum.map(&mw(&1, c, d, s)) |> best()

  defp branches(_clauses, _c, _d, _s), do: {0, []}

  defp best([]), do: {0, []}
  defp best(results), do: Enum.max_by(results, &elem(&1, 0))

  defp add({a, an}, {b, bn}), do: {a + b, an ++ bn}
end

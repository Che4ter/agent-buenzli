defmodule Buenzli.Credo.NoContextReadInUpdate do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      context_prefix: "MyApp.",
      allow: ["MyApp.Accounts.User.role_label"],
      guards: [],
      depth: 3
    ],
    explanations: [
      check: """
      A LiveComponent's `update/2` runs on every parent render that passes it new
      attrs. A database or context read there re-runs for every keystroke of the
      parent. Load once (`assign_new/3` with a function, or in the parent, passed as
      an attr) and keep `update/2` to assigning.

      In a `use ..., :live_component` module, flags a domain call (`context_prefix:`,
      not in `allow:`) reached from `update/2`, one issue per call site in `update/2`.
      A guarded load is not flagged:

      - inside an `assign_new` function;
      - a function passed as a capture to a load-once helper (`guards:`, e.g.
        `RevReload.refresh(socket, assigns, &load/1)`);
      - the branches of an `if`/`cond` whose condition compares a value kept on the
        socket (`socket.assigns[:key] == key`, `not same_card?` where
        `same_card? = socket.assigns[:card] == assigns.card`) or tests a
        `loaded*` flag on the socket;
      - a local function with a clause that returns its argument unchanged
        (`defp load(%{assigns: %{rev: rev, loaded_rev: rev}} = socket, _), do: socket`).

      A message clause is not flagged: an `update/2` clause whose first argument is a map pattern
      that does not bind the whole map and holds a value that is not a bare variable
      (`update(%{refresh: true}, socket)`, `update(%{event: {:added, id}}, socket)`) is reached
      through `send_update/3`, not on every parent render. The generic clause (`update(assigns, socket)`, `update(%{id: id} = assigns,
      socket)`) is still checked.

      Marker: `# update-load-ok: <reason>`.
      """,
      params: [
        context_prefix: "Module prefix of the domain layer.",
        allow: "Pure calls that are fine.",
        guards:
          "Load-once helpers (\"Mod.fun\", \"Mod.*\") whose capture arguments are not followed.",
        depth: "How many local call levels to follow."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do:
      Common.when_configured(
        source_file,
        params,
        __MODULE__,
        [:context_prefix],
        &configured_run/2
      )

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do:
      Common.once_per_run(
        exec,
        source_files,
        params,
        __MODULE__,
        Common.unconfigured(params, __MODULE__, [:context_prefix]),
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    prefix = Params.get(params, :context_prefix, __MODULE__)
    allow = Params.get(params, :allow, __MODULE__)
    guards = Params.get(params, :guards, __MODULE__)
    depth = Params.get(params, :depth, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    issues =
      for module <- Calls.module_bodies(ast),
          Calls.uses?(module, [:live_component]),
          funs = Calls.functions(module),
          clause <- Map.get(funs, {:update, 2}, []),
          not message_clause?(clause),
          body = Calls.unpipe(clause.body),
          opts = walk_opts(body, aliases, guards),
          {line, calls} <- sites(body, funs, aliases, depth, opts, prefix, allow),
          not Common.marked?(lines, line, ["update-load"]) do
        names = Enum.map_join(calls, ", ", fn {mod, fun} -> "#{mod}.#{fun}" end)
        {_mod, first} = hd(calls)

        Common.issue(
          issue_meta,
          __MODULE__,
          "update/2 reaches #{names}: load once (assign_new, the parent, or a guard on a key kept on the socket), keep update/2 to assigning.",
          line,
          "#{first}"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # `update(%{refresh: true}, socket)`: a map pattern, not bound as a whole (`= assigns`), with at
  # least one value that is not a bare variable (a literal, a tuple or a map): a message sent with
  # `send_update/3`. `%{id: id, user: user}` only destructures the parent's attrs.
  defp message_clause?(%{args: [{:%{}, _, [_ | _] = pairs} | _]}),
    do: Enum.any?(pairs, fn {_key, value} -> not bare_var?(value) end)

  defp message_clause?(_clause), do: false

  defp bare_var?({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: true
  defp bare_var?(_value), do: false

  # One entry per origin line in update/2: the domain calls reached from it.
  defp sites(body, funs, aliases, depth, opts, prefix, allow) do
    body
    |> Calls.reached_calls(funs, aliases, depth, opts)
    |> Enum.flat_map(fn
      {:remote, mod, fun, _arity, line} ->
        if String.starts_with?(mod <> ".", prefix) and not Calls.call_matches?(mod, fun, allow),
          do: [{line, {mod, fun}}],
          else: []

      _local ->
        []
    end)
    |> Enum.reverse()
    |> Enum.group_by(&elem(&1, 0), &elem(&1, 1))
    |> Enum.map(fn {line, calls} -> {line, Enum.uniq(calls)} end)
    |> Enum.sort()
  end

  defp walk_opts(body, aliases, guards) do
    guard_vars = guard_vars(body)

    [
      prune: &prune(&1, aliases, guards, guard_vars),
      skip_function: &identity_clause?/1
    ]
  end

  defp prune({:assign_new, meta, [socket, key, {:fn, _, _}]}, _a, _g, _v),
    do: {:assign_new, meta, [socket, key, nil]}

  defp prune({kind, meta, [condition, kw]} = node, _a, _g, vars)
       when kind in [:if, :unless] and is_list(kw) do
    if guard?(condition, vars), do: {kind, meta, [condition, nil]}, else: node
  end

  defp prune({:cond, meta, [[do: clauses]]}, _a, _g, vars) when is_list(clauses) do
    clauses =
      Enum.map(clauses, fn
        {:->, m, [[condition], body]} ->
          if guard?(condition, vars),
            do: {:->, m, [[condition], nil]},
            else: {:->, m, [[condition], body]}

        other ->
          other
      end)

    {:cond, meta, [[do: clauses]]}
  end

  defp prune(
         {{:., _, [{:__aliases__, ameta, parts}, fun]} = call, meta, args} = node,
         aliases,
         guards,
         _v
       )
       when is_list(args) and guards != [] do
    if Calls.call_matches?(Aliases.full_name(parts, aliases, ameta[:line]), fun, guards),
      do: {call, meta, Enum.map(args, &drop_capture/1)},
      else: node
  end

  defp prune(node, _a, _g, _v), do: node

  defp drop_capture({:&, _, _}), do: nil
  defp drop_capture(other), do: other

  # Variables bound in update/2 to a change guard (`same? = socket.assigns[:k] == k`).
  defp guard_vars(body) do
    {_ast, acc} =
      Macro.prewalk(body, MapSet.new(), fn
        {:=, _, [{name, _, ctx}, expr]} = node, acc when is_atom(name) and is_atom(ctx) ->
          if guard?(expr, acc), do: {node, MapSet.put(acc, name)}, else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp guard?({op, _, [x]}, vars) when op in [:not, :!], do: guard?(x, vars)

  defp guard?({op, _, [a, b]}, vars) when op in [:and, :or, :&&, :||],
    do: guard?(a, vars) or guard?(b, vars)

  defp guard?({op, _, [a, b]}, _vars) when op in [:==, :!=, :===, :!==],
    do: socket_read?(a) or socket_read?(b)

  defp guard?({name, _, ctx}, vars) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(vars, name)

  defp guard?(expr, _vars), do: loaded_flag?(expr)

  # `socket.assigns.loaded`, `socket.assigns[:loaded_for]`, `Map.get(socket.assigns, :loaded)`
  defp loaded_flag?(expr) do
    socket_read?(expr) and
      expr
      |> Macro.to_string()
      |> String.match?(~r/assigns(\.|\[:|, :)loaded/)
  end

  defp socket_read?(ast) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:., _, [{:socket, _, ctx}, :assigns]} = node, _acc when is_atom(ctx) -> {node, true}
        node, acc -> {node, acc}
      end)

    found
  end

  # A clause that returns its (socket) argument unchanged: the function loads only
  # when its other clauses match, i.e. when a key changed.
  defp identity_clause?(clauses) do
    length(clauses) > 1 and
      Enum.any?(clauses, fn
        %{body: [do: {name, _, ctx}], args: args} when is_atom(name) and is_atom(ctx) ->
          Enum.any?(args, &binds?(&1, name))

        _ ->
          false
      end)
  end

  defp binds?(pattern, name), do: name in Calls.pattern_vars(pattern)
end

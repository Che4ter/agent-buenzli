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
      A call whose function only computes from its arguments (a changeset or form builder, a
      pure helper) is not flagged: the check follows it through the files of the run, as
      NoWorkInRender does. What it cannot follow (a macro, a dependency other than
      `Ecto.Changeset`, a protocol, `apply/3`, a file outside the run) is flagged, so a run on
      one file flags every domain call.
      See "Credo on changed files only" in the package README.

      A guarded load is not flagged:

      - inside `assign_new` (the third argument);
      - a function passed as a capture to a load-once helper (`guards:`, e.g.
        `RevReload.refresh(socket, assigns, &load/1)`);
      - the branches of an `if`/`unless`/`cond` whose condition is about what changed:
        `changed?(socket, :key)`, a comparison of a value kept on the socket with a new one
        or with `nil` (`socket.assigns[:key] == key`, `not same_card?` where
        `same_card? = socket.assigns[:card] == assigns.card`),
        `is_map_key(socket.assigns, :key)` (or `Map.has_key?/2`), or a `loaded*` flag on the
        socket. In a `cond`, a guard clause that gives the socket back
        (`is_map_key(socket.assigns, :key) -> socket`) also covers the clauses after it.
        A comparison with a literal or a module attribute (`socket.assigns.mode == :edit`,
        `socket.assigns.rows == []`) is no guard; with `or`, both sides must be one;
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
  alias Buenzli.Credo.Common.Reads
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
      Reads.run_indexed(
        exec,
        source_files,
        params,
        __MODULE__,
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    domain = %{
      prefix: Params.get(params, :context_prefix, __MODULE__),
      allow: Params.get(params, :allow, __MODULE__),
      index: Reads.index(params)
    }

    guards = Params.get(params, :guards, __MODULE__)
    depth = Params.get(params, :depth, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    issues =
      for module <- Calls.module_bodies(ast),
          Calls.uses?(module, [:live_component], aliases),
          funs = Calls.functions(module),
          clause <- Map.get(funs, {:update, 2}, []),
          not message_clause?(clause),
          body = Calls.unpipe(clause.body),
          opts = walk_opts(body, aliases, guards),
          {line, calls} <- sites(body, funs, aliases, depth, opts, domain),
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
  defp sites(body, funs, aliases, depth, opts, domain) do
    body
    |> Calls.reached_calls(funs, aliases, depth, opts)
    |> Enum.flat_map(fn
      {:remote, mod, fun, arity, line} ->
        if reads?(mod, fun, arity, domain), do: [{line, {mod, fun}}], else: []

      _local ->
        []
    end)
    |> Enum.reverse()
    |> Enum.group_by(&elem(&1, 0), &elem(&1, 1))
    |> Enum.map(fn {line, calls} -> {line, Enum.uniq(calls)} end)
    |> Enum.sort()
  end

  # A domain call that does more than compute from its arguments. The walk is asked last.
  defp reads?(mod, fun, arity, %{prefix: prefix, allow: allow, index: index}) do
    String.starts_with?(mod <> ".", prefix) and not Calls.call_matches?(mod, fun, allow) and
      Reads.effect(index, mod, fun, arity) != :pure
  end

  defp walk_opts(body, aliases, guards) do
    env = guard_env(body, aliases)

    [
      prune: &prune(&1, guards, env),
      skip_function: &identity_clause?/1
    ]
  end

  defp prune({:assign_new, meta, [socket, key, _fun]}, _guards, _env),
    do: {:assign_new, meta, [socket, key, nil]}

  defp prune({kind, meta, [condition, kw]} = node, _guards, env)
       when kind in [:if, :unless] and is_list(kw) do
    if guard?(condition, env), do: {kind, meta, [condition, nil]}, else: node
  end

  defp prune({:cond, meta, [[do: clauses]]}, _guards, env) when is_list(clauses) do
    {clauses, _left?} = Enum.map_reduce(clauses, false, &prune_clause(&1, &2, env))
    {:cond, meta, [[do: clauses]]}
  end

  defp prune(
         {{:., _, [{:__aliases__, ameta, parts}, fun]} = call, meta, args} = node,
         guards,
         %{aliases: aliases}
       )
       when is_list(args) and guards != [] do
    if Calls.call_matches?(Aliases.full_name(parts, aliases, ameta[:line]), fun, guards),
      do: {call, meta, Enum.map(args, &drop_capture/1)},
      else: node
  end

  defp prune(node, _guards, _env), do: node

  # A `cond` clause on what changed runs only then. After one that leaves the socket alone
  # (`is_map_key(socket.assigns, :x) -> socket`), so do the clauses that follow.
  defp prune_clause({:->, meta, [[condition], body]}, left?, env) do
    guard? = guard?(condition, env)
    node = {:->, meta, [[condition], if(left? or guard?, do: nil, else: body)]}
    {node, left? or (guard? and untouched?(body))}
  end

  defp prune_clause(other, left?, _env), do: {other, left?}

  # A variable, or a tuple of an atom and a variable (`{:ok, socket}`).
  defp untouched?({tag, value}) when is_atom(tag), do: untouched?(value)
  defp untouched?({name, _, ctx}), do: is_atom(name) and is_atom(ctx)
  defp untouched?(_body), do: false

  defp drop_capture({:&, _, _}), do: nil
  defp drop_capture(other), do: other

  # Variables bound in update/2 to a change guard (`same? = socket.assigns[:k] == k`).
  # Returns what `guard?/2` needs: these variables and the file's aliases.
  defp guard_env(body, aliases) do
    {_ast, env} =
      Macro.prewalk(body, %{vars: MapSet.new(), aliases: aliases}, fn
        {:=, _, [{name, _, ctx}, expr]} = node, env when is_atom(name) and is_atom(ctx) ->
          if guard?(expr, env),
            do: {node, %{env | vars: MapSet.put(env.vars, name)}},
            else: {node, env}

        node, env ->
          {node, env}
      end)

    env
  end

  defp guard?({op, _, [x]}, env) when op in [:not, :!], do: guard?(x, env)

  defp guard?({op, _, [a, b]}, env) when op in [:and, :&&],
    do: guard?(a, env) or guard?(b, env)

  defp guard?({op, _, [a, b]}, env) when op in [:or, :||],
    do: guard?(a, env) and guard?(b, env)

  defp guard?({op, _, [a, b]}, _env) when op in [:==, :!=, :===, :!==],
    do: compares?(a, b) or compares?(b, a)

  # `Phoenix.Component.changed?/2`, imported.
  defp guard?({:changed?, _, [subject, _key]}, _env), do: socket?(subject)

  defp guard?({:is_map_key, _, [map, _key]}, _env), do: socket_read?(map)

  defp guard?({{:., _, _}, _, args} = node, env) do
    case {Calls.target(node, env.aliases), args} do
      {{"Phoenix.Component", :changed?}, [subject, _key]} -> socket?(subject)
      {{"Map", :has_key?}, [map, _key]} -> socket_read?(map)
      _ -> loaded_flag?(node)
    end
  end

  defp guard?({name, _, ctx}, env) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(env.vars, name)

  defp guard?(expr, _env), do: loaded_flag?(expr)

  # A value kept on the socket against another one. Against `nil` it asks whether it is there;
  # against another fixed value it holds on every update for as long as the value stands.
  defp compares?(kept, other), do: socket_read?(kept) and not fixed?(other)

  defp fixed?(nil), do: false
  defp fixed?(value), do: value |> Macro.postwalk(&as_literal/1) |> Macro.quoted_literal?()

  # What `Macro.quoted_literal?/1` does not take, though it is the same on every update.
  defp as_literal({:@, _, _}), do: 0
  defp as_literal({:-, _, [value]}), do: value

  defp as_literal({name, _, [{:<<>>, _, parts}, _modifiers]} = node) when is_atom(name) do
    if String.starts_with?(Atom.to_string(name), "sigil_") and Enum.all?(parts, &is_binary/1),
      do: 0,
      else: node
  end

  defp as_literal(node), do: node

  defp socket?({:socket, _, ctx}), do: is_atom(ctx)
  defp socket?(ast), do: socket_read?(ast)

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

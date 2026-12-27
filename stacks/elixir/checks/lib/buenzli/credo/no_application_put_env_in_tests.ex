defmodule Buenzli.Credo.NoApplicationPutEnvInTests do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [exempt_moduletags: []],
    explanations: [
      check: """
      `Application.put_env/3,4`, `Application.put_all_env/2,3`, `Application.delete_env/2,3` and
      the Erlang `:application.set_env/3,4`, `:application.unset_env/2,3` write global state, which
      forces `async: false` and slows the whole suite (TEST-06). Pass the value into the code
      under test as an argument instead.

      A module that really proves a VM-wide contract can be exempted with a module tag listed
      in `exempt_moduletags:` (`[:integration]`: `@moduletag :integration`,
      `@moduletag integration: true` or `@moduletag [:integration, :slow]`, with its reason in a
      comment); the tag exempts its own module only. `@describetag` exempts its `describe` block
      and `@tag` the next test. The default list is empty.

      The `:application` calls count like their `Application` twins in an undo and in a read.

      The undo of a write is not reported: inside `on_exit/1,2` or an `after` block, a
      `put_env`/`put_all_env` of a variable that the same test or setup bound directly from a `get_env`,
      `fetch_env` or `fetch_env!` call of the same app and key, and a `delete_env` of an app and key (literal atoms) that
      the same test or setup (or any test of the module) put. A call from there into a local `def`/`defp` is followed one step (a `delete_env` of a key the module puts; a `put_env` of a parameter under a key the module reads, when every call of that helper in the module sits in an undo block and passes a variable its own test or setup saved from a read of the same app and key; the key may be a parameter as well, then every call must be such an undo and pass a literal key), a `case saved do {:ok, old} -> ...` unwrap of a saved `fetch_env` counts, and a key may be a literal module alias, or `unquote(key)` within one macro. A put of a literal default is not proven a restore and takes the marker. The put itself is reported. A deliberate write in an
      `async: false` module takes `# app-env-ok: <reason>` on the line or above it.

      `test/test_helper.exs` is suite setup that runs before any test: not reported.

      Params: `exempt_moduletags`. Scope the check to the test files with Credo's `files:`.
      """,
      params: [
        exempt_moduletags: "Module tags (atoms) whose files may write the application env."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @writes [
    {"Application", :put_env},
    {"Application", :put_all_env},
    {"Application", :delete_env},
    {":application", :set_env},
    {":application", :unset_env}
  ]

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    if Path.basename(source_file.filename) == "test_helper.exs" and
         source_file.filename |> Path.dirname() |> Path.basename() == "test",
       do: [],
       else: check(source_file, params)
  end

  defp check(source_file, params) do
    exempt = Params.get(params, :exempt_moduletags, __MODULE__)
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)

    # A piped read or write has the same arguments as the direct call.
    ast = source_file |> SourceFile.ast() |> Calls.unpipe()

    ctx = %{
      undo: MapSet.new(),
      puts: [],
      reads: [],
      funs: %{},
      aliases: Aliases.aliases(ast)
    }

    ast
    |> stmts()
    |> scan(exempt, nil, false, ctx)
    |> Enum.reject(fn {line, _call, _trigger} -> Common.marked?(lines, line, ["app-env"]) end)
    |> Enum.map(fn {line, call, trigger} -> issue(issue_meta, line, call, trigger) end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp stmts({:__block__, _, list}) when is_list(list), do: list
  defp stmts(nil), do: []
  defp stmts(node), do: [node]

  # The env writes of a list of statements. `exempt?` is inherited from an enclosing describe;
  # a `@moduletag` / `@describetag` (per `scope_tag`) in the statements exempts the whole scope;
  # a `@tag` exempts the next `test`. A nested module does not inherit.
  defp scan(statements, exempt, scope_tag, inherited?, ctx) do
    scope? = inherited? or Enum.any?(statements, &tag_stmt?(&1, scope_tag, exempt))
    ctx = if scope_tag == :moduletag, do: module_ctx(statements, ctx.aliases), else: ctx

    {calls, _pending} =
      Enum.reduce(statements, {[], false}, &scan_stmt(&1, &2, exempt, scope?, ctx))

    calls
  end

  defp scan_stmt({:@, _, [{:tag, _, [tag]}]}, {acc, pending?}, exempt, _scope?, _ctx),
    do: {acc, pending? or exempt_tag?(tag, exempt)}

  defp scan_stmt({:@, _, [{tag, _, _}]}, {acc, pending?}, _exempt, _scope?, _ctx)
       when tag in [:moduletag, :describetag],
       do: {acc, pending?}

  defp scan_stmt({:defmodule, _, [_name, [do: body]]}, {acc, pending?}, exempt, _scope?, ctx),
    do: {acc ++ scan(stmts(body), exempt, :moduletag, false, ctx), pending?}

  defp scan_stmt({:describe, _, [_name, [do: body]]}, {acc, pending?}, exempt, scope?, ctx),
    do: {acc ++ scan(stmts(body), exempt, :describetag, scope?, ctx), pending?}

  defp scan_stmt({:test, _, _} = stmt, {acc, pending?}, exempt, scope?, ctx),
    do: {acc ++ calls_in(stmt, exempt, scope? or pending?, ctx), false}

  defp scan_stmt(stmt, {acc, pending?}, exempt, scope?, ctx),
    do: {acc ++ calls_in(stmt, exempt, scope?, ctx), pending?}

  defp tag_stmt?({:@, _, [{kind, _, [tag]}]}, kind, exempt)
       when kind in [:moduletag, :describetag],
       do: exempt_tag?(tag, exempt)

  defp tag_stmt?(_stmt, _kind, _exempt), do: false

  defp exempt_tag?(tag, exempt), do: Enum.any?(tags(tag), &(&1 in exempt))

  # The writes inside one statement (none when it is exempt); a module defined inside it is
  # scanned on its own.
  defp calls_in(node, exempt, exempt?, ctx) do
    undo = MapSet.union(ctx.undo, undo_sites(node, ctx))

    {_ast, found} =
      Macro.prewalk(node, [], fn
        {:defmodule, _, [_name, [do: body]]}, acc ->
          {nil, scan(stmts(body), exempt, :moduletag, false, ctx) ++ acc}

        {_, meta, _} = n, acc when not exempt? ->
          target = Calls.target(n, ctx.aliases)

          if target in @writes and not MapSet.member?(undo, site(n)),
            do: {n, [write(target, meta[:line]) | acc]},
            else: {n, acc}

        n, acc ->
          {n, acc}
      end)

    Enum.reverse(found)
  end

  defp write({mod, fun}, line), do: {line, "#{mod}.#{fun}", Atom.to_string(fun)}

  # The env calls of one test or setup that only undo an earlier write: inside `on_exit` or an
  # `after` block, a put of a variable saved from a read, or a delete of an app and key that the
  # same statement put outside those blocks.
  defp undo_sites(node, ctx) do
    %{aliases: aliases} = ctx
    saved = saved_vars(node, aliases)
    {in_undo, outside} = split_calls(node, aliases)
    put_keys = for({n, key} <- outside, key != nil, put?(n, aliases), do: key) ++ ctx.puts

    for {n, key} <- in_undo,
        restore?(n, key, saved, put_keys, aliases),
        into: MapSet.new(),
        do: site(n)
  end

  defp site({{:., _, _}, meta, _args}), do: {meta[:line], meta[:column]}

  # `{fun, args}` of an application env call, the Erlang spellings under the `Application` names;
  # nil for any other node.
  defp env_call({_, _, args} = node, aliases) do
    case Calls.target(node, aliases) do
      {"Application", fun} -> {fun, args}
      {":application", fun} -> {erlang_name(fun, length(args)), args}
      _ -> nil
    end
  end

  defp env_call(_node, _aliases), do: nil

  defp erlang_name(:set_env, arity) when arity >= 3, do: :put_env
  defp erlang_name(:unset_env, _arity), do: :delete_env
  defp erlang_name(fun, _arity), do: fun

  defp env_fun(node, aliases) do
    case env_call(node, aliases) do
      {fun, _args} -> fun
      nil -> nil
    end
  end

  # `{in_undo, outside}`: the `{call, {app, key}}` pairs of the env calls inside an undo block
  # (`on_exit` arguments, the `after` of a `try`) and those outside every such block.
  defp split_calls(node, aliases) do
    {_ast, in_undo} =
      Macro.prewalk(node, [], fn
        {:on_exit, _, args} = n, acc when is_list(args) ->
          {n, env_calls(args, aliases) ++ acc}

        {:try, _, [opts]} = n, acc when is_list(opts) ->
          {n, env_calls(opts[:after], aliases) ++ acc}

        n, acc ->
          {n, acc}
      end)

    skip = MapSet.new(in_undo, fn {n, _key} -> site(n) end)

    outside =
      Enum.reject(env_calls(node, aliases), fn {n, _key} -> MapSet.member?(skip, site(n)) end)

    {in_undo, outside}
  end

  defp env_calls(nil, _aliases), do: []

  defp env_calls(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn n, acc ->
        if env_call(n, aliases),
          do: {n, [{n, call_key(n, aliases)} | acc]},
          else: {n, acc}
      end)

    found
  end

  defp call_key({{:., _, [_mod, _fun]}, _, [app, key | _]}, aliases) when is_atom(app) do
    case key_term(key, aliases) do
      nil -> nil
      key -> {app, key}
    end
  end

  defp call_key(_call, _aliases), do: nil

  # A key is a literal atom or a module, under its full name (`Mod.Name`).
  defp key_term(key, _aliases) when is_atom(key), do: key

  defp key_term({:__aliases__, _, _} = key, aliases) do
    with name when is_binary(name) <- Calls.module_name(key, aliases), do: {:alias, name}
  end

  # `unquote(key)` in the quote of a macro: the same key within that macro only.
  defp key_term({:unquote, _, [{name, _, ctx}]}, _aliases) when is_atom(name) and is_atom(ctx),
    do: {:unquote, name}

  defp key_term(_key, _aliases), do: nil

  # A key that means the same everywhere in the module.
  defp module_key?({_app, {:unquote, _name}}), do: false
  defp module_key?(key), do: key != nil

  # What the statements of one module know: the keys it puts (outside undo blocks) and reads, and
  # the sites of the local-helper restores (see `helper_undo_sites/3`).
  defp module_ctx(statements, aliases) do
    block = {:__block__, [], statements}
    {_in_undo, outside} = split_calls(block, aliases)
    puts = for {n, key} <- outside, module_key?(key), put?(n, aliases), do: key

    reads =
      for {n, key} <- env_calls(block, aliases), module_key?(key), read?(n, aliases), do: key

    funs = statements |> Enum.filter(&definition?/1) |> Calls.functions()
    ctx = %{undo: MapSet.new(), puts: puts, reads: reads, funs: funs, aliases: aliases}
    %{ctx | undo: helper_undo_sites(statements, ctx)}
  end

  defp read?(node, aliases), do: env_fun(node, aliases) in [:get_env, :fetch_env, :fetch_env!]

  defp definition?({kind, _, _}), do: kind in [:def, :defp]
  defp definition?(_statement), do: false

  # One call into a local `def`/`defp` from an undo block (`on_exit`, `after`) is followed: in the
  # helper's clauses a `delete_env` of a key the module puts is a restore, and a `put_env` of a
  # parameter is one only when every call of that helper in the module sits in an undo block and
  # passes, for that parameter, a variable its own test or setup saved from a read of the same app
  # and key. A literal default, or one call from a test body, keeps the put reported. The key may
  # be a parameter too: then it is the one each call passes, and every call of the helper has to
  # sit in an undo block for the delete as well.
  defp helper_undo_sites(statements, ctx) do
    units = units(statements)
    total = statements |> Enum.flat_map(&all_calls(&1, ctx)) |> Enum.frequencies()

    undo_calls =
      for unit <- units,
          saved = saved_vars(unit, ctx.aliases),
          {key, args, _site} <- undo_local_calls(unit, ctx),
          do: {key, args, saved}

    undo_by_key = Enum.group_by(undo_calls, &elem(&1, 0))

    for {key, _calls} <- undo_by_key,
        clause <- Map.fetch!(ctx.funs, key),
        # a parameter the body binds again no longer holds what the call passed
        params = clause.args |> Enum.map(&kept_param(&1, bound_in(clause.body))),
        calls = {params, Map.fetch!(undo_by_key, key), total[key]},
        {n, k} <- env_calls(clause.body, ctx.aliases),
        helper_restore?(n, k || key_param(n, params), calls, ctx),
        into: MapSet.new(),
        do: site(n)
  end

  defp kept_param(arg, bound), do: if(Enum.any?(vars_in(arg), &(&1 in bound)), do: nil, else: arg)

  # The names a `=`, a generator or a clause in `body` binds; the clauses of `cond` hold conditions.
  defp bound_in(body) do
    {_ast, names} =
      Macro.prewalk(body, [], fn
        {:cond, _, [[do: clauses]]}, acc when is_list(clauses) ->
          {for({:->, _, [conditions, clause_body]} <- clauses, do: {conditions, clause_body}),
           acc}

        {op, _, [lhs, _rhs]} = n, acc when op in [:=, :<-] ->
          {n, Calls.pattern_vars(lhs) ++ acc}

        # `case old do old ->` is the same value
        {:case, meta, [{name, _, ctx} = subject, [do: clauses]]}, acc
        when is_atom(name) and is_atom(ctx) and is_list(clauses) ->
          {{:case, meta, [subject, [do: Enum.map(clauses, &without_subject(&1, name))]]}, acc}

        {:->, _, [patterns, _body]} = n, acc ->
          {n, patterns |> without_guard() |> Calls.pattern_vars() |> Kernel.++(acc)}

        n, acc ->
          {n, acc}
      end)

    names
  end

  defp without_subject({:->, meta, [patterns, body]}, name) do
    case without_guard(patterns) do
      [{^name, _, ctx}] when is_atom(ctx) -> {:->, meta, [[], body]}
      _other -> {:->, meta, [patterns, body]}
    end
  end

  defp without_subject(other, _name), do: other

  defp without_guard([{:when, _, parts}]), do: Enum.drop(parts, -1)
  defp without_guard(patterns), do: patterns

  # The statements that are one test, setup or free-standing block (a `describe` is opened, a
  # `def`/`defp` and a nested module are not units).
  defp units(statements) do
    Enum.flat_map(statements, fn
      {:describe, _, [_name, [do: body]]} -> units(stmts(body))
      {kind, _, _} when kind in [:def, :defp, :defmodule] -> []
      stmt -> [stmt]
    end)
  end

  defp undo_local_calls(unit, ctx) do
    {_ast, found} =
      Macro.prewalk(unit, [], fn
        {:on_exit, _, args} = n, acc when is_list(args) ->
          {n, local_calls(args, ctx) ++ acc}

        {:try, _, [opts]} = n, acc when is_list(opts) ->
          {n, local_calls(opts[:after], ctx) ++ acc}

        n, acc ->
          {n, acc}
      end)

    # a call in an `after` inside `on_exit` was found twice
    Enum.uniq_by(found, fn {key, _args, site} -> {key, site} end)
  end

  defp helper_restore?(node, key, calls, ctx),
    do: helper_restore?(env_fun(node, ctx.aliases), env_call(node, ctx.aliases), key, calls, ctx)

  defp helper_restore?(:delete_env, _call, {:param, _, _} = key, calls, ctx) do
    {_head_args, undo_calls, total} = calls
    total == length(undo_calls) and Enum.all?(undo_calls, &(passed_key(key, &1, ctx) in ctx.puts))
  end

  defp helper_restore?(:delete_env, _call, key, _calls, ctx), do: key != nil and key in ctx.puts

  defp helper_restore?(:put_env, {_fun, args}, key, calls, ctx) do
    {head_args, undo_calls, total} = calls

    with {:var, name} <- saved_arg(:put_env, args),
         true <- total == length(undo_calls),
         [_ | _] = positions <- positions_of(head_args, name) do
      Enum.all?(undo_calls, fn call ->
        key = passed_key(key, call, ctx)
        key != nil and key in ctx.reads and passes_saved?(call, positions, key)
      end)
    else
      _ -> false
    end
  end

  defp helper_restore?(_fun, _call, _key, _calls, _ctx), do: false

  # `{:param, app, position}` of a key that is a plain parameter of the helper.
  defp key_param({{:., _, _}, _, [app, {name, _, ctx} | _]}, head_args)
       when is_atom(app) and is_atom(name) and is_atom(ctx) do
    case Enum.find_index(head_args, &(var(&1) == {:var, name})) do
      nil -> nil
      position -> {:param, app, position}
    end
  end

  defp key_param(_call, _head_args), do: nil

  # The key a call of the helper writes, nil when the call does not say it.
  defp passed_key({:param, app, position}, {_name, call_args, _saved}, ctx) do
    with key when key != nil <- call_args |> Enum.at(position) |> key_term(ctx.aliases),
         true <- module_key?({app, key}),
         do: {app, key},
         else: (_ -> nil)
  end

  defp passed_key(key, _call, _ctx), do: key

  # The call passes, at every position of the parameter, a variable saved from `key`.
  defp passes_saved?({_name, call_args, saved}, positions, key) do
    Enum.all?(positions, fn i ->
      case call_args |> Enum.at(i) |> var() do
        {:var, v} -> Map.get(saved, v) == key
        _other -> false
      end
    end)
  end

  defp positions_of(head_args, name) do
    for {arg, i} <- Enum.with_index(head_args), name in vars_in(arg), do: i
  end

  # The module's own functions the statement calls, one `{name, arity}` per call (a `def`'s head
  # is not a call).
  defp all_calls({kind, _, [_head | rest]}, ctx) when kind in [:def, :defp],
    do: for({key, _args, _site} <- local_calls(rest, ctx), do: key)

  defp all_calls(stmt, ctx), do: for({key, _args, _site} <- local_calls(stmt, ctx), do: key)

  # `{{name, arity} of the definition, args as written, site}` per call of an own function; the
  # argument of a capture is its `fun/arity`, never a saved variable.
  defp local_calls(ast, ctx) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn node, acc -> {node, own_calls(node, ctx) ++ acc} end)

    found
  end

  defp own_calls({_, meta, args} = node, ctx) when is_list(args) do
    case Calls.call_of(node, ctx.aliases) do
      {:local, name, arity, _line} ->
        for key <- Calls.reachable(ctx.funs, name, arity),
            do: {key, args, {meta[:line], meta[:column]}}

      _ ->
        []
    end
  end

  defp own_calls(_node, _ctx), do: []

  defp vars_in(ast) do
    {_ast, vars} =
      Macro.prewalk(ast, [], fn
        {name, _, ctx} = n, acc when is_atom(name) and is_atom(ctx) -> {n, [name | acc]}
        n, acc -> {n, acc}
      end)

    vars
  end

  defp put?(node, aliases), do: env_fun(node, aliases) == :put_env

  defp restore?(call, key, saved, put_keys, aliases) do
    {fun, args} = env_call(call, aliases)

    case {fun, saved_arg(fun, args)} do
      {:delete_env, _} ->
        key != nil and key in put_keys

      {:put_env, {:var, name}} ->
        match?({:ok, {_app, _key}}, Map.fetch(saved, name)) and
          Map.fetch!(saved, name) == call_key(call, aliases)

      {:put_all_env, {:var, name}} ->
        Map.has_key?(saved, name)

      _other ->
        false
    end
  end

  # The value argument when it is a bare variable: the third of `put_env`, the first of
  # `put_all_env`.
  defp saved_arg(:put_env, [_app, _key, value | _]), do: var(value)
  defp saved_arg(:put_all_env, [value | _]), do: var(value)
  defp saved_arg(_fun, _args), do: nil

  defp var({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: {:var, name}
  defp var(_ast), do: nil

  # `%{variable => {app, key}}` for the variables the statement binds directly from a read of
  # the application env (`x = Application.get_env(...)`, `{:ok, x} = Application.fetch_env(...)`).
  # A wrapped read is not a saved value.
  defp saved_vars(node, aliases) do
    {_ast, direct} =
      Macro.prewalk(node, %{}, fn
        {:=, _, [lhs, rhs]} = n, acc ->
          with name when name != nil <- bound_var(lhs),
               {:ok, key} <- env_read(rhs, aliases) do
            {n, Map.put(acc, name, key)}
          else
            _ -> {n, acc}
          end

        n, acc ->
          {n, acc}
      end)

    unwrap_cases(node, direct)
  end

  # `case saved do {:ok, old} -> ... end`: `old` carries the saved value of `saved`.
  defp unwrap_cases(node, saved) do
    {_ast, vars} =
      Macro.prewalk(node, saved, fn
        {:case, _, [subject, [do: clauses]]} = n, acc when is_list(clauses) ->
          with name when name != nil <- bound_var(subject),
               {:ok, key} <- Map.fetch(saved, name) do
            {n, Enum.reduce(clauses, acc, &unwrap_clause(&1, &2, key))}
          else
            _ -> {n, acc}
          end

        n, acc ->
          {n, acc}
      end)

    vars
  end

  defp unwrap_clause({:->, _, [[pattern], _body]}, acc, key) do
    case bound_var(pattern) do
      nil -> acc
      name -> Map.put_new(acc, name, key)
    end
  end

  defp unwrap_clause(_clause, acc, _key), do: acc

  defp bound_var({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: name
  defp bound_var({:ok, {name, _, ctx}}) when is_atom(name) and is_atom(ctx), do: name
  defp bound_var(_lhs), do: nil

  defp env_read(call, aliases) do
    if env_fun(call, aliases) in [:get_env, :fetch_env, :fetch_env!, :get_all_env],
      do: {:ok, call_key(call, aliases)},
      else: :error
  end

  # The atoms a tag argument switches on: `:integration`, `integration: true`,
  # `[:integration, :slow]` and `[integration: true, slow: 1]` (a tag set to `false` is off).
  defp tags(tag) when is_atom(tag), do: [tag]
  defp tags(tags) when is_list(tags), do: Enum.flat_map(tags, &tag/1)
  defp tags(_other), do: []

  defp tag(tag) when is_atom(tag), do: [tag]
  defp tag({tag, value}) when is_atom(tag) and value not in [false, nil], do: [tag]
  defp tag(_other), do: []

  defp issue(issue_meta, line, call, trigger) do
    Common.issue(
      issue_meta,
      __MODULE__,
      "TEST-06: pass the value as an argument instead of #{call}, " <>
        "or tag the module with an exempt moduletag and state why",
      line,
      trigger
    )
  end
end

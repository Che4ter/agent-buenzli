defmodule Buenzli.Credo.IndexFromParams do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      The browser sends any index it likes (WEB-20). `Enum.at/2`, `List.replace_at/3` and the
      others count a negative one from the end, so a forged `-1` edits the last item, and
      `Enum.fetch!/2` raises on one that is too large. Send the item's id and look that up; in a
      list that never changes, parse the index and check `0 <= i < length(list)`.

      `List.delete_at` reports with a range check too: the list changes, and a second click that
      leaves before the answer to the first still has the old position, so it removes another row
      than the one clicked. Give each row a key, send the key and find the row by it.

      Reads `handle_event/3`: the index argument of `Enum.at`, `fetch`, `fetch!` and
      `List.replace_at`, `delete_at`, `update_at`, `insert_at`, `pop_at`, when it is a param, or
      a variable bound to one, also through `String.to_integer`, `Integer.parse`, `Map.get` or
      `+` and `-`, or through a function of the project that parses a number and returns it (no
      range check, no `max`, `min` or `clamp`, no other call that gets the number). A
      name that is bound again to something else is no param from there on. A `<`, `<=`, `>`,
      `>=` or `in` on that variable, a function with a `?` at its end that gets it
      (`valid_index?(i, items)`), or an `Enum.any?` whose function reads it, counts as the range
      check anywhere in the clause, whatever its bounds; `==` and `is_integer/1` do not.

      For `List.delete_at` none of these counts, and a position stays one through `max` and `min`.
      Two cases are fine. A list that the same event brings (`params["rows"]`) needs the range
      check only. Where the event brings the version of the list and the server compares it
      first, as for a drag, the check cannot see that: mark the line.

      A param that a call hands to a function of the project is followed into it, up to four
      calls deep, by the module's name, a `defdelegate` or an `import` written in the file. An
      index used in another file is reported at the line of the call in this one, with the name of
      the function; the marker stands there. A `handle_event/3` that is called is read in
      its own file.

      Not seen: a range-checked position in any function but `List.delete_at`, though the list may
      have changed there too; a param inside a map, list or tuple argument, or put into the socket
      first; a call of a function that is not in the run (the one-file hook knows one file), that a
      `use` brings in, or through a dynamic module; a parser that parses with another function of
      its own; and a list index used elsewhere (`elem/2`, `Enum.slice/3`).
      See "Credo on changed files only" in the package README.

      Marker: `# index-ok: <reason>`.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ProjectIndex
  alias Buenzli.Credo.Common.Reads

  @indexed %{
    "Enum" => [:at, :fetch, :fetch!],
    "List" => [:replace_at, :delete_at, :update_at, :insert_at, :pop_at]
  }
  # Calls whose result is still the param of their first argument.
  @passes [
    "Integer.parse",
    "String.to_integer",
    "String.trim",
    "Kernel.to_string",
    "Map.get",
    "Map.fetch",
    "Map.fetch!",
    "Access.get"
  ]
  @parses ["Integer.parse", "String.to_integer"]
  # Local forms that a helper may put a parsed number in and still only hand it on.
  @hands_on [:__block__, :{}, :elem, :to_string, :returned, :if, :unless, :is_integer, :is_nil] ++
              [:||, :&&, :!, :and, :or, :not, :==, :!=, :===, :!==, :+, :-]
  @ranges [:<, :<=, :>, :>=, :in]
  # What else a helper may do with a number that is still a position afterwards.
  @bounds_it @ranges ++ [:max, :min]
  @blocks [:do, :else, :rescue, :catch, :after]

  # How many calls deep an index is followed from `handle_event/3`.
  @max_depth 4

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do: Reads.with_index(exec, source_files, params, &super(exec, source_files, &1))

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    ast = source_file |> SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)
    functions = Calls.functions(ast)

    env = %{
      aliases: aliases,
      funs: functions,
      imports: Calls.imports(ast, aliases),
      index: Reads.index(params),
      module: nil,
      remote: false,
      checked: MapSet.new(),
      depth: @max_depth,
      seen: MapSet.new(),
      helper: false,
      # whether this pass looks for the removals from a list of the server, range-checked or not
      removal: false
    }

    for clause <- Map.get(functions, {:handle_event, 3}, []),
        {line, {trigger, place}} <- event_hits(clause, env),
        not Common.marked?(lines, line, ["index"], previous_line: false) do
      Common.issue(issue_meta, __MODULE__, message(trigger, place), line, trigger)
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp message("List.delete_at" = trigger, place) do
    "WEB-20: #{trigger}#{place && " in " <> place} removes a row by a position from the browser; " <>
      "after a quick second click that is another row, in range or not: " <>
      "send the row's key and find the row by it, or compare the list's version and mark the line"
  end

  defp message(trigger, place) do
    "WEB-20: #{trigger}#{place && " in " <> place} takes an index from the browser; " <>
      "look the item up by its id, or check `0 <= i < length(list)` first if the list never changes"
  end

  # Whether the clauses of a function parse a number and only hand it on: what they return is
  # still the param they got. One that knows a bound, or gives the number to any other call, does
  # not, except for a removal.
  defp parser?(clauses, env) do
    if env.removal or collect(Enum.map(clauses, &[&1.guard, &1.body]), &bound/1) == [] do
      uses = Enum.flat_map(clauses, &uses(&1, %{env | helper: true}))
      :returned in uses and :given not in uses
    else
      false
    end
  end

  # What a clause does with a number it parsed: `:returned`, `:given` to another call.
  defp uses(clause, env) do
    {_names, found} = clause.body |> returned() |> walk({MapSet.new(), []}, env)
    for {_line, use, _index} <- found, do: use
  end

  # The code with each expression whose value the function returns wrapped in a call `returned`.
  defp returned([{key, _} | _] = opts) when key in @blocks do
    Enum.map(opts, fn
      {:after, body} -> {:after, body}
      {key, [{:->, _, _} | _] = clauses} -> {key, Enum.map(clauses, &returned/1)}
      {key, body} -> {key, returned(body)}
    end)
  end

  defp returned({:->, meta, [patterns, body]}), do: {:->, meta, [patterns, returned(body)]}

  defp returned({form, meta, [_ | _] = args})
       when form in [:__block__, :if, :unless, :case, :cond, :with, :try],
       do: {form, meta, List.update_at(args, -1, &returned/1)}

  defp returned({tag, value}) when is_atom(tag), do: returned(value)
  defp returned(value), do: {:returned, [], [value]}

  defp bound({op, _, [_, _]}) when op in @ranges, do: true
  defp bound({name, _, args}) when is_atom(name) and is_list(args), do: bounds?(name) || nil
  defp bound({{:., _, [_module, name]}, _, _}) when is_atom(name), do: bounds?(name) || nil
  defp bound(_node), do: nil

  defp bounds?(name), do: name in [:max, :min, :clamp] or predicate?(name)

  defp event_hits(%{args: [_event, params, _socket]} = clause, env) do
    names = MapSet.new(Calls.pattern_vars(params))
    Enum.flat_map([false, true], &hits(clause, names, %{env | removal: &1}))
  end

  # The index calls that get one of `names` unchecked, in the clause or in a function it calls.
  defp hits(clause, names, env) do
    checked = range_checked([clause.guard, clause.body], env)
    {_names, found} = walk(clause.body, {names, []}, %{env | checked: checked})

    for {line, trigger, index} <- found,
        MapSet.disjoint?(vars(index), checked),
        do: {line, trigger}
  end

  # The same in the function of the project that a call gives a param to. What lies in another
  # file is told at the line of the call here, with the name of its function. A `handle_event/3`
  # is read in its own file.
  defp followed({_, meta, [_ | _] = args} = node, names, env) do
    arity = length(args)

    given =
      for {arg, i} <- Enum.with_index(args),
          param?(arg, names, env),
          MapSet.disjoint?(vars(arg), env.checked),
          do: i

    with [_ | _] <- given,
         true <- env.depth > 0,
         {:ok, name, clauses, callee} when {name, arity} != {:handle_event, 3} <-
           callee(node, env),
         call = {callee.module, name, arity, given},
         false <- MapSet.member?(env.seen, call),
         false <- parser?(clauses, callee) do
      callee = %{callee | depth: env.depth - 1, seen: MapSet.put(env.seen, call)}

      clauses
      |> used(args, given, callee)
      |> Enum.map(&seen_from(&1, "#{callee.module}.#{name}/#{arity}", meta[:line], callee, env))
    else
      _ -> []
    end
  end

  defp followed(_node, _names, _env), do: []

  # A hit in the callee as its caller tells it: in the caller's file, one of another file stands at
  # the line of the call.
  defp seen_from({line, trigger}, _name, _call_line, %{remote: false}, _env),
    do: {line, trigger, []}

  defp seen_from({line, {trigger, place}}, name, call_line, _callee, env),
    do: {if(env.remote, do: line, else: call_line), {trigger, place || name}, []}

  # The index calls in `clauses` that get one of the arguments at the places `given`.
  defp used(clauses, args, given, env) do
    taken = for clause <- clauses, {:ok, taken} <- [taken(clause, args)], do: {clause, taken}
    given = given -- Enum.flat_map(taken, &checked_places(&1, env))

    Enum.flat_map(taken, fn {clause, taken} ->
      names = given |> Enum.map(&Enum.at(taken, &1)) |> Calls.pattern_vars() |> MapSet.new()
      hits(clause, names, env)
    end)
  end

  # The pattern that takes each argument, `:error` for a clause that does not take them. A call
  # leaves out the last of the default arguments; a head without a body may declare them.
  defp taken(%{args: patterns, default_places: places}, args) do
    left_out = Enum.take(places, min(length(args) - length(patterns), 0))

    taken =
      for {pattern, place} <- Enum.with_index(patterns), place not in left_out do
        case pattern do
          {:\\, _, [pattern, _default]} -> pattern
          pattern -> pattern
        end
      end

    if length(taken) == length(args) and not Enum.any?(Enum.zip(taken, args), &other_literal?/1),
      do: {:ok, taken},
      else: :error
  end

  defp other_literal?({pattern, arg}),
    do:
      (is_binary(pattern) or is_atom(pattern)) and (is_binary(arg) or is_atom(arg)) and
        pattern != arg

  # The places whose argument a clause checks: `def move(s, i) when i < 0` speaks for the clauses
  # after it too.
  defp checked_places({clause, taken}, env) do
    checked = range_checked([clause.guard, clause.body], env)

    for {{name, _, ctx}, i} <- Enum.with_index(taken),
        is_atom(ctx) and MapSet.member?(checked, name),
        do: i
  end

  # The function of the project a call reaches: its clauses, and the `env` to read them in.
  defp callee(node, env) do
    case Calls.call_of(node, env.aliases) do
      {:local, name, arity, _line} ->
        case clauses(env.funs, name, arity) do
          [] -> imported(name, arity, env)
          found -> {:ok, name, found, env}
        end

      {:remote, mod, name, arity, _line} ->
        remote(mod, name, arity, env)

      nil ->
        :error
    end
  end

  defp clauses(funs, name, arity) do
    for key <- Calls.reachable(funs, name, arity),
        clause <- Map.fetch!(funs, key),
        do: %{clause | body: Calls.unpipe(clause.body)}
  end

  defp imported(name, arity, env) do
    Enum.find_value(env.imports, :error, fn {mod, names} ->
      with true <- names == :all or {name, arity} in names,
           {:ok, _, _, _} = found <- remote(mod, name, arity, env) do
        found
      else
        _ -> nil
      end
    end)
  end

  defp remote(mod, name, arity, env) do
    with {:ok, entry} <- ProjectIndex.module(env.index, mod) do
      case {clauses(entry.funs, name, arity), entry.delegates} do
        {[%{kind: :def} | _] = found, _delegates} ->
          code = Map.take(entry, [:aliases, :funs, :imports])
          {:ok, name, found, env |> Map.merge(code) |> Map.merge(%{module: mod, remote: true})}

        {[], %{{^name, ^arity} => {{to, fun, ^arity}, []}}} when to != mod ->
          remote(to, fun, arity, env)

        _ ->
          :error
      end
    end
  end

  # Reads the code in its order. `acc` is `{the names that hold a param here, index calls that get
  # one}`: a match gives a name its new value for what follows, a clause only for its own body.
  defp walk({:=, _, [pattern, value]}, acc, env) do
    {names, found} = walk(value, acc, env)
    {bind(pattern, param?(value, names, env), names), found}
  end

  defp walk({:<-, _, [pattern, value]}, acc, env),
    do: walk({:=, [], [unguarded(pattern), value]}, acc, env)

  defp walk({:case, _, [value, opts]}, acc, env) when is_list(opts) do
    {names, _found} = acc = walk(value, acc, env)
    branches(opts, acc, env, param?(value, names, env))
  end

  # The clauses of a `cond` start with an expression, not with a pattern.
  defp walk({:cond, _, [[do: clauses]]}, acc, env) when is_list(clauses) do
    Enum.reduce(clauses, acc, fn
      {:->, _, [[condition], body]}, acc -> scoped([condition, body], acc, env)
      _other, acc -> acc
    end)
  end

  # What a `with` or `for` binds holds in its `do` only.
  defp walk({form, _, [_ | _] = args}, {names, _found} = acc, env)
       when form in [:with, :for] do
    {clauses, opts} = Enum.split_while(args, &(not Keyword.keyword?(&1)))
    {inner, found} = walk(clauses, acc, env)
    opts = Enum.concat(opts)
    {_, found} = branches(Keyword.delete(opts, :else), {inner, found}, env, false)
    branches(Keyword.take(opts, [:else]), {names, found}, env, false)
  end

  defp walk({:fn, _, clauses}, acc, env), do: clauses(clauses, acc, env, false)

  defp walk({form, _, args} = node, acc, env) when is_list(args) do
    acc = walk(form, acc, env)
    {names, found} = walk(args, acc, env)

    case indexed(node, names, env) do
      {_line, _trigger, index} = hit ->
        {names, if(any_param?(index, names, env), do: [hit | found], else: found)}

      nil ->
        {names, if(env.helper, do: found, else: followed(node, names, env) ++ found)}
    end
  end

  defp walk([{key, _} | _] = opts, acc, env) when key in @blocks,
    do: branches(opts, acc, env, false)

  defp walk(list, acc, env) when is_list(list),
    do: Enum.reduce(list, acc, &walk(&1, &2, env))

  defp walk({left, right}, acc, env), do: walk([left, right], acc, env)
  defp walk(_leaf, acc, _env), do: acc

  # The blocks of a `do … end`: each starts with the names from before it.
  defp branches(opts, acc, env, param?) do
    Enum.reduce(opts, acc, fn
      {_key, [{:->, _, _} | _] = clauses}, acc -> clauses(clauses, acc, env, param?)
      {_key, body}, acc -> scoped(body, acc, env)
      other, acc -> walk(other, acc, env)
    end)
  end

  # `param?`: whether the value that the patterns match is a param.
  defp clauses(clauses, {names, found}, env, param?) do
    found =
      Enum.reduce(clauses, found, fn
        {:->, _, [patterns, body]}, found ->
          inner = bind(Enum.map(patterns, &unguarded/1), param?, names)
          body |> walk({inner, found}, env) |> elem(1)

        _other, found ->
          found
      end)

    {names, found}
  end

  defp scoped(ast, {names, _found} = acc, env),
    do: {names, ast |> walk(acc, env) |> elem(1)}

  defp bind(pattern, param?, names) do
    bound = MapSet.new(Calls.pattern_vars(pattern))
    if param?, do: MapSet.union(names, bound), else: MapSet.difference(names, bound)
  end

  # In a helper: every use of a value that is more than handing it on.
  defp indexed({:returned, _, [value]}, _names, %{helper: true}), do: {nil, :returned, value}

  defp indexed({form, _, [_ | _] = args} = node, _names, %{helper: true} = env) do
    case Calls.named_call(node, env.aliases) do
      {:remote, mod, fun, _arity, _line} when is_binary(mod) ->
        if not Calls.call_matches?(mod, fun, @passes), do: {nil, :given, args}

      _other ->
        if form not in @hands_on and not (env.removal and bounds_it?(form)),
          do: {nil, :given, args}
    end
  end

  defp indexed(_node, _names, %{helper: true}), do: nil

  defp indexed(node, names, env) do
    with {:remote, mod, fun, arity, line} when arity > 1 <- Calls.named_call(node, env.aliases),
         true <- fun in Map.get(@indexed, mod, []),
         {_, _, [list, index | _]} <- node,
         true <- env.removal == (fun == :delete_at and not param?(list, names, env)) do
      {line, {"#{mod}.#{fun}", nil}, index}
    else
      _ -> nil
    end
  end

  defp bounds_it?(form), do: form in @bounds_it or (is_atom(form) and predicate?(form))

  defp any_param?(args, names, env) when is_list(args),
    do: Enum.any?(args, &param?(&1, names, env))

  defp any_param?(index, names, env), do: param?(index, names, env)

  defp unguarded({:when, _, args}), do: Enum.drop(args, -1)
  defp unguarded(pattern), do: pattern

  defp param?({name, _, ctx}, names, _env) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(names, name)

  defp param?({:=, _, [_pattern, value]}, names, env), do: param?(value, names, env)

  defp param?({op, _, [left, right]}, names, env) when op in [:+, :-, :||],
    do: param?(left, names, env) or param?(right, names, env)

  defp param?({form, _, [left, right]}, names, %{removal: true} = env) when form in [:max, :min],
    do: param?(left, names, env) or param?(right, names, env)

  defp param?({form, _, [value | _]}, names, env) when form in [:to_string, :elem],
    do: param?(value, names, env)

  defp param?({_, _, [first | _]} = node, names, env) do
    case Calls.named_call(node, env.aliases) do
      {:remote, mod, fun, _arity, _line} when is_binary(mod) ->
        # in a helper the number starts where it is parsed
        Calls.call_matches?(mod, fun, if(env.helper, do: @parses, else: [])) or
          if(Calls.call_matches?(mod, fun, @passes),
            do: param?(first, names, env),
            else: parsed?(node, names, env)
          )

      _other ->
        parsed?(node, names, env)
    end
  end

  defp param?(_node, _names, _env), do: false

  # A param that went through a parser of the project; a helper's own calls are not followed.
  defp parsed?(_node, _names, %{helper: true}), do: false

  defp parsed?({_, _, args} = node, names, env) do
    with true <- Enum.any?(args, &param?(&1, names, env)),
         {:ok, _name, clauses, callee} <- callee(node, env) do
      parser?(clauses, callee)
    else
      _ -> false
    end
  end

  # The variables that the code checks a range of; none where that does not help.
  defp range_checked(_ast, %{removal: true}), do: MapSet.new()

  defp range_checked(ast, _env) do
    ast
    |> collect(fn
      {op, _, [left, right]} when op in @ranges -> [vars(left), vars(right)]
      {{:., _, [_module, name]}, _, args} when is_atom(name) -> asked(name, args)
      {name, _, args} when is_atom(name) and is_list(args) -> asked(name, args)
      _node -> nil
    end)
    |> Enum.concat()
    |> Enum.reduce(MapSet.new(), &MapSet.union/2)
  end

  # The variables that a predicate gets, not what it gets from them; `any?` asks with a function
  # whether the list has such an item (`Enum.any?(rows, &(&1.no == index))`).
  defp asked(:any?, [_list, fun]), do: [vars(fun)]

  defp asked(name, args) do
    if predicate?(name),
      do: for({var, _, ctx} <- args, is_atom(var) and is_atom(ctx), do: MapSet.new([var]))
  end

  defp predicate?(name), do: name |> Atom.to_string() |> String.ends_with?("?")

  defp vars(ast) do
    ast
    |> collect(fn
      {name, _, ctx} when is_atom(name) and is_atom(ctx) -> name
      _node -> nil
    end)
    |> MapSet.new()
  end

  # What `fun` returns for the nodes of `ast`, without nil.
  defp collect(ast, fun) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn node, acc ->
        case fun.(node) do
          nil -> {node, acc}
          value -> {node, [value | acc]}
        end
      end)

    found
  end
end

defmodule Buenzli.Credo.IndexFromParams do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      The browser sends any index it likes (WEB-20). `Enum.at/2`, `List.replace_at/3` and the
      others count a negative one from the end, so a forged `-1` edits the last item, and
      `Enum.fetch!/2` raises on one that is too large. Parse it, then check
      `0 <= i < length(list)`; or send the item's id and look that up.

      Reads `handle_event/3`: the index argument of `Enum.at`, `fetch`, `fetch!` and
      `List.replace_at`, `delete_at`, `update_at`, `insert_at`, `pop_at`, when it is a param, or
      a variable bound to one, also through `String.to_integer`, `Integer.parse`, `Map.get` or
      `+` and `-`, or through a function of the same file that parses a number and returns it (no range
      check, no `max`, `min` or `clamp`, no other call that gets the number). A
      name that is bound again to something else is no param from there on. A `<`, `<=`, `>`,
      `>=` or `in` on that variable, or a function with a `?` at its end that gets it
      (`valid_index?(i, items)`), counts as the range check anywhere in the clause, whatever its
      bounds; `==` and `is_integer/1` do not.

      Not seen: an index that went through a function of another module, or through one of this
      file that parses with another function of its own or compares anything with `<`; one that
      is checked or used in a function `handle_event/3` calls; and a list index used elsewhere
      (`elem/2`, `Enum.slice/3`).

      Marker: `# index-ok: <reason>`.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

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
  @blocks [:do, :else, :rescue, :catch, :after]

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    ast = source_file |> SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)
    functions = Calls.functions(ast)
    env = %{aliases: aliases, parsers: parsers(functions, aliases), helper: false}

    for clause <- Map.get(functions, {:handle_event, 3}, []),
        {line, trigger} <- hits(clause, env),
        not Common.marked?(lines, line, ["index"], previous_line: false) do
      message =
        "WEB-20: #{trigger} takes an index from the browser; check `0 <= i < length(list)` first, " <>
          "or look the item up by its id"

      Common.issue(issue_meta, __MODULE__, message, line, trigger)
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # The functions of this file that parse a number and only hand it on: what they return is still
  # the param they got. One that knows a bound, or gives the number to any other call, is none.
  defp parsers(functions, aliases) do
    env = %{aliases: aliases, parsers: MapSet.new(), helper: true}

    for {{name, arity}, clauses} <- functions,
        collect(Enum.map(clauses, &[&1.guard, &1.body]), &bound/1) == [],
        uses = Enum.flat_map(clauses, &uses(&1, env)),
        :returned in uses and :given not in uses,
        fewer <- 0..hd(clauses).defaults,
        into: MapSet.new(),
        do: {name, arity - fewer}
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

  defp hits(%{args: [_event, params, _socket]} = clause, env) do
    checked = range_checked([clause.guard, clause.body])
    names = MapSet.new(Calls.pattern_vars(params))
    {_names, found} = walk(clause.body, {names, []}, env)

    for {line, trigger, index} <- found,
        MapSet.disjoint?(vars(index), checked),
        do: {line, trigger}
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

    case indexed(node, env) do
      {_line, _trigger, index} = hit ->
        {names, if(any_param?(index, names, env), do: [hit | found], else: found)}

      nil ->
        {names, found}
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
  defp indexed({:returned, _, [value]}, %{helper: true}), do: {nil, :returned, value}

  defp indexed({form, _, [_ | _] = args} = node, %{helper: true} = env) do
    case Calls.named_call(node, env.aliases) do
      {:remote, mod, fun, _arity, _line} when is_binary(mod) ->
        if not Calls.call_matches?(mod, fun, @passes), do: {nil, :given, args}

      _other ->
        if form not in @hands_on, do: {nil, :given, args}
    end
  end

  defp indexed(_node, %{helper: true}), do: nil

  defp indexed(node, env) do
    with {:remote, mod, fun, arity, line} when arity > 1 <- Calls.named_call(node, env.aliases),
         true <- fun in Map.get(@indexed, mod, []),
         {_, _, [_list, index | _]} <- node do
      {line, "#{mod}.#{fun}", index}
    else
      _ -> nil
    end
  end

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

  defp param?({form, _, [value | _]}, names, env) when form in [:to_string, :elem],
    do: param?(value, names, env)

  defp param?({_, _, [first | _] = args} = node, names, env) do
    case Calls.named_call(node, env.aliases) do
      {:remote, mod, fun, _arity, _line} when is_binary(mod) ->
        # in a helper the number starts where it is parsed
        Calls.call_matches?(mod, fun, if(env.helper, do: @parses, else: [])) or
          (Calls.call_matches?(mod, fun, @passes) and param?(first, names, env))

      _other ->
        parser?(node, env) and Enum.any?(args, &param?(&1, names, env))
    end
  end

  defp param?(_node, _names, _env), do: false

  defp parser?({name, _, args}, env) when is_atom(name),
    do: MapSet.member?(env.parsers, {name, length(args)})

  defp parser?(_node, _env), do: false

  defp range_checked(ast) do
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

  # The variables that a predicate gets, not what it gets from them.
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

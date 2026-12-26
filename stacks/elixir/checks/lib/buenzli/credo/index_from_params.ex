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
      `+` and `-`. A name that is bound again to something else is no param from there on. A
      `<`, `<=`, `>`, `>=` or `in` on that variable, or a function with a `?` at its end that
      gets it (`valid_index?(i, items)`), counts as the range check anywhere in the clause,
      whatever its bounds; `==` and `is_integer/1` do not.

      Not seen: an index that went through another function, and a list index used elsewhere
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
  @ranges [:<, :<=, :>, :>=, :in]
  @blocks [:do, :else, :rescue, :catch, :after]

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    ast = source_file |> SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)

    for clause <- Map.get(Calls.functions(ast), {:handle_event, 3}, []),
        {line, trigger} <- hits(clause, aliases),
        not Common.marked?(lines, line, ["index"], previous_line: false) do
      message =
        "WEB-20: #{trigger} takes an index from the browser; check `0 <= i < length(list)` first, " <>
          "or look the item up by its id"

      Common.issue(issue_meta, __MODULE__, message, line, trigger)
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp hits(%{args: [_event, params, _socket]} = clause, aliases) do
    checked = range_checked([clause.guard, clause.body])
    names = MapSet.new(Calls.pattern_vars(params))
    {_names, found} = walk(clause.body, {names, []}, aliases)

    for {line, trigger, index} <- found,
        MapSet.disjoint?(vars(index), checked),
        do: {line, trigger}
  end

  # Reads the code in its order. `acc` is `{the names that hold a param here, index calls that get
  # one}`: a match gives a name its new value for what follows, a clause only for its own body.
  defp walk({:=, _, [pattern, value]}, acc, aliases) do
    {names, found} = walk(value, acc, aliases)
    {bind(pattern, param?(value, names, aliases), names), found}
  end

  defp walk({:<-, _, [pattern, value]}, acc, aliases),
    do: walk({:=, [], [unguarded(pattern), value]}, acc, aliases)

  defp walk({:case, _, [value, opts]}, acc, aliases) when is_list(opts) do
    {names, _found} = acc = walk(value, acc, aliases)
    branches(opts, acc, aliases, param?(value, names, aliases))
  end

  # The clauses of a `cond` start with an expression, not with a pattern.
  defp walk({:cond, _, [[do: clauses]]}, acc, aliases) when is_list(clauses) do
    Enum.reduce(clauses, acc, fn
      {:->, _, [[condition], body]}, acc -> scoped([condition, body], acc, aliases)
      _other, acc -> acc
    end)
  end

  # What a `with` or `for` binds holds in its `do` only.
  defp walk({form, _, [_ | _] = args}, {names, _found} = acc, aliases)
       when form in [:with, :for] do
    {clauses, opts} = Enum.split_while(args, &(not Keyword.keyword?(&1)))
    {inner, found} = walk(clauses, acc, aliases)
    opts = Enum.concat(opts)
    {_, found} = branches(Keyword.delete(opts, :else), {inner, found}, aliases, false)
    branches(Keyword.take(opts, [:else]), {names, found}, aliases, false)
  end

  defp walk({:fn, _, clauses}, acc, aliases), do: clauses(clauses, acc, aliases, false)

  defp walk({form, _, args} = node, acc, aliases) when is_list(args) do
    acc = walk(form, acc, aliases)
    {names, found} = walk(args, acc, aliases)

    case indexed(node, aliases) do
      {_line, _trigger, index} = hit ->
        {names, if(param?(index, names, aliases), do: [hit | found], else: found)}

      nil ->
        {names, found}
    end
  end

  defp walk([{key, _} | _] = opts, acc, aliases) when key in @blocks,
    do: branches(opts, acc, aliases, false)

  defp walk(list, acc, aliases) when is_list(list),
    do: Enum.reduce(list, acc, &walk(&1, &2, aliases))

  defp walk({left, right}, acc, aliases), do: walk([left, right], acc, aliases)
  defp walk(_leaf, acc, _aliases), do: acc

  # The blocks of a `do … end`: each starts with the names from before it.
  defp branches(opts, acc, aliases, param?) do
    Enum.reduce(opts, acc, fn
      {_key, [{:->, _, _} | _] = clauses}, acc -> clauses(clauses, acc, aliases, param?)
      {_key, body}, acc -> scoped(body, acc, aliases)
      other, acc -> walk(other, acc, aliases)
    end)
  end

  # `param?`: whether the value that the patterns match is a param.
  defp clauses(clauses, {names, found}, aliases, param?) do
    found =
      Enum.reduce(clauses, found, fn
        {:->, _, [patterns, body]}, found ->
          inner = bind(Enum.map(patterns, &unguarded/1), param?, names)
          body |> walk({inner, found}, aliases) |> elem(1)

        _other, found ->
          found
      end)

    {names, found}
  end

  defp scoped(ast, {names, _found} = acc, aliases),
    do: {names, ast |> walk(acc, aliases) |> elem(1)}

  defp bind(pattern, param?, names) do
    bound = MapSet.new(Calls.pattern_vars(pattern))
    if param?, do: MapSet.union(names, bound), else: MapSet.difference(names, bound)
  end

  defp indexed(node, aliases) do
    with {:remote, mod, fun, arity, line} when arity > 1 <- Calls.named_call(node, aliases),
         true <- fun in Map.get(@indexed, mod, []),
         {_, _, [_list, index | _]} <- node do
      {line, "#{mod}.#{fun}", index}
    else
      _ -> nil
    end
  end

  defp unguarded({:when, _, args}), do: Enum.drop(args, -1)
  defp unguarded(pattern), do: pattern

  defp param?({name, _, ctx}, names, _aliases) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(names, name)

  defp param?({:=, _, [_pattern, value]}, names, aliases), do: param?(value, names, aliases)

  defp param?({op, _, [left, right]}, names, aliases) when op in [:+, :-, :||],
    do: param?(left, names, aliases) or param?(right, names, aliases)

  defp param?({:to_string, _, [value]}, names, aliases), do: param?(value, names, aliases)

  defp param?({_, _, [first | _]} = node, names, aliases) do
    case Calls.named_call(node, aliases) do
      {:remote, mod, fun, _arity, _line} when is_binary(mod) ->
        Calls.call_matches?(mod, fun, @passes) and param?(first, names, aliases)

      _other ->
        false
    end
  end

  defp param?(_node, _names, _aliases), do: false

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
    if name |> Atom.to_string() |> String.ends_with?("?"),
      do: for({var, _, ctx} <- args, is_atom(var) and is_atom(ctx), do: MapSet.new([var]))
  end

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

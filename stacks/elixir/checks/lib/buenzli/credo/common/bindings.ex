defmodule Buenzli.Credo.Common.Bindings do
  @moduledoc false
  # Which binding each use of a variable belongs to. A name alone does not say it: `x` may be
  # bound again, or stand for something else in a clause or an `fn`. Elixir has lexical scopes, so
  # a use has exactly one binding, and the code alone tells which.

  @typedoc """
  A place that binds a name: `value` is the expression its pattern takes (the right side of `=` and
  `<-`, the subject of a `case`), nil where the code does not say it (an argument, a message);
  `whole?` whether the name stands for all of it and not for a part; `by` what binds it: `=`, `<-`,
  a clause (`->`), or the head of a function or test and a message asserted on; `at` the meta of the
  name.
  """
  @type binding :: %{
          name: atom(),
          value: Macro.t() | nil,
          whole?: boolean(),
          by: :match | :arrow | :clause | :head,
          at: keyword()
        }

  @type bindings :: %{pos_integer() => binding()}

  @definitions [:def, :defp, :defmacro, :defmacrop]
  # Forms of ExUnit whose last argument before the block is a pattern.
  @with_context [:test, :setup, :setup_all]
  @receives [:assert_receive, :assert_received, :refute_receive, :refute_received]
  # What a pattern takes where the code does not say it.
  @given %{value: nil, whole?: true, by: :head}
  @unquotes [:unquote, :unquote_splicing]
  # The key of a scope in quoted code for the scope of the code around; no name is a string.
  @around "unquote"
  @reserved [:__MODULE__, :__ENV__, :__DIR__, :__CALLER__, :__STACKTRACE__, :_]

  @doc """
  The code with the id of its binding on each variable (`id/1`), and the bindings by id. A variable
  that nothing in `ast` binds has none. Read any code, with or without pipes. Quoted code has a
  scope of its own, and its `unquote` reads the code around it.
  """
  @spec resolve(Macro.t()) :: {Macro.t(), bindings()}
  def resolve(ast) do
    {ast, _scope, bindings} = expr(ast, %{}, %{})
    {ast, bindings}
  end

  @doc "The id of the binding that a variable of a resolved `ast` belongs to, nil for any other node."
  @spec id(Macro.t()) :: pos_integer() | nil
  def id({name, meta, ctx}) when is_atom(name) and is_atom(ctx), do: meta[:binding]
  def id(_node), do: nil

  @doc """
  The ids of the bindings for which `holds?.(binding, held)` is true; `held` has those bound before
  it, so a value can be followed from name to name (`a = f()`, `b = a`).
  """
  @spec held(bindings(), (binding(), MapSet.t(pos_integer()) -> boolean())) ::
          MapSet.t(pos_integer())
  def held(bindings, holds?) do
    # a value is numbered before the names that take it
    bindings
    |> Enum.sort()
    |> Enum.reduce(MapSet.new(), fn {id, binding}, held ->
      if holds?.(binding, held), do: MapSet.put(held, id), else: held
    end)
  end

  @doc "The ids of the variables that a resolved pattern, or the code around one, binds."
  @spec bound(Macro.t()) :: [pos_integer()]
  def bound(ast) do
    for {name, meta, ctx} when is_atom(name) and is_atom(ctx) <- Macro.prewalker(ast),
        meta[:binds],
        do: meta[:binding]
  end

  @doc "The variables that resolved code uses and does not bind itself, in the order of the code."
  @spec free(Macro.t()) :: [Macro.t()]
  def free(ast) do
    bound = bound(ast)

    {_ast, used} =
      Macro.prewalk(ast, [], fn
        {:@, _, _}, acc ->
          {nil, acc}

        # of the type of a segment only the size is code
        {:"::", _, [part, type]}, acc ->
          {[part | for({:size, _, [size]} <- Macro.prewalker(type), do: size)], acc}

        {name, _, ctx} = node, acc
        when is_atom(name) and is_atom(ctx) and name not in @reserved ->
          {node, if(id(node) in bound, do: acc, else: [node | acc])}

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(used)
  end

  # expr(node, scope, bindings) -> {node, scope for what follows, bindings}; `scope` maps the
  # names to their ids.
  defp expr({:=, meta, [pattern, value]}, scope, all) do
    {value, after_value, all} = expr(value, scope, all)

    {pattern, bound, all} =
      pattern(pattern, %{@given | value: value, by: :match}, {scope, %{}, all})

    {{:=, meta, [pattern, value]}, Map.merge(after_value, bound), all}
  end

  defp expr({:<-, _, [_, _]} = step, scope, all), do: arrow(step, true, scope, all)

  defp expr({:__block__, meta, exprs}, scope, all) when is_list(exprs) do
    {exprs, scope, all} = in_order(exprs, scope, all, &expr/3)
    {{:__block__, meta, exprs}, scope, all}
  end

  # What the code around binds is known in quoted code only through `unquote`. The options (`unquote:`,
  # `bind_quoted:`) stand outside it.
  defp expr({:quote, meta, [_ | _] = args}, scope, all) do
    {opts, [last]} = Enum.split(args, -1)
    {opts, _scope, all} = expr(opts, scope, all)

    {last, all} = quoted_block(last, scope, all)
    {{:quote, meta, opts ++ [last]}, scope, all}
  end

  defp expr({form, meta, [_] = args} = node, scope, all) when form in @unquotes do
    case scope do
      %{@around => around} ->
        {args, _around, all} = expr(args, around, all)
        {{form, meta, args}, scope, all}

      _not_quoted ->
        {node, scope, all}
    end
  end

  defp expr({form, meta, [head | rest]}, scope, all) when form in @definitions do
    {head, inner, all} = head(head, Map.take(scope, [@around]), all)
    {rest, _inner, all} = expr(rest, inner, all)
    {{form, meta, [head | rest]}, scope, all}
  end

  defp expr({form, meta, [_ | _] = args}, scope, all) when form in @with_context do
    {args, [block]} = Enum.split(args, -1)
    {name, context} = Enum.split(args, if(form == :test, do: 1, else: 0))
    {context, inner, all} = patterns(context, @given, scope, all)
    {block, _inner, all} = expr(block, inner, all)
    {{form, meta, name ++ context ++ [block]}, scope, all}
  end

  defp expr({form, meta, [pattern | rest]}, scope, all) when form in @receives do
    {rest, _scope, all} = expr(rest, scope, all)
    {[pattern], scope, all} = patterns([pattern], @given, scope, all)
    {{form, meta, [pattern | rest]}, scope, all}
  end

  defp expr({:match?, meta, [pattern, value]}, scope, all) do
    {value, after_value, all} = expr(value, scope, all)

    {[pattern], _inner, all} =
      patterns([pattern], %{@given | value: value, by: :match}, scope, all)

    {{:match?, meta, [pattern, value]}, after_value, all}
  end

  defp expr({:case, meta, [subject, [{:do, [{:->, _, _} | _] = clauses}]]}, scope, all) do
    {subject, scope, all} = expr(subject, scope, all)
    {clauses, all} = clauses(clauses, subject, scope, all)
    {{:case, meta, [subject, [do: clauses]]}, scope, all}
  end

  defp expr({:cond, meta, [[do: [{:->, _, _} | _] = clauses]]}, scope, all) do
    {clauses, all} = conditions(clauses, scope, all)
    {{:cond, meta, [[do: clauses]]}, scope, all}
  end

  # What a step binds holds for the next one and in `do`; the other options see the code around.
  defp expr({form, meta, [_ | _] = args}, scope, all) when form in [:with, :for] do
    {opts, steps} = args |> Enum.reverse() |> Enum.split_while(&options?/1)
    steps = Enum.reverse(steps)
    {steps, inner, all} = in_order(steps, scope, all, &step(form, &1, &2, &3))

    {opts, all} =
      opts
      |> Enum.reverse()
      |> Enum.concat()
      |> Enum.map_reduce(all, &option(&1, if(elem(&1, 0) == :do, do: inner, else: scope), &2))

    {{form, meta, steps ++ [opts]}, scope, all}
  end

  defp expr({op, meta, [_, _] = sides}, scope, all) when op in [:&&, :||, :and, :or] do
    {sides, scope, all} = in_order(sides, scope, all, &expr/3)
    {{op, meta, sides}, scope, all}
  end

  defp expr({:fn, meta, clauses}, scope, all) do
    {clauses, all} = clauses(clauses, nil, scope, all)
    {{:fn, meta, clauses}, scope, all}
  end

  defp expr({name, _, ctx} = node, scope, all) when is_atom(name) and is_atom(ctx),
    do: {use_of(node, scope), scope, all}

  # A block sees what the arguments before it bind (`if x = f() do`).
  defp expr({form, meta, [_ | _] = args}, scope, all) do
    {args, block} = Enum.split_while(args, &(not match?([{:do, _} | _], &1)))
    {[form | args], scope, all} = parallel([form | args], scope, all)
    {block, _inner, all} = parallel(block, scope, all)
    {{form, meta, args ++ block}, scope, all}
  end

  defp expr({form, meta, []}, scope, all) do
    {form, scope, all} = expr(form, scope, all)
    {{form, meta, []}, scope, all}
  end

  defp expr(list, scope, all) when is_list(list) do
    if match?([{:do, _} | _], list) and options?(list) do
      {opts, all} = Enum.map_reduce(list, all, &option(&1, scope, &2))
      {opts, scope, all}
    else
      parallel(list, scope, all)
    end
  end

  defp expr({left, right}, scope, all) do
    {[left, right], scope, all} = parallel([left, right], scope, all)
    {{left, right}, scope, all}
  end

  defp expr(leaf, scope, all), do: {leaf, scope, all}

  defp options?(arg), do: arg != [] and Keyword.keyword?(arg)

  defp quoted_block(last, scope, all) do
    if options?(last),
      do: Enum.map_reduce(last, all, &quoted_option(&1, scope, &2)),
      else: {last, all}
  end

  defp quoted_option({:do, block}, scope, all) do
    {block, _inner, all} = expr(block, quoted(scope), all)
    {{:do, block}, all}
  end

  defp quoted_option(opt, scope, all), do: option(opt, scope, all)

  # A `quote` in quoted code starts afresh: its `unquote` reads the quoted code.
  defp quoted(scope), do: %{@around => scope}

  # The steps of a `for` take an element of the value, those of a `with` the value.
  defp step(:for, {:<-, _, [_, _]} = step, scope, all), do: arrow(step, false, scope, all)

  defp step(:for, {:<<>>, meta, [_ | _] = parts} = node, scope, all) do
    case List.pop_at(parts, -1) do
      {{:<-, arrow, [last, value]}, first} ->
        {{:<-, arrow, [{:<<>>, _, parts}, value]}, scope, all} =
          arrow({:<-, arrow, [{:<<>>, [], first ++ [last]}, value]}, false, scope, all)

        {first, [last]} = Enum.split(parts, -1)
        {{:<<>>, meta, first ++ [{:<-, arrow, [last, value]}]}, scope, all}

      _filter ->
        expr(node, scope, all)
    end
  end

  defp step(_form, step, scope, all), do: expr(step, scope, all)

  defp arrow({:<-, meta, [pattern, value]}, whole?, scope, all) do
    {value, scope, all} = expr(value, scope, all)

    {[pattern], scope, all} =
      patterns([pattern], %{value: value, whole?: whole?, by: :arrow}, scope, all)

    {{:<-, meta, [pattern, value]}, scope, all}
  end

  defp in_order(exprs, scope, all, fun) do
    {exprs, {scope, all}} =
      Enum.map_reduce(exprs, {scope, all}, fn expr, {scope, all} ->
        {expr, scope, all} = fun.(expr, scope, all)
        {expr, {scope, all}}
      end)

    {exprs, scope, all}
  end

  # The arguments of a call do not see what the others bind; the code after the call does.
  defp parallel(exprs, scope, all) do
    {exprs, {after_all, all}} =
      Enum.map_reduce(exprs, {scope, all}, fn expr, {after_all, all} ->
        {expr, inner, all} = expr(expr, scope, all)
        new = Map.reject(inner, fn {name, id} -> scope[name] == id end)
        {expr, {Map.merge(after_all, new), all}}
      end)

    {exprs, after_all, all}
  end

  # `do`, `else` and the like hold clauses or an expression, and bind nothing for the code after
  # them. The `after` of a `receive` starts with a time limit, not with a pattern.
  defp option({:after, [{:->, _, _} | _] = clauses}, scope, all) do
    {clauses, all} = conditions(clauses, scope, all)
    {{:after, clauses}, all}
  end

  defp option({key, [{:->, _, _} | _] = clauses}, scope, all) do
    {clauses, all} = clauses(clauses, nil, scope, all)
    {{key, clauses}, all}
  end

  defp option({key, value}, scope, all) do
    {value, _inner, all} = expr(value, scope, all)
    {{key, value}, all}
  end

  # Clauses that start with an expression.
  defp conditions(clauses, scope, all) do
    Enum.map_reduce(clauses, all, fn {:->, meta, [condition, body]}, all ->
      {condition, inner, all} = expr(condition, scope, all)
      {body, _inner, all} = expr(body, inner, all)
      {{:->, meta, [condition, body]}, all}
    end)
  end

  defp clauses(clauses, subject, scope, all) do
    taken = %{@given | value: subject, by: :clause}

    Enum.map_reduce(clauses, all, fn {:->, meta, [patterns, body]}, all ->
      {patterns, inner, all} = patterns(patterns, taken, scope, all)
      {body, _inner, all} = expr(body, inner, all)
      {{:->, meta, [patterns, body]}, all}
    end)
  end

  # `scope` is what a head sees of the code around: nothing but what `unquote` reads.
  defp head({:when, meta, [head, guard]}, scope, all) do
    {head, inner, all} = head(head, scope, all)
    {guard, _inner, all} = expr(guard, inner, all)
    {{:when, meta, [head, guard]}, inner, all}
  end

  defp head({form, _, [_]} = head, scope, all) when form in @unquotes, do: expr(head, scope, all)

  defp head({name, meta, args}, scope, all) when is_list(args) do
    {name, _scope, all} = expr(name, scope, all)
    {args, inner, all} = patterns(args, @given, scope, all)
    {{name, meta, args}, inner, all}
  end

  defp head(head, scope, all), do: {head, scope, all}

  # Patterns side by side, the last with the guard of them all, and the scope of what follows.
  # `taken` holds the value, `whole?` and `by` of what they bind.
  defp patterns([{:when, meta, args}], taken, scope, all) do
    {patterns, [guard]} = Enum.split(args, -1)
    {patterns, scope, all} = patterns(patterns, taken, scope, all)
    {guard, _scope, all} = expr(guard, scope, all)
    {[{:when, meta, patterns ++ [guard]}], scope, all}
  end

  defp patterns(patterns, taken, scope, all) do
    {patterns, {bound, all}} =
      Enum.map_reduce(patterns, {%{}, all}, fn pattern, {bound, all} ->
        {pattern, bound, all} = pattern(pattern, taken, {scope, bound, all})
        {pattern, {bound, all}}
      end)

    {patterns, Map.merge(scope, bound), all}
  end

  # pattern(pattern, taken, {scope, bound, bindings}) -> {pattern, bound, bindings};
  # `scope` is that of the code around, `bound` what the pattern has bound so far.
  defp pattern({:^, meta, [name]}, _taken, {scope, bound, all}),
    do: {{:^, meta, [use_of(name, scope)]}, bound, all}

  defp pattern({:@, _, _} = attribute, _taken, {_scope, bound, all}), do: {attribute, bound, all}

  defp pattern({form, _, [_]} = code, _taken, {scope, bound, all}) when form in @unquotes do
    {code, _scope, all} = expr(code, scope, all)
    {code, bound, all}
  end

  defp pattern({name, _, ctx} = node, _taken, {_scope, bound, all})
       when name in @reserved and is_atom(ctx),
       do: {node, bound, all}

  defp pattern({name, meta, ctx} = node, taken, {_scope, bound, all})
       when is_atom(name) and is_atom(ctx) do
    if Map.has_key?(bound, name) do
      {use_of(node, bound), bound, all}
    else
      id = map_size(all) + 1
      bound = Map.put(bound, name, id)
      binding = Map.merge(taken, %{name: name, at: meta})
      {{name, [binding: id, binds: true] ++ meta, ctx}, bound, Map.put(all, id, binding)}
    end
  end

  defp pattern({:=, meta, [left, right]}, taken, {scope, _bound, _all} = acc) do
    {left, bound, all} = pattern(left, taken, acc)
    {right, bound, all} = pattern(right, taken, {scope, bound, all})
    {{:=, meta, [left, right]}, bound, all}
  end

  # On the right of these stands code: a default value, the size of a segment, a module to rescue.
  defp pattern({form, meta, [name, code]}, taken, {scope, _bound, _all} = acc)
       when form in [:\\, :"::", :in] do
    {name, bound, all} = pattern(name, taken, acc)
    {code, _scope, all} = expr(code, Map.merge(scope, bound), all)
    {{form, meta, [name, code]}, bound, all}
  end

  defp pattern({form, meta, args}, taken, acc) when is_list(args) do
    {args, bound, all} = pattern(args, taken, acc)
    {{form, meta, args}, bound, all}
  end

  defp pattern({left, right}, taken, acc) do
    {[left, right], bound, all} = pattern([left, right], taken, acc)
    {{left, right}, bound, all}
  end

  defp pattern(list, taken, {scope, bound, all}) when is_list(list) do
    {list, {bound, all}} =
      Enum.map_reduce(list, {bound, all}, fn part, {bound, all} ->
        {part, bound, all} = pattern(part, %{taken | whole?: false}, {scope, bound, all})
        {part, {bound, all}}
      end)

    {list, bound, all}
  end

  defp pattern(leaf, _taken, {_scope, bound, all}), do: {leaf, bound, all}

  defp use_of({name, meta, ctx} = node, scope) when is_atom(name) and is_atom(ctx) do
    case scope do
      %{^name => id} -> {name, [binding: id] ++ meta, ctx}
      _unbound -> node
    end
  end

  defp use_of(node, _scope), do: node
end

defmodule Buenzli.Credo.Common.ErrorReason do
  @moduledoc false
  # Whether an error variable is proven to hold an atom (`:enoent`, `:timeout`), where printing it
  # leaks no row data. Shared by NoRawErrorInLogger and the flash check.
  #
  # The innermost enclosing clause that binds the variable decides (a rebinding shadows an outer
  # proof); no binding clause means not proven. A clause proves it by:
  #
  # - a guard `is_atom(v)`, `is_nil(v)`, `is_boolean(v)`, `v in [:a, :b]` or `v in ~w(a b)a`,
  #   `v == :a` (`and` needs one side, `or` both sides),
  # - a pattern `v = :a` or `:a = v`,
  # - being a clause of `case v do` whose pattern is an atom literal (`:enoent ->`), or whose
  #   pattern variable the guard proves (`other when is_atom(other) ->`).
  #
  # A `<-` clause of `with` and `for` binds for the clauses after it and the body (read as a
  # nested clause, so a `<-` rebinding shadows a proof).
  #
  # Limit: a rebinding in a body (`v = expr`) is not seen.
  #
  # `safe_bound?/4` is the second proof: the variable's innermost binding clause binds it as
  # `{:error, v}` and every call the clause matches against is a remote call to a module of the
  # check's `safe_reason_calls:` (such as `File`, whose reasons are posix atoms). The calls a
  # clause matches against: the subject of `case <call> do` (a pipe's last call), the right side
  # of a `<-` generator of `with` (not `for`: its elements come from an enumerable), and for an
  # `else` clause of `with` the right side of every `<-`. A `=` in the clause body that binds the
  # variable again voids this proof.
  #
  # `carries_values?/3` is the opposite question: whether the clause that binds the variable says
  # that it holds an exception, an exit reason or a changeset, which carry values by their nature.

  alias Buenzli.Credo.Common.Calls

  @defs [:def, :defp, :defmacro, :defmacrop]

  @doc "The names of bare variables that conventionally hold an error term."
  def names, do: [:reason, :error, :exception, :e, :changeset]

  @doc """
  True when the innermost one of the `binders` (enclosing clauses, innermost first, as `reduce/3`
  hands them over) that binds the variable `name`, or is a `case` clause on it, proves it an atom.
  """
  @spec atom_bound?([Macro.t()], atom()) :: boolean()
  def atom_bound?(binders, name) when is_list(binders) and is_atom(name) do
    Enum.find_value(binders, false, fn binder ->
      case verdict(binder, name) do
        :skip -> nil
        :yes -> :proven
        :no -> :not_proven
      end
    end) == :proven
  end

  @doc """
  True when the innermost one of the `binders` that binds the variable `name` binds it as
  `{:error, name}` and every call it matches against (see the module comment) is a remote call to
  one of `modules` (full names; an entry also covers the modules under it, `File` covers
  `File.Stream`, never `FileStore`; a `{module, fun}` entry covers that module's function
  only). `aliases` is the file's table (`Aliases.aliases/1`).
  """
  @spec safe_bound?([Macro.t()], atom(), [String.t() | {String.t(), atom()}], map()) :: boolean()
  def safe_bound?(_binders, _name, [], _aliases), do: false

  def safe_bound?(binders, name, modules, aliases) when is_list(binders) and is_atom(name) do
    case Enum.find(binders, &binds_name?(&1, name)) do
      {:->, meta, [args, body]} ->
        {patterns, _guard} = split_guard(args)
        sources = Keyword.get(meta, :error_source, [])

        sources != [] and Enum.any?(patterns, &error_pair?(&1, name)) and
          Enum.all?(sources, &safe_call?(&1, modules, aliases)) and
          not rebinds?(body, name)

      _ ->
        false
    end
  end

  @doc """
  True when the code says that the variable `name` holds an exception, an exit reason or a
  changeset. The innermost one of the `binders` that binds it decides:

  - a `rescue` or `catch` clause,
  - the reason of an exit (`{:exit, name}`, `{:EXIT, _, name}`, `{:DOWN, _, _, _, name}`),
  - `%Ecto.Changeset{} = name`, a struct whose module ends in `Error` or `Exception`,
    `%{__exception__: true} = name` or the guard `is_exception(name)`,
  - a clause of `case v do` that binds the whole of a `v` that holds one,
  - `name = v` with such a `v`, or `name = Exception.normalize(...)`.

  `aliases` is the file's table (`Aliases.aliases/1`).
  """
  @spec carries_values?([Macro.t()], atom(), map()) :: boolean()
  def carries_values?(binders, name, aliases) when is_list(binders) and is_atom(name),
    do: holds_value?(binders, name, {aliases, []})

  # `seen` are the names already asked for: `a = b` and `b = a` would ask forever.
  defp holds_value?([], _name, _ctx), do: false

  defp holds_value?([binder | outer] = binders, name, {aliases, seen} = ctx) do
    cond do
      assigned_value?(binder, binders, name, {aliases, [name | seen]}) -> true
      binds_name?(binder, name) -> binds_value?(binder, outer, name, ctx)
      true -> holds_value?(outer, name, ctx)
    end
  end

  @doc """
  The sites (`{line, column}`) of the `inspect(name)` calls that NoRawErrorInLogger judges at its
  defaults when they stand in a `Logger` call: it reports them, or knows that they hold an atom.
  NoRawErrorNearLogger leaves out these and no other.
  """
  @spec judged_inspects(Macro.t(), map()) :: MapSet.t()
  def judged_inspects(ast, aliases) do
    reduce(ast, MapSet.new(), fn
      {:inspect, meta, [{name, _, ctx}]}, binders, acc when is_atom(name) and is_atom(ctx) ->
        if name in names() and judged?(binders, name, aliases),
          do: MapSet.put(acc, site(meta)),
          else: acc

      _node, _binders, acc ->
        acc
    end)
  end

  @doc "Where a node stands, `{line, column}`."
  def site(meta), do: {meta[:line], meta[:column]}

  defp judged?(binders, name, aliases) do
    name == :changeset or atom_bound?(binders, name) or
      safe_bound?(binders, name, ["File"], aliases) or carries_values?(binders, name, aliases)
  end

  defp binds_value?({:->, meta, [args, _body]}, outer, name, {aliases, _seen} = ctx) do
    {patterns, guard} = split_guard(args)

    Keyword.has_key?(meta, :raised) or exception_guard?(guard, name) or
      value_pattern?(patterns, name, aliases) or
      (meta[:case_subject] != nil and Enum.any?(patterns, &whole?(&1, name)) and
         holds_value?(outer, meta[:case_subject], ctx))
  end

  defp binds_value?({_def, _, [head, _body]}, _outer, name, {aliases, _seen}) do
    {patterns, guard} = split_head(head)
    exception_guard?(guard, name) or value_pattern?(patterns, name, aliases)
  end

  # `name = v` in the body of the clause, with a `v` that holds one there.
  defp assigned_value?({_kind, _, [_head, body]}, binders, name, ctx) do
    {_ast, found} =
      Macro.prewalk(body, false, fn
        {:=, _, [{^name, _, var_ctx}, value]} = node, acc when is_atom(var_ctx) ->
          {node, acc or value?(value, binders, ctx)}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp value?({other, _, var_ctx}, binders, {_aliases, seen} = ctx)
       when is_atom(other) and is_atom(var_ctx),
       do: other not in seen and holds_value?(binders, other, ctx)

  defp value?(call, _binders, {aliases, _seen}),
    do: Calls.target(call, aliases) == {"Exception", :normalize}

  # The pattern binds the whole value: `name`, `%Mod{} = name`.
  defp whole?({:=, _, [left, right]}, name), do: whole?(left, name) or whole?(right, name)
  defp whole?(pattern, name), do: var?(pattern, name)

  defp exception_guard?({:is_exception, _, [value | _]}, name), do: var?(value, name)

  defp exception_guard?({:and, _, [left, right]}, name),
    do: exception_guard?(left, name) or exception_guard?(right, name)

  defp exception_guard?(_guard, _name), do: false

  defp value_pattern?(patterns, name, aliases) do
    {_ast, found} =
      Macro.prewalk(patterns, false, fn node, acc ->
        {node, acc or name in value_vars(node, aliases)}
      end)

    found
  end

  defp value_vars({:exit, reason}, _aliases), do: Calls.pattern_vars(reason)
  defp value_vars({:{}, _, [:EXIT, _pid, reason]}, _aliases), do: Calls.pattern_vars(reason)

  defp value_vars({:{}, _, [:DOWN, _ref, _type, _object, reason]}, _aliases),
    do: Calls.pattern_vars(reason)

  defp value_vars({:=, _, [left, right]}, aliases) do
    cond do
      value_struct?(left, aliases) -> own_name(right)
      value_struct?(right, aliases) -> own_name(left)
      true -> []
    end
  end

  defp value_vars(_node, _aliases), do: []

  defp value_struct?({:%, _, [module, _fields]}, aliases) do
    case Calls.module_name(module, aliases) do
      nil -> false
      "Ecto.Changeset" -> true
      name -> String.ends_with?(name, ["Error", "Exception"])
    end
  end

  defp value_struct?({:%{}, _, fields}, _aliases) when is_list(fields),
    do: {:__exception__, true} in fields

  defp value_struct?(_pattern, _aliases), do: false

  defp own_name({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: [name]
  defp own_name(_pattern), do: []

  @doc """
  The `safe_reason_calls:` entries as full module names: a module atom (`File`) becomes its name
  (`"File"`), a string stays, and `{Module, :fun}` (or `{"Module", :fun}`) becomes
  `{"Module", :fun}`, which covers that one function; anything else raises an `ArgumentError`
  naming the param. A module entry covers every function of the module.
  """
  @spec safe_modules!(list()) :: [String.t() | {String.t(), atom()}]
  def safe_modules!(entries) when is_list(entries) do
    Enum.map(entries, fn
      entry when is_binary(entry) ->
        entry

      entry when is_atom(entry) ->
        inspect(entry)

      {mod, fun} when (is_atom(mod) or is_binary(mod)) and is_atom(fun) and not is_nil(fun) ->
        {if(is_binary(mod), do: mod, else: inspect(mod)), fun}

      other ->
        raise ArgumentError, "safe_reason_calls: #{inspect(other)} is no module or string"
    end)
  end

  def safe_modules!(other),
    do: raise(ArgumentError, "safe_reason_calls: #{inspect(other)} is no list")

  # A `name = expr` (or a pattern binding `name` on the left of `=`) anywhere in the clause body:
  # the binding the proof is about may be shadowed, so the proof does not hold.
  defp rebinds?(body, name) do
    {_ast, found} =
      Macro.prewalk(body, false, fn
        {:=, _, [lhs, _rhs]} = node, acc -> {node, acc or name in Calls.pattern_vars(lhs)}
        node, acc -> {node, acc}
      end)

    found
  end

  defp binds_name?({:->, _, [args, _body]}, name) when is_list(args) do
    {patterns, _guard} = split_guard(args)
    binds?(patterns, name)
  end

  defp binds_name?({kind, _, [head, _body]}, name) when kind in @defs do
    {patterns, _guard} = split_head(head)
    binds?(patterns, name)
  end

  defp binds_name?(_node, _name), do: false

  defp error_pair?({:error, v}, name), do: var?(v, name)
  defp error_pair?({:=, _, [l, r]}, name), do: error_pair?(l, name) or error_pair?(r, name)
  defp error_pair?(_pattern, _name), do: false

  defp safe_call?(call, modules, aliases) do
    case Calls.named_call(call, aliases) do
      {:remote, module, fun, _arity, _line} when is_binary(module) ->
        Enum.any?(modules, &safe_entry?(&1, module, fun))

      _ ->
        false
    end
  end

  defp safe_entry?({mod, fun}, module, called), do: module == mod and called == fun

  defp safe_entry?(mod, module, _called),
    do: module == mod or String.starts_with?(module, mod <> ".")

  @doc """
  Walks `ast` in order, calling `fun.(node, binders, acc)` (returns the new `acc`) for every node;
  `binders` are the enclosing `->` clauses and function heads, innermost first.
  """
  @spec reduce(Macro.t(), acc, (Macro.t(), [Macro.t()], acc -> acc)) :: acc when acc: term()
  def reduce(ast, acc, fun) do
    {_ast, {_stack, acc}} =
      Macro.traverse(
        ast,
        {[], acc},
        fn node, {stack, acc} ->
          node = node |> tag_case() |> nest_generators()
          stack = if binder?(node), do: [node | stack], else: stack
          {node, {stack, fun.(node, stack, acc)}}
        end,
        fn node, {stack, acc} ->
          stack = if binder?(node), do: tl(stack), else: stack
          {node, {stack, acc}}
        end
      )

    acc
  end

  # The clauses of `case v do` carry the subject's name in their meta, so a clause is a binder
  # that knows what it was matched against.
  defp tag_case({:case, meta, [{name, _, ctx} = subject, [do: clauses]]})
       when is_atom(name) and is_atom(ctx) and is_list(clauses) do
    tagged =
      Enum.map(clauses, fn
        {:->, cmeta, [args, body]} ->
          {:->, [{:case_subject, name}, {:error_source, [subject]} | cmeta], [args, body]}

        other ->
          other
      end)

    {:case, meta, [subject, [do: tagged]]}
  end

  defp tag_case({:case, meta, [subject, [do: clauses]]}) when is_list(clauses),
    do: {:case, meta, [subject, [do: tag_clauses(clauses, [subject])]]}

  # `rescue` and `catch` clauses bind what was raised, exited or thrown.
  defp tag_case({kind, clauses}) when kind in [:rescue, :catch] and is_list(clauses) do
    {kind,
     Enum.map(clauses, fn
       {:->, cmeta, [args, body]} -> {:->, [{:raised, true} | cmeta], [args, body]}
       other -> other
     end)}
  end

  defp tag_case(node), do: node

  defp tag_clauses(clauses, sources) do
    Enum.map(clauses, fn
      {:->, cmeta, [args, body]} -> {:->, [{:error_source, sources} | cmeta], [args, body]}
      other -> other
    end)
  end

  # `with a <- x, b <- y do body else ... end` becomes `with (a -> [x, (b -> [y, body])]), else`
  # so each `<-` is a binder over what follows it. `for` the same, its other options kept.
  defp nest_generators({kind, meta, args} = node) when kind in [:with, :for] and is_list(args) do
    {clauses, opts} = Enum.split(args, -1)

    with [opts] when is_list(opts) <- opts,
         true <- Keyword.keyword?(opts),
         {:ok, body} <- Keyword.fetch(opts, :do) do
      sources = for {:<-, _, [_pattern, rhs]} <- clauses, do: rhs
      opts = Keyword.delete(opts, :do)

      opts =
        case Keyword.fetch(opts, :else) do
          {:ok, else_clauses} when kind == :with and is_list(else_clauses) ->
            Keyword.put(opts, :else, tag_clauses(else_clauses, sources))

          _ ->
            opts
        end

      {kind, meta, [nest(clauses, body, kind), opts]}
    else
      _ -> node
    end
  end

  defp nest_generators(node), do: node

  # A `with` generator matches its call's return; a `for` generator matches the elements of an
  # enumerable, so only a `with` generator records the call as the clause's error source.
  defp nest([], body, _kind), do: body

  defp nest([{:<-, cmeta, [pattern, rhs]} | rest], body, kind) do
    cmeta = if kind == :with, do: [{:error_source, [rhs]} | cmeta], else: cmeta
    {:->, cmeta, [[pattern], {:__block__, [], [rhs, nest(rest, body, kind)]}]}
  end

  defp nest([other | rest], body, kind), do: {:__block__, [], [other, nest(rest, body, kind)]}

  defp binder?({:->, _, [args, _body]}) when is_list(args), do: true
  defp binder?({kind, _, [_head, _body]}) when kind in @defs, do: true
  defp binder?(_), do: false

  # :yes (proves), :no (binds it, does not prove), :skip (not about this variable).
  defp verdict({:->, meta, [args, _body]}, name) do
    {patterns, guard} = split_guard(args)

    cond do
      binds?(patterns, name) -> yes_no(guard_or_pattern?(patterns, guard, name))
      meta[:case_subject] == name -> case_clause(patterns, guard)
      true -> :skip
    end
  end

  defp verdict({kind, _, [head, _body]}, name) when kind in @defs do
    {patterns, guard} = split_head(head)
    if binds?(patterns, name), do: yes_no(guard_or_pattern?(patterns, guard, name)), else: :skip
  end

  defp verdict(_other, _name), do: :skip

  defp yes_no(true), do: :yes
  defp yes_no(false), do: :no

  defp guard_or_pattern?(patterns, guard, name),
    do: guard_proves?(guard, name) or Enum.any?(patterns, &pattern_proves?(&1, name))

  # A clause on `case v do`: an atom literal pattern, or a variable the guard proves.
  defp case_clause([pattern], guard) do
    cond do
      is_atom(pattern) ->
        :yes

      match?({name, _, ctx} when is_atom(name) and is_atom(ctx), pattern) ->
        var_case(pattern, guard)

      true ->
        :skip
    end
  end

  defp case_clause(_patterns, _guard), do: :skip

  defp var_case({var, _, _}, guard), do: if(guard_proves?(guard, var), do: :yes, else: :skip)

  defp split_guard(args) do
    case List.last(args) do
      {:when, _, parts} when is_list(parts) ->
        {patterns, [guard]} = Enum.split(parts, -1)
        {Enum.drop(args, -1) ++ patterns, guard}

      _ ->
        {args, nil}
    end
  end

  defp split_head({:when, _, [call, guard]}) do
    {patterns, _} = split_head(call)
    {patterns, guard}
  end

  defp split_head({_fun, _, args}) when is_list(args), do: {args, nil}
  defp split_head(_other), do: {[], nil}

  defp binds?(patterns, name), do: Enum.any?(patterns, &(name in Calls.pattern_vars(&1)))

  # `v = :a` or `:a = v`, anywhere in the pattern.
  defp pattern_proves?(pattern, name) do
    {_ast, found} =
      Macro.prewalk(pattern, false, fn
        {:=, _, [l, r]} = node, acc -> {node, acc or atom_pair?(l, r, name)}
        node, acc -> {node, acc}
      end)

    found
  end

  defp atom_pair?(l, r, name),
    do: (var?(l, name) and is_atom(r)) or (var?(r, name) and is_atom(l))

  defp guard_proves?(nil, _name), do: false

  defp guard_proves?({fun, _, [v]}, name) when fun in [:is_atom, :is_nil, :is_boolean],
    do: var?(v, name)

  defp guard_proves?({:in, _, [v, list]}, name), do: var?(v, name) and atoms?(list)
  defp guard_proves?({op, _, [l, r]}, name) when op in [:==, :===], do: atom_pair?(l, r, name)

  defp guard_proves?({:and, _, [l, r]}, name),
    do: guard_proves?(l, name) or guard_proves?(r, name)

  defp guard_proves?({:or, _, [l, r]}, name),
    do: guard_proves?(l, name) and guard_proves?(r, name)

  defp guard_proves?({:when, _, [l, r]}, name),
    do: guard_proves?(l, name) and guard_proves?(r, name)

  defp guard_proves?(_other, _name), do: false

  defp atoms?(list) when is_list(list), do: list != [] and Enum.all?(list, &is_atom/1)
  defp atoms?({:sigil_w, _, [{:<<>>, _, _}, [?a]]}), do: true
  defp atoms?(_), do: false

  defp var?({name, _, ctx}, name) when is_atom(ctx), do: true
  defp var?(_ast, _name), do: false
end

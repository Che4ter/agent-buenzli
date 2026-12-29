defmodule Buenzli.Credo.Common.Specs do
  @moduledoc false
  # The `@spec`s and `@type`s of a file, keyed by `{module, name, arity}`, and whether a
  # function's spec lets it return an `Ecto.Changeset`. SwallowedChangesetError reads them
  # (`trust_specs:`); `ProjectIndex.build_specs/1` merges the maps of every file of a run.

  alias Buenzli.Credo.Common.Aliases

  @typedoc "Return types of a function's `@spec` clauses and bodies of a type, both normalized."
  @type entry :: %{spec: [Macro.t()], type: [Macro.t()]}
  @type t :: %{optional({String.t(), atom(), arity()}) => entry()}

  # Built-in types that cannot hold a changeset (`term`, `any`, `map` and `struct` can; they
  # are checked first) and the operators of the type syntax: their arguments are checked.
  @builtin_types ~w(atom binary bitstring boolean byte char charlist nonempty_charlist float
                    function fun identifier integer iodata iolist keyword list nonempty_list
                    maybe_improper_list nonempty_maybe_improper_list nonempty_improper_list
                    mfa module neg_integer no_return node non_neg_integer none number pid port
                    pos_integer reference timeout tuple arity as_boolean nil)a
  @type_operators [:|, :{}, :%{}, :%, :"=>", :.., :<<>>, :"::", :required, :optional, :->, :-]
  @changeset_capable [:term, :any, :map, :struct]

  # Remote types that cannot hold a changeset (their arguments are still checked). Any other
  # remote type that the map does not define counts as a possible changeset.
  @safe_remote ~w(String DateTime Date Time NaiveDateTime Decimal URI Regex MapSet Range
                  Keyword Version)

  @doc """
  The specs and types of every module defined in `ast`: `%{{"Mod", name, arity} =>
  %{spec: [return type], type: [body]}}`. Module names in the types are resolved through the
  file's aliases (and `__MODULE__`), so maps of several files can be merged (`merge/2`).
  `aliases` is the alias table of `ast`, for a caller that has it.
  """
  @spec collect(Macro.t(), map() | nil) :: t()
  def collect(ast, aliases \\ nil) do
    aliases = aliases || Aliases.aliases(ast)

    {_ast, {_stack, acc}} =
      Macro.traverse(
        ast,
        {[], %{}},
        &pre(&1, &2, aliases),
        &post/2
      )

    acc
  end

  @doc "Merges two maps of `collect/1`; the clauses of a key defined in both are joined."
  @spec merge(t(), t()) :: t()
  def merge(a, b) do
    Map.merge(a, b, fn _key, x, y -> %{spec: x.spec ++ y.spec, type: x.type ++ y.type} end)
  end

  @doc """
  False only when `mod.fun/arity` has a `@spec` in `specs` and no clause can return a value
  that an `{:error, _}` pattern matches with a changeset in it; true without a spec.

  The return type is split into its union members, through named local and remote `@type`s
  and `when` constraints. A tuple whose first element is an atom other than `:error` (and a
  `{:error, _, _}`) cannot match `{:error, _}`, nor can a non-tuple built-in (`atom()`,
  `integer()`, a list, a struct other than a changeset). `{:error, x}` counts when `x` can
  hold a changeset: an alias ending in `Changeset`, `term()`, `any()`, `map()`, `struct()`,
  a free type variable, a local type that is neither built in nor defined in the module, or
  a remote type that `specs` does not define and that is not a known safe one
  (`String.t()`, `DateTime.t()`, ...). Any other member counts: `term()`, `any()`, `map()`,
  `tuple()`, a variable, an unresolved type, a bare changeset.
  """
  @spec may_return_changeset?(t(), String.t(), atom(), arity()) :: boolean()
  def may_return_changeset?(specs, mod, fun, arity) do
    case Map.get(specs, {mod, fun, arity}) do
      %{spec: [_ | _] = rets} -> Enum.any?(rets, &error_member?(&1, mod, specs, MapSet.new()))
      _ -> true
    end
  end

  @doc "`may_return_changeset?/4` for every function with a spec: `%{{mod, fun, arity} => boolean}`."
  @spec changeset_returns(t()) :: %{optional({String.t(), atom(), arity()}) => boolean()}
  def changeset_returns(specs) do
    for {{mod, fun, arity} = key, %{spec: [_ | _]}} <- specs,
        into: %{},
        do: {key, may_return_changeset?(specs, mod, fun, arity)}
  end

  @typedoc "A function as `{module, name, arity}`."
  @type mfa_key :: {String.t(), atom(), arity()}

  @doc """
  Every `defdelegate` of every module in `ast`: `%{{"Facade", name, arity} => {"Target",
  as, full_arity}}`. `Kernel.defdelegate/2` defines one facade arity per default and calls
  the target with every argument, so each arity maps to the target at the full arity; of two
  `defdelegate`s of one function the first wins, as its clause is the one that runs. Module
  names resolve as in `collect/1`. A `to:` that is not an alias or `__MODULE__` form (an
  Erlang module, a variable, `unquote`), and a name or `as:` that is not an atom, are left out.
  """
  @spec delegates(Macro.t(), map() | nil) :: %{optional(mfa_key()) => mfa_key()}
  def delegates(ast, aliases \\ nil) do
    Map.new(delegate_definitions(ast, aliases), fn {facade, {target, _defaults}} ->
      {facade, target}
    end)
  end

  @doc """
  `delegates/1` with, per facade arity, the default values a call of that arity leaves to the
  facade, which evaluates them: `%{facade => {target, defaults}}`.
  """
  @spec delegate_definitions(Macro.t(), map() | nil) :: %{
          optional(mfa_key()) => {mfa_key(), [Macro.t()]}
        }
  def delegate_definitions(ast, aliases \\ nil) do
    aliases = aliases || Aliases.aliases(ast)

    {_ast, {_stack, acc}} =
      Macro.traverse(ast, {[], %{}}, &delegate_pre(&1, &2, aliases), &post/2)

    acc
  end

  defp delegate_pre({:defdelegate, _, [funs, opts]} = node, {[mod | _] = stack, acc}, aliases)
       when is_list(opts) do
    acc =
      if Keyword.keyword?(opts),
        do: funs |> List.wrap() |> Enum.reduce(acc, &put_delegate(&2, &1, opts, mod, aliases)),
        else: acc

    {node, {stack, acc}}
  end

  defp delegate_pre({:defmodule, _, _} = node, state, aliases), do: pre(node, state, aliases)
  defp delegate_pre(node, state, _aliases), do: {node, state}

  defp put_delegate(acc, fun, opts, mod, aliases) do
    with {name, args} <- delegate_head(fun),
         target when is_binary(target) <- delegate_target(Keyword.get(opts, :to), mod, aliases),
         as when is_atom(as) <- Keyword.get(opts, :as, name) do
      full = length(args)
      defaults = for {:\\, _, [_arg, value]} <- args, do: value
      required = full - length(defaults)

      # Elixir fills the optional arguments from the left.
      Enum.reduce(required..full//1, acc, fn arity, acc ->
        left_out = Enum.drop(defaults, arity - required)
        Map.put_new(acc, {mod, name, arity}, {{target, as, full}, left_out})
      end)
    else
      _ -> acc
    end
  end

  defp delegate_head({name, _, args})
       when is_atom(name) and name not in [:when, :unquote, :unquote_splicing] and is_list(args),
       do: {name, args}

  defp delegate_head({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: {name, []}
  defp delegate_head(_fun), do: nil

  defp delegate_target({:__aliases__, meta, [_ | tail] = parts}, mod, aliases) do
    if Enum.all?(tail, &is_atom/1) do
      case module(parts, meta, mod, aliases) do
        "?" -> nil
        name -> name
      end
    end
  end

  defp delegate_target({:__MODULE__, _, c}, mod, _aliases) when is_atom(c), do: mod
  defp delegate_target(_to, _mod, _aliases), do: nil

  # --- collect ---

  # Every `defmodule` is pushed, one with an unknown name as "?", which no lookup asks for.
  defp pre({:defmodule, meta, [_ | _]} = node, {stack, acc}, aliases) do
    name = Aliases.full_name([{:__MODULE__, meta, nil}], aliases) || "?"
    {node, {[name | stack], acc}}
  end

  defp pre({:@, _, [{kind, _, [type]}]} = node, {[mod | _] = stack, acc}, aliases)
       when kind in [:spec, :type, :typep, :opaque] do
    key = if kind == :spec, do: :spec, else: :type
    {node, {stack, put(acc, key, mod, normalize(type, mod, aliases))}}
  end

  defp pre(node, state, _aliases), do: {node, state}

  defp post({:defmodule, _, [_ | _]} = node, {[_ | stack], acc}),
    do: {node, {stack, acc}}

  defp post(node, state), do: {node, state}

  # `name(args) :: ret when var: type`: the constraint types count as part of the return.
  defp put(acc, key, mod, {:when, _, [{:"::", _, [head, ret]}, constraints]})
       when is_list(constraints),
       do: put(acc, key, mod, {:"::", [], [head, {:when, [], [ret, constraints]}]})

  defp put(acc, key, mod, {:"::", _, [{name, _, args}, ret]}) when is_atom(name) do
    arity = if is_list(args), do: length(args), else: 0
    empty = %{spec: [], type: []}

    Map.update(
      acc,
      {mod, name, arity},
      Map.put(empty, key, [ret]),
      &Map.update!(&1, key, fn l -> l ++ [ret] end)
    )
  end

  defp put(acc, _key, _mod, _type), do: acc

  # Module names become `{:__module__, [], "Full.Name"}` and remote types
  # `{:__remote_type__, [], {"Full.Name", name, args}}`, resolved where they are written.
  defp normalize({{:., _, [{:__aliases__, meta, parts}, name]}, _, args}, mod, aliases)
       when is_atom(name) and is_list(args) do
    {:__remote_type__, [],
     {module(parts, meta, mod, aliases), name, normalize(args, mod, aliases)}}
  end

  defp normalize({{:., _, [{:__MODULE__, _, c}, name]}, _, args}, mod, aliases)
       when is_atom(c) and is_atom(name) and is_list(args),
       do: {:__remote_type__, [], {mod, name, normalize(args, mod, aliases)}}

  defp normalize({{:., _, [erl, name]}, _, args}, mod, aliases)
       when is_atom(erl) and is_atom(name) and is_list(args),
       do: {:__remote_type__, [], {inspect(erl), name, normalize(args, mod, aliases)}}

  defp normalize({:__aliases__, meta, parts}, mod, aliases),
    do: {:__module__, [], module(parts, meta, mod, aliases)}

  defp normalize({:__MODULE__, _, c}, mod, _aliases) when is_atom(c), do: {:__module__, [], mod}

  defp normalize({name, meta, args}, mod, aliases) when is_list(args),
    do: {normalize(name, mod, aliases), meta, normalize(args, mod, aliases)}

  defp normalize(list, mod, aliases) when is_list(list),
    do: Enum.map(list, &normalize(&1, mod, aliases))

  defp normalize({a, b}, mod, aliases),
    do: {normalize(a, mod, aliases), normalize(b, mod, aliases)}

  defp normalize(other, _mod, _aliases), do: other

  # Inside `mod`, `__MODULE__` means `mod` (the alias table would resolve it by line too).
  defp module([{:__MODULE__, _, c} | tail], _meta, mod, _aliases) when is_atom(c),
    do: Enum.join([mod | Enum.map(tail, &Atom.to_string/1)], ".")

  defp module(parts, meta, _mod, aliases),
    do: Aliases.full_name(parts, aliases, meta[:line]) || "?"

  # --- the predicate: the union members that can match `{:error, _}` ---

  @not_error_builtins @builtin_types -- [:tuple]

  defp error_member?({:when, _, [ret, constraints]}, mod, specs, seen) when is_list(constraints),
    do: ret |> substitute(constraints) |> error_member?(mod, specs, seen)

  defp error_member?({:|, _, [a, b]}, mod, specs, seen),
    do: error_member?(a, mod, specs, seen) or error_member?(b, mod, specs, seen)

  defp error_member?({:"::", _, [{name, _, ctx}, type]}, mod, specs, seen)
       when is_atom(name) and is_atom(ctx),
       do: error_member?(type, mod, specs, seen)

  defp error_member?({first, x}, mod, specs, seen),
    do: tuple_member?([first, x], mod, specs, seen)

  defp error_member?({:{}, _, elems}, mod, specs, seen) when is_list(elems),
    do: tuple_member?(elems, mod, specs, seen)

  defp error_member?({:%, _, [{:__module__, _, name}, _fields]}, _mod, _specs, _seen),
    do: changeset_module?(name)

  defp error_member?({:__module__, _, name}, _mod, _specs, _seen), do: changeset_module?(name)

  defp error_member?({:__remote_type__, _, {rmod, name, args}}, _mod, specs, seen) do
    cond do
      changeset_module?(rmod) -> true
      rmod in @safe_remote -> false
      true -> expand_members({rmod, name, length(args)}, specs, seen)
    end
  end

  defp error_member?({name, _, ctx}, _mod, _specs, _seen) when is_atom(name) and is_atom(ctx),
    do: true

  defp error_member?({name, _, args}, mod, specs, seen) when is_atom(name) and is_list(args) do
    key = {mod, name, length(args)}

    cond do
      match?(%{type: [_ | _]}, Map.get(specs, key)) -> expand_members(key, specs, seen)
      name in @not_error_builtins -> false
      true -> true
    end
  end

  # A list type, an atom or another literal is not a tuple.
  defp error_member?(_other, _mod, _specs, _seen), do: false

  defp tuple_member?([:error, x], mod, specs, seen), do: changeset?(x, mod, specs, seen)
  defp tuple_member?([first | _], _mod, _specs, _seen) when is_atom(first), do: false
  defp tuple_member?(_elems, _mod, _specs, _seen), do: true

  # The members of a named type, read in its own module (a recursive type is entered once);
  # an undefined one can be anything.
  defp expand_members({tmod, _name, _arity} = key, specs, seen) do
    case Map.get(specs, key) do
      %{type: [_ | _] = bodies} ->
        not MapSet.member?(seen, key) and
          Enum.any?(bodies, &error_member?(&1, tmod, specs, MapSet.put(seen, key)))

      _ ->
        true
    end
  end

  # `ret when x: type`: each bound variable becomes its constraint (`x: var` stays free).
  defp substitute(ret, constraints) do
    bound =
      for {var, type} <- constraints,
          is_atom(var),
          not match?({:var, _, nil}, type),
          into: %{},
          do: {var, type}

    subst(ret, bound)
  end

  # The normalized type nodes (`__remote_type__`, `__module__`) are not plain AST, so no
  # `Macro.postwalk/2` here; a substituted type is not walked again.
  defp subst({:__remote_type__, meta, {rmod, name, args}}, bound),
    do: {:__remote_type__, meta, {rmod, name, subst(args, bound)}}

  defp subst({:__module__, _, _} = node, _bound), do: node

  defp subst({name, _, ctx} = node, bound) when is_atom(name) and is_atom(ctx),
    do: Map.get(bound, name, node)

  defp subst({name, meta, args}, bound) when is_list(args),
    do: {subst(name, bound), meta, subst(args, bound)}

  defp subst(list, bound) when is_list(list), do: Enum.map(list, &subst(&1, bound))
  defp subst({a, b}, bound), do: {subst(a, bound), subst(b, bound)}
  defp subst(other, _bound), do: other

  # --- whether a type can hold a changeset ---

  defp changeset?({:when, _, [ret, constraints]}, mod, specs, seen) when is_list(constraints),
    do: ret |> substitute(constraints) |> changeset?(mod, specs, seen)

  defp changeset?({:__module__, _, name}, _mod, _specs, _seen), do: changeset_module?(name)

  defp changeset?({:__remote_type__, _, {rmod, name, args}}, mod, specs, seen) do
    key = {rmod, name, length(args)}

    cond do
      changeset_module?(rmod) -> true
      rmod in @safe_remote -> changeset?(args, mod, specs, seen)
      true -> expand(key, args, mod, specs, seen)
    end
  end

  # A struct type `%Mod{field: type}` is a changeset only when `Mod` is one: the field types
  # say what the fields hold, not what the value is.
  defp changeset?({:%, _, [{:__module__, _, name}, _fields]}, _mod, _specs, _seen),
    do: changeset_module?(name)

  # A named type (`result :: {:ok, t()}`): only the type counts, not its name.
  defp changeset?({:"::", _, [{name, _, ctx}, type]}, mod, specs, seen)
       when is_atom(name) and is_atom(ctx),
       do: changeset?(type, mod, specs, seen)

  # A free type variable can be anything.
  defp changeset?({name, _, ctx}, _mod, _specs, _seen) when is_atom(name) and is_atom(ctx),
    do: true

  defp changeset?({name, _, args}, mod, specs, seen) when is_atom(name) and is_list(args) do
    key = {mod, name, length(args)}

    cond do
      name in @changeset_capable and args == [] -> true
      match?(%{type: [_ | _]}, Map.get(specs, key)) -> expand(key, args, mod, specs, seen)
      name in @builtin_types or name in @type_operators -> changeset?(args, mod, specs, seen)
      true -> true
    end
  end

  defp changeset?(list, mod, specs, seen) when is_list(list),
    do: Enum.any?(list, &changeset?(&1, mod, specs, seen))

  defp changeset?({a, b}, mod, specs, seen),
    do: changeset?(a, mod, specs, seen) or changeset?(b, mod, specs, seen)

  defp changeset?(_literal, _mod, _specs, _seen), do: false

  # A type defined in `specs`: its body is checked in its own module (a recursive type is
  # entered once); an undefined one counts as a possible changeset.
  defp expand({tmod, _name, _arity} = key, args, mod, specs, seen) do
    case Map.get(specs, key) do
      %{type: [_ | _] = bodies} ->
        not MapSet.member?(seen, key) and
          (changeset?(args, mod, specs, seen) or
             changeset?(bodies, tmod, specs, MapSet.put(seen, key)))

      _ ->
        true
    end
  end

  defp changeset_module?(name) when is_binary(name),
    do: name == "Changeset" or String.ends_with?(name, ".Changeset")
end

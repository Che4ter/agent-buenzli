defmodule Buenzli.Credo.Common.Aliases do
  @moduledoc false
  # The alias table of a source file and full-name resolution through it.

  alias Buenzli.Credo.Common.Calls

  @block_parts [:do, :else, :rescue, :catch, :after]

  @doc """
  The alias table of a source file. The map `last segment => full segment list` is the
  file-wide union (a fallback for a lookup without a position); under the key `:__scopes__`
  every `defmodule` has its own scope (line range, full module name, aliases), and so has every
  block part (`do`, `else`, `rescue`, `catch`, `after`) and every `->` clause that holds an
  alias. A leading
  `__MODULE__` (`alias __MODULE__.State`, `alias __MODULE__.{A, B}`) is resolved to the
  enclosing `defmodule`'s full name (nested modules are tracked), and a first segment that an
  earlier alias names is expanded (`alias MyApp.Accounts`, then `alias Accounts.User`).
  `call_of/2` and `full_name/3` look a name up in the scopes holding its line: a module's
  aliases apply inside it and the modules nested in it, not in a sibling later in the file, an
  alias in a function body, a branch or a clause applies there only (by line: branches written
  on one line share it), and `__MODULE__` is the innermost module
  around the call; a nested `defmodule Repo` also aliases `Repo` to the module it creates
  (`Demo.Repo`). The key `:__MODULE__` holds the first module of the file, for a lookup
  without a position.
  """
  def aliases(ast) do
    root = %{kind: :file, from: 0, to: :infinity, module: nil, table: %{}}

    {_ast, {done, stack, first}} =
      Macro.traverse(ast, {[], [root], nil}, &alias_pre/2, &alias_post/2)

    # Outer before inner, also for two modules that begin on one line (`sort_by` is stable).
    scopes = stack ++ done
    flat = scopes |> Enum.sort_by(& &1.from) |> Enum.reduce(%{}, &Map.merge(&2, &1.table))
    flat = if first, do: Map.put(flat, :__MODULE__, first), else: flat
    Map.put(flat, :__scopes__, scopes)
  end

  defp alias_pre({:defmodule, meta, [name | rest]} = node, {done, stack, first}) do
    full = module_name(name, stack)
    stack = put_implicit_alias(stack, name)
    {node, {done, [scope(:module, meta, rest, full) | stack], first || full}}
  end

  defp alias_pre(
         {:alias, _, [{{:., _, [base, :{}]}, _, children} | _opts]} = node,
         {done, stack, first}
       ) do
    stack =
      case target_parts(base, stack) do
        nil -> stack
        base -> Enum.reduce(children, stack, &put_child(&1, &2, base))
      end

    {node, {done, stack, first}}
  end

  defp alias_pre({:alias, _, [target | opts]} = node, {done, stack, first}) do
    with [_ | _] = full <- target_parts(target, stack),
         name when name != nil <- alias_name(full, opts) do
      {node, {done, put_alias(stack, name, full), first}}
    else
      _ -> {node, {done, stack, first}}
    end
  end

  # A block part and a `->` clause: an alias in one is lexical to it.
  defp alias_pre({part, _body} = node, state) when part in @block_parts,
    do: {node, open_block(state)}

  defp alias_pre({:->, _, [_, _]} = node, state), do: {node, open_block(state)}

  # `require Logger, as: L` sets an alias like `alias` does; without `as:` it sets none.
  defp alias_pre({:require, _, [target, opts]} = node, state) when is_list(opts) do
    if List.keymember?(opts, :as, 0) do
      {_node, state} = alias_pre({:alias, [], [target, opts]}, state)
      {node, state}
    else
      {node, state}
    end
  end

  defp alias_pre(node, state), do: {node, state}

  # `[_ | _]`: a `defmodule` without arguments (`&defmodule/2`) opened no scope.
  defp alias_post({:defmodule, _, [_ | _]} = node, {done, [scope | stack], first}),
    do: {node, {[scope | done], stack, first}}

  defp alias_post({part, body} = node, state) when part in @block_parts,
    do: {node, close_block(state, fn -> min_line(body) end, body)}

  defp alias_post({:->, meta, [_, body]} = node, state),
    do: {node, close_block(state, fn -> meta[:line] || 0 end, body)}

  defp alias_post(node, state), do: {node, state}

  # The lines are read when the block closes, and only of one that is kept: read for every block,
  # each would read all blocks inside it again.
  defp open_block({done, [%{module: module} | _] = stack, first}),
    do: {done, [%{kind: :block, from: nil, to: nil, module: module, table: %{}} | stack], first}

  # A block without an alias of its own changes no lookup.
  defp close_block({done, [%{table: table} | outer], first}, _from, _body) when table == %{},
    do: {done, outer, first}

  defp close_block({done, [scope | outer], first}, from, body) do
    from = from.()
    {[%{scope | from: from, to: Calls.max_line(body, from)} | done], outer, first}
  end

  # The first line of a block part (0 when nothing in it has one, so it holds no `alias`).
  defp min_line(ast) do
    {_ast, min} =
      Macro.prewalk(ast, nil, fn
        {_, meta, _} = node, acc when is_list(meta) -> {node, min(acc, meta[:line])}
        node, acc -> {node, acc}
      end)

    min || 0
  end

  defp scope(kind, meta, args, module) do
    %{
      kind: kind,
      from: meta[:line] || 0,
      to: scope_end(meta, args),
      module: module,
      table: %{}
    }
  end

  # A `defmodule` nested in another module aliases the first segment of its name to the
  # module it creates under the enclosing one (`defmodule Repo` inside `Demo` makes `Repo`
  # mean `Demo.Repo`); a top-level `defmodule` and a `__MODULE__`-led name alias nothing.
  defp put_implicit_alias([%{module: parent} | _] = stack, {:__aliases__, _, [first | _] = parts})
       when is_list(parent) and is_atom(first) do
    if all_atoms?(parts), do: put_alias(stack, first, parent ++ [first]), else: stack
  end

  defp put_implicit_alias(stack, _name), do: stack

  defp put_alias([scope | rest], name, full),
    do: [%{scope | table: Map.put(scope.table, name, full)} | rest]

  defp put_child({:__aliases__, _, parts}, stack, base) when is_list(parts) do
    if Enum.all?(parts, &is_atom/1),
      do: put_alias(stack, List.last(parts), base ++ parts),
      else: stack
  end

  defp put_child(_child, stack, _base), do: stack

  # The last line a `defmodule` covers (its `end`, else the last line of its body).
  defp scope_end(meta, rest) do
    with kw when is_list(kw) <- meta[:end],
         l when is_integer(l) <- kw[:line] do
      l
    else
      _ -> Calls.max_line(rest, meta[:line])
    end
  end

  # The full name of the module a `defmodule` declares: relative to the module around it.
  # Unknown inside a module whose own name is unknown.
  defp module_name({:__aliases__, _, [{:__MODULE__, _, _} | _]} = name, stack),
    do: target_parts(name, stack)

  defp module_name({:__aliases__, _, parts}, [%{module: parent} | _] = stack) do
    known? = parent != nil or not Enum.any?(stack, &(&1.kind == :module))
    if all_atoms?(parts) and known?, do: (parent || []) ++ parts
  end

  defp module_name(_name, _stack), do: nil

  # The full segment list an `alias` names: a leading `__MODULE__` is the enclosing module, any
  # other first segment is looked up in the aliases in force (the innermost scope first). Nil
  # when the module is unknown or a part is not an atom.
  defp target_parts({:__MODULE__, _, ctx} = node, stack) when is_atom(ctx),
    do: target_parts({:__aliases__, [], [node]}, stack)

  defp target_parts({:__aliases__, _, [{:__MODULE__, _, ctx} | tail]}, [%{module: module} | _])
       when is_atom(ctx) do
    if module && Enum.all?(tail, &is_atom/1), do: module ++ tail
  end

  # An Erlang module (`alias :timer, as: T`): its one segment is the name calls report (`:timer`).
  defp target_parts(module, _stack) when is_atom(module), do: [inspect(module)]

  defp target_parts({:__aliases__, _, [head | tail] = parts}, stack) do
    if all_atoms?(parts), do: Enum.find_value(stack, [head], & &1.table[head]) ++ tail
  end

  defp target_parts(_target, _stack), do: nil

  defp all_atoms?(parts), do: parts != [] and Enum.all?(parts, &is_atom/1)

  # The name an alias is known by: `as:` among the options, else the last segment; nil for an
  # `as:` that is no plain name.
  defp alias_name(full, opts) do
    with [opts] when is_list(opts) <- opts,
         {:as, as} <- List.keyfind(opts, :as, 0) do
      case as do
        {:__aliases__, _, [name]} when is_atom(name) -> name
        _ -> nil
      end
    else
      _ -> List.last(full)
    end
  end

  # The `{module, table}` in force at `line`: the scopes holding it, outermost first, merged
  # (the innermost alias wins), and the innermost module. Without a line (or a scope list),
  # the file-wide fallback.
  defp scope_at(aliases, line) do
    case {Map.get(aliases, :__scopes__), line} do
      {scopes, line} when is_list(scopes) and is_integer(line) ->
        inside =
          scopes
          |> Enum.filter(&(&1.from <= line and (&1.to == :infinity or line <= &1.to)))
          |> Enum.sort_by(& &1.from)

        # Never from a block: one on the line of a `defmodule` may lie beside it.
        module = inside |> Enum.reject(&(&1.kind == :block)) |> List.last()

        {module.module, Enum.reduce(inside, %{}, &Map.merge(&2, &1.table))}

      _ ->
        {Map.get(aliases, :__MODULE__), aliases}
    end
  end

  @doc """
  Expands an alias segment list to its full dotted name (a string), or nil when a part
  is not an atom (and a leading `__MODULE__` has no enclosing module in `aliases`). `line`
  is where the name is written (default: the line of a leading `__MODULE__`), and selects
  the module scope the lookup runs in. A nil name is one that cannot be known: skip it.

  `__MODULE__` at the line of a `defmodule` is the module that `defmodule` declares, so
  `full_name([{:__MODULE__, meta, nil}], aliases)` with its `meta` is that module's full
  name; without a line it is the first module of the file.
  """
  def full_name(parts, aliases, line \\ nil)

  def full_name([{:__MODULE__, meta, ctx} | tail], aliases, line) when is_atom(ctx) do
    case scope_at(aliases, line || meta[:line]) do
      {nil, _table} -> nil
      {module, _table} -> full_name(module ++ tail, %{}, nil)
    end
  end

  def full_name([head | tail] = parts, aliases, line) when is_atom(head) do
    if Enum.all?(tail, &is_atom/1) do
      {_module, table} = scope_at(aliases, line)

      case Map.fetch(table, head) do
        {:ok, full} -> Enum.join(full ++ tail, ".")
        :error -> Enum.join(parts, ".")
      end
    end
  end

  def full_name(_parts, _aliases, _line), do: nil
end

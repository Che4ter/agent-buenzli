defmodule PhoenixGuardrails.Credo.Common.Aliases do
  @moduledoc false
  # The alias table of a source file and full-name resolution through it.

  alias PhoenixGuardrails.Credo.Common.Calls

  @doc """
  The alias table of a source file. The map `last segment => full segment list` is the
  file-wide union (a fallback for a lookup without a position); under the key `:__scopes__`
  every `defmodule` has its own scope (line range, full module name, aliases). A leading
  `__MODULE__` (`alias __MODULE__.State`, `alias __MODULE__.{A, B}`) is resolved to the
  enclosing `defmodule`'s full name (nested modules are tracked). `call_of/2` and
  `full_name/3` look a name up in the scopes holding its line: a module's aliases apply
  inside it and the modules nested in it, not in a sibling later in the file, and
  `__MODULE__` is the innermost module around the call; a nested `defmodule Repo` also
  aliases `Repo` to the module it creates (`Demo.Repo`). The key `:__MODULE__` holds the
  first module of the file, for a lookup without a position.
  """
  def aliases(ast) do
    root = %{from: 0, to: :infinity, module: nil, table: %{}}

    {_ast, {done, stack, first}} =
      Macro.traverse(ast, {[], [root], nil}, &alias_pre/2, &alias_post/2)

    scopes = Enum.reverse(done) ++ stack
    flat = scopes |> Enum.sort_by(& &1.from) |> Enum.reduce(%{}, &Map.merge(&2, &1.table))
    flat = if first, do: Map.put(flat, :__MODULE__, first), else: flat
    Map.put(flat, :__scopes__, scopes)
  end

  defp alias_pre({:defmodule, meta, [name | rest]} = node, {done, stack, first}) do
    full = module_name(name, current_module(stack))
    scope = %{from: meta[:line] || 0, to: module_end(meta, rest), module: full, table: %{}}
    stack = put_implicit_alias(stack, name)
    {node, {done, [scope | stack], first || full}}
  end

  defp alias_pre({:alias, _, [{:__aliases__, _, parts} | opts]} = node, {done, stack, first})
       when is_list(parts) do
    case resolve_parts(parts, current_module(stack)) do
      nil -> {node, {done, stack, first}}
      full -> {node, {done, put_alias(stack, alias_name(full, opts), full), first}}
    end
  end

  defp alias_pre({:alias, _, [{:__MODULE__, _, ctx}]} = node, {done, stack, first})
       when is_atom(ctx) do
    case current_module(stack) do
      nil -> {node, {done, stack, first}}
      full -> {node, {done, put_alias(stack, List.last(full), full), first}}
    end
  end

  defp alias_pre({:alias, _, [{{:., _, [base, :{}]}, _, children}]} = node, {done, stack, first}) do
    stack =
      case base_parts(base, current_module(stack)) do
        nil -> stack
        base -> Enum.reduce(children, stack, &put_child(&1, &2, base))
      end

    {node, {done, stack, first}}
  end

  defp alias_pre(node, state), do: {node, state}

  defp alias_post({:defmodule, _, _} = node, {done, [scope | stack], first}),
    do: {node, {[scope | done], stack, first}}

  defp alias_post(node, state), do: {node, state}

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

  defp base_parts({:__aliases__, _, parts}, module) when is_list(parts),
    do: resolve_parts(parts, module)

  defp base_parts({:__MODULE__, _, ctx}, module) when is_atom(ctx), do: module
  defp base_parts(_base, _module), do: nil

  defp current_module([%{module: module} | _]), do: module
  defp current_module([]), do: nil

  # The last line a `defmodule` covers (its `end`, else the last line of its body).
  defp module_end(meta, rest) do
    with kw when is_list(kw) <- meta[:end],
         l when is_integer(l) <- kw[:line] do
      l
    else
      _ -> Calls.max_line(rest, meta[:line])
    end
  end

  # The full name of the module a `defmodule` declares: relative to the module around it.
  defp module_name({:__aliases__, _, parts}, parent) when is_list(parts) do
    case parts do
      [{:__MODULE__, _, _} | _] -> resolve_parts(parts, parent)
      _ -> if all_atoms?(parts), do: (parent || []) ++ parts
    end
  end

  defp module_name(_name, _parent), do: nil

  # Replaces a leading `__MODULE__` by the enclosing module's parts; nil when that is
  # unknown or a part is not an atom.
  defp resolve_parts([{:__MODULE__, _, ctx} | tail], module) when is_atom(ctx) do
    if module && all_atoms?(tail), do: module ++ tail
  end

  defp resolve_parts(parts, _module), do: if(all_atoms?(parts), do: parts)

  defp all_atoms?(parts), do: parts != [] and Enum.all?(parts, &is_atom/1)

  defp alias_name(_parts, [[as: {:__aliases__, _, [as]}]]), do: as
  defp alias_name(parts, _opts), do: List.last(parts)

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

        {inside |> List.last() |> Map.fetch!(:module),
         Enum.reduce(inside, %{}, &Map.merge(&2, &1.table))}

      _ ->
        {Map.get(aliases, :__MODULE__), aliases}
    end
  end

  @doc """
  Expands an alias segment list to its full dotted name (a string), or nil when a part
  is not an atom (and a leading `__MODULE__` has no enclosing module in `aliases`). `line`
  is where the name is written (default: the line of a leading `__MODULE__`), and selects
  the module scope the lookup runs in.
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

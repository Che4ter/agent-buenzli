defmodule Buenzli.Credo.Common.ProjectIndex do
  @moduledoc false
  # The modules of a Credo run, indexed by full name: their function clauses, the alias table of
  # their file and the clauses a walk into them must not enter. `Calls.reached_calls/5` follows
  # remote calls through it.

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @type entry :: %{
          funs: %{{atom(), arity()} => [map()]},
          aliases: map(),
          skip: MapSet.t({atom(), pos_integer()})
        }
  @type t :: %{optional(String.t()) => entry()}
  @typedoc "An index stored in an ETS table for the length of one run (`with_table/2`)."
  @type handle :: {:ets, :ets.tid()}

  @doc "An index without modules."
  @spec empty() :: t()
  def empty, do: %{}

  @doc """
  Indexes every `defmodule` of `files` (unique by filename, taken in filename order; a file
  that does not parse is skipped; a module defined twice keeps the first file's clauses).
  `skip_fun` gets a module's `funs` and returns the `{name, line}` keys of its clauses a walk
  must not enter.
  """
  @spec build([Credo.SourceFile.t()], (map() -> MapSet.t())) :: t()
  def build(files, skip_fun) do
    files
    |> Enum.uniq_by(& &1.filename)
    |> Enum.sort_by(& &1.filename)
    |> Enum.filter(&(&1.status == :valid))
    |> Enum.reduce(%{}, fn file, index ->
      ast = Credo.SourceFile.ast(file)
      aliases = Aliases.aliases(ast)

      ast
      |> modules(nil)
      |> Enum.reduce(index, fn {name, body}, acc ->
        funs = Calls.functions(body)
        Map.put_new(acc, name, %{funs: funs, aliases: aliases, skip: skip_fun.(funs)})
      end)
    end)
  end

  @doc """
  Stores `index` in a new ETS table, one row per module, and calls `fun` with a small handle
  to it; the table is deleted when `fun` returns or raises. The handle, not the index, goes
  into the params Credo copies into every per-file task; a lookup copies one module's entry.
  The calling process owns the table (OTP-14): the data lives exactly as long as this call,
  and the table is `:protected`, so only the owner writes and the per-file tasks read.
  """
  @spec with_table(t(), (handle() -> result)) :: result when result: var
  def with_table(index, fun) when is_map(index) and is_function(fun, 1) do
    table = :ets.new(__MODULE__, [:set, :protected, read_concurrency: true])

    try do
      true = :ets.insert(table, Map.to_list(index))
      fun.({:ets, table})
    after
      :ets.delete(table)
    end
  end

  @doc "The entry of `module` when it is indexed and has a `def` clause of `{name, arity}`."
  @spec public_function(t() | handle(), String.t(), {atom(), arity()}) :: {:ok, entry()} | :error
  def public_function({:ets, table}, module, key) do
    case :ets.lookup(table, module) do
      [{^module, entry}] -> public_entry(entry, key)
      [] -> :error
    end
  end

  def public_function(index, module, key) when is_map(index) do
    case Map.fetch(index, module) do
      {:ok, entry} -> public_entry(entry, key)
      :error -> :error
    end
  end

  defp public_entry(entry, key) do
    with clauses when is_list(clauses) <- Map.get(entry.funs, key),
         true <- Enum.any?(clauses, &(&1.kind == :def)) do
      {:ok, entry}
    else
      _ -> :error
    end
  end

  # `{full name, body without nested modules}` of every module in `ast`, nested ones included.
  defp modules(ast, parent) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:defmodule, _, [name, [do: body]]}, acc ->
          {nil, [{full_name(name, parent), body} | acc]}

        node, acc ->
          {node, acc}
      end)

    found
    |> Enum.reverse()
    |> Enum.flat_map(fn
      {nil, _body} ->
        []

      {name, body} ->
        {stripped, _nested} = strip_modules(body)
        [{name, stripped} | modules(body, name)]
    end)
  end

  defp strip_modules(body) do
    Macro.prewalk(body, [], fn
      {:defmodule, _, _} = node, acc -> {nil, [node | acc]}
      node, acc -> {node, acc}
    end)
  end

  defp full_name({:__aliases__, _, [{:__MODULE__, _, ctx} | tail]}, parent)
       when is_atom(ctx) and is_binary(parent),
       do: join(parent, tail)

  defp full_name({:__aliases__, _, parts}, parent) when is_list(parts) do
    if parts != [] and Enum.all?(parts, &is_atom/1) do
      if parent, do: join(parent, parts), else: Enum.join(parts, ".")
    end
  end

  defp full_name(_name, _parent), do: nil

  defp join(parent, parts) do
    if Enum.all?(parts, &is_atom/1), do: Enum.join([parent | parts], "."), else: nil
  end
end

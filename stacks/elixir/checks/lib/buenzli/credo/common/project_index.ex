defmodule Buenzli.Credo.Common.ProjectIndex do
  @moduledoc false
  # The modules of a Credo run, indexed by full name: their function clauses, the alias table of
  # their file and what else their names can mean.
  # `Calls.reached_calls/5` follows remote calls through it, `Reads.effect/4` asks it what a
  # function does.

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Specs

  @typedoc """
  `delegates`: the target `{module, fun, arity}` of each `defdelegate` and the default values a
  call of that arity leaves out (`Specs.delegate_definitions/1`);
  `uses`: the modules the module itself `use`s; `imports`: `Calls.imports/2`; `kernel_import`: it has an `import Kernel, ...`,
  so a Kernel name may be another function there; `changeset_import`: it has an
  `import Ecto.Changeset`.
  """
  @type entry :: %{
          funs: %{{atom(), arity()} => [map()]},
          aliases: map(),
          delegates: %{{atom(), arity()} => {Specs.mfa_key(), [Macro.t()]}},
          uses: [String.t() | nil],
          imports: [{String.t(), :all | [{atom(), arity()}]}],
          kernel_import: boolean(),
          changeset_import: boolean()
        }
  @type t :: %{optional(String.t()) => entry()}
  @typedoc "An index stored in an ETS table for the length of one run (`with_table/2`)."
  @type handle :: {:ets, :ets.tid()}

  @doc "An index without modules."
  @spec empty() :: t()
  def empty, do: %{}

  @doc """
  Indexes every `defmodule` of `files` (`readable/1`; a module defined twice keeps the first
  file's clauses).
  """
  @spec build([Credo.SourceFile.t()]) :: t()
  def build(files) do
    for file <- readable(files), {name, entry} <- entries(file), reduce: empty() do
      index -> Map.put_new(index, name, entry)
    end
  end

  @doc """
  Writes the index `build/1` makes of `files` to an ETS table, file by file: the whole index
  never lies in the heap of the calling process, whose garbage collections would copy it.
  """
  @spec fill(:ets.tid(), [Credo.SourceFile.t()]) :: :ok
  def fill(table, files) do
    for file <- readable(files), row <- entries(file), do: :ets.insert_new(table, row)
    :ok
  end

  @doc """
  The files an index is made of: unique by filename, in filename order, without those that do
  not parse.
  """
  @spec readable([Credo.SourceFile.t()]) :: [Credo.SourceFile.t()]
  def readable(files) do
    files
    |> Enum.uniq_by(& &1.filename)
    |> Enum.sort_by(& &1.filename)
    |> Enum.filter(&(&1.status == :valid))
  end

  defp entries(file) do
    ast = Credo.SourceFile.ast(file)
    aliases = Aliases.aliases(ast)
    delegates = Specs.delegate_definitions(ast, aliases)

    for {name, body} <- modules(ast, nil) do
      imports = Calls.imports(body, aliases)

      {name,
       %{
         funs: Calls.functions(body),
         aliases: aliases,
         delegates:
           for({{^name, fun, arity}, to} <- delegates, into: %{}, do: {{fun, arity}, to}),
         uses: for({used, _selector} <- own_uses(body, aliases), do: used),
         imports: imports,
         kernel_import: List.keymember?(imports, "Kernel", 0),
         changeset_import: List.keymember?(imports, "Ecto.Changeset", 0)
       }}
    end
  end

  # How far a facade's `defdelegate` is followed to a function with a `@spec`, in hops (one hop
  # is one `defdelegate`); a longer chain, like a cycle, gives the facade no entry.
  @max_delegate_hops 8

  @doc """
  The spec index of a run: for every `{module, fun, arity}` with a `@spec` in `files` (unique
  by filename, a file that does not parse skipped), whether one of its clauses can return an
  `Ecto.Changeset` (`Specs.may_return_changeset?/4` over the specs and types of all files, so
  a remote type defined in another file of the run is resolved).

  A `defdelegate` without its own `@spec` (`Specs.delegates/1`; a function defined twice keeps
  the first file's target) takes the entry of its target, following further `defdelegate`s up
  to #{@max_delegate_hops} hops; a cycle, a longer chain or a target without an entry gives
  it none. A facade's own `@spec` wins.
  """
  @spec build_specs([Credo.SourceFile.t()]) :: %{
          optional({String.t(), atom(), arity()}) => boolean()
        }
  def build_specs(files) do
    {specs, delegates} =
      files
      |> readable()
      |> Enum.reduce({%{}, %{}}, fn file, {specs, delegates} ->
        ast = Credo.SourceFile.ast(file)
        aliases = Aliases.aliases(ast)

        {Specs.merge(specs, Specs.collect(ast, aliases)),
         Map.merge(Specs.delegates(ast, aliases), delegates)}
      end)

    returns = Specs.changeset_returns(specs)

    for {facade, target} <- delegates,
        not Map.has_key?(returns, facade),
        {:ok, may} <- [delegated(target, delegates, returns, @max_delegate_hops)],
        into: returns,
        do: {facade, may}
  end

  # The entry of `key`, or of the function it delegates to, within `hops` more hops.
  defp delegated(key, delegates, returns, hops) do
    case Map.fetch(returns, key) do
      {:ok, may} ->
        {:ok, may}

      :error when hops > 1 ->
        case Map.fetch(delegates, key) do
          {:ok, next} -> delegated(next, delegates, returns, hops - 1)
          :error -> :error
        end

      :error ->
        :error
    end
  end

  @doc """
  The schema index of a run: `%{module => :schema}` for every module of `files` (unique by
  filename, a file that does not parse skipped) that has `use Ecto.Schema`, or, one hop,
  `use` of a project module whose `defmacro __using__` brings in `use Ecto.Schema`
  (`schema_provider/2`). A quote outside `__using__` counts for nothing, and the macro
  module itself is no schema. Module names are resolved through each file's aliases.
  """
  @spec build_schemas([Credo.SourceFile.t()]) :: %{optional(String.t()) => :schema}
  def build_schemas(files) do
    files = readable(files)

    first =
      files
      |> Enum.filter(&String.contains?(Credo.SourceFile.source(&1), "Ecto.Schema"))
      |> Enum.flat_map(&module_infos/1)

    direct = for {name, uses, _provider} <- first, {"Ecto.Schema", _} <- uses, do: name

    providers =
      for {name, _uses, provider} <- first, provider != nil, into: %{}, do: {name, provider}

    via_macro =
      if providers == %{} do
        []
      else
        tails = providers |> Map.keys() |> Enum.map(&(&1 |> String.split(".") |> List.last()))

        for file <- files,
            String.contains?(Credo.SourceFile.source(file), tails),
            {name, uses, _provider} <- module_infos(file),
            Enum.any?(uses, &provided?(&1, providers)),
            uniq: true,
            do: name
      end

    Map.new(direct ++ via_macro, &{&1, :schema})
  end

  @doc "True when `module` is in a schema index (`build_schemas/1`) or its table."
  @spec schema_module?(map() | handle(), String.t()) :: boolean()
  def schema_module?({:ets, table}, module) when is_binary(module), do: :ets.member(table, module)
  def schema_module?(index, module) when is_map(index), do: Map.has_key?(index, module)
  def schema_module?(_index, _module), do: false

  defp provided?({mod, selector}, providers) do
    case Map.get(providers, mod) do
      {true, _atoms} -> true
      {false, atoms} -> selector in atoms
      nil -> false
    end
  end

  # `{module, [{used module, first argument atom or nil}], schema provider or nil}` of every
  # module of the file. `use` inside a `quote` or a function is not the module's own.
  defp module_infos(file) do
    ast = Credo.SourceFile.ast(file)
    aliases = Aliases.aliases(ast)

    for {name, body} <- modules(ast, nil) do
      {name, own_uses(body, aliases), schema_provider(body, aliases)}
    end
  end

  defp own_uses(body, aliases) do
    {_ast, found} =
      Macro.prewalk(body, [], fn
        {kind, _, _}, acc when kind in [:quote, :def, :defp, :defmacro, :defmacrop] ->
          {nil, acc}

        {:use, _, [{:__aliases__, meta, parts} | rest]} = node, acc ->
          selector =
            case rest do
              [atom | _] when is_atom(atom) -> atom
              _ -> nil
            end

          {node, [{Aliases.full_name(parts, aliases, meta[:line]), selector} | acc]}

        node, acc ->
          {node, acc}
      end)

    found
  end

  # How a module's `defmacro __using__` brings in `use Ecto.Schema`: `{true, _}` for every
  # `use` of it (a clause whose body quotes it unconditionally, outside any branch (see
  # `unconditional/1`), without dispatching on its argument), or
  # `{false, atoms}` for `use Mod, :atom` with one of `atoms`: a clause whose head is the
  # atom, a `case` on the argument whose branch quotes it or calls a local function that
  # does, or `apply(__MODULE__, arg, _)` selecting such a function (the root-module
  # dispatcher). Any other shape counts for nothing; nil when no clause brings it in.
  defp schema_provider(body, aliases) do
    if quotes_schema?(body, aliases) do
      quoting = quoting_functions(body, aliases)

      {all, atoms} =
        body
        |> using_clauses()
        |> Enum.map(fn {arg, clause_body} -> using_clause(arg, clause_body, quoting, aliases) end)
        |> Enum.reduce({false, MapSet.new()}, &add_selection/2)

      if all or MapSet.size(atoms) > 0, do: {all, atoms}
    end
  end

  defp add_selection(:all, {_all, atoms}), do: {true, atoms}
  defp add_selection(selected, {all, atoms}), do: {all, MapSet.union(atoms, MapSet.new(selected))}

  defp using_clauses(body) do
    {_ast, found} =
      Macro.prewalk(body, [], fn
        {:defmacro, _, [head, [do: clause_body]]} = node, acc ->
          case strip_when(head) do
            {:__using__, _, [arg]} -> {node, [{strip_default(arg), clause_body} | acc]}
            _ -> {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp strip_when({:when, _, [head | _]}), do: head
  defp strip_when(head), do: head

  defp strip_default({:\\, _, [arg, _default]}), do: arg
  defp strip_default(arg), do: arg

  defp using_clause(arg, clause_body, quoting, aliases) when is_atom(arg),
    do: if(selects_schema?(clause_body, quoting, aliases), do: [arg], else: [])

  defp using_clause({var, _, ctx}, clause_body, quoting, aliases)
       when is_atom(var) and is_atom(ctx) do
    case dispatch(clause_body, var) do
      {:case, branches} ->
        for {atom, expr} <- branches, selects_schema?(expr, quoting, aliases), do: atom

      :apply ->
        MapSet.to_list(quoting)

      nil ->
        if quotes_schema?(unconditional(clause_body), aliases), do: :all, else: []
    end
  end

  defp using_clause(_arg, clause_body, _quoting, aliases),
    do: if(quotes_schema?(unconditional(clause_body), aliases), do: :all, else: [])

  # The clause body without its branches: a quote inside `if`, `unless`, `case`, `cond`,
  # `with`, `try`, an anonymous function, or the right side of `&&`, `||`, `and` or `or`
  # (`if opts[:schema]`, `opts[:schema] && quote(...)`) is chosen by the options or the
  # run, so it cannot make every `use` a schema.
  defp unconditional(clause_body) do
    Macro.prewalk(clause_body, fn
      {kind, _, _} when kind in [:if, :unless, :case, :cond, :with, :try, :fn] -> nil
      {op, meta, [left, _right]} when op in [:&&, :||, :and, :or] -> {op, meta, [left, nil]}
      node -> node
    end)
  end

  # How the clause dispatches on its argument `var`: the atom branches of a `case var`, or
  # `apply(__MODULE__, var, _)`.
  defp dispatch(clause_body, var) do
    {_ast, found} =
      Macro.prewalk(clause_body, nil, fn
        {:case, _, [{^var, _, ctx}, [do: clauses]]} = node, nil when is_atom(ctx) ->
          {node,
           {:case, for({:->, _, [[atom], expr]} <- clauses, is_atom(atom), do: {atom, expr})}}

        {:apply, _, [{:__MODULE__, _, _}, {^var, _, ctx}, _args]} = node, nil when is_atom(ctx) ->
          {node, :apply}

        node, acc ->
          {node, acc}
      end)

    found
  end

  # A branch that quotes `use Ecto.Schema` itself or calls a local function that does.
  defp selects_schema?(expr, quoting, aliases) do
    quotes_schema?(expr, aliases) or
      Enum.any?(local_calls(expr), &MapSet.member?(quoting, &1))
  end

  defp local_calls(expr) do
    {_ast, found} =
      Macro.prewalk(expr, [], fn
        {name, _, args} = node, acc when is_atom(name) and is_list(args) -> {node, [name | acc]}
        node, acc -> {node, acc}
      end)

    found
  end

  # Names of the module's `def`/`defp` whose body quotes `use Ecto.Schema`.
  defp quoting_functions(body, aliases) do
    for {{name, _arity}, clauses} <- Calls.functions(body),
        Enum.any?(clauses, &quotes_schema?(&1.body, aliases)),
        into: MapSet.new(),
        do: name
  end

  # True when a `quote` in `ast` holds `use Ecto.Schema`.
  defp quotes_schema?(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:quote, _, _} = node, false -> {node, "Ecto.Schema" in used(node, aliases)}
        node, acc -> {node, acc}
      end)

    found
  end

  defp used(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:use, _, [{:__aliases__, meta, parts} | _]} = node, acc ->
          {node, [Aliases.full_name(parts, aliases, meta[:line]) | acc]}

        node, acc ->
          {node, acc}
      end)

    found
  end

  @doc "`{:ok, may_return_changeset}` of `{module, fun, arity}` in a spec index, else `:error`."
  @spec spec_changeset(map() | handle(), {String.t(), atom(), arity()}) ::
          {:ok, boolean()} | :error
  def spec_changeset({:ets, table}, key) do
    case :ets.lookup(table, key) do
      [{^key, may}] -> {:ok, may}
      [] -> :error
    end
  end

  def spec_changeset(index, key) when is_map(index), do: Map.fetch(index, key)

  @doc """
  Stores `index` in a new ETS table, one row per module, and calls `fun` with a small handle
  to it; the table is deleted when `fun` returns or raises. The handle, not the index, goes
  into the params Credo copies into every per-file task; a lookup copies one module's entry.
  The calling process owns the table (OTP-14): the data lives exactly as long as this call,
  and the table is `:protected`, so only the owner writes and the per-file tasks read.
  """
  @spec with_table(t(), (handle() -> result)) :: result when result: var
  def with_table(index, fun) when is_map(index),
    do: with_new_table(&:ets.insert(&1, Map.to_list(index)), fun)

  @doc "`with_table/2` for the index `build/1` makes of `files`, written with `fill/2`."
  @spec with_files([Credo.SourceFile.t()], (handle() -> result)) :: result when result: var
  def with_files(files, fun), do: with_new_table(&fill(&1, files), fun)

  defp with_new_table(write, fun) when is_function(fun, 1) do
    table = :ets.new(__MODULE__, [:set, :protected, read_concurrency: true])

    try do
      write.(table)
      fun.({:ets, table})
    after
      :ets.delete(table)
    end
  end

  @doc "The entry of `module`, `:error` when it is not indexed."
  @spec module(t() | handle(), String.t()) :: {:ok, entry()} | :error
  def module({:ets, table}, module) do
    case :ets.lookup(table, module) do
      [{^module, entry}] -> {:ok, entry}
      [] -> :error
    end
  end

  def module(index, module) when is_map(index), do: Map.fetch(index, module)

  @doc """
  The entry of `module` when it is indexed and has a `def` that a call `{name, arity}` can
  reach (`Calls.reachable/3`).
  """
  @spec public_function(t() | handle(), String.t(), {atom(), arity()}) :: {:ok, entry()} | :error
  def public_function(index, module, key) do
    with {:ok, entry} <- module(index, module), do: public_entry(entry, key)
  end

  defp public_entry(entry, {name, arity}) do
    public? =
      entry.funs
      |> Calls.reachable(name, arity)
      |> Enum.any?(fn key -> Enum.any?(entry.funs[key], &(&1.kind == :def)) end)

    if public?, do: {:ok, entry}, else: :error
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

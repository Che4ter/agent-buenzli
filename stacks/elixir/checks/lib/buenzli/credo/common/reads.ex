defmodule Buenzli.Credo.Common.Reads do
  @moduledoc false
  # What a function of the project does when it is called: reads something outside its arguments,
  # writes, computes from them, or cannot be told; and whether it can only return `:ok`. Walks
  # the `ProjectIndex` of the run.

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ProjectIndex
  alias Buenzli.Credo.Common.Writes

  @typedoc """
  `:reads`: a repo, query, process, clock, random, file, network or application environment
  call is reached. `:pure`: every call reached is resolved and does none of that. `:unknown`: the
  module is not in the run, or a call on the way cannot be resolved.
  """
  @type effect :: :reads | :pure | :unknown

  @typedoc """
  `:writes`: a repo write or transaction, a message or call to a process, a broadcast, or an
  ETS, file or network write is reached (or another call of the `:reads` kind that is not known
  to only read). `:none`: every call reached is resolved and does none of that; it may read.
  `:unknown`: as in `t:effect/0`.
  """
  @type write_effect :: :writes | :none | :unknown

  # How many calls deep a function is followed; what lies deeper is `:unknown`.
  @max_depth 8

  # What `import Ecto.Changeset` brings in and the module's name can be called with; all of
  # them work on the changeset they get, but `unsafe_validate_unique`, which asks the repo.
  @changeset ~w(add_error apply_action apply_action! apply_changes assoc_constraint cast
                cast_assoc cast_embed change changed? check_constraint constraints delete_change
                empty_values exclusion_constraint fetch_change fetch_change! fetch_field
                fetch_field! field_missing? force_change foreign_key_constraint get_assoc
                get_change get_embed get_field merge no_assoc_constraint optimistic_lock
                prepare_changes put_assoc put_change put_embed redact_params reorder_assoc
                traverse_errors traverse_validations unique_constraint update_change
                validate_acceptance validate_change validate_confirmation validate_exclusion
                validate_format validate_inclusion validate_length validate_number
                validate_required validate_subset validations)a
  @changeset_reads :unsafe_validate_unique

  # The other functions `use Ecto.Repo` defines that ask the database (ecto 3.14.2, ecto_sql 3.14.0).
  @repo_queries ~w(delete delete! delete_all explain insert insert! insert_all insert_or_update
                   insert_or_update! query query! query_many query_many! transact transaction
                   update update! update_all)a

  # Patterns of `Calls.call_matches?/3`. Elixir's standard library is pure but for these; of
  # Erlang's, only what `@pure` and `@erlang_pure` name is.
  @reads ~w(Agent.* Application.* Code.* Config.* DynamicSupervisor.* File.* GenEvent.*
            GenServer.* IO.* Kernel.CLI.* Kernel.ParallelCompiler.* Node.* PartitionSupervisor.*
            Port.* Process.* Registry.* StringIO.* Supervisor.* System.* Task.*
            Calendar.get_time_zone_database Calendar.put_time_zone_database Date.utc_today
            DateTime.now DateTime.now! DateTime.utc_now NaiveDateTime.local_now
            NaiveDateTime.utc_now Time.utc_now Enum.random Enum.shuffle Enum.take_random
            Exception.format_stacktrace Inspect.Opts.default_inspect_fun URI.default_port
            Kernel.make_ref Path.absname Path.expand Path.relative_to_cwd
            Path.safe_relative Path.safe_relative_to Path.wildcard Record.extract
            Record.extract_all Stream.interval Stream.timer Kernel.dbg Kernel.node Kernel.self
            Kernel.send Kernel.spawn Kernel.spawn_link Kernel.spawn_monitor
            :dets.* :ets.* :file.* :gen_server.* :gen_tcp.* :gen_udp.* :httpc.* :mnesia.* :os.*
            :persistent_term.* :ssl.* :erlang.monotonic_time :erlang.system_time
            Ecto.Query.* Ecto.Repo.* Ecto.Adapters.SQL.*)
  # What of `@reads`, `Ecto.Changeset` and a repo only reads; the rest may write.
  @read_only ~w(Application.get_env Application.fetch_env Application.fetch_env!
                Application.get_all_env System.get_env System.fetch_env System.fetch_env!
                DateTime.utc_now NaiveDateTime.utc_now Date.utc_today Time.utc_now DateTime.now!
                Enum.random Enum.shuffle Enum.take_random Kernel.make_ref Kernel.self
                Kernel.node Process.get Path.* File.read File.read! File.exists? File.stat
                File.stat! File.dir? File.regular? File.ls File.ls! File.cwd File.cwd!
                :ets.lookup :ets.lookup_element :ets.member :persistent_term.get Ecto.Query.*
                Registry.lookup :erlang.monotonic_time :erlang.system_time
                Ecto.Changeset.unsafe_validate_unique)
  @repo_reads ~w(aggregate all all_by checked_out? config default_options exists? get get!
                 get_by get_by! get_dynamic_repo in_transaction? load one one! preload reload
                 reload! stream)a
  # What a repo answers without asking its database.
  @repo_state ~w(checked_out? config default_options get_dynamic_repo in_transaction?
                 put_dynamic_repo)a
  # A dependency, so not in `@reads`; a function named like a write may only broadcast.
  @broadcasts ~w(Phoenix.PubSub.*broadcast*)
  @pure ~w(IO.chardata_to_string IO.iodata_empty? IO.iodata_length IO.iodata_to_binary
           :crypto.hash :erlang.md5 :erlang.phash2 :erlang.term_to_binary)
  # They call, or name for a later call, a function the code does not show.
  @dynamic ~w(Kernel.apply Function.capture)

  @erlang_pure ~w(:array :base64 :binary :gb_sets :gb_trees :lists :maps :math :orddict :ordsets
                  :proplists :queue :sets :string :unicode :uri_string)
  @library :elixir
           |> :application.get_key(:modules)
           |> elem(1)
           |> Enum.map(&inspect/1)
           |> Enum.reject(&String.starts_with?(&1, ":"))
           |> Kernel.++(@erlang_pure)
           |> Map.from_keys(true)

  @kernel Map.from_keys(Kernel.__info__(:functions) ++ Kernel.__info__(:macros), true)

  @doc "True when `module` is one of Elixir's own or an Erlang one that only computes."
  @spec library?(String.t()) :: boolean()
  def library?(module), do: is_map_key(@library, module)

  @doc "True when a bare `fun/arity` is Kernel's, where nothing else defines it."
  @spec kernel?(atom(), arity()) :: boolean()
  def kernel?(fun, arity), do: is_map_key(@kernel, {fun, arity})

  @doc "What a call of `module.fun/arity` does (`t:effect/0`), over the modules of `index`."
  @spec effect(ProjectIndex.t() | ProjectIndex.handle(), String.t(), atom(), arity()) :: effect()
  def effect(index, module, fun, arity),
    do: walk([{module, fun, arity}], index, :reads, MapSet.new(), @max_depth, :pure)

  @doc "What a call of `module.fun/arity` writes (`t:write_effect/0`), over the modules of `index`."
  @spec write_effect(ProjectIndex.t() | ProjectIndex.handle(), String.t(), atom(), arity()) ::
          write_effect()
  def write_effect(index, module, fun, arity) do
    case walk([{module, fun, arity}], index, :writes, MapSet.new(), @max_depth, :pure) do
      :reads -> :writes
      :pure -> :none
      :unknown -> :unknown
    end
  end

  @doc """
  True when a call of `module.fun/arity` is seen to reach the database: a repo function, raw SQL,
  or `Ecto.Changeset.unsafe_validate_unique`. The state of a process, a cache, a file or the
  application environment is none, and neither is a query nobody runs. What cannot be followed
  counts for nothing, so false does not say that no database is reached.
  """
  @spec database?(ProjectIndex.t() | ProjectIndex.handle(), String.t(), atom(), arity()) ::
          boolean()
  def database?(index, module, fun, arity),
    do: walk([{module, fun, arity}], index, :database, MapSet.new(), @max_depth, :pure) == :reads

  @doc """
  True when `module.fun/arity` is in the run and every clause a call reaches ends in a literal
  `:ok` or in a call of the same function and arity (one at least in `:ok`), with no `rescue`,
  `catch` or `else` part: `:ok = ...` on it cannot fail to match.
  """
  @spec always_ok?(ProjectIndex.t() | ProjectIndex.handle(), String.t(), atom(), arity()) ::
          boolean()
  def always_ok?(index, module, fun, arity) do
    with {:ok, entry} <- ProjectIndex.module(index, module),
         [_ | _] = keys <- Calls.reachable(entry.funs, fun, arity) do
      Enum.all?(keys, fn key ->
        tails = Enum.map(entry.funs[key], &tail(&1.body, key))
        :ok in tails and Enum.all?(tails, &(&1 in [:ok, :same]))
      end)
    else
      _ -> false
    end
  end

  # What a clause of `key` ends in: `:ok`, `:same` (a call of the same function) or `:other`.
  defp tail([{:do, {:__block__, _, [_ | _] = exprs}}], key),
    do: tail([do: List.last(exprs)], key)

  defp tail([{:do, :ok}], _key), do: :ok

  defp tail([{:do, expr}], {fun, arity}) do
    case Calls.unpipe(expr) do
      {^fun, _, args} when is_list(args) and length(args) == arity -> :same
      _ -> :other
    end
  end

  defp tail(_body, _key), do: :other

  @doc """
  `effect/4` for a call whose arity is not known (a name in a template): the worst of every
  arity the module defines, each with its default arguments left out.
  """
  @spec effect(ProjectIndex.t() | ProjectIndex.handle(), String.t(), atom()) :: effect()
  def effect(index, module, fun) do
    arities =
      with {:ok, entry} <- ProjectIndex.module(index, module),
           [_ | _] = arities <- arities(entry, fun) do
        arities
      else
        _ -> [0]
      end

    arities
    |> Enum.map(&{module, fun, &1})
    |> walk(index, :reads, MapSet.new(), @max_depth, :pure)
  end

  defp arities(entry, fun) do
    defined = for {{^fun, n}, [%{defaults: defaults} | _]} <- entry.funs, do: n - defaults
    defined ++ for({^fun, n} <- Map.keys(entry.delegates), do: n)
  end

  @doc """
  Calls `fun` with the params for the per-file runs of a check that asks `effect/4`
  (`run_on_all_source_files/3`): `:project_index` is a handle to an index of every file of
  the run, not only of those the check's `files:` filter passes (the contexts lie outside the
  web scope). A one-file run (the Credo hook after an edit) knows only that file, so a call
  into any other module is `:unknown`.
  """
  @spec with_index(Credo.Execution.t(), [Credo.SourceFile.t()], keyword(), (keyword() -> result)) ::
          result
        when result: var
  def with_index(_exec, [], params, fun), do: fun.(params)

  def with_index(exec, source_files, params, fun) do
    exec
    |> Credo.Execution.get_source_files()
    |> Kernel.++(source_files)
    |> ProjectIndex.with_files(&fun.([{:project_index, &1} | Baseline.named_files(params, exec)]))
  end

  @doc """
  `run_on_all_source_files/3` of a check that asks `effect/4` below its `context_prefix:`:
  with the placeholder prefix only the config notice, else `fun` as in `with_index/4`.
  """
  def run_indexed(exec, source_files, params, check, fun) do
    Common.once_per_run(
      exec,
      source_files,
      params,
      check,
      Common.unconfigured(params, check, [:context_prefix]),
      &with_index(exec, source_files, &1, fun)
    )
  end

  @doc "`run_indexed/5`, with the schema modules of `Writes.with_schema_index/5` too."
  def run_indexed_with_schemas(exec, source_files, params, check, fun) do
    run_indexed(exec, source_files, params, check, fn indexed ->
      Writes.with_schema_index(exec, source_files, indexed, true, fun)
    end)
  end

  @doc "The index the per-file run gets from `with_index/4`, else an empty one."
  def index(params), do: Keyword.get_lazy(params, :project_index, &ProjectIndex.empty/0)

  # Breadth first, one level of calls at a time; a function is entered once, so recursion ends.
  # A read decides at once, an unknown call only when no read is found. With `mode` `:writes`,
  # `:reads` stands for a write, with `:database` for a call that reaches the database.
  defp walk([], _index, _mode, _seen, _depth, effect), do: effect
  defp walk(_calls, _index, _mode, _seen, 0, _effect), do: :unknown

  defp walk(calls, index, mode, seen, depth, effect) do
    {effects, next} = calls |> Enum.map(&step(&1, index, mode)) |> Enum.unzip()
    effect = worst([effect | effects])

    if effect == :reads do
      :reads
    else
      seen = MapSet.union(seen, MapSet.new(calls))

      next
      |> Enum.concat()
      |> Enum.uniq()
      |> Enum.reject(&MapSet.member?(seen, &1))
      |> walk(index, mode, seen, depth - 1, effect)
    end
  end

  defp worst(effects), do: Enum.find([:reads, :unknown], :pure, &(&1 in effects))

  # The effect of the call itself and the calls its body makes.
  defp step({module, fun, arity}, index, mode) do
    case ProjectIndex.module(index, module) do
      {:ok, entry} ->
        if repo_call?(mode, module, fun),
          do: {repo_effect(mode, fun), []},
          else: project_step(entry, module, fun, arity, index, mode)

      :error ->
        {library_effect(mode, module, fun), []}
    end
  end

  defp project_step(entry, module, fun, arity, index, mode) do
    case {Calls.reachable(entry.funs, fun, arity), entry.delegates} do
      {[_ | _] = keys, _delegates} ->
        bodies = for key <- keys, clause <- entry.funs[key], do: executed(clause, key, arity)
        code_step(bodies, entry, module, mode)

      {[], %{{^fun, ^arity} => {target, defaults}}} ->
        {effect, calls} = code_step(defaults, entry, module, mode)
        {effect, [target | calls]}

      _ ->
        # `use Ecto.Repo` brings in the repo functions; anything else it or a macro brings in is
        # not in the index.
        {if("Ecto.Repo" in entry.uses, do: repo_effect(mode, fun), else: :unknown),
         imported(entry, fun, arity, index, mode)}
    end
  end

  # The function an import of a module of the run brings in. Only `:database` follows it.
  defp imported(entry, fun, arity, index, :database) do
    for {module, names} <- entry.imports,
        names == :all or {fun, arity} in names,
        {:ok, target} <- [ProjectIndex.module(index, module)],
        public?(target, fun, arity) or repo_call?(:database, module, fun),
        do: {module, fun, arity}
  end

  defp imported(_entry, _fun, _arity, _index, _mode), do: []

  defp public?(entry, fun, arity) do
    is_map_key(entry.delegates, {fun, arity}) or
      Enum.any?(
        Calls.reachable(entry.funs, fun, arity),
        &match?([%{kind: :def} | _], entry.funs[&1])
      )
  end

  # The project's `Repo` may take its functions from another `use`, or define them itself around
  # `super` or a replica: a function of `Ecto.Repo` is one there too. Its other functions are read.
  defp repo_call?(:database, module, fun),
    do:
      (module == "Repo" or String.ends_with?(module, ".Repo")) and
        (fun in @repo_reads or fun in @repo_state or fun in @repo_queries)

  defp repo_call?(_mode, _module, _fun), do: false

  defp repo_effect(:writes, fun) when fun in @repo_reads, do: :pure
  defp repo_effect(:database, fun) when fun in @repo_state, do: :pure
  defp repo_effect(_mode, _fun), do: :reads

  # `step/2` of code in `module`.
  defp code_step(bodies, entry, module, mode) do
    {bodies |> Enum.map(&syntax_effect(&1, entry.aliases, mode)) |> worst(),
     Enum.flat_map(bodies, &calls(&1, entry, module))}
  end

  # What a call with `arity` arguments runs: the body, and the default of each argument left
  # out (Elixir fills the optional arguments from the left).
  defp executed(clause, {_name, n}, arity),
    do: [clause.body | Enum.take(clause.default_values, arity - n)]

  defp library_effect(:writes, module, fun) do
    cond do
      Calls.call_matches?(module, fun, @read_only) -> :pure
      Calls.call_matches?(module, fun, @broadcasts) -> :reads
      true -> library_effect(:reads, module, fun)
    end
  end

  defp library_effect(:database, "Ecto.Changeset", @changeset_reads), do: :reads
  defp library_effect(:database, "Ecto.Adapters.SQL", _fun), do: :reads

  # A repo that is not in the run (a one-file run) is known by its name.
  defp library_effect(:database, module, fun),
    do: if(String.ends_with?(module, "Repo"), do: repo_effect(:database, fun), else: :pure)

  defp library_effect(:reads, "Ecto.Changeset", @changeset_reads), do: :reads
  defp library_effect(:reads, "Ecto.Changeset", fun) when fun in @changeset, do: :pure

  defp library_effect(:reads, module, fun) do
    cond do
      Calls.call_matches?(module, fun, @pure) -> :pure
      Calls.call_matches?(module, fun, @reads) -> :reads
      Calls.call_matches?(module, fun, @dynamic) -> :unknown
      library?(module) -> :pure
      true -> :unknown
    end
  end

  # The calls written in `body`. A local name the module does not define is Kernel's when Kernel
  # has it, else one `step/2` does not find.
  defp calls(body, entry, module) do
    for call <- Calls.reached_calls(body, %{}, entry.aliases, 0, prune: &drop_bit_type/1) do
      case call do
        {:remote, mod, fun, arity, _line} -> {mod, fun, arity}
        {:local, fun, arity, _line} -> {local_module(entry, module, fun, arity), fun, arity}
      end
    end
  end

  defp local_module(entry, module, fun, arity) do
    own? =
      Calls.reachable(entry.funs, fun, arity) != [] or
        is_map_key(entry.delegates, {fun, arity})

    cond do
      own? -> module
      kernel?(fun, arity) and not entry.kernel_import -> "Kernel"
      entry.changeset_import and changeset_name?(fun) -> "Ecto.Changeset"
      true -> module
    end
  end

  defp changeset_name?(fun), do: fun == @changeset_reads or fun in @changeset

  # `binary-size(n)` in `<<x::binary-size(n)>>` is a type, not a call.
  defp drop_bit_type({:"::", _, [value, _type]}), do: value
  defp drop_bit_type(node), do: node

  # What the calls do not show: a `receive`, and code whose callee has no name. No database call
  # is hidden there that `database?/4` could name.
  defp syntax_effect(_body, _aliases, :database), do: :pure

  defp syntax_effect(body, aliases, _mode) do
    {_ast, effects} =
      Macro.prewalk(body, [], fn node, acc -> {node, [node_effect(node, aliases) | acc]} end)

    worst(effects)
  end

  defp node_effect({:receive, _, [_]}, _aliases), do: :reads

  # Template code is text here; the others stand for code of another place.
  defp node_effect({name, _, args}, _aliases)
       when name in [:sigil_H, :sigil_p, :super, :use, :quote, :unquote] and
              is_list(args),
       do: :unknown

  # `&mod.fun/1`: its inner node looks like a field read.
  defp node_effect({:&, _, [{:/, _, [{{:., _, [mod, _]}, _, []}, n]}]}, aliases)
       when is_integer(n),
       do: named_effect(mod, aliases)

  # `mod.fun(x)`; without parentheses it reads a field.
  defp node_effect({{:., _, [mod, _name]}, meta, _args}, aliases),
    do: if(meta[:no_parens], do: :pure, else: named_effect(mod, aliases))

  # `fun.(x)`, `unquote(name)(x)`
  defp node_effect({callee, _, args}, _aliases) when is_tuple(callee) and is_list(args),
    do: :unknown

  defp node_effect(_node, _aliases), do: :pure

  defp named_effect(mod, aliases),
    do: if(Calls.module_name(mod, aliases), do: :pure, else: :unknown)
end

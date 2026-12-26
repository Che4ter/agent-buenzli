defmodule Buenzli.Credo.ObanDiscardReturn do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [workers: ["Oban.Worker", "Oban.Pro.Worker"]],
    explanations: [
      check: """
      A worker returns `{:cancel, reason}` for what a retry cannot fix, never `:discard` or
      `{:discard, reason}` (OBAN-03): both are deprecated (`Oban.Worker`, "result", Oban
      2.24.3), and the first records no reason.

      Reads the modules that `use` one of `workers:`. `{:discard, reason}` is reported wherever
      such a module builds it, since a worker hands it to `perform/1` through transactions and
      helpers. The bare atom is reported only where it is the value of `perform/1` (`process/1`
      of Oban Pro), followed through branches and the module's own functions: elsewhere it is
      another word (a job state, a tag for a log line, `Enum.chunk_every(list, 2, 2,
      :discard)`). Patterns, comparisons and typespecs are not read.

      Not seen: a bare `:discard` inside an anonymous function (`Repo.transaction(fn -> ... end)`),
      in a variable or from another module.

      Marker: `# discard-ok: <reason>` on the line or in the comment block above it.
      """,
      params: [
        workers:
          "Modules (or their names) whose `use` makes a worker; add your own wrapper of `Oban.Worker`."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @comparisons [:==, :!=, :===, :!==, :in, :match?]

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    source = SourceFile.source(source_file)
    hits = if source =~ "discard", do: hits(source, params), else: []
    lines = if hits == [], do: [], else: SourceFile.lines(source_file)

    for {line, trigger} <- hits,
        not Common.marked?(lines, line, ["discard"], previous_line: false) do
      Common.issue(
        issue_meta,
        __MODULE__,
        "OBAN-03: Oban deprecates #{trigger} as a worker result; return `{:cancel, reason}`, or mark " <>
          "the site `# discard-ok: <reason>`",
        line,
        trigger
      )
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp hits(source, params) do
    workers = params |> Params.get(:workers, __MODULE__) |> List.wrap() |> Enum.map(&name/1)

    case parse(source) do
      {:ok, ast} ->
        aliases = Aliases.aliases(ast)

        for %{body: body} <- Calls.modules(ast, aliases),
            own = Calls.own_body(body, [:quote]),
            Calls.uses?(own, workers, aliases),
            hit <- module_hits(own, entries(own, workers, aliases)),
            uniq: true,
            do: hit

      _error ->
        []
    end
  end

  defp name(module) when is_atom(module), do: inspect(module)
  defp name(name), do: name

  # A plain worker's `process/1` is a function like any other.
  defp entries(own, workers, aliases) do
    if Calls.uses?(own, workers -- ["Oban.Worker"], aliases),
      do: [perform: 1, process: 1],
      else: [perform: 1]
  end

  # A literal atom has no line in the AST: only `:discard` is wrapped, as `{:__block__, meta,
  # [:discard]}`, so the rest keeps the shape the shared helpers read.
  defp parse(source) do
    Code.string_to_quoted(source,
      emit_warnings: false,
      literal_encoder: fn
        :discard, meta -> {:ok, {:__block__, meta, [:discard]}}
        literal, _meta -> {:ok, literal}
      end
    )
  end

  defp module_hits(own, entries) do
    funs =
      Map.new(Calls.functions(own), fn {key, clauses} ->
        {key, Enum.map(clauses, &%{&1 | body: &1.body |> Calls.unpipe() |> values_only()})}
      end)

    tuples = for {_key, clauses} <- funs, clause <- clauses, hit <- tuples(clause.body), do: hit
    acc = Enum.reduce(entries, {[], MapSet.new()}, &called(&1, &2, funs))
    tuples ++ elem(acc, 0)
  end

  # The AST without the parts that are read, not returned: patterns, comparisons, map keys.
  defp values_only(ast) do
    Macro.prewalk(ast, fn
      # The value goes on only when the pattern does not match, and this one takes `:discard`.
      {:<-, meta, [{:__block__, _, [:discard]}, value]} -> {:=, meta, [nil, value]}
      {form, meta, [_pattern, value]} when form in [:->, :=, :<-] -> {form, meta, [nil, value]}
      {form, _, [_, _]} when form in @comparisons -> nil
      {:%{}, meta, pairs} -> {:%{}, meta, map_values(pairs)}
      node -> node
    end)
  end

  defp map_values(pairs) do
    Enum.map(pairs, fn
      {_key, value} -> value
      other -> other
    end)
  end

  defp tuples(ast) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {{:__block__, meta, [:discard]}, _reason} = node, acc ->
          if meta[:format] == :keyword,
            do: {node, acc},
            else: {node, [{meta[:line], "{:discard, _}"} | acc]}

        node, acc ->
          {node, acc}
      end)

    found
  end

  ## The bare atom as a result. `acc` is `{hits, functions already followed}`.

  defp called({name, arity} = key, {hits, seen} = acc, funs) do
    if key in seen do
      acc
    else
      funs
      |> Calls.reachable(name, arity)
      |> Enum.flat_map(&funs[&1])
      |> Enum.reduce({hits, MapSet.put(seen, key)}, &blocks(&1.body, &2, funs))
    end
  end

  defp result({:__block__, meta, [:discard]}, {hits, seen}, _funs),
    do: {[{meta[:line], ":discard"} | hits], seen}

  defp result({:__block__, _, [_ | _] = exprs}, acc, funs),
    do: exprs |> List.last() |> result(acc, funs)

  defp result({form, _, [_ | _] = args}, acc, funs)
       when form in [:if, :unless, :case, :cond, :try, :receive],
       do: args |> List.last() |> blocks(acc, funs)

  defp result({:with, _, [_ | _] = args}, acc, funs) do
    {clauses, [opts]} = Enum.split(args, -1)
    passed_on = if is_list(opts) and List.keymember?(opts, :else, 0), do: [], else: clauses

    passed_on
    |> Enum.reduce(acc, fn
      {:<-, _, [_, value]}, acc -> result(value, acc, funs)
      _clause, acc -> acc
    end)
    |> then(&blocks(opts, &1, funs))
  end

  defp result({form, _, [left, right]}, acc, funs) when form in [:||, :&&, :and, :or],
    do: result(right, result(left, acc, funs), funs)

  defp result({{:., _, [{:__MODULE__, _, _}, name]}, _, args}, acc, funs),
    do: called({name, length(args)}, acc, funs)

  defp result({name, _, args}, acc, funs) when is_atom(name) and is_list(args),
    do: called({name, length(args)}, acc, funs)

  defp result(_node, acc, _funs), do: acc

  # The blocks of a function or a `do … end`; the value of `after` is dropped except in `receive`,
  # where it is a clause.
  defp blocks(opts, acc, funs) when is_list(opts) do
    Enum.reduce(opts, acc, fn
      {:after, [{:->, _, _} | _] = clauses}, acc -> clauses(clauses, acc, funs)
      {:after, _body}, acc -> acc
      {_key, [{:->, _, _} | _] = clauses}, acc -> clauses(clauses, acc, funs)
      {_key, body}, acc -> result(body, acc, funs)
      _other, acc -> acc
    end)
  end

  defp blocks(_opts, acc, _funs), do: acc

  defp clauses(clauses, acc, funs),
    do: Enum.reduce(clauses, acc, fn {:->, _, [_, body]}, acc -> result(body, acc, funs) end)
end

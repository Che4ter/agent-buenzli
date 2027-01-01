defmodule Buenzli.Credo.SwallowedChangesetError do
  alias Buenzli.Credo.Common.Writes

  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      context_prefix: "MyApp.",
      write_prefixes: Writes.default_write_prefixes(),
      submit_events: ["save", "submit"],
      submit_patterns: ["^save_", "^submit_", "_save$"],
      depth: 4,
      dynamic_receivers: [:store],
      stale_calls: [],
      stale_wrapper: nil,
      trust_specs: true
    ],
    explanations: [
      check: """
      In a module with a form (`to_form/1,2`, a `phx-submit=` or a raw `<form`), a context write's changeset error goes
      back to the form: `{:error, %Ecto.Changeset{} = cs} -> assign(socket, :form,
      to_form(cs, action: :validate))`. A bare `{:error, _}` or `{:error, reason}`
      clause replaces field errors with a generic flash.

      The handing back counts for a local or imported `to_form` and for `Phoenix.Component.to_form`.
      Guards are read: a guarded `{:error, %Ecto.Changeset{}}` clause (or one guarded by
      `is_struct(cs, Ecto.Changeset)`) handles the changeset, and a guarded `{:error, reason}`
      clause counts unless its guard lets no changeset through: a type test a struct fails
      (`is_atom(reason)`, `is_exception(reason)`, `not is_map(reason)`), `is_struct(reason, Mod)`
      of a module not named `...Changeset`, `is_map_key` with a key a changeset lacks, `==` a
      literal, or `in` a list of literals, a `~w`, a range or a module attribute. A guard the
      check does not know (a `defguard` of the project, `reason in [a, b]`) counts.

      Flags, inside a form-submit `handle_event/3` (an event named in a
      `phx-submit="..."` of the module, or in `submit_events:`), a `case` on a domain
      write call (and a `with` whose steps include one) that has an
      `{:error, _}`/`{:error, var}` clause but no `{:error, %Ecto.Changeset{}}` clause,
      in the handler or in a local function it calls (up to `depth:` levels), in a module
      with a form. An event name matching `submit_patterns:` is a submit. A toggle or delete
      button is not a form submit.

      A clause that passes its changeset on is handled: to `to_form`; to an assign named
      `form` or `changeset` (or ending in `_form`, `_changeset`); to `Repo.rollback/1`; or to
      a local function that does one of these with it. The changeset may be changed on the way
      by `Map.put`, `Map.replace`, `%{cs | ...}` or `Ecto.Changeset.add_error`/`put_change`.
      A transaction (`Repo.transaction`, `Repo.transact`, or a local function ending in one)
      that rolls back the changeset of a write's `{:error, var}` clause (of a `case` or `with`;
      a bang write raises and has none) returns it to its caller, so the `case` or `with` with
      an `{:error, _}` clause on that transaction is judged like one on the write. Without such
      a reader (the result is ignored, piped on, or bound in a local function) the clause that
      rolls back is still judged itself, and `Repo.rollback/1` does not hand the changeset on.
      A transaction in another module is not followed; review covers it.
      A write through a pluggable store (`a.store.save(...)`, `dynamic_receivers:`)
      counts as a domain write.
      Not a write: a name ending in `_changeset` (a changeset builder), and a call into a
      schema module of the `mix credo` run: a module with `use Ecto.Schema`, or with `use`
      of a project module whose `defmacro __using__` brings it in (quotes it outside any
      branch, or, for `use Mod, :which`, selects a function `which` that quotes it). A
      quote outside `__using__` does not count. Hook limit: a one-file run (the Credo hook after an edit)
      sees no schema module of another file, so it can count a call into one that a full
      run skips.
      Known limit: a module whose form lives in another module, or whose write helper is not
      reached from a submit-named event, is not seen (a form component that submits to its
      parent, a write helper called from a differently named event); review covers those.
      By default (`trust_specs: true`) a write whose callee has a `@spec` (same
      function and arity) whose `{:error, _}` branches cannot carry a changeset is skipped.
      The specs of every file of the `mix credo` run are read, so a context function in
      another file counts. The return type is split into its union members (named `@type`s
      and `when` constraints expanded); `{:ok, _}` and other tuples tagged with another atom
      are ignored. An `{:error, x}` member counts when `x` names an `Ecto.Changeset` (any
      alias ending in `Changeset`), `term()`, `any()`, `map()`, `struct()`, a free type
      variable, an unknown local type, or a remote type that no file of the run defines and
      that is not a known safe one (`String.t()`, `DateTime.t()`, ...); any other member that
      could be an error tuple (`term()`, `tuple()`, a variable, an unresolved type) counts
      too. A callee without a spec is checked. A callee that is a `defdelegate` without its
      own `@spec` takes the spec of its target (through further `defdelegate`s, up to 8 hops),
      when the target's file is in the run. Hook limit: a one-file run (the Credo hook after an edit) sees only
      that file's specs, so it can report a site that a full `mix credo` run skips.
      See "Credo on changed files only" in the package README.
      Marker: `# changeset-ok: <reason>` (the write cannot return a changeset),
      directly above the `case`/`with` line that calls the function (the reported line),
      not above the `{:error, _}` clause.

      Advisory: not in the example config (below 80% in a consuming project, where the callee
      cannot return a changeset).

      Opt-in (`stale_calls:`, empty by default): a write that fails with a stale changeset
      when its row was deleted meanwhile (`{Module, :fun}`, e.g. an update by id) must not
      show that as a field error. A `case` on such a call (not wrapped in another call,
      e.g. `stale_wrapper:`, which turns the stale changeset into `{:error, :not_found}`)
      with an `{:error, %Ecto.Changeset{}}` clause is reported.
      Marker: `# stale-ok: <reason>` (the row cannot be deleted meanwhile).
      """,
      params: [
        context_prefix: "Module prefix of the domain layer.",
        write_prefixes: "Function name prefixes that write.",
        submit_events: "Event names that are form submits even without a phx-submit in the file.",
        submit_patterns: "Regex sources; an event name matching one is a form submit.",
        depth: "How many local call levels below the submit handle_event to follow.",
        dynamic_receivers: "Field or variable names of pluggable write modules (`a.store.save`).",
        stale_calls:
          "Writes (`{Module, :fun}`) whose stale changeset must be wrapped (default []).",
        stale_wrapper:
          "Name of the wrapper the message suggests (e.g. `\"MyAppWeb.Stale.to_not_found/1\"`).",
        trust_specs:
          "Skip a write whose callee's `@spec` (any file of the run) has no `{:error, x}` branch that can carry a changeset " <>
            "(`x` a changeset, `term()`, `any()`, `map()`, `struct()`, free type variable, unknown local or unresolved " <>
            "remote type) and no member that could be one (`term()`, `tuple()`, an unresolved type) (default true)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Bindings
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ProjectIndex
  alias Buenzli.Credo.Common.Specs
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do:
      Common.when_configured(
        source_file,
        params,
        __MODULE__,
        [:context_prefix],
        &configured_run/2
      )

  # The first config notice of a run, `nil` without one.
  defp config_problem(params),
    do:
      Common.unconfigured(params, __MODULE__, [:context_prefix]) ||
        Common.regex_list_problem(params, __MODULE__, [:submit_patterns])

  @typedoc "Runs the check on the files with the given params."
  @type per_file_run(result) :: (keyword() -> result)

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem = config_problem(params)

    Common.once_per_run(exec, source_files, params, __MODULE__, problem, fn run_params ->
      Writes.with_schema_index(exec, source_files, run_params, true, fn schema_params ->
        with_spec_index(exec, source_files, schema_params, &super(exec, source_files, &1))
      end)
    end)
  end

  @doc false
  # Calls `fun` with the params for the per-file runs. With `trust_specs: true` the spec index
  # spans every file of the run, not only the ones this check's `files:` filter passes (the
  # contexts are outside the web scope), and the params carry only a handle to it
  # (`ProjectIndex.with_table/2`). Off, or with `context_prefix:` unconfigured, no index is built.
  @spec with_spec_index(
          Credo.Execution.t(),
          [Credo.SourceFile.t()],
          keyword(),
          per_file_run(result)
        ) :: result
        when result: var
  def with_spec_index(exec, source_files, params, fun) do
    # Unconfigured (`context_prefix:` still the placeholder), every file reports only that,
    # so no index is needed.
    if Params.get(params, :trust_specs, __MODULE__) == true and source_files != [] and
         Common.unconfigured(params, __MODULE__, [:context_prefix]) == nil do
      exec
      |> Credo.Execution.get_source_files()
      |> Kernel.++(source_files)
      |> ProjectIndex.build_specs()
      |> ProjectIndex.with_table(&fun.([{:spec_index, &1} | params]))
    else
      fun.(params)
    end
  end

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    case Common.regex_list(params, __MODULE__, :submit_patterns) do
      {:ok, patterns} ->
        submit_issues(source_file, params, issue_meta, patterns)

      :error ->
        message = Common.bad_regex_message(__MODULE__, :submit_patterns, :list)
        [Common.issue(issue_meta, __MODULE__, message, 1)]
    end
  end

  defp submit_issues(source_file, params, issue_meta, patterns) do
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)
    {ast, bindings} = Bindings.resolve(ast)

    ctx = %{
      bindings: bindings,
      aliases: aliases,
      prefix: Params.get(params, :context_prefix, __MODULE__),
      writes: Params.get(params, :write_prefixes, __MODULE__),
      dynamic: Params.get(params, :dynamic_receivers, __MODULE__),
      stale: params |> Params.get(:stale_calls, __MODULE__) |> Enum.map(&call_name/1),
      stale_wrapper: Params.get(params, :stale_wrapper, __MODULE__),
      trust_specs: Params.get(params, :trust_specs, __MODULE__) == true,
      specs: if(Params.get(params, :trust_specs, __MODULE__) == true, do: Specs.collect(ast)),
      spec_index: Keyword.get_lazy(params, :spec_index, &ProjectIndex.empty/0),
      schemas: Writes.schema_index(params)
    }

    source = Credo.SourceFile.source(source_file)
    funs = Calls.functions(ast)
    depth = Params.get(params, :depth, __MODULE__)
    ctx = Map.merge(ctx, %{funs: funs, depth: depth})

    submits =
      Params.get(params, :submit_events, __MODULE__) ++
        for [_, name] <- Regex.scan(~r/phx-submit\s*=\s*["']([^"']+)["']/, source), do: name

    # Only form submissions: the submit handle_event/3 clauses and the local helpers they call.
    issues =
      if form_module?(ast, source, aliases) do
        for clause <- Map.get(funs, {:handle_event, 3}, []),
            submit?(clause, submits, patterns),
            reached = bodies(clause.body, funs, aliases, depth),
            followed = followed_rollbacks(reached, ctx),
            body <- reached,
            bctx = Map.merge(ctx, %{followed: followed}),
            {_ast, found} = Macro.prewalk(body, [], &walk(&1, &2, bctx, lines, issue_meta)),
            issue <- found,
            uniq: true,
            do: issue
      else
        []
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp submit?(%{args: [name | _]}, submits, patterns) when is_binary(name),
    do: name in submits or Enum.any?(patterns, &Regex.match?(&1, name))

  defp submit?(_clause, _submits, _patterns), do: false

  # The handler body plus the bodies of the local functions it calls, `depth` levels down.
  defp bodies(body, funs, aliases, depth),
    do: bodies([body], funs, aliases, depth, MapSet.new(), [body])

  defp bodies(_level, _funs, _aliases, 0, _seen, acc), do: acc

  defp bodies(level, funs, aliases, depth, seen, acc) do
    keys =
      for body <- level,
          {:local, name, arity, _line} <- Calls.reached_calls(body, funs, aliases, 0),
          key <- Calls.reachable(funs, name, arity),
          not MapSet.member?(seen, key),
          uniq: true,
          do: key

    next = for key <- keys, clause <- Map.fetch!(funs, key), do: clause.body

    if next == [],
      do: acc,
      else:
        bodies(next, funs, aliases, depth - 1, MapSet.union(seen, MapSet.new(keys)), acc ++ next)
  end

  defp walk({:case, meta, [subject, [do: clauses]]} = node, acc, ctx, lines, issue_meta) do
    direct = write_call(subject, ctx) || bound_write(subject, ctx)
    # Not on a transaction: a wrapper for a stale changeset sits around the write inside it.
    acc = check_stale(direct, clauses, meta, acc, {ctx, lines, issue_meta})
    write = direct || rolled_back(subject, ctx)
    {node, check(write, clauses, meta, acc, {ctx, lines, issue_meta})}
  end

  defp walk({:with, meta, args} = node, acc, ctx, lines, issue_meta) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)

    write =
      Enum.find_value(steps, fn
        {:<-, _, [_pattern, call]} -> write_call(call, ctx) || rolled_back(call, ctx)
        _ -> nil
      end)

    {node, check(write, else_clauses(opts), meta, acc, {ctx, lines, issue_meta})}
  end

  defp walk(node, acc, _ctx, _lines, _issue_meta), do: {node, acc}

  # `result = case ... do ... -> Context.create_x(...) end` followed by `case result do`:
  # the variable stands for the write calls inside the expression it was bound to, or for what a
  # variable it was bound to stands for (`result = tap(result, &log/1)`).
  defp bound_write(subject, ctx), do: followed_write([Bindings.id(subject)], MapSet.new(), ctx)

  # Each binding once: names bound again and again lead to the same ones on many ways.
  defp followed_write([], _seen, _ctx), do: nil

  defp followed_write([id | rest], seen, ctx) do
    expr = if id not in seen, do: bound_to(id, ctx)
    seen = MapSet.put(seen, id)

    cond do
      expr == nil -> followed_write(rest, seen, ctx)
      write = written_in(expr, ctx) -> write
      true -> followed_write(Enum.map(results(expr, ctx), &Bindings.id/1) ++ rest, seen, ctx)
    end
  end

  defp written_in(expr, ctx),
    do: expr |> nodes() |> Enum.find_value(&(write_call(&1, ctx) || rolled_back(&1, ctx)))

  # The expressions whose value `expr` may have as it is.
  defp results({:tap, _, [value | _]}, ctx), do: results(value, ctx)

  defp results({:__block__, _, [_ | _] = exprs}, ctx),
    do: exprs |> List.last() |> results(ctx)

  # What the clause for the good result of a variable passes on of it is no error.
  defp results({:case, _, [subject, [{:do, [{:->, _, _} | _] = clauses}]]}, ctx) do
    Enum.flat_map(clauses, fn {:->, _, [patterns, body]} ->
      if good?(patterns),
        do: Enum.reject(results(body, ctx), &same?(&1, subject, ctx)),
        else: results(body, ctx)
    end)
  end

  defp results({form, _, [_ | _] = args}, ctx)
       when form in [:if, :unless, :case, :cond, :with] do
    case List.last(args) do
      [{:do, _} | _] = opts -> Enum.flat_map(opts, &option_results(&1, ctx))
      _no_block -> []
    end
  end

  defp results(expr, _ctx), do: [expr]

  defp option_results({_key, [{:->, _, _} | _] = clauses}, ctx),
    do: Enum.flat_map(clauses, fn {:->, _, [_patterns, body]} -> results(body, ctx) end)

  defp option_results({_key, body}, ctx), do: results(body, ctx)
  defp option_results(_other, _ctx), do: []

  defp good?([{:when, _, [pattern, _guard]}]), do: good?([pattern])
  defp good?(patterns), do: match?([{:ok, _}], patterns)

  # Two names of one value count as the same.
  defp same?(one, other, ctx) do
    first = one |> Bindings.id() |> first_name(ctx)
    first != nil and first == other |> Bindings.id() |> first_name(ctx)
  end

  # The binding whose value the binding `id` took over as it is (`kept = result`).
  defp first_name(id, ctx) do
    case Bindings.id(bound_to(id, ctx)) do
      nil -> id
      earlier -> first_name(earlier, ctx)
    end
  end

  # The expression the variable of a binding was bound to, nil for anything else.
  defp bound_to(id, ctx) do
    case ctx.bindings[id] do
      %{whole?: true, value: value} -> value
      _other -> nil
    end
  end

  # The write whose changeset a transaction rolls back: its changeset reaches the caller.
  defp rolled_back(expr, ctx) do
    if transaction?(expr, ctx, ctx.depth) do
      expr |> transaction_nodes(ctx) |> Enum.find_value(&rolled_back_write(&1, ctx))
    end
  end

  # The nodes of the transaction and of the local functions it reaches.
  defp transaction_nodes(expr, ctx),
    do: expr |> bodies(ctx.funs, ctx.aliases, ctx.depth) |> Enum.flat_map(&nodes/1)

  # A `case` or `with` whose `{:error, var}` clause rolls back the changeset of its write.
  defp rolled_back_write({:case, _, [subject, [do: clauses]]}, ctx),
    do: rolls_write_back(step_write(subject, ctx), clauses, ctx)

  defp rolled_back_write({:with, _, args}, ctx) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)

    write =
      Enum.find_value(steps, fn
        {:<-, _, [_pattern, call]} -> step_write(call, ctx)
        _ -> nil
      end)

    rolls_write_back(write, else_clauses(opts), ctx)
  end

  defp rolled_back_write(_node, _ctx), do: nil

  defp rolls_write_back(nil, _clauses, _ctx), do: nil

  defp rolls_write_back(write, clauses, ctx) do
    rolls? =
      Enum.any?(error_clauses(clauses), fn
        {{:error, pattern}, _guard, body} ->
          Enum.any?(bound_names(pattern), &rolls_back?(body, &1, ctx, ctx.depth))

        _ ->
          false
      end)

    if rolls?, do: write
  end

  defp rolls_back?(body, name, ctx, depth) do
    Enum.any?(nodes(body), fn node ->
      changeset_of?(rollback_arg(node, ctx.aliases), name, ctx.aliases) or
        helper?(node, name, ctx, depth, &rolls_back?/4)
    end)
  end

  # The write of a step that can return a changeset (a bang write raises instead), directly,
  # through local functions or through a variable bound to one.
  defp step_write(expr, ctx) do
    (bound_to(Bindings.id(expr), ctx) || expr)
    |> transaction_nodes(ctx)
    |> Enum.find_value(fn node ->
      write = write_call(node, ctx)
      if write && not String.ends_with?(write, "!"), do: write
    end)
  end

  # The rollback calls of the transactions whose result a `case` or `with` of these bodies
  # reads in an `{:error, _}` clause: only there is the caller judged instead.
  defp followed_rollbacks(bodies, ctx) do
    for body <- bodies,
        subject <- body |> nodes() |> Enum.flat_map(&read_results/1),
        expr <- result_exprs(subject, ctx),
        transaction?(expr, ctx, ctx.depth),
        node <- transaction_nodes(expr, ctx),
        rollback_arg(node, ctx.aliases) != nil,
        into: MapSet.new(),
        do: position(node)
  end

  defp read_results({:case, _, [subject, [do: clauses]]}),
    do: if(reads_error?(clauses), do: [subject], else: [])

  defp read_results({:with, _, args}) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)

    if reads_error?(else_clauses(opts)),
      do: for({:<-, _, [_pattern, call]} <- steps, do: call),
      else: []
  end

  defp read_results(_node), do: []

  defp reads_error?(clauses) when is_list(clauses),
    do: Enum.any?(error_clauses(clauses), &match?({{:error, _}, _, _}, &1))

  defp reads_error?(_clauses), do: false

  # The subject itself, or what its variable was bound to.
  defp result_exprs(subject, ctx) do
    case bound_to(Bindings.id(subject), ctx) do
      nil -> [subject]
      expr -> nodes(expr)
    end
  end

  defp position({_, meta, _}), do: meta

  defp else_clauses(opts) do
    case List.last(opts) do
      kw when is_list(kw) -> Keyword.get(kw, :else, [])
      _ -> []
    end
  end

  # A transaction call, or a local call to a function that ends in one.
  defp transaction?(expr, ctx, depth) do
    case Calls.call_of(expr, ctx.aliases) do
      {:remote, mod, fun, _arity, _line} ->
        fun in [:transaction, :transact] and repo?(mod)

      {:local, name, arity, _line} when depth > 0 ->
        Enum.any?(clauses(ctx.funs, name, arity), fn %{body: body} ->
          transaction?(last_expr(body), ctx, depth - 1)
        end)

      _ ->
        false
    end
  end

  defp last_expr([{:do, {:__block__, _, [_ | _] = exprs}} | _]), do: List.last(exprs)
  defp last_expr([{:do, expr} | _]), do: expr
  defp last_expr(_body), do: nil

  defp clauses(funs, name, arity),
    do: funs |> Calls.reachable(name, arity) |> Enum.flat_map(&Map.fetch!(funs, &1))

  defp rollback_arg(node, aliases) do
    case Calls.named_call(node, aliases) do
      {:remote, mod, :rollback, 1, _line} -> if repo?(mod), do: hd(elem(node, 2))
      _ -> nil
    end
  end

  defp repo?(mod), do: mod |> String.split(".") |> List.last() |> String.ends_with?("Repo")

  defp nodes(ast), do: ast |> Macro.prewalker() |> Enum.to_list()

  # A write that can return a changeset: a domain or store write, unless a same-file `@spec`
  # of the callee says it cannot.
  defp write_call(call, ctx) do
    case any_write(call, ctx) do
      nil -> nil
      name -> if spec_without_changeset?(call, ctx), do: nil, else: name
    end
  end

  # A domain write, or a write through a pluggable store (`a.store.save(...)`).
  defp any_write({{:., _, [receiver, fun]}, _, args} = call, ctx)
       when is_atom(fun) and is_list(args) do
    case receiver_name(receiver) do
      name when is_atom(name) and name != nil ->
        if name in ctx.dynamic and Writes.domain_write?(ctx.prefix <> "Store", fun, ctx),
          do: "#{name}.#{fun}",
          else: Writes.write_call(call, ctx)

      _ ->
        Writes.write_call(call, ctx)
    end
  end

  defp any_write(call, ctx), do: Writes.write_call(call, ctx)

  defp receiver_name({{:., _, [_base, field]}, _, []}) when is_atom(field), do: field
  defp receiver_name({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: name
  defp receiver_name(_), do: nil

  defp call_name({mod, fun}) when is_binary(mod), do: "#{mod}.#{fun}"
  defp call_name({mod, fun}), do: "#{inspect(mod)}.#{fun}"

  # A stale-prone write whose changeset clause would show a deleted row as a field error.
  defp check_stale(write, clauses, meta, acc, {ctx, lines, issue_meta}) when is_list(clauses) do
    if write in ctx.stale and
         Enum.any?(error_clauses(clauses), &changeset_clause?(&1, ctx.aliases)) and
         not Common.marked_between?(lines, meta[:line], meta[:line], ["stale"]) do
      wrapper =
        if ctx.stale_wrapper, do: "`#{ctx.stale_wrapper}`", else: "a stale-to-not-found wrapper"

      [
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{write} has an `{:error, %Ecto.Changeset{}}` clause without #{wrapper} around the call: " <>
            "a row deleted meanwhile shows as a field error (or `# stale-ok: <reason>`).",
          meta[:line],
          write
        )
        | acc
      ]
    else
      acc
    end
  end

  defp check_stale(_write, _clauses, _meta, acc, _ctx), do: acc

  defp check(nil, _clauses, _meta, acc, _ctx), do: acc

  defp check(write, clauses, meta, acc, {ctx, lines, issue_meta}) when is_list(clauses) do
    aliases = ctx.aliases
    parts = error_clauses(clauses)

    generic =
      Enum.find_value(parts, fn {p, guard, body} ->
        if generic_error?(p) and not excludes_changeset?(guard, p, aliases) and
             not passed_on?(p, body, ctx),
           do: p
      end)

    if generic && not Enum.any?(parts, &changeset_clause?(&1, aliases)) &&
         not Common.marked_between?(lines, meta[:line], meta[:line], ["changeset"]) do
      [
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{write}: `#{Macro.to_string(generic)}` swallows the changeset; add `{:error, %Ecto.Changeset{} = cs}` " <>
            "and assign `to_form(cs, action: :validate)` (or `# changeset-ok: <reason>`).",
          meta[:line],
          write
        )
        | acc
      ]
    else
      acc
    end
  end

  defp check(_write, _clauses, _meta, acc, _ctx), do: acc

  # `{pattern, guard, body}` of the one-pattern clauses; the guard is nil without `when`.
  defp error_clauses(clauses) do
    Enum.flat_map(clauses, fn
      {:->, _, [[{:when, _, [p, guard]}], body]} -> [{p, guard, body}]
      {:->, _, [[p], body]} -> [{p, nil, body}]
      _ -> []
    end)
  end

  # `{:error, cs} -> ... to_form(cs ...)`: the clause hands the changeset on.
  defp passed_on?({:error, {name, _, _}}, body, ctx), do: hands_on?(body, name, ctx, ctx.depth)

  defp hands_on?(body, name, ctx, depth) do
    assigned =
      for {key, value, _line} <- Writes.assign_writes(body), form_key?(key), do: value

    Enum.any?(assigned, &changeset_of?(&1, name, ctx.aliases)) or
      Enum.any?(nodes(body), fn node ->
        first_of?(to_form_args(node, ctx.aliases), name, ctx.aliases) or
          rolled_to_caller?(node, name, ctx) or
          helper?(node, name, ctx, depth, &hands_on?/4)
      end)
  end

  defp rolled_to_caller?(node, name, ctx),
    do:
      changeset_of?(rollback_arg(node, ctx.aliases), name, ctx.aliases) and
        MapSet.member?(ctx.followed, position(node))

  defp first_of?([first | _], name, aliases), do: changeset_of?(first, name, aliases)
  defp first_of?(_args, _name, _aliases), do: false

  defp form_key?(key), do: Atom.to_string(key) =~ ~r/(\A|_)(form|changeset)\z/

  # The variable itself, or a changeset made of it.
  defp changeset_of?(node, name, aliases), do: root_var(node, aliases) == name

  # The variable a changeset expression starts from, else nil.
  defp root_var({name, _, context}, _aliases) when is_atom(name) and is_atom(context), do: name

  defp root_var({:%{}, _, [{:|, _, [base, _]}]}, aliases), do: root_var(base, aliases)

  defp root_var({_, _, [first | _]} = node, aliases) do
    case Calls.named_call(node, aliases) do
      {:remote, "Map", fun, _, _} when fun in [:put, :replace, :replace!] ->
        root_var(first, aliases)

      {:remote, "Ecto.Changeset", fun, _, _} when fun in [:add_error, :put_change] ->
        root_var(first, aliases)

      _ ->
        nil
    end
  end

  defp root_var(_node, _aliases), do: nil

  # A local function that gets the changeset and does `does?` with it.
  defp helper?(node, name, ctx, depth, does?) when depth > 0 do
    case Calls.call_of(node, ctx.aliases) do
      {:local, fun, arity, _line} ->
        positions =
          for {arg, i} <- Enum.with_index(elem(node, 2) || []),
              changeset_of?(arg, name, ctx.aliases),
              do: i

        ctx.funs
        |> clauses(fun, arity)
        |> Enum.any?(&clause_does?(&1, positions, ctx, depth - 1, does?))

      _ ->
        false
    end
  end

  defp helper?(_node, _name, _ctx, _depth, _does?), do: false

  defp clause_does?(clause, positions, ctx, depth, does?) do
    names = Enum.flat_map(positions, &bound_names(Enum.at(clause.args, &1)))
    Enum.any?(names, &does?.(clause.body, &1, ctx, depth))
  end

  # The variables that are the whole argument: `cs`, `%Ecto.Changeset{} = cs`.
  defp bound_names({:=, _, [left, right]}), do: bound_names(left) ++ bound_names(right)
  defp bound_names({name, _, context}) when is_atom(name) and is_atom(context), do: [name]
  defp bound_names(_pattern), do: []

  # The arguments of a `to_form` call: a local or imported one, or `Phoenix.Component.to_form`.
  defp to_form_args({:to_form, _, args}, _aliases) when is_list(args), do: args

  defp to_form_args({{:., _, [_, :to_form]}, _, args} = node, aliases) do
    case Calls.named_call(node, aliases) do
      {:remote, "Phoenix.Component", :to_form, _arity, _line} -> args
      _ -> nil
    end
  end

  defp to_form_args(_node, _aliases), do: nil

  defp generic_error?({:error, {name, _, ctx}}) when is_atom(name) and is_atom(ctx), do: true
  defp generic_error?(_), do: false

  defp changeset_clause?({{:error, pattern}, guard, _body}, aliases),
    do: changeset_pattern?(pattern, aliases) or changeset_guard?(guard, pattern, aliases)

  defp changeset_clause?(_clause, _aliases), do: false

  defp changeset_pattern?({:=, _, [a, b]}, aliases),
    do: changeset_pattern?(a, aliases) or changeset_pattern?(b, aliases)

  defp changeset_pattern?({:%, _, [module, _]}, aliases), do: changeset?(module, aliases)
  defp changeset_pattern?(_pattern, _aliases), do: false

  # `is_struct(cs, Ecto.Changeset)`, alone or in an `and`.
  defp changeset_guard?({:is_struct, _, [{name, _, _}, module]}, {name, _, _}, aliases),
    do: changeset?(module, aliases)

  defp changeset_guard?({op, _, [a, b]}, var, aliases) when op in [:and, :&&],
    do: changeset_guard?(a, var, aliases) or changeset_guard?(b, var, aliases)

  defp changeset_guard?(_guard, _var, _aliases), do: false

  # A module whose full name ends in the segment `Changeset`.
  defp changeset?(module, aliases) do
    full = Calls.module_name(module, aliases)
    full != nil and full |> String.split(".") |> List.last() == "Changeset"
  end

  # The fields of `%Ecto.Changeset{}`; a struct has no other key.
  @changeset_fields ~w(__struct__ valid? repo repo_opts data params changes errors validations
                       required prepare constraints filters action types empty_values)a

  # Type tests that are false for every struct (a struct is a map).
  @non_struct_tests ~w(is_atom is_binary is_bitstring is_boolean is_float is_function is_integer
                       is_list is_nil is_number is_pid is_port is_reference is_tuple)a

  # A guard no changeset passes: the clause leaves the changeset to the other clauses.
  # A guard this does not know counts as one a changeset may pass.
  defp excludes_changeset?(guard, {:error, {name, _, _}}, aliases),
    do: excludes?(guard, name, aliases)

  defp excludes?({op, _, [a, b]}, name, aliases) when op in [:when, :or, :||],
    do: excludes?(a, name, aliases) and excludes?(b, name, aliases)

  defp excludes?({op, _, [a, b]}, name, aliases) when op in [:and, :&&],
    do: excludes?(a, name, aliases) or excludes?(b, name, aliases)

  defp excludes?({:not, _, [{:is_map, _, [{name, _, _}]}]}, name, _aliases), do: true
  defp excludes?({:not, _, [{:is_struct, _, [{name, _, _}]}]}, name, _aliases), do: true

  defp excludes?({:not, _, [{:is_struct, _, [{name, _, _}, module]}]}, name, aliases),
    do: Calls.module_name(module, aliases) == "Ecto.Changeset"

  defp excludes?({:is_struct, _, [{name, _, _}, module]}, name, aliases) do
    full = Calls.module_name(module, aliases)
    full != nil and not String.ends_with?(full, "Changeset")
  end

  # A changeset is no exception.
  defp excludes?({:is_exception, _, [{name, _, _} | _]}, name, _aliases), do: true
  defp excludes?({:is_function, _, [{name, _, _}, _]}, name, _aliases), do: true

  defp excludes?({test, _, [{name, _, _}]}, name, _aliases) when test in @non_struct_tests,
    do: true

  defp excludes?({:is_map_key, _, [{name, _, _}, key]}, name, _aliases),
    do: is_atom(key) and key not in @changeset_fields

  defp excludes?({:in, _, [{name, _, _}, values]}, name, _aliases), do: no_changeset_in?(values)

  defp excludes?({op, _, [{name, _, _}, value]}, name, _aliases) when op in [:==, :===],
    do: literal?(value)

  defp excludes?({op, _, [value, {name, _, _}]}, name, _aliases) when op in [:==, :===],
    do: literal?(value)

  defp excludes?(_guard, _name, _aliases), do: false

  # The right side of `in`: a list of literals, a `~w` sigil, a range, or a module attribute
  # (a list of constants by convention).
  defp no_changeset_in?(list) when is_list(list), do: Enum.all?(list, &literal?/1)
  defp no_changeset_in?({:sigil_w, _, _}), do: true
  defp no_changeset_in?({op, _, _}) when op in [:.., :..//], do: true
  defp no_changeset_in?({:@, _, [{_name, _, ctx}]}), do: is_atom(ctx)
  defp no_changeset_in?(_values), do: false

  defp literal?(value), do: is_atom(value) or is_binary(value) or is_number(value)

  # A module with a form: it calls `to_form`, or its template has a `phx-submit=` or a raw
  # `<form` (the form of a component whose save handler lives here).
  defp form_module?(ast, source, aliases) do
    source =~ ~r/phx-submit\s*=|<form/ or calls_to_form?(ast, aliases)
  end

  defp calls_to_form?(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn node, acc ->
        {node, acc or to_form_args(node, aliases) != nil}
      end)

    found
  end

  # --- trust_specs: a `@spec` of the callee that names no changeset ---

  # The run's spec index first (it holds every file of a full run); without an entry, the
  # file's own specs (a one-file run, or a check run without `run_on_all_source_files/3`).
  defp spec_without_changeset?(call, %{trust_specs: true} = ctx) do
    case Calls.named_call(call, ctx.aliases) do
      {:remote, mod, fun, arity, _line} ->
        case ProjectIndex.spec_changeset(ctx.spec_index, {mod, fun, arity}) do
          {:ok, may} -> not may
          :error -> not Specs.may_return_changeset?(ctx.specs, mod, fun, arity)
        end

      _ ->
        false
    end
  end

  defp spec_without_changeset?(_call, _ctx), do: false
end

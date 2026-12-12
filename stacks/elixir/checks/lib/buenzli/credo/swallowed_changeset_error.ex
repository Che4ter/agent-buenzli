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
      trust_specs: false
    ],
    explanations: [
      check: """
      In a module with a form (`to_form/1,2`, a `phx-submit=` or a raw `<form`), a context write's changeset error goes
      back to the form: `{:error, %Ecto.Changeset{} = cs} -> assign(socket, :form,
      to_form(cs, action: :validate))`. A bare `{:error, _}` or `{:error, reason}`
      clause replaces field errors with a generic flash.

      Flags, inside a form-submit `handle_event/3` (an event named in a
      `phx-submit="..."` of the module, or in `submit_events:`), a `case` on a domain
      write call (and a `with` whose steps include one) that has an
      `{:error, _}`/`{:error, var}` clause but no `{:error, %Ecto.Changeset{}}` clause,
      in the handler or in a local function it calls (up to `depth:` levels), in a module
      with a form. An event name matching `submit_patterns:` is a submit. A clause that passes its variable to
      `to_form/1,2` counts as handled. A toggle or delete button is not a form submit.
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
      Opt-in (`trust_specs: true`, off by default): a write whose callee has a `@spec` (same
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
      Marker: `# changeset-ok: <reason>` (the write cannot return a changeset),
      directly above the `case`/`with` line that calls the function (the reported line),
      not above the `{:error, _}` clause.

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
            "remote type) and no member that could be one (`term()`, `tuple()`, an unresolved type) (default false)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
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

  @typedoc "Runs the check on the files with the given params."
  @type per_file_run(result) :: (keyword() -> result)

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem = Common.unconfigured(params, __MODULE__, [:context_prefix])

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
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)

    ctx = %{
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

    patterns =
      for src <- Params.get(params, :submit_patterns, __MODULE__), do: Regex.compile!(src)

    submits =
      Params.get(params, :submit_events, __MODULE__) ++
        for [_, name] <- Regex.scan(~r/phx-submit=["']([^"']+)["']/, source), do: name

    # Only form submissions: the submit handle_event/3 clauses and the local helpers they call.
    issues =
      if form_module?(ast, source) do
        for clause <- Map.get(funs, {:handle_event, 3}, []),
            submit?(clause, submits, patterns),
            body <- bodies(clause.body, funs, aliases, depth),
            bctx = Map.put(ctx, :bound, bindings(body, ctx)),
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
          Map.has_key?(funs, {name, arity}),
          key = {name, arity},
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
    write = write_call(subject, ctx) || bound_write(subject, ctx)
    acc = check_stale(write, clauses, meta, acc, {ctx, lines, issue_meta})
    {node, check(write, clauses, meta, acc, lines, issue_meta)}
  end

  defp walk({:with, meta, args} = node, acc, ctx, lines, issue_meta) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)

    write =
      Enum.find_value(steps, fn
        {:<-, _, [_pattern, call]} -> write_call(call, ctx)
        _ -> nil
      end)

    clauses =
      case List.last(opts) do
        kw when is_list(kw) -> Keyword.get(kw, :else, [])
        _ -> []
      end

    {node, check(write, clauses, meta, acc, lines, issue_meta)}
  end

  defp walk(node, acc, _ctx, _lines, _issue_meta), do: {node, acc}

  # `result = case ... do ... -> Context.create_x(...) end` followed by `case result do`:
  # the variable stands for the write calls inside the expression it was bound to.
  defp bindings(body, ctx) do
    {_ast, found} =
      Macro.prewalk(body, %{}, fn
        {:=, _, [{name, _, c}, expr]} = node, acc when is_atom(name) and is_atom(c) ->
          {node, put_bound(acc, name, expr, ctx)}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp put_bound(acc, name, expr, ctx) do
    {_ast, write} =
      Macro.prewalk(expr, nil, fn node, w -> {node, w || write_call(node, ctx)} end)

    if write, do: Map.put(acc, name, write), else: acc
  end

  defp bound_write({name, _, c}, ctx) when is_atom(name) and is_atom(c),
    do: Map.get(ctx.bound, name)

  defp bound_write(_subject, _ctx), do: nil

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
         Enum.any?(for({:->, _, [[p], _]} <- clauses, do: p), &changeset_error?/1) and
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

  defp check(nil, _clauses, _meta, acc, _lines, _issue_meta), do: acc

  defp check(write, clauses, meta, acc, lines, issue_meta) when is_list(clauses) do
    patterns = for {:->, _, [[p], _]} <- clauses, do: p

    generic =
      Enum.find_value(clauses, fn
        {:->, _, [[p], body]} -> if generic_error?(p) and not to_form_of_var?(p, body), do: p
        _ -> nil
      end)

    if generic && not Enum.any?(patterns, &changeset_error?/1) &&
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

  defp check(_write, _clauses, _meta, acc, _lines, _issue_meta), do: acc

  # `{:error, cs} -> ... to_form(cs ...)` hands the changeset to the form.
  defp to_form_of_var?({:error, {name, _, _ctx}}, body) do
    {_ast, found} =
      Macro.prewalk(body, false, fn
        {:to_form, _, [{^name, _, c} | _]} = node, _acc when is_atom(c) -> {node, true}
        node, acc -> {node, acc}
      end)

    found
  end

  defp generic_error?({:error, {name, _, ctx}}) when is_atom(name) and is_atom(ctx), do: true
  defp generic_error?(_), do: false

  defp changeset_error?({:error, pattern}), do: changeset_pattern?(pattern)
  defp changeset_error?(_), do: false

  defp changeset_pattern?({:=, _, [a, b]}), do: changeset_pattern?(a) or changeset_pattern?(b)

  defp changeset_pattern?({:%, _, [{:__aliases__, _, parts}, _]}),
    do: List.last(parts) == :Changeset

  defp changeset_pattern?(_), do: false

  # A module with a form: it calls `to_form`, or its template has a `phx-submit=` or a raw
  # `<form` (the form of a component whose save handler lives here).
  defp form_module?(ast, source) do
    String.contains?(source, ["phx-submit=", "<form"]) or calls_to_form?(ast)
  end

  defp calls_to_form?(ast) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:to_form, _, args} = node, _acc when is_list(args) -> {node, true}
        node, acc -> {node, acc}
      end)

    found
  end

  # --- trust_specs: a `@spec` of the callee that names no changeset ---

  # The run's spec index first (it holds every file of a full run); without an entry, the
  # file's own specs (a one-file run, or a check run without `run_on_all_source_files/3`).
  defp spec_without_changeset?(call, %{trust_specs: true} = ctx) do
    case Calls.call_of(call, ctx.aliases) do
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

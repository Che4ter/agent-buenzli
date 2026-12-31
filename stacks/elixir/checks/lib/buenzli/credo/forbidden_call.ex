defmodule Buenzli.Credo.ForbiddenCall do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [rules: [], placeholders: :error],
    explanations: [
      check: """
      One check driven by a table of rules, each a call (or keyword pair, or field read)
      that must not appear in a path scope. The default table is empty;
      `config.credo.exs.example` carries a commented rule set for the generic rules:
      ECTO-11 (no new `Repo.transaction`), ECTO-09 (`on_conflict: :replace_all`), FP-12
      (`Req.*!`), OTP-20 (process dictionary), OTP-16 (`:timer.send_*`), OTP-19
      (`:sys.get_state` in runtime code), OTP-09 (unsupervised `Task.start`/`spawn`), OTP-14
      (a `:public` `:ets.new` without a reason), OTP-15 (`:persistent_term.put` without a reason),
      TEST-13 (`Worker.perform/1` in tests), UNSAFE-18 (`:xmerl_scan`), CFG-04
      (`verify: :verify_none`), LV-08 (`Map.put` into `assigns`), WEB-15 (`.client_type`
      read) and WEB-10 (`send_file`/`send_download` outside the download helper).

      Param `rules:`, a list of maps with the keys

        * `id` (rule id, cited in the message), `message` (optional text)
        * `calls` (optional, default `[]`; remote-call patterns, `Calls.call_matches?/3` grammar after alias
          resolution: `"MyApp.Repo.transaction"`, `"Req.*!"`, `":timer.send_*"`; a call written
          with a bare segment that equals the last segment of a pattern's module, such as
          `Repo.transaction`, counts as that module when the file neither aliases nor defines
          that segment, since a `use` (a case template, `use MyAppWeb, :live_view`) can inject the
          alias; not for a pattern with `*` in its module part, and not when the segment is a
          loadable top-level module such as `Supervisor` or `Logger`), `pairs`
          (keyword pairs such as `{:on_conflict, :replace_all}`), `fields` (a field read such
          as `entry.client_type`)
        * `paths` (path prefixes the rule applies to; absent or empty: every file), `except`
          (path prefixes it skips)
        * `marker` (`"repo-transaction-ok"` or nil): `# <marker>: <reason>` on the line or in
          the comment block directly above exempts; an empty reason does not
        * `locals` (names of imported, unqualified calls), `first_arg_var` (only calls whose
          first argument is that variable, also when it is piped in; a call that sets the key
          `:__changed__` alone is exempt: it switches LiveView's change tracking off, which
          `assign` cannot do)
        * `arity` (an integer; absent: every arity): only a call with that many arguments is a
          hit, the piped argument of a pipeline step counted (`job |> Worker.perform()` is
          `perform/1`), a capture by its written arity (`&Worker.perform/1`); TEST-13's row
          uses `arity: 1`, so a `perform/2` test seam is not `Oban.Worker`'s `perform/1`
        * `only_with_option` (an atom such as `:public`): only a call whose last argument is
          an options list holding that atom (or `{atom, true}`) is a hit; a last argument that
          is not a literal list counts as a hit (`:ets.new(name, opts)`)
        * `skip_key_prefix` (first argument is an atom or string starting with this prefix:
          exempt)
        * `skip_pipe_from` (module names, aliases resolved, a bare `Multi` read as above): a call that is a step of a pipeline
          whose first expression is a call of one of these modules is exempt
          (`Ecto.Multi.new() |> ... |> Repo.transaction()` with `["Ecto.Multi"]`)
        * `skip_in` (a list of `{call_pattern, "name/arity"}`): that call is exempt inside a
          function of that name and arity (`{"Task.start_link", "start_link/1"}`: the start
          function of a supervised child)
        * `baseline` (`false`; default `true`): no baseline entry covers a hit of this row. For
          a call only its owner may make ("Holding an owner" in the package README): the
          baseline counts per file, all rows together, so a new hit could take the place of a
          removed one

      A key not listed here is reported once per run, on line 1 of the first file (a typo such as `path:`
      would otherwise widen the rule to every file). A table still holding the `MyApp`
      placeholder reports once on line 1 instead of matching nothing; `placeholders: :allow`
      skips that for an app really named `MyApp`.

      Every hit goes through the per-file baseline (`Common.finish/4`, key `ForbiddenCall`),
      except those of a row with `baseline: false`.
      """,
      params: [rules: "The rule table, see above."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @keys ~w(id message calls pairs fields paths except marker locals first_arg_var
           only_with_option skip_key_prefix skip_pipe_from skip_in arity baseline)a

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params),
    do: Common.when_configured(source_file, params, __MODULE__, [:rules], &configured_run/2)

  # A placeholder table is the whole notice; a typo key or a bad arity joins the findings, so
  # the first file carries it and the others run with `config_notice: false`.
  @doc false
  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem = Common.unconfigured(params, __MODULE__, [:rules])

    Common.once_per_run(exec, source_files, params, __MODULE__, problem, fn run_params ->
      rules = Params.get(run_params, :rules, __MODULE__)
      notice? = rule_messages(rules) != []

      Common.notice_once(
        exec,
        source_files,
        run_params,
        __MODULE__,
        notice?,
        Keyword.put(run_params, :config_notice, false),
        &super(exec, &1, &2)
      )
    end)
  end

  defp configured_run(%SourceFile{} = source_file, params) do
    rules = Params.get(params, :rules, __MODULE__)
    file = relative(source_file.filename)
    issue_meta = IssueMeta.for(source_file, params)

    unknown =
      if Keyword.get(params, :config_notice, true),
        do: Enum.map(rule_messages(rules), &Common.issue(issue_meta, __MODULE__, &1, 1)),
        else: []

    case Enum.filter(rules, &applies?(&1, file)) do
      [] -> unknown
      active -> check(source_file, params, active) ++ unknown
    end
  end

  defp rule_messages(rules),
    do:
      Enum.reject(
        [unknown_key_message(rules), bad_arity_message(rules), bad_baseline_message(rules)],
        &is_nil/1
      )

  defp unknown_key_message(rules) do
    found =
      for rule <- rules, keys = Map.keys(rule) -- @keys, keys != [] do
        "rule #{inspect(Map.get(rule, :id, "?"))}: #{Enum.map_join(keys, ", ", &inspect/1)}"
      end

    if found != [] do
      "#{inspect(__MODULE__)}: unknown rule key(s) (#{Enum.join(found, "; ")}); " <>
        "known keys: #{Enum.map_join(@keys, ", ", &inspect/1)}."
    end
  end

  # An `arity:` that is not a non-negative integer would match no call and turn the row off.
  defp bad_arity_message(rules) do
    found =
      for rule <- rules,
          Map.has_key?(rule, :arity),
          not (is_integer(rule.arity) and rule.arity >= 0) do
        "rule #{inspect(Map.get(rule, :id, "?"))}: #{inspect(rule.arity)}"
      end

    if found != [] do
      "#{inspect(__MODULE__)}: :arity must be a non-negative integer (#{Enum.join(found, "; ")})."
    end
  end

  # `baseline: "false"` or `nil` would leave the row under the baseline without a word.
  defp bad_baseline_message(rules) do
    found =
      for rule <- rules, not is_boolean(Map.get(rule, :baseline, true)) do
        "rule #{inspect(Map.get(rule, :id, "?"))}: #{inspect(rule.baseline)}"
      end

    if found != [] do
      "#{inspect(__MODULE__)}: :baseline must be true or false (#{Enum.join(found, "; ")})."
    end
  end

  defp check(source_file, params, rules) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    ast = SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    taken = taken(ast, aliases)

    ctx = %{
      aliases: aliases,
      piped: piped_steps(ast, {aliases, taken}, rules),
      arity_nodes: arity_nodes(ast, rules),
      piped_in: piped_in(ast),
      taken: taken
    }

    {_ast, {_stack, hits}} =
      Macro.traverse(
        ast,
        {[], []},
        fn node, {stack, acc} ->
          stack = push_function(node, stack)
          {node, {stack, hits(node, rules, ctx, stack) ++ acc}}
        end,
        fn node, {stack, acc} -> {node, {pop_function(node, stack), acc}} end
      )

    {hard, ratchet} =
      hits
      |> Enum.uniq()
      |> Enum.reject(fn {rule, line, _} -> exempt?(rule, lines, line) end)
      |> Enum.split_with(fn {rule, _line, _trigger} ->
        Map.get(rule, :baseline, true) == false
      end)

    # A hit of a `baseline: false` row is outside the baseline: no allowance covers it.
    Enum.sort_by(
      issues(hard, issue_meta) ++
        Common.finish(issues(ratchet, issue_meta), __MODULE__, source_file, issue_meta),
      & &1.line_no
    )
  end

  defp issues(hits, issue_meta) do
    for {rule, line, trigger} <- hits,
        uniq: true,
        do: Common.issue(issue_meta, __MODULE__, message(rule, trigger), line, trigger)
  end

  defp relative(filename), do: filename |> Path.expand() |> Path.relative_to_cwd()

  defp applies?(rule, file) do
    paths = Map.get(rule, :paths, [])

    (paths == [] or Enum.any?(paths, &String.starts_with?(file, &1))) and
      not Enum.any?(Map.get(rule, :except, []), &String.starts_with?(file, &1))
  end

  defp exempt?(rule, lines, line) do
    case Map.get(rule, :marker) do
      nil -> false
      marker -> Common.marked?(lines, line, [String.replace_suffix(marker, "-ok", "")])
    end
  end

  defp message(rule, trigger) do
    Map.get(rule, :message) || "#{Map.get(rule, :id, "rule")}: #{trigger} is forbidden here"
  end

  ## Enclosing functions: `{name, arity}` stack of `def`/`defp` being walked

  defp push_function({kind, _, [head | _]} = node, stack) when kind in [:def, :defp],
    do: [{node, head_key(head)} | stack]

  defp push_function(_node, stack), do: stack

  defp pop_function(node, [{node, _key} | stack]), do: stack
  defp pop_function(_node, stack), do: stack

  defp head_key({:when, _, [head | _]}), do: head_key(head)

  defp head_key({name, _, args}) when is_atom(name) and is_list(args),
    do: "#{name}/#{length(args)}"

  defp head_key({name, _, _}) when is_atom(name), do: "#{name}/0"
  defp head_key(_head), do: nil

  ## Pipelines: the steps of a pipe chain whose first expression is a call of a `skip_pipe_from` module

  defp piped_steps(ast, names, rules) do
    modules = rules |> Enum.flat_map(&Map.get(&1, :skip_pipe_from, [])) |> Enum.uniq()

    if modules == [] do
      MapSet.new()
    else
      {_ast, acc} =
        Macro.prewalk(ast, MapSet.new(), fn
          {:|>, _, [lhs, step]} = node, acc ->
            {node, add_step(acc, step, pipe_root_in?(lhs, names, modules))}

          node, acc ->
            {node, acc}
        end)

      acc
    end
  end

  defp add_step(acc, step, true), do: MapSet.put(acc, step)
  defp add_step(acc, _step, false), do: acc

  defp pipe_root_in?({:|>, _, [lhs, _step]}, names, modules),
    do: pipe_root_in?(lhs, names, modules)

  # The root's module, resolved like a call (an alias a `use` injects included: `Multi.new()`
  # with the `use` aliasing `Ecto.Multi`).
  defp pipe_root_in?(expr, {aliases, taken}, modules) do
    case Calls.named_call(expr, aliases) do
      {:remote, mod, _fun, _arity, _line} when is_binary(mod) ->
        mod in modules or injected_root?(written_segment(expr), mod, modules, taken)

      _ ->
        false
    end
  end

  defp injected_root?(segment, mod, modules, taken) do
    injectable?(segment, mod, taken) and Enum.any?(modules, &String.ends_with?(&1, "." <> mod))
  end

  ## Hits

  defp hits(node, rules, ctx, stack) do
    for rule <- rules,
        {line, trigger} <- matches(node, rule, ctx, stack),
        do: {rule, line, trigger}
  end

  defp matches(node, rule, ctx, stack) do
    call_hits(node, rule, ctx, stack) ++
      pair_hits(node, rule) ++ field_hits(node, rule)
  end

  defp call_hits(node, rule, ctx, stack) do
    if skip_pipe?(node, rule, ctx.piped) do
      []
    else
      node
      |> Calls.readings(ctx.aliases)
      |> Enum.filter(&arity_ok?(&1, node, rule, ctx.arity_nodes))
      |> Enum.flat_map(&call_hit(&1, node, Map.get(rule, :calls, []), rule, {stack, ctx}))
      |> Enum.take(1)
    end
  end

  ## Arity: a row's `arity:` counts the arguments as written plus the piped one

  defp arity_ok?(_call, _node, rule, _nodes) when not is_map_key(rule, :arity), do: true

  defp arity_ok?(call, node, %{arity: want}, {steps, captured}) do
    case call do
      _ when is_map_key(captured, node) -> false
      {:remote, _mod, _fun, arity, _line} -> arity + piped(node, steps) == want
      {:local, _name, arity, _line} -> arity + piped(node, steps) == want
    end
  end

  defp piped(node, steps), do: if(MapSet.member?(steps, node), do: 1, else: 0)

  # Read only when a row sets `arity:`. `steps`: every right-hand step of a `|>` (its call gets
  # the left side as first argument). `captured`: the inner call node of a capture `&W.f/2`
  # (written with no arguments, so `call_of/2` would read it as arity 0; the capture itself
  # carries the arity).
  defp arity_nodes(ast, rules) do
    if Enum.any?(rules, &Map.has_key?(&1, :arity)) do
      {_ast, acc} =
        Macro.prewalk(ast, {MapSet.new(), %{}}, fn
          {:|>, _, [_lhs, step]} = node, {steps, captured} ->
            {node, {MapSet.put(steps, step), captured}}

          {:&, _, [{:/, _, [inner, arity]}]} = node, {steps, captured} when is_integer(arity) ->
            {node, {steps, Map.put(captured, inner, true)}}

          node, acc ->
            {node, acc}
        end)

      acc
    else
      {MapSet.new(), %{}}
    end
  end

  # `node` with the left side of its pipe as first argument.
  defp unpiped({form, meta, args} = node, piped_in) when is_list(args) do
    case piped_in do
      %{^node => lhs} -> {form, meta, [lhs | args]}
      _ -> node
    end
  end

  defp unpiped(node, _piped_in), do: node

  # Every right-hand step of a `|>` and what is piped into it.
  defp piped_in(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, %{}, fn
        {:|>, _, [lhs, step]} = node, acc -> {node, Map.put(acc, step, lhs)}
        node, acc -> {node, acc}
      end)

    acc
  end

  defp call_hit({:remote, mod, fun, _arity, line}, node, calls, rule, {stack, ctx})
       when is_binary(mod) do
    case matched_module(mod, fun, calls, node, ctx.taken) do
      nil ->
        []

      full ->
        if arg_ok?(unpiped(node, ctx.piped_in), rule) and not skip_in?(rule, full, fun, stack),
          do: [{line, "#{full}.#{fun}"}],
          else: []
    end
  end

  defp call_hit({:local, name, _arity, line}, node, _calls, rule, {_stack, ctx}) do
    if name in Map.get(rule, :locals, []) and arg_ok?(unpiped(node, ctx.piped_in), rule),
      do: [{line, "#{name}"}],
      else: []
  end

  ## An alias a `use` injects

  # A `use` (a case template's `using` block, `use MyAppWeb, :live_view`) can inject
  # `alias MyApp.Repo`, which the file's own alias table does not show. A call written with a
  # bare single segment (`Repo.transaction`) that equals the last segment of a configured
  # module (`MyApp.Repo.transaction`) is read as that module when the row's module part has no
  # `*` (a glob row stays as written) and the file neither aliases nor defines that segment
  # (`taken/2`) and the segment is no module of its own (`Supervisor`, `Logger`, `Enum`: a loaded
  # top-level module is called as written, never through an injected alias). Cost if wrong: a
  # call through a bare segment that a `use` aliases to a module other than the configured one
  # is reported (or, at a pipeline root, exempted).
  defp matched_module(mod, fun, calls, node, taken) do
    if Calls.call_matches?(mod, fun, calls),
      do: mod,
      else: injected_module(written_segment(node), mod, fun, calls, taken)
  end

  defp injected_module(segment, mod, fun, calls, taken) do
    if injectable?(segment, mod, taken),
      do: Enum.find_value(calls, &injected_match(&1, mod, fun))
  end

  # The call is written with a bare segment that no alias of the file resolves, the file does not
  # alias or define it elsewhere, and no top-level module of that name is loadable.
  defp injectable?(segment, mod, taken) when is_atom(segment) and segment != nil do
    mod == Atom.to_string(segment) and not MapSet.member?(taken, segment) and
      not Code.ensure_loaded?(Module.concat([segment]))
  end

  defp injectable?(_segment, _mod, _taken), do: false

  defp injected_match(pattern, mod, fun) do
    with {:ok, module} <- plain_module(pattern),
         true <- String.ends_with?(module, "." <> mod),
         true <- Calls.call_matches?(module, fun, [pattern]) do
      module
    else
      _ -> nil
    end
  end

  # The module part of a call pattern (before its last dot), unless it holds a `*`.
  defp plain_module(pattern) do
    case String.split(pattern, ".") do
      [_single] ->
        :error

      parts ->
        module = parts |> Enum.drop(-1) |> Enum.join(".")
        if String.contains?(module, "*"), do: :error, else: {:ok, module}
    end
  end

  defp written_segment({{:., _, [{:__aliases__, _, [segment]}, _fun]}, _, _}), do: segment

  defp written_segment(
         {:&, _, [{:/, _, [{{:., _, [{:__aliases__, _, [segment]}, _]}, _, _}, _]}]}
       ),
       do: segment

  defp written_segment(_node), do: nil

  # Every segment the file aliases (in any module) or uses in a `defmodule` name.
  defp taken(ast, aliases) do
    aliased =
      for {name, _full} <- aliases,
          is_atom(name),
          name not in [:__MODULE__, :__scopes__],
          do: name

    {_ast, defined} =
      Macro.prewalk(ast, aliased, fn
        {:defmodule, _, [{:__aliases__, _, parts} | _]} = node, acc ->
          {node, Enum.filter(parts, &is_atom/1) ++ acc}

        node, acc ->
          {node, acc}
      end)

    MapSet.new(defined)
  end

  defp skip_pipe?(node, rule, piped),
    do: Map.has_key?(rule, :skip_pipe_from) and MapSet.member?(piped, node)

  defp skip_in?(rule, mod, fun, stack) do
    Enum.any?(Map.get(rule, :skip_in, []), fn {pattern, function} ->
      Calls.call_matches?(mod, fun, [pattern]) and
        Enum.any?(stack, fn {_node, key} -> key == function end)
    end)
  end

  # `skip_key_prefix` exempts a call whose first argument is a `$`-style key;
  # `first_arg_var` restricts the rule to calls whose first argument is that variable.
  defp arg_ok?(node, rule),
    do: not skipped_key?(node, rule) and first_arg_var?(node, rule) and option?(node, rule)

  # `only_with_option` restricts the rule to calls whose last argument (the options list) holds
  # that atom; an options argument that is not a literal list cannot be read and counts as a hit.
  defp option?({_, _, args}, %{only_with_option: option}) when is_list(args) do
    case List.last(args) do
      opts when is_list(opts) -> option in opts or Enum.any?(opts, &option_pair?(&1, option))
      _ -> true
    end
  end

  defp option?(_node, %{only_with_option: _}), do: true
  defp option?(_node, _rule), do: true

  defp option_pair?({option, true}, option), do: true
  defp option_pair?(_term, _option), do: false

  defp first_arg_var?({_, _, [_var, :__changed__ | _]}, %{first_arg_var: _}), do: false

  defp first_arg_var?({_, _, [_var, {:%{}, _, [{:__changed__, _}]}]}, %{first_arg_var: _}),
    do: false

  defp first_arg_var?({_, _, [{name, _, ctx} | _]}, %{first_arg_var: var}) when is_atom(ctx),
    do: name == var

  defp first_arg_var?(_node, %{first_arg_var: _}), do: false
  defp first_arg_var?(_node, _rule), do: true

  # A keyword pair carries no line: the call it is an argument of supplies it. The search goes
  # through lists and 2-tuples only, never into a nested call, so a pair is reported once.
  defp pair_hits({_, meta, args}, %{pairs: pairs}) when is_list(args) and is_list(meta) do
    for pair <- pairs, Enum.any?(args, &pair_in?(&1, pair)), do: {meta[:line], pair_text(pair)}
  end

  defp pair_hits(_node, _rule), do: []

  defp pair_in?(list, pair) when is_list(list), do: Enum.any?(list, &pair_in?(&1, pair))
  defp pair_in?(pair, pair), do: true
  defp pair_in?({_key, value}, pair), do: pair_in?(value, pair)
  defp pair_in?(_term, _pair), do: false

  defp pair_text({key, value}), do: "#{key}: #{inspect(value)}"

  defp field_hits({{:., meta, [_target, field]}, call_meta, []}, %{fields: fields})
       when is_atom(field) do
    if field in fields and call_meta[:no_parens] == true,
      do: [{meta[:line], "." <> Atom.to_string(field)}],
      else: []
  end

  defp field_hits(_node, _rule), do: []

  defp skipped_key?({_, _, [key | _]}, %{skip_key_prefix: prefix}) do
    case key do
      key when is_atom(key) and not is_nil(key) ->
        String.starts_with?(Atom.to_string(key), prefix)

      key when is_binary(key) ->
        String.starts_with?(key, prefix)

      _ ->
        false
    end
  end

  defp skipped_key?(_node, _rule), do: false
end

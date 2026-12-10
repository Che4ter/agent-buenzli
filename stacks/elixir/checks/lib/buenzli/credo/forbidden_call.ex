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
          resolution: `"MyApp.Repo.transaction"`, `"Req.*!"`, `":timer.send_*"`), `pairs`
          (keyword pairs such as `{:on_conflict, :replace_all}`), `fields` (a field read such
          as `entry.client_type`)
        * `paths` (path prefixes the rule applies to; absent or empty: every file), `except`
          (path prefixes it skips)
        * `marker` (`"repo-transaction-ok"` or nil): `# <marker>: <reason>` on the line or in
          the comment block directly above exempts; an empty reason does not
        * `locals` (names of imported, unqualified calls), `first_arg_var` (only calls whose
          first argument is that variable)
        * `only_with_option` (an atom such as `:public`): only a call whose last argument is
          an options list holding that atom (or `{atom, true}`) is a hit; a last argument that
          is not a literal list counts as a hit (`:ets.new(name, opts)`)
        * `skip_key_prefix` (first argument is an atom or string starting with this prefix:
          exempt)
        * `skip_pipe_from` (module names, aliases resolved): a call that is a step of a pipeline
          whose first expression is a call of one of these modules is exempt
          (`Ecto.Multi.new() |> ... |> Repo.transaction()` with `["Ecto.Multi"]`)
        * `skip_in` (a list of `{call_pattern, "name/arity"}`): that call is exempt inside a
          function of that name and arity (`{"Task.start_link", "start_link/1"}`: the start
          function of a supervised child)

      A key not listed here is reported once per file, on line 1 (a typo such as `path:`
      would otherwise widen the rule to every file). A table still holding the `MyApp`
      placeholder reports once on line 1 instead of matching nothing; `placeholders: :allow`
      skips that for an app really named `MyApp`.

      Every hit goes through the per-file baseline (`Common.finish/4`, key `ForbiddenCall`).
      """,
      params: [rules: "The rule table, see above."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @keys ~w(id message calls pairs fields paths except marker locals first_arg_var
           only_with_option skip_key_prefix skip_pipe_from skip_in)a

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params),
    do: Common.when_configured(source_file, params, __MODULE__, [:rules], &configured_run/2)

  defp configured_run(%SourceFile{} = source_file, params) do
    rules = Params.get(params, :rules, __MODULE__)
    file = relative(source_file.filename)
    unknown = unknown_key_issue(rules, IssueMeta.for(source_file, params))

    case Enum.filter(rules, &applies?(&1, file)) do
      [] -> unknown
      active -> check(source_file, params, active) ++ unknown
    end
  end

  defp unknown_key_issue(rules, issue_meta) do
    found =
      for rule <- rules, keys = Map.keys(rule) -- @keys, keys != [] do
        "rule #{inspect(Map.get(rule, :id, "?"))}: #{Enum.map_join(keys, ", ", &inspect/1)}"
      end

    case found do
      [] ->
        []

      _ ->
        message =
          "#{inspect(__MODULE__)}: unknown rule key(s) (#{Enum.join(found, "; ")}); " <>
            "known keys: #{Enum.map_join(@keys, ", ", &inspect/1)}."

        [Common.issue(issue_meta, __MODULE__, message, 1)]
    end
  end

  defp check(source_file, params, rules) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    ast = SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    piped = piped_steps(ast, aliases, rules)

    {_ast, {_stack, hits}} =
      Macro.traverse(
        ast,
        {[], []},
        fn node, {stack, acc} ->
          stack = push_function(node, stack)
          {node, {stack, hits(node, rules, aliases, stack, piped) ++ acc}}
        end,
        fn node, {stack, acc} -> {node, {pop_function(node, stack), acc}} end
      )

    hits
    |> Enum.uniq()
    |> Enum.reject(fn {rule, line, _} -> exempt?(rule, lines, line) end)
    |> Enum.map(fn {rule, line, trigger} ->
      Common.issue(issue_meta, __MODULE__, message(rule, trigger), line, trigger)
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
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

  defp piped_steps(ast, aliases, rules) do
    modules = rules |> Enum.flat_map(&Map.get(&1, :skip_pipe_from, [])) |> Enum.uniq()

    if modules == [] do
      MapSet.new()
    else
      {_ast, acc} =
        Macro.prewalk(ast, MapSet.new(), fn
          {:|>, _, [lhs, step]} = node, acc ->
            {node, add_step(acc, step, pipe_root_module(lhs, aliases) in modules)}

          node, acc ->
            {node, acc}
        end)

      acc
    end
  end

  defp add_step(acc, step, true), do: MapSet.put(acc, step)
  defp add_step(acc, _step, false), do: acc

  defp pipe_root_module({:|>, _, [lhs, _step]}, aliases), do: pipe_root_module(lhs, aliases)

  defp pipe_root_module(expr, aliases) do
    case Calls.call_of(expr, aliases) do
      {:remote, mod, _fun, _arity, _line} -> mod
      _ -> nil
    end
  end

  ## Hits

  defp hits(node, rules, aliases, stack, piped) do
    for rule <- rules,
        {line, trigger} <- matches(node, rule, aliases, stack, piped),
        do: {rule, line, trigger}
  end

  defp matches(node, rule, aliases, stack, piped) do
    call_hits(node, rule, aliases, stack, piped) ++
      pair_hits(node, rule) ++ field_hits(node, rule)
  end

  defp call_hits(node, rule, aliases, stack, piped) do
    if skip_pipe?(node, rule, piped) do
      []
    else
      call_hit(Calls.call_of(node, aliases), node, Map.get(rule, :calls, []), rule, stack)
    end
  end

  defp call_hit({:remote, mod, fun, _arity, line}, node, calls, rule, stack)
       when is_binary(mod) do
    if Calls.call_matches?(mod, fun, calls) and arg_ok?(node, rule) and
         not skip_in?(rule, mod, fun, stack),
       do: [{line, "#{mod}.#{fun}"}],
       else: []
  end

  defp call_hit({:local, name, _arity, line}, node, _calls, rule, _stack) do
    if name in Map.get(rule, :locals, []) and arg_ok?(node, rule),
      do: [{line, "#{name}"}],
      else: []
  end

  defp call_hit(_call, _node, _calls, _rule, _stack), do: []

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

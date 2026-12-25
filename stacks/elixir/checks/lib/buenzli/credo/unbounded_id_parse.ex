defmodule Buenzli.Credo.UnboundedIdParse do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      helper: "MyAppWeb.Params.parse_positive/1",
      id_names: ["id", "ids", "*_id", "*_ids", "id_*"]
    ],
    explanations: [
      check: """
      An id from params, `phx-value-*` or an event payload is untrusted. `Integer.parse/1`
      and `String.to_integer/1` accept values beyond the bigint range, which reach
      `Repo.get` and raise. Parse ids with the shared helper (`helper:`), which bounds
      them to the database id range.

      Flags `Integer.parse` and `String.to_integer` (also as a capture) when the parse
      is about an id: its argument (a variable or field), the variable its result is
      bound to (`{id, ""} <- Integer.parse(raw)`), or the enclosing function's name is
      named like an id (`id_names:` globs, e.g. `raw_id`, `parse_id`, `ids`). For a
      capture (`Enum.map(ids, &Integer.parse/1)`) the clause head's variables count
      too. Minutes, days, indexes and status codes are not ids and are not flagged.
      A parse the names miss (`int_param(params["set"])`) is left to review.
      Not flagged: an id the function only compares (`==`, `in`, `<`) or interpolates into a
      string (a topic name), and an id the function bounds from above (`id <= @max_id`,
      `id in 1..n`), wherever in the function the bound stands.
      Marker: `# id-parse-ok: <reason>` (an id with its own bound).
      Advisory: not in the example config (fewer than 5 classified public hits).
      """,
      params: [
        helper: "The shared id parser the message points to.",
        id_names: "Name globs of ids (variables, fields, functions)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Render
  alias Credo.IssueMeta

  @parsers ["Integer.parse", "String.to_integer"]
  @comparisons [:==, :!=, :===, :!==, :<, :>, :<=, :>=, :in]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    helper = Params.get(params, :helper, __MODULE__)
    id_names = Params.get(params, :id_names, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)

    issues =
      for {{name, _arity}, clauses} <- Calls.functions(ast),
          clause <- clauses,
          {trigger, line, tokens, safe?} <- parses(clause, aliases),
          not safe?,
          Enum.any?([name | tokens], &Render.name_matches?(&1, id_names)),
          not Common.marked?(lines, line, ["id-parse"]) do
        message =
          "#{trigger} on an id: parse ids with #{helper}, or add `# id-parse-ok: <reason>`."

        Common.issue(issue_meta, __MODULE__, message, line, trigger)
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # Every parse in the clause: {trigger, line, names around it, harmless where it goes}.
  defp parses(clause, aliases) do
    body = Calls.unpipe(clause.body)
    bound = bindings(body)
    head = Enum.flat_map(clause.args, &Calls.pattern_vars/1)

    {_ast, acc} =
      Macro.prewalk(body, [], fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, mod, fun, _arity, line} when mod in ["Integer", "String"] ->
            {node, add_parse(acc, node, {mod, fun, line}, bound, {head, body})}

          _ ->
            {node, acc}
        end
      end)

    acc
  end

  defp add_parse(acc, node, {mod, fun, line}, bound, {head, body}) do
    if Calls.call_matches?(mod, fun, @parsers) do
      vars = bound_to(bound, node)
      safe? = harmless?(body, node, vars)
      [{"#{mod}.#{fun}", line, parse_tokens(node, vars, head), safe?} | acc]
    else
      acc
    end
  end

  # The variables the result of this call is bound to.
  defp bound_to(bound, node), do: for({^node, vars} <- bound, var <- vars, do: var)

  defp parse_tokens({:&, _, _}, _vars, head), do: head
  defp parse_tokens({_call, _meta, args}, vars, _head), do: names(args) ++ vars

  # The id cannot reach a query unbounded: the parse itself is only compared or
  # interpolated, or what it is bound to is so everywhere, or bounded from above.
  defp harmless?(body, parse, vars) do
    ast = expressions(body, parse)
    local = local_operands(ast)

    parse in local_operands(body) or
      Enum.any?(vars, &upper_bounded?(ast, &1)) or
      (vars != [] and Enum.all?(vars, &only_local?(ast, local, &1)))
  end

  # The body without its patterns (guards stay) and without the parse itself.
  defp expressions(body, parse) do
    Macro.prewalk(body, fn
      ^parse ->
        :parsed

      {:->, _, [args, clause]} ->
        {:__block__, [], guards(args) ++ [clause]}

      {op, _, [pattern, value]} when op in [:<-, :=] ->
        {:__block__, [], guards([pattern]) ++ [value]}

      node ->
        node
    end)
  end

  defp guards(patterns), do: for({:when, _, parts} <- patterns, do: List.last(parts))

  # The operands of comparisons and the values interpolated into strings.
  defp local_operands(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {op, _, [left, right]} = node, acc when op in @comparisons ->
          {node, [left, right | acc]}

        {:"::", _, [{{:., _, [Kernel, :to_string]}, _, [value]}, _]} = node, acc ->
          {node, [value | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  # Every read of `var` is a local operand (a variable node carries its line and column, so
  # equal nodes are the same read), and there is one.
  defp only_local?(ast, local, var) do
    {_ast, reads} =
      Macro.prewalk(ast, [], fn
        {^var, _, ctx} = node, acc when is_atom(ctx) -> {node, [node | acc]}
        node, acc -> {node, acc}
      end)

    reads != [] and Enum.all?(reads, &(&1 in local))
  end

  defp upper_bounded?(ast, var) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn node, acc -> {node, acc or upper_bound?(node, var)} end)

    found
  end

  defp upper_bound?({op, _, [{var, _, ctx}, _]}, var) when op in [:<, :<=] and is_atom(ctx),
    do: true

  defp upper_bound?({op, _, [_, {var, _, ctx}]}, var) when op in [:>, :>=] and is_atom(ctx),
    do: true

  defp upper_bound?({:in, _, [{var, _, ctx}, {:.., _, _}]}, var) when is_atom(ctx), do: true
  defp upper_bound?(_node, _var), do: false

  # {call_ast, vars} for `pattern <- call`, `pattern = call` and `case call do pattern -> ...`.
  defp bindings(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {op, _, [pattern, call]} = node, acc when op in [:<-, :=] ->
          {node, [{call, Calls.pattern_vars(pattern)} | acc]}

        {:case, _, [call, [do: clauses]]} = node, acc when is_list(clauses) ->
          vars = for {:->, _, [[pattern], _]} <- clauses, v <- Calls.pattern_vars(pattern), do: v
          {node, [{call, vars} | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  # Variable and field names in the argument (`raw_id`, `row.owner_id`).
  defp names(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {{:., _, [_receiver, field]}, _, []} = node, acc when is_atom(field) ->
          {node, [field | acc]}

        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node, [name | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end
end

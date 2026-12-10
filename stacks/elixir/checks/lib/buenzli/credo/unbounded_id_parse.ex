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
      Marker: `# id-parse-ok: <reason>` (an id with its own bound).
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
          {trigger, line, tokens} <- parses(clause, aliases),
          Enum.any?([name | tokens], &Render.name_matches?(&1, id_names)),
          not Common.marked?(lines, line, ["id-parse"]) do
        message =
          "#{trigger} on an id: parse ids with #{helper}, or add `# id-parse-ok: <reason>`."

        Common.issue(issue_meta, __MODULE__, message, line, trigger)
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # Every parse in the clause: {trigger, line, names around it}.
  defp parses(clause, aliases) do
    body = Calls.unpipe(clause.body)
    bound = bindings(body)
    head = Enum.flat_map(clause.args, &Calls.pattern_vars/1)

    {_ast, acc} =
      Macro.prewalk(body, [], fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, mod, fun, _arity, line} when mod in ["Integer", "String"] ->
            {node, add_parse(acc, node, {mod, fun, line}, bound, head)}

          _ ->
            {node, acc}
        end
      end)

    acc
  end

  defp add_parse(acc, node, {mod, fun, line}, bound, head) do
    if Calls.call_matches?(mod, fun, @parsers) do
      [{"#{mod}.#{fun}", line, parse_tokens(node, bound, head)} | acc]
    else
      acc
    end
  end

  defp parse_tokens({:&, _, _}, _bound, head), do: head

  defp parse_tokens({_call, _meta, args} = node, bound, _head),
    do:
      names(args) ++
        Enum.flat_map(bound, fn {call, vars} -> if call == node, do: vars, else: [] end)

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

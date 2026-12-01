defmodule PhoenixGuardrails.Credo.ComponentWithoutAttrs do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A function component (`def name(assigns)` whose body renders `~H`) must declare
      its assigns with `attr` and `slot`, so callers are checked at compile time and
      change tracking works on named inputs. A static fragment that reads no assign is exempt. A helper that only needs a few values is a
      plain function with arguments, not a component. `render/1` of a LiveView is exempt.
      """
    ]

  alias Credo.IssueMeta
  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({:defmodule, _, [_name, [do: body]]} = ast, issues, issue_meta) do
    {ast, check_body(body, issues, issue_meta)}
  end

  defp walk(ast, issues, _issue_meta), do: {ast, issues}

  defp check_body({:__block__, _, statements}, issues, issue_meta),
    do: scan(statements, false, MapSet.new(), issues, issue_meta)

  defp check_body(statement, issues, issue_meta),
    do: scan([statement], false, MapSet.new(), issues, issue_meta)

  defp scan([], _declared?, _seen, issues, _issue_meta), do: issues

  defp scan([{call, _, _} | rest], _declared?, seen, issues, issue_meta)
       when call in [:attr, :slot],
       do: scan(rest, true, seen, issues, issue_meta)

  defp scan([{kind, meta, [head | _]} = def_ast | rest], declared?, seen, issues, issue_meta)
       when kind in [:def, :defp] do
    case component_name(head) do
      nil ->
        # `attr`/`slot` belong to the next function only: a plain function ends them,
        # unless it is an early clause (a guard clause) of the component that follows.
        scan(rest, declared? and clause_of_component?(head, rest), seen, issues, issue_meta)

      name ->
        issues =
          if reads_assigns?(def_ast) and name != :render and not declared? and
               not MapSet.member?(seen, name) do
            [
              format_issue(issue_meta,
                message:
                  "Function component `#{name}/1` has no `attr`/`slot` declaration: declare its assigns, or make it a plain function with arguments.",
                trigger: Atom.to_string(name),
                line_no: meta[:line]
              )
              | issues
            ]
          else
            issues
          end

        # Declarations apply to the whole function, i.e. all of its clauses.
        scan(rest, false, MapSet.put(seen, name), issues, issue_meta)
    end
  end

  defp scan([_ | rest], declared?, seen, issues, issue_meta),
    do: scan(rest, declared?, seen, issues, issue_meta)

  defp clause_of_component?(head, rest) do
    name = head |> unwrap_when() |> elem(0)

    Enum.any?(rest, fn
      {kind, _, [next | _]} when kind in [:def, :defp] -> component_name(next) == name
      _ -> false
    end)
  end

  defp unwrap_when({:when, _, [head | _]}), do: head
  defp unwrap_when(head), do: head

  defp component_name({:when, _, [head | _]}), do: component_name(head)

  defp component_name({name, _, [{:assigns, _, ctx}]}) when is_atom(name) and is_atom(ctx),
    do: name

  defp component_name({name, _, [{:=, _, [_, {:assigns, _, _}]}]}) when is_atom(name), do: name
  defp component_name({name, _, [{:=, _, [{:assigns, _, _}, _]}]}) when is_atom(name), do: name
  defp component_name(_), do: nil

  # A component that renders `~H` and reads at least one assign. A static fragment
  # (no `@name`, no `assigns` in the template) has nothing to declare.
  defp reads_assigns?(ast) do
    {_, found} =
      Macro.prewalk(ast, false, fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          {node, acc or Regex.match?(~r/@[a-z_]|\bassigns\b/, Heex.blank_heex_comments(text))}

        node, acc ->
          {node, acc}
      end)

    found
  end
end

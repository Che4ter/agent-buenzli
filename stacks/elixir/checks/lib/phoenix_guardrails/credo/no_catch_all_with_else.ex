defmodule PhoenixGuardrails.Credo.NoCatchAllWithElse do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [disable_check: "PhoenixGuardrails.Credo.CatchAllElse"],
    explanations: [
      check: """
      Folds into `PhoenixGuardrails.Credo.CatchAllElse`: together they report every
      catch-all clause of a `with` else once, and every exemption states a reason.

      A catch-all clause is `_ ->`, `_reason ->`, `{:error, _} ->`, or a bare variable
      the clause body does not use. It swallows every reason the named clauses did
      not list. Match each named reason, or pass the value through (`other -> other`).

      - A trailing `_`/`_x`/`{:error, _}` clause without an exemption is left to
        CatchAllElse (it reports it), so a site is reported once.
      - Any other catch-all (an unused bare variable, a clause before the last) is
        reported here.
      - The exemption is `# else-ok: <reason>`, or CatchAllElse's
        `# credo:disable-for-next-line PhoenixGuardrails.Credo.CatchAllElse` with a reason
        comment in the same comment block above the clause. A disable without a
        reason line is reported here.
      """,
      params: [disable_check: "The check whose credo:disable counts as the exemption."]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Calls
  alias PhoenixGuardrails.Credo.Common.Markers
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    disable_check = Params.get(params, :disable_check, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)

    {_ast, issues} =
      source_file
      |> Credo.SourceFile.ast()
      |> Macro.prewalk([], fn
        {:with, _meta, args} = node, acc when is_list(args) ->
          clauses = else_clauses(List.last(args))
          last = length(clauses) - 1

          found =
            for {{:->, meta, [[pattern], body]}, index} <- Enum.with_index(clauses),
                swallows?(pattern, body),
                message = problem(lines, meta[:line], pattern, index == last, disable_check),
                message != nil do
              Common.issue(issue_meta, __MODULE__, message, meta[:line], "else")
            end

          {node, found ++ acc}

        node, acc ->
          {node, acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp problem(lines, line, pattern, last?, disable_check) do
    clause = "`#{Macro.to_string(pattern)} ->`"

    cond do
      Common.marked?(lines, line, ["else"]) ->
        nil

      Markers.credo_disabled_with_reason?(lines, line, disable_check) ->
        nil

      disabled?(lines, line, disable_check) ->
        "catch-all clause #{clause} is exempted from #{disable_check} without a reason: " <>
          "add a comment line saying why every other reason may be swallowed."

      last? and discards_reason?(pattern) ->
        # CatchAllElse reports it.
        nil

      true ->
        "catch-all clause #{clause} in a `with` else: match the named reasons, or pass the value through."
    end
  end

  defp disabled?(lines, line, check) do
    Enum.any?(lines, fn {no, text} ->
      no == line - 1 and String.contains?(text, "credo:disable-for-next-line " <> check)
    end)
  end

  defp else_clauses(opts) when is_list(opts) do
    case Keyword.fetch(opts, :else) do
      {:ok, clauses} when is_list(clauses) -> clauses
      _ -> []
    end
  end

  defp else_clauses(_), do: []

  defp swallows?({:when, _, _}, _body), do: false
  defp swallows?({:_, _, ctx}, _body) when is_atom(ctx), do: true

  defp swallows?({name, _, ctx}, body) when is_atom(name) and is_atom(ctx) do
    name |> Atom.to_string() |> String.starts_with?("_") or not Calls.uses_var?(body, name)
  end

  defp swallows?({:error, {name, _, ctx}}, _body) when is_atom(name) and is_atom(ctx),
    do: name |> Atom.to_string() |> String.starts_with?("_")

  defp swallows?(_pattern, _body), do: false

  # The shapes CatchAllElse reports on the last clause.
  defp discards_reason?({:_, _, ctx}) when is_atom(ctx), do: true

  defp discards_reason?({name, _, ctx}) when is_atom(name) and is_atom(ctx),
    do: name |> Atom.to_string() |> String.starts_with?("_")

  defp discards_reason?({:error, reason}), do: discards_reason?(reason)
  defp discards_reason?(_), do: false
end

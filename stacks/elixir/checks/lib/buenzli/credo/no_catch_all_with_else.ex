defmodule Buenzli.Credo.NoCatchAllWithElse do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [disable_check: "Buenzli.Credo.CatchAllElse"],
    explanations: [
      check: """
      A second check on the catch-all clauses of a `with` else, beside
      `Buenzli.Credo.CatchAllElse`, with one exemption grammar.

      A catch-all clause is an unguarded `_ ->`, `_reason ->`, `{:error, _reason} ->`, or a
      bare variable the clause body does not use. It swallows every reason the named clauses
      did not list. Match each named reason, or pass the value through (`other -> other`).

      - Reported here, in every `with`, read-only ones too: an unused bare variable (also
        `_reason`) or `_` or `{:error, _reason}` clause, except the next case.
      - A trailing `_`, `_reason` or `{:error, _reason}` clause is left to CatchAllElse. With
        its default `scope: :writing` that check reports only a writing `with`, so in a
        read-only `with` neither reports it.
      - In a writing `with`, CatchAllElse also reports the unused variables and the clauses
        before the last one: both checks report those. An unused variable inside
        `{:error, reason}` is CatchAllElse's alone.
      - The exemption is `# else-ok: <reason>`, or CatchAllElse's
        `# credo:disable-for-next-line Buenzli.Credo.CatchAllElse` with a reason
        comment in the same comment block above the clause. A disable without a
        reason line is reported here.

      Advisory: not in the example config (no classified hit). With it off, the trailing
      `_` of a read-only `with` and the clauses named above are left to CatchAllElse (a
      writing `with`) or to review (a read-only one).
      """,
      params: [disable_check: "The check whose credo:disable counts as the exemption."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Markers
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
          clauses = Common.else_clauses(List.last(args))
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

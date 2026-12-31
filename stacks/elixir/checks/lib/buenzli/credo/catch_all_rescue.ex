defmodule Buenzli.Credo.CatchAllRescue do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Rescuing every exception hides bugs. Rescue the named exceptions you handle
      (`rescue e in [ArgumentError]`), or, at an IO/process boundary that logs and fails
      closed, keep the catch-all and mark it with `# rescue-ok: <boundary>: <reason>` on
      the clause line, the line above it or the comment block above (the shared marker
      grammar, `Buenzli.Credo.Common.marked?/3`; `<boundary>: <reason>` fills
      the reason slot).

      Flags a `rescue` clause whose pattern is a bare variable or `_`, unless the clause
      ends by re-raising that exception (`reraise e, __STACKTRACE__` or `raise e`, after
      cleanup or not).
      """
    ]

  alias Buenzli.Credo.Common
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, lines))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({:rescue, clauses} = ast, issues, issue_meta, lines) when is_list(clauses) do
    found =
      for {:->, meta, [[pattern], body]} <- clauses,
          catch_all?(pattern),
          not reraises?(pattern, body),
          line = meta[:line],
          not Common.marked?(lines, line, ["rescue"]),
          do: issue(issue_meta, line)

    {ast, Enum.reverse(found, issues)}
  end

  defp walk(ast, issues, _issue_meta, _lines), do: {ast, issues}

  defp catch_all?({name, _, context}) when is_atom(name) and is_atom(context), do: true
  defp catch_all?({:in, _, [_, {:_, _, context}]}) when is_atom(context), do: true
  defp catch_all?(_), do: false

  # The clause ends by re-raising the exception it bound (`reraise e, __STACKTRACE__` or
  # `raise e`), optionally after cleanup: nothing is hidden.
  defp reraises?({name, _, ctx}, body) when is_atom(name) and is_atom(ctx) do
    case last_expr(body) do
      {kind, _, [{^name, _, c} | _]} when kind in [:reraise, :raise] and is_atom(c) -> true
      _ -> false
    end
  end

  defp reraises?({:in, _, [bound, _]}, body), do: reraises?(bound, body)
  defp reraises?(_pattern, _body), do: false

  defp last_expr({:__block__, _, [_ | _] = exprs}), do: List.last(exprs)
  defp last_expr(expr), do: expr

  defp issue(issue_meta, line) do
    format_issue(issue_meta,
      message:
        "rescue of every exception: name the exceptions, or add `# rescue-ok: <boundary>: <reason>` at an IO/process boundary.",
      trigger: "rescue",
      line_no: line
    )
  end
end

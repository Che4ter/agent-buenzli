defmodule PhoenixGuardrails.Credo.CatchAllElse do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A `with` whose `else` ends in `_ ->` (or `{:error, _} ->`) cannot tell which step
      failed and drops the reason. Let each step return a named reason
      (`{:error, :not_found}`, `{:error, %Ecto.Changeset{}}`, `{:error, :unauthorized}`)
      and match those in `else`, or pass the unmatched value through with a bound variable.

      Flags a `with` whose `else` is a single clause with the pattern `_`, an
      underscore-prefixed variable or `{:error, _}`, and a trailing clause of that shape in
      a multi-clause `else`. A deliberate fallback (e.g. an untrusted-input parser) carries
      a `# credo:disable-for-next-line` with a reason.

      Limit: it does not see a catch-all moved into a helper or into a `case` after the
      `with`. Those are left to review.
      """
    ]

  alias Credo.IssueMeta
  alias PhoenixGuardrails.Credo.Common

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({:with, _meta, args} = ast, issues, issue_meta) when is_list(args) do
    found =
      case else_clauses(List.last(args)) do
        [] ->
          []

        clauses ->
          {:->, meta, [[pattern], _body]} = List.last(clauses)
          if discards_reason?(pattern), do: [issue(issue_meta, meta[:line])], else: []
      end

    {ast, Enum.reverse(found, issues)}
  end

  defp walk(ast, issues, _issue_meta), do: {ast, issues}

  defp else_clauses(opts) when is_list(opts) do
    case Keyword.fetch(opts, :else) do
      {:ok, clauses} when is_list(clauses) -> clauses
      _ -> []
    end
  end

  defp else_clauses(_), do: []

  defp discards_reason?({:_, _, context}) when is_atom(context), do: true

  defp discards_reason?({name, _, context}) when is_atom(name) and is_atom(context),
    do: name |> Atom.to_string() |> String.starts_with?("_")

  defp discards_reason?({:error, reason}), do: discards_reason?(reason)
  defp discards_reason?(_), do: false

  defp issue(issue_meta, line) do
    format_issue(issue_meta,
      message:
        "catch-all `else` in `with`: let each step return a named reason and match it, or bind and pass the value on.",
      trigger: "else",
      line_no: line
    )
  end
end

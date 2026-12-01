defmodule PhoenixGuardrails.Credo.StreamRowsInAssigns do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Stream rows are freed after render. Keeping the same rows (or a copy for change
      detection) in an assign defeats the stream: the socket holds the list again and
      every change re-sends it. Keep ids, counts or a version instead
      (`assign(socket, :item_count, length(rows))`).

      Flags (1) an assign whose key is also the name of a stream of the module
      (`stream(_, :items, _)` and `assign(_, :items, _)`), and (2) within one function,
      a variable passed as the rows of `stream/3,4` that is also an assign value.
      Marker: `# stream-rows-ok: <reason>`.
      """
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Calls
  alias PhoenixGuardrails.Credo.Common.Writes
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    stream_names = ast |> Writes.stream_calls() |> MapSet.new(&elem(&1, 0))

    same_name =
      for {key, _value, line} <- Writes.assign_writes(ast),
          MapSet.member?(stream_names, key),
          do: {line, "assign :#{key} has the name of a stream: keep ids/counts, never the rows"}

    same_var =
      for {_key, clauses} <- Calls.functions(ast),
          clause <- clauses,
          vars = stream_row_vars(clause.body),
          vars != [],
          {key, {var, _, ctx}, line} <- Writes.assign_writes(clause.body),
          is_atom(ctx) and var in vars,
          do:
            {line,
             "assign :#{key} keeps the rows `#{var}` that are also streamed: keep ids/counts, never the rows"}

    issues =
      for {line, message} <- same_name ++ same_var,
          not Common.marked?(lines, line, ["stream-rows"]),
          do: Common.issue(issue_meta, __MODULE__, message <> ".", line)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp stream_row_vars(body) do
    for {_name, {var, _, ctx}, _opts, _line} <- Writes.stream_calls(body),
        is_atom(var),
        is_atom(ctx),
        do: var
  end
end

defmodule PhoenixGuardrails.Credo.StreamResetPlacement do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      allowed_functions: [:mount, :handle_params, :update, :attach],
      allowed_name_parts: ["filter", "select", "screen", "reset", "open", "show"]
    ],
    explanations: [
      check: """
      `stream(..., reset: true)` re-sends the whole list. It belongs where the list's
      meaning changes: mount, handle_params, a filter, selection or screen change.
      On a tick, a broadcast or a toggle, re-insert the one changed row
      (`stream_insert/4`) or delete it (`stream_delete/3`).

      Flags `reset: true` in a `stream/4` call unless the enclosing function is in
      `allowed_functions:` or its name contains one of `allowed_name_parts:` (a filter,
      selection, screen change, or a panel or dialog that opens or shows a list).
      Marker: `# stream-reset-ok: <reason>` on the line or the line above.
      """,
      params: [
        allowed_functions: "Functions where a reset is always fine.",
        allowed_name_parts: "Name fragments of functions where a reset is fine."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Calls
  alias PhoenixGuardrails.Credo.Common.Writes
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    allowed = Params.get(params, :allowed_functions, __MODULE__)
    parts = Params.get(params, :allowed_name_parts, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)

    issues =
      for {{name, _arity}, clauses} <- Calls.functions(ast),
          not allowed?(name, allowed, parts),
          clause <- clauses,
          {stream, _rows, opts, line} <- Writes.stream_calls(clause.body),
          reset?(opts),
          not Common.marked?(lines, line, ["stream-reset"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "stream(:#{stream}, reset: true) in #{name}: re-insert or delete the changed row; " <>
            "reset only when a filter, screen or selection changes (or `# stream-reset-ok: <reason>`).",
          line,
          "reset"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp allowed?(name, allowed, parts) do
    name in allowed or Enum.any?(parts, &String.contains?(Atom.to_string(name), &1))
  end

  defp reset?(opts) when is_list(opts), do: Keyword.get(opts, :reset) == true
  defp reset?(_), do: false
end

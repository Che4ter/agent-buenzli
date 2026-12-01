defmodule PhoenixGuardrails.Credo.NoFunctionInAssigns do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A closure in an assign is never equal to its previous value, so change tracking
      re-renders everything that reads it on every update, and it cannot be sent to
      a component as data. Assign data; let the component send a message or call a
      named function.

      Flags `assign/3` whose value is an `fn` or a capture `&...`, and `assign/2`
      with a keyword list or map literal containing one. The initializer of
      `assign_new/3` and the updater of `update/3` are fine.
      Marker: `# fn-assign-ok: <reason>`.
      """
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    {_ast, issues} =
      source_file
      |> Credo.SourceFile.ast()
      |> Calls.unpipe()
      |> Macro.prewalk([], fn node, acc ->
        found =
          for {key, value, line} <- assign_values(node),
              function?(value),
              not Common.marked?(lines, line, ["fn-assign"]) do
            Common.issue(
              issue_meta,
              __MODULE__,
              "assign :#{key} stores a function: assign data, never closures.",
              line,
              to_string(key)
            )
          end

        {node, found ++ acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp assign_values({:assign, meta, [_socket, key, value]}) when is_atom(key),
    do: [{key, value, meta[:line]}]

  defp assign_values({:assign, meta, [_socket, kw]}) when is_list(kw),
    do: for({k, v} <- kw, is_atom(k), do: {k, v, meta[:line]})

  defp assign_values({:assign, meta, [_socket, {:%{}, _, kv}]}),
    do: for({k, v} <- kv, is_atom(k), do: {k, v, meta[:line]})

  defp assign_values(_), do: []

  defp function?({:fn, _, _}), do: true
  defp function?({:&, _, _}), do: true
  defp function?(_), do: false
end

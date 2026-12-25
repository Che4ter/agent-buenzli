defmodule Buenzli.Credo.UnmarkedSelfTimer do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [markers: ["tick", "debounce", "expiry"]],
    explanations: [
      check: """
      Line-level extension of `Buenzli.Credo.NoPollingTick` (which exempts a whole
      module once it carries one `# tick-ok:` and only sees a handler that re-sends its
      own message). In a LiveView or web helper every self-timer must say why it exists:
      `Process.send_after(self(), ...)`, `:timer.send_interval`, `:timer.send_after`
      `:timer.apply_interval` and `send_update_after` (a component update to the own
      process) need `# tick-ok: <reason>` (display tick),
      `# debounce-ok: <reason>` or `# expiry-ok: <reason>` on the line, in the comment
      block above it, or above the head of the function clause that arms it (one
      reason for a handler that re-arms its own tick).
      This also catches a retry loop that re-arms itself through a helper function.

      Live data arrives by broadcast; a timer that re-reads the server or the database
      is polling and is never justified.
      """,
      params: [markers: "Accepted marker names (`# <name>-ok: <reason>`)."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @timer_funs [:send_interval, :send_after, :apply_interval, :apply_after]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    markers = Params.get(params, :markers, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()

    aliases = Aliases.aliases(ast)

    heads =
      for {_key, clauses} <- Calls.functions(ast), c <- clauses, do: {c.line, c.end_line}

    {_ast, issues} =
      Macro.prewalk(ast, [], fn node, acc ->
        case timer(node, aliases) do
          {trigger, line} ->
            marked? =
              Common.marked?(lines, line, markers) or head_marked?(heads, lines, line, markers)

            {node, add_issue(acc, marked?, issue_meta, trigger, line)}

          nil ->
            {node, acc}
        end
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp add_issue(acc, true, _issue_meta, _trigger, _line), do: acc

  defp add_issue(acc, false, issue_meta, trigger, line) do
    message =
      "#{trigger} without a reason: add `# tick-ok:`, `# debounce-ok:` or `# expiry-ok: <reason>` " <>
        "on the line or above the function head; never poll the server or the database."

    [Common.issue(issue_meta, __MODULE__, message, line, trigger) | acc]
  end

  # The innermost function clause around `line` carries the marker above its head.
  defp head_marked?(heads, lines, line, markers) do
    heads
    |> Enum.filter(fn {from, to} -> is_integer(from) and from <= line and line <= to end)
    |> Enum.max_by(fn {from, _to} -> from end, fn -> nil end)
    |> case do
      {from, _to} -> Common.marked?(lines, from, markers)
      nil -> false
    end
  end

  defp timer({:send_update_after, meta, args}, _aliases)
       when is_list(args) and length(args) in 3..4,
       do: {"send_update_after", meta[:line]}

  defp timer({_, meta, args} = node, aliases) when is_list(args) do
    case Calls.target(node, aliases) do
      {"Process", :send_after} ->
        if match?([{:self, _, _} | _], args),
          do: {"Process.send_after(self(), ...)", meta[:line]}

      {"Phoenix.LiveView", :send_update_after} ->
        {"Phoenix.LiveView.send_update_after", meta[:line]}

      {":timer", fun} when fun in @timer_funs ->
        {":timer.#{fun}", meta[:line]}

      _ ->
        nil
    end
  end

  defp timer(_node, _aliases), do: nil
end

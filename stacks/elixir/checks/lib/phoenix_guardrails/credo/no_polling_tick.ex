defmodule PhoenixGuardrails.Credo.NoPollingTick do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A LiveView must not poll. Live data arrives by PubSub; a local tick may only
      re-derive display from socket data (prefer the client `<.countdown>`).

      Flags `:timer.send_interval/2,3` and a `handle_info` clause that re-sends its own
      message with `Process.send_after(self(), same_message, _)`, directly or through a
      local helper function of the same module that does the send. A `# tick-ok: <reason>`
      marker exempts the flagged line: on it or in the comment block directly above (the
      shared marker grammar, `PhoenixGuardrails.Credo.Common.marked?/4`). A marker
      trailing the previous code line does not count, so it never exempts a second
      timer that follows it.
      """
    ]

  alias Credo.IssueMeta
  alias PhoenixGuardrails.Credo.Common

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    helpers = helper_senders(source_file)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, helpers))
    |> Enum.reject(&Common.marked?(lines, &1.line_no, ["tick"], previous_line: false))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # Local functions (other than handle_info) that `Process.send_after(self(), msg, _)`:
  # %{name => [message key]}.
  defp helper_senders(source_file) do
    source_file
    |> Credo.Code.prewalk(
      fn
        {kind, _, [head, body]} = ast, acc when kind in [:def, :defp] ->
          case {function_name(head), sent_messages(body)} do
            {nil, _} -> {ast, acc}
            {:handle_info, _} -> {ast, acc}
            {_, []} -> {ast, acc}
            {name, keys} -> {ast, Map.update(acc, name, keys, &(keys ++ &1))}
          end

        ast, acc ->
          {ast, acc}
      end,
      %{}
    )
  end

  defp function_name({:when, _, [head | _]}), do: function_name(head)

  defp function_name({name, _, args}) when is_atom(name) and (is_list(args) or is_nil(args)),
    do: name

  defp function_name(_), do: nil

  defp walk({:., _, [:timer, :send_interval]} = ast, issues, issue_meta, _helpers),
    do: {ast, [issue(issue_meta, ast, ":timer.send_interval polls") | issues]}

  defp walk({kind, _, [head, body]} = ast, issues, issue_meta, helpers)
       when kind in [:def, :defp] do
    case handled_message(head) do
      nil -> {ast, issues}
      msg -> {ast, reschedules(body, msg, ast, issues, issue_meta, helpers)}
    end
  end

  defp walk(ast, issues, _issue_meta, _helpers), do: {ast, issues}

  defp handled_message({:when, _, [head | _]}), do: handled_message(head)
  defp handled_message({:handle_info, _, [msg, _socket]}), do: message_key(msg)
  defp handled_message(_), do: nil

  defp reschedules(body, msg, def_ast, issues, issue_meta, helpers) do
    if msg in sent_messages(body) or calls_sender?(body, msg, helpers) do
      [issue(issue_meta, def_ast, "handle_info re-sends its own message (polling)") | issues]
    else
      issues
    end
  end

  # Message keys of every `Process.send_after(self(), message, _)` in `body`.
  defp sent_messages(body) do
    body
    |> Macro.prewalk([], fn
      {{:., _, [{:__aliases__, _, [:Process]}, :send_after]}, _, [target, sent, _ms | _]} = node,
      acc ->
        key = message_key(sent)
        {node, if(self_call?(target) and key != nil, do: [key | acc], else: acc)}

      node, acc ->
        {node, acc}
    end)
    |> elem(1)
  end

  # A call to a local helper that re-sends `msg`.
  defp calls_sender?(body, msg, helpers) do
    body
    |> Macro.prewalk(false, fn
      {name, _, args} = node, acc when is_atom(name) and is_list(args) ->
        {node, acc or msg in Map.get(helpers, name, [])}

      node, acc ->
        {node, acc}
    end)
    |> elem(1)
  end

  defp self_call?({:self, _, _}), do: true
  defp self_call?(_), do: false

  # An atom, or a tuple identified by its first element.
  defp message_key(atom) when is_atom(atom), do: atom
  defp message_key({first, _second}), do: {:tuple, literal(first)}
  defp message_key({:{}, _, [first | _]}), do: {:tuple, literal(first)}
  defp message_key(_), do: nil

  defp literal(atom) when is_atom(atom), do: atom
  defp literal(_), do: :other

  defp issue(issue_meta, {_, meta, _}, trigger) do
    format_issue(issue_meta,
      message:
        "#{trigger}: receive live data by PubSub, or add `# tick-ok: <reason>` for a local display tick.",
      trigger: trigger,
      line_no: meta[:line]
    )
  end
end

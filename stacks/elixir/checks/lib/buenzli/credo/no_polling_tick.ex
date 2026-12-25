defmodule Buenzli.Credo.NoPollingTick do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A LiveView must not poll. Live data arrives by PubSub; a local tick may only
      re-derive display from socket data (prefer the client `<.countdown>`).

      Flags `:timer.send_interval/2,3` and a `handle_info` clause that re-sends its own
      message with `Process.send_after(self(), same_message, _)`, directly or through a
      local helper function of the same module that does the send. A tuple message is
      identified by its first element; one tagged with a module (`{Mod, :tick}`,
      `{Mod, {:refresh_at, at}}`) by the module's full name (aliases resolved, `__MODULE__`
      the enclosing module) plus the atom, tuple head or nested module tag after it, so
      `{Mod, {:refresh_at, _}}` arming `{Mod, :tick}` is another message, not a re-send.
      A variable there (`{Mod, msg}`) can be any message of that module and matches all.
      A `# tick-ok: <reason>` marker exempts the flagged line: on it or in the comment
      block directly above (the shared marker grammar, `Buenzli.Credo.Common.marked?/4`). A marker
      trailing the previous code line does not count, so it never exempts a second
      timer that follows it.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)
    helpers = helper_senders(ast, aliases)

    ast
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, {helpers, aliases}))
    |> Enum.reject(&Common.marked?(lines, &1.line_no, ["tick"], previous_line: false))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # Local functions (other than handle_info) that `Process.send_after(self(), msg, _)`:
  # %{name => [message key]}.
  defp helper_senders(ast, aliases) do
    ast
    |> Credo.Code.prewalk(
      fn
        {kind, _, [head, body]} = ast, acc when kind in [:def, :defp] ->
          case {function_name(head), sent_messages(body, aliases)} do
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

  defp walk({kind, _, [head, body]} = ast, issues, issue_meta, {_helpers, aliases} = ctx)
       when kind in [:def, :defp] do
    case handled_message(head, aliases) do
      nil -> {ast, issues}
      msg -> {ast, reschedules(body, msg, ast, issues, issue_meta, ctx)}
    end
  end

  defp walk(ast, issues, issue_meta, {_helpers, aliases}) do
    if Calls.target(ast, aliases) == {":timer", :send_interval},
      do: {ast, [issue(issue_meta, ast, ":timer.send_interval polls") | issues]},
      else: {ast, issues}
  end

  defp handled_message({:when, _, [head | _]}, aliases), do: handled_message(head, aliases)

  defp handled_message({:handle_info, _, [msg, _socket]}, aliases),
    do: message_key(msg, aliases)

  defp handled_message(_, _aliases), do: nil

  defp reschedules(body, msg, def_ast, issues, issue_meta, {helpers, aliases}) do
    if Enum.any?(sent_messages(body, aliases), &same?(msg, &1)) or
         calls_sender?(body, msg, {helpers, aliases}) do
      [issue(issue_meta, def_ast, "handle_info re-sends its own message (polling)") | issues]
    else
      issues
    end
  end

  # Message keys of every `Process.send_after(self(), message, _)` in `body`.
  defp sent_messages(body, aliases) do
    body
    |> Macro.prewalk([], fn
      {_, _, [target, sent, _ms | _]} = node, acc ->
        key = message_key(sent, aliases)

        sent? =
          self_call?(target) and key != nil and
            Calls.target(node, aliases) == {"Process", :send_after}

        {node, if(sent?, do: [key | acc], else: acc)}

      node, acc ->
        {node, acc}
    end)
    |> elem(1)
  end

  # A call to a local helper that re-sends `msg`.
  defp calls_sender?(body, msg, {helpers, aliases}) do
    body
    |> Macro.prewalk(false, fn node, acc ->
      case Calls.call_of(node, aliases) do
        {:local, name, _arity, _line} ->
          {node, acc or Enum.any?(Map.get(helpers, name, []), &same?(msg, &1))}

        _ ->
          {node, acc}
      end
    end)
    |> elem(1)
  end

  defp self_call?({:self, _, _}), do: true
  defp self_call?(_), do: false

  # An atom, or a tuple identified by its first element. A tuple tagged with a module
  # (`{Mod, :tick}`, `{Mod, {:refresh_at, at}}`, `{__MODULE__, :tick}`) is identified by the
  # module's full name (resolved through the file's aliases, `__MODULE__` as the enclosing
  # module) plus the head of its second element (`head/2`): another module or another head
  # is another message.
  defp message_key(atom, _aliases) when is_atom(atom), do: atom
  defp message_key({first, second}, aliases), do: tuple_key(first, second, aliases)

  defp message_key({:{}, _, [first, second | _]}, aliases),
    do: tuple_key(first, second, aliases)

  defp message_key({:{}, _, [first | _]}, _aliases), do: {:tuple, literal(first)}
  defp message_key(_, _aliases), do: nil

  defp tuple_key(first, second, aliases) do
    case module_tag(first, aliases) do
      nil -> {:tuple, literal(first)}
      tag -> {:tuple, tag, head(second, aliases)}
    end
  end

  defp literal(atom) when is_atom(atom), do: atom
  defp literal(_), do: :other

  defp module_tag({:__aliases__, meta, parts}, aliases) when is_list(parts),
    do: {:module, Aliases.full_name(parts, aliases, meta[:line]) || inspect(parts)}

  defp module_tag({:__MODULE__, meta, ctx} = node, aliases) when is_atom(ctx),
    do: {:module, Aliases.full_name([node], aliases, meta[:line]) || "__MODULE__"}

  defp module_tag(_first, _aliases), do: nil

  # The head of a module-tagged message's second element: an atom, the first atom of a
  # tuple, or for a tuple tagged with a module `{module, head of its second element}`.
  # Anything else (a variable, a call, a map) is `:any`: it can be every message.
  defp head(atom, _aliases) when is_atom(atom), do: atom
  defp head({first, second}, aliases), do: nested_head(first, second, aliases)
  defp head({:{}, _, [first, second | _]}, aliases), do: nested_head(first, second, aliases)
  defp head({:{}, _, [first]}, _aliases) when is_atom(first), do: first
  defp head(_other, _aliases), do: :any

  defp nested_head(first, _second, _aliases) when is_atom(first), do: first

  defp nested_head(first, second, aliases) do
    case module_tag(first, aliases) do
      nil -> :any
      tag -> {tag, head(second, aliases)}
    end
  end

  # Two message keys that can name one message: equal, or one module tag whose heads match,
  # where `:any` matches every head.
  defp same?(a, a), do: true
  defp same?({:tuple, tag, h1}, {:tuple, tag, h2}), do: same_head?(h1, h2)
  defp same?(_a, _b), do: false

  defp same_head?(:any, _h), do: true
  defp same_head?(_h, :any), do: true
  defp same_head?({tag, h1}, {tag, h2}), do: same_head?(h1, h2)
  defp same_head?(h, h), do: true
  defp same_head?(_h1, _h2), do: false

  defp issue(issue_meta, {_, meta, _}, trigger) do
    format_issue(issue_meta,
      message:
        "#{trigger}: receive live data by PubSub, or add `# tick-ok: <reason>` for a local display tick.",
      trigger: trigger,
      line_no: meta[:line]
    )
  end
end

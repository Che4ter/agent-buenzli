defmodule Buenzli.Credo.InfinityNeedsReason do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      calls: [
        "GenServer.call",
        "GenServer.multi_call",
        "Task.await",
        "Task.await_many",
        "Task.yield",
        "Task.yield_many",
        "Agent.get",
        "Agent.update",
        "Agent.get_and_update",
        "GenServer.stop",
        "Supervisor.stop",
        ":gen_server.call"
      ],
      timeout_keyword: false
    ],
    explanations: [
      check: """
      A wait without a deadline (`GenServer.call(pid, msg, :infinity)`, `Task.await(task,
      :infinity)`, `Task.yield(task, :infinity)`, and the same for `GenServer.multi_call`,
      `Task.await_many`, `Task.yield_many`, `Agent.get`, `Agent.update`, `Agent.get_and_update`,
      `GenServer.stop/3`, `Supervisor.stop/3`, `:gen_server.call/3`)
      hangs its caller for good when the other side stalls (OTP-07). Each one carries an
      `# infinity-ok: <reason>` marker (`Common.marked?/3`, kind `infinity`), on the same line or
      in the comment block directly above it. A plain comment or an empty reason does not count.

      Only the timeout position is read: `GenServer.call(pid, :infinity)` sends the message
      `:infinity` and is not a wait without a deadline. A `timeout: :infinity` keyword option in
      the timeout position (or last) counts like the positional form. A variable that holds
      `:infinity` is not tracked. A piped call is read with its piped argument in place.

      `Task.async_stream` is not covered: its `timeout: :infinity` is the documented idiom for a
      bounded stream with back-pressure.

      Opt-in (`timeout_keyword: true`, off by default): a `timeout: :infinity` keyword in the
      last argument of any other call with a module name (`Repo.transaction(fun, timeout:
      :infinity)`, `__MODULE__.run(fun, timeout: :infinity)`) is flagged too;
      `Task.async_stream` and `Task.Supervisor.async_stream*` stay exempt. A bare call is not
      read: `@tag timeout: :infinity`, a function head and a macro option look the same.

      Params: `calls`, each a pattern of `Calls.call_matches?/3`, or `{pattern, index}`
      (zero-based position of the timeout argument; negative counts from the end), or
      `{pattern, index, min_arity}` (ignored below that arity). A plain pattern uses the
      built-in position of the default calls, else the last argument. Scope it with Credo's
      `files:` (runtime code; a CLI boundary such as mix tasks is usually excluded).
      """,
      params: [
        calls: "Calls whose `:infinity` timeout argument needs a reason, see above.",
        timeout_keyword:
          "Also flag a `timeout: :infinity` keyword of any call with a module name (default false)."
      ]
    ]

  # Per call, `{timeout index (zero-based), arity}` for each arity that has a timeout argument
  # (a form whose timeout is defaulted at another arity is not listed: `Agent.get/4` takes
  # `(agent, module, fun, args)` and has none).
  @positions %{
    "GenServer.call" => [{2, 3}],
    "GenServer.multi_call" => [{3, 4}],
    "Task.await" => [{1, 2}],
    "Task.await_many" => [{1, 2}],
    "Task.yield" => [{1, 2}],
    "Task.yield_many" => [{1, 2}],
    "Agent.get" => [{2, 3}, {4, 5}],
    "Agent.update" => [{2, 3}, {4, 5}],
    "Agent.get_and_update" => [{2, 3}, {4, 5}],
    "GenServer.stop" => [{2, 3}],
    "Supervisor.stop" => [{2, 3}],
    ":gen_server.call" => [{2, 3}]
  }

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    calls = Params.get(params, :calls, __MODULE__)
    keyword? = Params.get(params, :timeout_keyword, __MODULE__) == true
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    ast = source_file |> SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)

    {_ast, hits} =
      Macro.prewalk(ast, [], fn node, acc ->
        case infinity_call(node, calls, aliases) || (keyword? && keyword_call(node, aliases)) do
          hit when is_tuple(hit) -> {node, [hit | acc]}
          _none -> {node, acc}
        end
      end)

    hits
    |> Enum.uniq()
    |> Enum.reject(fn {line, _} -> Common.marked?(lines, line, ["infinity"]) end)
    |> Enum.map(fn {line, trigger} ->
      Common.issue(
        issue_meta,
        __MODULE__,
        "OTP-07: #{trigger} with :infinity needs `# infinity-ok: <reason>` saying why no deadline is safe",
        line,
        trigger
      )
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp infinity_call({_, _, args} = node, calls, aliases) when is_list(args) do
    with {:remote, mod, fun, _arity, line} when is_binary(mod) <- Calls.named_call(node, aliases),
         spec when not is_nil(spec) <- spec(mod, fun, calls),
         arg when not is_nil(arg) <- timeout_arg(args, spec),
         true <- infinity_arg?(arg) do
      {line, "#{mod}.#{fun}"}
    else
      _ -> nil
    end
  end

  defp infinity_call(_node, _calls, _aliases), do: nil

  @stream_calls ["Task.async_stream", "Task.Supervisor.async_stream*"]

  # Any `Mod.fun` call whose last argument is a keyword list with `timeout: :infinity`.
  defp keyword_call({_, _, [_ | _] = args} = node, aliases) do
    with true <- infinity_arg?(List.last(args)),
         {:remote, mod, fun, _arity, line} <- Calls.named_call(node, aliases),
         false <- Calls.call_matches?(mod, fun, @stream_calls) do
      {line, "#{mod}.#{fun}"}
    else
      _ -> nil
    end
  end

  defp keyword_call(_node, _aliases), do: nil

  # The position specs of the first configured call that matches: `{index, arity}` (exactly
  # that arity) or `{index, {:min, arity}}` (from a configured param).
  defp spec(mod, fun, calls) do
    Enum.find_value(calls, fn
      {pattern, index} ->
        if Calls.call_matches?(mod, fun, [pattern]), do: [{index, {:min, 0}}]

      {pattern, index, min} ->
        if Calls.call_matches?(mod, fun, [pattern]), do: [{index, {:min, min}}]

      pattern ->
        if Calls.call_matches?(mod, fun, [pattern]),
          do: Map.get(@positions, pattern, [{-1, {:min, 0}}])
    end)
  end

  defp timeout_arg(args, specs) do
    arity = length(args)

    Enum.find_value(specs, fn
      {index, {:min, min}} when arity >= min -> arg_at(args, index)
      {index, ^arity} -> arg_at(args, index)
      _ -> nil
    end)
  end

  defp arg_at(args, index) do
    index = if index < 0, do: length(args) + index, else: index
    if index >= 0, do: Enum.at(args, index)
  end

  # A literal `:infinity`, or a `timeout: :infinity` keyword in an options list.
  defp infinity_arg?(:infinity), do: true

  defp infinity_arg?(opts) when is_list(opts),
    do: Keyword.keyword?(opts) and opts[:timeout] == :infinity

  defp infinity_arg?(_), do: false
end

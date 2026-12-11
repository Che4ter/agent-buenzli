defmodule Buenzli.Credo.NoRawErrorNearLogger do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      describe: "the project's error-kind helper",
      describers: ["MyApp.ErrorText.*"]
    ],
    explanations: [
      check: """
      Extends `Buenzli.Credo.NoRawErrorInLogger`, which flags
      `Exception.message/1` and `inspect(reason)` written inside a `Logger` call, to
      the forms it misses: the message bound to a variable first
      (`msg = Exception.message(e); Logger.error(msg)`), and a rescued exception
      interpolated or inspected in a Logger argument (`Logger.error("\#{e}")`,
      `inspect(err)` where `err` was bound by `rescue err ->`). A database
      exception carries row data (a constraint `detail`, parameters).

      Flags `Exception.message/1` anywhere in a function that also calls `Logger.*`
      (except inside the Logger call itself, which NoRawErrorInLogger reports), and a
      rescued variable used inside a Logger call's arguments.
      A rescued variable passed to a safe describer (`describers:`, e.g. a
      `defdelegate` of `ErrorText.describe_error/1` in another module) is fine.
      Marker: `# raw-error-ok: <reason>`.
      """,
      params: [
        describe:
          "The safe describer the message points to (default: the project's error-kind helper); name your own, such as `MyApp.ErrorText.describe_error/1`.",
        describers: "Safe describer calls (\"Mod.fun\", \"Mod.*\"), delegates included."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @levels [:debug, :info, :notice, :warning, :warn, :error, :critical, :alert, :emergency, :log]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    describe = Params.get(params, :describe, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    safe = {Aliases.aliases(ast), Params.get(params, :describers, __MODULE__)}

    issues =
      for {_key, clauses} <- Calls.functions(ast),
          clause <- clauses,
          logger_calls = logger_calls(clause.body),
          logger_calls != [],
          {trigger, line} <-
            bound_messages(clause.body) ++ rescued_in_logger(clause.body, logger_calls, safe),
          not Common.marked?(lines, line, ["raw-error"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{trigger} near a Logger call can print row data: log #{describe} instead.",
          line,
          trigger
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp logger_calls(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {{:., _, [{:__aliases__, _, [:Logger]}, level]}, _, args} = node, acc
        when level in @levels and is_list(args) ->
          {node, [args | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  # Exception.message outside any Logger call (inside one, NoRawErrorInLogger reports it).
  defp bound_messages(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {{:., _, [{:__aliases__, _, [:Logger]}, level]}, _, _}, acc when level in @levels ->
          {:skip, acc}

        {{:., _, [{:__aliases__, _, [:Exception]}, :message]}, meta, _} = node, acc ->
          {node, [{"Exception.message", meta[:line]} | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp rescued_in_logger(body, logger_calls, safe) do
    rescued = rescued_vars(body)

    for args <- logger_calls,
        var <- rescued,
        line = var_line(args, var, safe),
        line != nil,
        do: {"the rescued `#{var}`", line}
  end

  defp rescued_vars(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {:rescue, clauses} = node, acc when is_list(clauses) ->
          vars =
            for {:->, _, [[pattern], _]} <- clauses,
                var <- rescue_var(pattern),
                do: var

          {node, vars ++ acc}

        node, acc ->
          {node, acc}
      end)

    Enum.uniq(acc)
  end

  defp rescue_var({:in, _, [{name, _, ctx}, _]}) when is_atom(name) and is_atom(ctx), do: [name]
  defp rescue_var({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: [name]
  defp rescue_var(_), do: []

  # Inside `Exception.message(...)` NoRawErrorInLogger reports it; a describer call and
  # `e.__struct__` are the safe forms.
  defp var_line(args, var, {aliases, describers}) do
    {_ast, line} =
      Macro.prewalk(args, nil, fn
        {{:., _, [{:__aliases__, _, [:Exception]}, :message]}, _, _}, acc ->
          {:skip, acc}

        {{:., _, [{:__aliases__, ameta, parts}, fun]}, _, _} = node, acc when is_atom(fun) ->
          if Calls.call_matches?(
               Aliases.full_name(parts, aliases, ameta[:line]),
               fun,
               describers
             ),
             do: {:skip, acc},
             else: {node, acc}

        {{:., _, [_, :__struct__]}, _, _}, acc ->
          {:skip, acc}

        {^var, meta, ctx} = node, nil when is_atom(ctx) ->
          {node, meta[:line]}

        node, acc ->
          {node, acc}
      end)

    line
  end
end

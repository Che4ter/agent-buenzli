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
      interpolated, formatted or inspected in a Logger argument (`Logger.error("\#{e}")`,
      `inspect(err)` where `err` was bound by `rescue err ->` or `catch kind, err ->`). A database
      exception carries row data (a constraint `detail`, parameters).

      Flags `Exception.message/1` anywhere in a function that also calls `Logger.*`
      (except inside the Logger call itself, which NoRawErrorInLogger reports), also when
      the text goes elsewhere, and a rescued variable used inside a Logger call's arguments
      (except the `inspect(error)` that NoRawErrorInLogger reports).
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
  alias Buenzli.Credo.Common.Bindings
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ErrorReason
  alias Credo.IssueMeta

  @levels [:debug, :info, :notice, :warning, :warn, :error, :critical, :alert, :emergency, :log]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    describe = Params.get(params, :describe, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)

    {ast, bindings} =
      source_file |> Credo.SourceFile.ast() |> Calls.unpipe() |> Bindings.resolve()

    aliases = Aliases.aliases(ast)
    judged = ErrorReason.judged_inspects(ast, aliases)
    safe = {aliases, Params.get(params, :describers, __MODULE__), judged, bindings}

    issues =
      for {_key, clauses} <- Calls.functions(ast),
          clause <- clauses,
          logger_calls = logger_calls(clause.body, aliases),
          logger_calls != [],
          {trigger, line} <-
            bound_messages(clause.body, aliases) ++ rescued_in_logger(clause.body, safe),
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

  defp logger_calls(body, aliases) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {_, _, args} = node, acc ->
          if logger?(node, aliases), do: {node, [args | acc]}, else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp logger?(node, aliases),
    do: match?({"Logger", level} when level in @levels, Calls.target(node, aliases))

  # Exception.message outside any Logger call (inside one, NoRawErrorInLogger reports it).
  defp bound_messages(body, aliases) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {_, meta, _} = node, acc ->
          cond do
            logger?(node, aliases) ->
              {:skip, acc}

            Calls.target(node, aliases) == {"Exception", :message} ->
              {node, [{"Exception.message", meta[:line]} | acc]}

            true ->
              {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp rescued_in_logger(body, {aliases, _describers, _judged, bindings} = safe) do
    for {how, {:->, _, [patterns, clause_body]} = clause} <- raise_clauses(body),
        var <- raised_var(patterns),
        not ErrorReason.atom_bound?([clause], var),
        held = held(bindings, elem(var, 0)),
        args <- logger_calls(clause_body, aliases),
        line = var_line(args, held, safe),
        line != nil,
        do: {"the #{how} `#{elem(var, 0)}`", line}
  end

  # The bindings of `name` that may hold what was raised: all but those to a value that has nothing
  # to do with one (`e = :known`). What an `fn` gets is not known, so it counts.
  defp held(bindings, name) do
    Bindings.held(bindings, fn binding, held ->
      binding.name == name and
        (binding.value == nil or
           binding.value |> Macro.prewalker() |> Enum.any?(&(Bindings.id(&1) in held)))
    end)
  end

  defp raise_clauses(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {kind, clauses} = node, acc when kind in [:rescue, :catch] and is_list(clauses) ->
          {node,
           acc ++
             for(
               {:->, _, [_patterns, _body]} = clause <- clauses,
               do: {if(kind == :catch, do: "caught", else: "rescued"), clause}
             )}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  # `rescue error ->`, `catch reason ->` and `catch kind, reason ->`, with or without a guard.
  defp raised_var([{:when, _, parts}]), do: parts |> Enum.drop(-1) |> raised_var()
  defp raised_var(patterns), do: patterns |> List.last() |> rescue_var()

  defp rescue_var({:in, _, [var, _modules]}), do: rescue_var(var)
  defp rescue_var(var), do: if(Bindings.id(var), do: [var], else: [])

  defp safe_form?({"Exception", :message}, _describers), do: true
  defp safe_form?({mod, fun}, describers), do: Calls.call_matches?(mod, fun, describers)
  defp safe_form?(nil, _describers), do: false

  # `Exception.message(...)` and the `inspect(error)` it judges are NoRawErrorInLogger's; a describer
  # call and `e.__struct__` are the safe forms.
  defp var_line(args, held, {aliases, describers, judged, _bindings}) do
    {_ast, line} =
      Macro.prewalk(args, nil, fn
        {:inspect, meta, [arg]} = node, acc ->
          if Bindings.id(arg) in held and MapSet.member?(judged, ErrorReason.site(meta)),
            do: {:skip, acc},
            else: {node, acc}

        {{:., _, [_, fun]}, _, _} = node, acc when fun != :__struct__ ->
          if safe_form?(Calls.target(node, aliases), describers),
            do: {:skip, acc},
            else: {node, acc}

        {{:., _, [_, :__struct__]}, _, _}, acc ->
          {:skip, acc}

        {_, meta, _} = node, nil ->
          {node, if(Bindings.id(node) in held, do: meta[:line])}

        node, acc ->
          {node, acc}
      end)

    line
  end
end

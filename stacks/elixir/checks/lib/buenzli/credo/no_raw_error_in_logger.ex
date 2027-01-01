defmodule Buenzli.Credo.NoRawErrorInLogger do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A database exception or error term can carry the offending row (a
      constraint `detail`, changeset values, call arguments). A `Logger` call
      must not print `Exception.message/1`, or `inspect/1` of a bare variable named `reason`,
      `error`, `exception`, `e` or `changeset` that holds such a term: what a `rescue` or `catch`
      clause binds, the reason of an exit (`{:exit, reason}`, an `:EXIT` or `:DOWN` message) and a
      changeset. Use the project's error-kind helper (the `describe:` param names it in the
      message), which prints names and constraints only.

      The reason of any other call (`{:error, reason} ->`, a function's argument) is reported with
      `error_reasons: true` only. It can hold a response body or a changeset just as well as a
      plain `:timeout`, and the file alone does not say which: on public apps about half of these
      reports were right.

      A reason proven to be an atom by its clause passes (`{:error, reason} when
      is_atom(reason)`, `reason in [:enoent, :eacces]`, `reason = :timeout`): an atom
      carries no row data. So does a reason bound as `{:error, reason}` by a clause that matches
      only calls of a module in `safe_reason_calls:` (`case File.read(p) do {:error, reason} ->`,
      `{:error, reason} <- File.rm(p)`, or an `else` clause of a `with` whose every `<-` calls
      such a module): their reasons carry no row data (`File`: posix atoms).
      """,
      params: [
        error_reasons:
          "Report `inspect/1` of every error variable, also of the `{:error, reason}` of a call " <>
            "(default `false`). For a project that passes each reason through its describer.",
        describe:
          "What the message tells the author to use instead (default: the project's error-kind helper); name your own describer, such as `MyApp.ErrorText.describe_error/1`.",
        safe_reason_calls:
          "Modules whose `{:error, reason}` carries no row data (full names, aliases expanded; " <>
            "an entry covers the modules under it) or `{Module, :fun}` for one function. " <>
            "A module entry covers every function of the module, so a context module that " <>
            "can return a changeset or a database error is rarely a valid entry."
      ]
    ],
    param_defaults: [
      error_reasons: false,
      describe: "the project's error-kind helper",
      safe_reason_calls: ["File"]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Bindings
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ErrorReason
  alias Credo.IssueMeta

  @error_names ErrorReason.names()

  @levels [:debug, :info, :notice, :warning, :warn, :error, :critical, :alert, :emergency, :log]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    {ast, _bindings} =
      source_file |> Credo.SourceFile.ast() |> Calls.unpipe() |> Bindings.resolve()

    describe = Params.get(params, :describe, __MODULE__)
    modules = params |> Params.get(:safe_reason_calls, __MODULE__) |> ErrorReason.safe_modules!()
    all? = Params.get(params, :error_reasons, __MODULE__)
    safe = {modules, Aliases.aliases(ast), all?}

    ast
    |> ErrorReason.reduce([], &walk(&1, &2, &3, {issue_meta, safe, describe}))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({_, _, args} = node, binders, issues, {issue_meta, safe, describe}) do
    case Calls.target(node, elem(safe, 1)) do
      {"Logger", level} when level in @levels ->
        report(args, binders, issues, {issue_meta, safe, describe})

      _ ->
        issues
    end
  end

  defp walk(_ast, _binders, issues, _ctx), do: issues

  defp report(args, binders, issues, {issue_meta, safe, describe}) do
    {_args, found} = Macro.prewalk(args, [], &raw_error(&1, &2, {binders, safe}))

    Enum.reduce(found, issues, fn {trigger, line}, acc ->
      [
        format_issue(issue_meta,
          message: "#{trigger} in a Logger call: use #{describe}.",
          trigger: trigger,
          line_no: line
        )
        | acc
      ]
    end)
  end

  defp raw_error({:inspect, meta, [{name, _, vctx} = arg]} = ast, acc, ctx)
       when name in @error_names and is_atom(vctx) do
    if atom_var?(arg, ctx) or not reported?(arg, ctx),
      do: {ast, acc},
      else: {ast, [{"inspect(#{name})", meta[:line]} | acc]}
  end

  defp raw_error({_, meta, args} = ast, acc, {_binders, {_modules, aliases, _all?}} = ctx) do
    with {"Exception", :message} <- Calls.target(ast, aliases),
         false <- match?([_], args) and atom_var?(hd(args), ctx) do
      {ast, [{"Exception.message", meta[:line]} | acc]}
    else
      _ -> {ast, acc}
    end
  end

  defp raw_error(ast, acc, _ctx), do: {ast, acc}

  defp reported?({:changeset, _, _}, _ctx), do: true

  defp reported?(var, {binders, {_modules, aliases, all?}}),
    do: all? or ErrorReason.carries_values?(binders, var, aliases)

  defp atom_var?({name, _, vctx} = var, {binders, {modules, aliases, _all?}})
       when is_atom(name) and is_atom(vctx),
       do:
         ErrorReason.atom_bound?(binders, var) or
           ErrorReason.safe_bound?(binders, var, modules, aliases)

  defp atom_var?(_arg, _ctx), do: false
end

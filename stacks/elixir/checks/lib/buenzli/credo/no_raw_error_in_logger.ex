defmodule Buenzli.Credo.NoRawErrorInLogger do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A database exception or error term can carry the offending row (a
      constraint `detail`, changeset values, call arguments). A `Logger` call
      must not print `Exception.message/1` or `inspect/1` of a bare error
      variable (`reason`, `error`, `exception`, `e`, `changeset`); use
      `MyApp.ErrorText.describe_error/1`, which prints names and
      constraints only.

      A reason proven to be an atom by its clause passes (`{:error, reason} when
      is_atom(reason)`, `reason in [:enoent, :eacces]`, `reason = :timeout`): an atom
      carries no row data. So does a reason bound as `{:error, reason}` by a clause that matches
      only calls of a module in `safe_reason_calls:` (`case File.read(p) do {:error, reason} ->`,
      `{:error, reason} <- File.rm(p)`, or an `else` clause of a `with` whose every `<-` calls
      such a module): their reasons carry no row data (`File`: posix atoms).
      """,
      params: [
        safe_reason_calls:
          "Modules whose `{:error, reason}` carries no row data (full names, aliases expanded; " <>
            "an entry covers the modules under it)."
      ]
    ],
    param_defaults: [safe_reason_calls: ["File"]]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.ErrorReason
  alias Credo.IssueMeta

  # Bare variables that conventionally hold an error term.
  @error_names [:reason, :error, :exception, :e, :changeset]

  @levels [:debug, :info, :notice, :warning, :warn, :error, :critical, :alert, :emergency, :log]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    ast = Credo.SourceFile.ast(source_file)
    modules = params |> Params.get(:safe_reason_calls, __MODULE__) |> ErrorReason.safe_modules!()
    safe = {modules, Aliases.aliases(ast)}

    ast
    |> ErrorReason.reduce([], &walk(&1, &2, &3, {issue_meta, safe}))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk(
         {{:., _, [{:__aliases__, _, [:Logger]}, level]}, _, args},
         binders,
         issues,
         {issue_meta, safe}
       )
       when level in @levels do
    {_args, found} = Macro.prewalk(args, [], &raw_error(&1, &2, {binders, safe}))

    Enum.reduce(found, issues, fn {trigger, line}, acc ->
      [
        format_issue(issue_meta,
          message: "#{trigger} in a Logger call: use ErrorText.describe_error/1.",
          trigger: trigger,
          line_no: line
        )
        | acc
      ]
    end)
  end

  defp walk(_ast, _binders, issues, _ctx), do: issues

  defp raw_error(
         {{:., _, [{:__aliases__, _, [:Exception]}, :message]}, meta, [arg]} = ast,
         acc,
         ctx
       ),
       do:
         if(atom_var?(arg, ctx),
           do: {ast, acc},
           else: {ast, [{"Exception.message", meta[:line]} | acc]}
         )

  defp raw_error(
         {{:., _, [{:__aliases__, _, [:Exception]}, :message]}, meta, _} = ast,
         acc,
         _ctx
       ),
       do: {ast, [{"Exception.message", meta[:line]} | acc]}

  defp raw_error({:inspect, meta, [{name, _, vctx} = arg]} = ast, acc, ctx)
       when name in @error_names and is_atom(vctx) do
    if atom_var?(arg, ctx),
      do: {ast, acc},
      else: {ast, [{"inspect(#{name})", meta[:line]} | acc]}
  end

  defp raw_error(ast, acc, _ctx), do: {ast, acc}

  defp atom_var?({name, _, vctx}, {binders, {modules, aliases}})
       when is_atom(name) and is_atom(vctx),
       do:
         ErrorReason.atom_bound?(binders, name) or
           ErrorReason.safe_bound?(binders, name, modules, aliases)

  defp atom_var?(_arg, _ctx), do: false
end

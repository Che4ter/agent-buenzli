defmodule PhoenixGuardrails.Credo.NoRawErrorInLogger do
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
      """
    ]

  alias Credo.IssueMeta
  alias PhoenixGuardrails.Credo.Common

  # Bare variables that conventionally hold an error term.
  @error_names [:reason, :error, :exception, :e, :changeset]

  @levels [:debug, :info, :notice, :warning, :warn, :error, :critical, :alert, :emergency, :log]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({{:., _, [{:__aliases__, _, [:Logger]}, level]}, _, args} = ast, issues, issue_meta)
       when level in @levels do
    {_args, found} = Macro.prewalk(args, [], &raw_error/2)

    issues =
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

    {ast, issues}
  end

  defp walk(ast, issues, _issue_meta), do: {ast, issues}

  defp raw_error({{:., _, [{:__aliases__, _, [:Exception]}, :message]}, meta, _} = ast, acc),
    do: {ast, [{"Exception.message", meta[:line]} | acc]}

  defp raw_error({:inspect, meta, [{name, _, ctx}]} = ast, acc)
       when name in @error_names and is_atom(ctx),
       do: {ast, [{"inspect(#{name})", meta[:line]} | acc]}

  defp raw_error(ast, acc), do: {ast, acc}
end

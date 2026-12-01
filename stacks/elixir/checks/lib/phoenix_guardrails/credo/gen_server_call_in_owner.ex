defmodule PhoenixGuardrails.Credo.GenServerCallInOwner do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      `GenServer.call/cast` belongs in the module that implements the server: it
      owns the message protocol, the timeout and the `{:error, :timeout}` conversion.
      Other modules call the owner's public function.

      A module is an owner when its body has `use GenServer` or `@behaviour GenServer`.
      """
    ]

  alias Credo.IssueMeta
  alias PhoenixGuardrails.Credo.Common

  @calls [:call, :cast, :multi_call]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({:defmodule, _, [_name, [do: body]]} = ast, issues, issue_meta) do
    if owner?(body), do: {ast, issues}, else: {ast, calls(body, issue_meta) ++ issues}
  end

  defp walk(ast, issues, _issue_meta), do: {ast, issues}

  defp owner?(body) do
    {_, found?} =
      Macro.prewalk(body, false, fn
        {:defmodule, _, _}, acc -> {nil, acc}
        {:use, _, [{:__aliases__, _, [:GenServer]} | _]} = node, _ -> {node, true}
        {:@, _, [{:behaviour, _, [{:__aliases__, _, [:GenServer]}]}]} = node, _ -> {node, true}
        node, acc -> {node, acc}
      end)

    found?
  end

  defp calls(body, issue_meta) do
    {_, issues} =
      Macro.prewalk(body, [], fn
        {:defmodule, _, _}, acc ->
          {:skip, acc}

        {{:., _, [{:__aliases__, _, [:GenServer]}, fun]}, meta, _} = node, acc
        when fun in @calls ->
          {node, [issue(issue_meta, fun, meta[:line]) | acc]}

        node, acc ->
          {node, acc}
      end)

    issues
  end

  defp issue(issue_meta, fun, line) do
    format_issue(issue_meta,
      message:
        "GenServer.#{fun} outside the server's own module: call the owner's public function.",
      trigger: "GenServer.#{fun}",
      line_no: line
    )
  end
end

defmodule Buenzli.Credo.NoAliveAssert do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A test does not wait for or prove anything with `Process.alive?/1` (TEST-01): it reads
      one moment, so a process that is about to stop passes and one that is still stopping
      fails. To wait for the end, `Process.monitor/1` and `assert_receive {:DOWN, ^ref,
      :process, ^pid, _}`; to show that a process still runs, a synchronous call to it (after
      one, an `alive?` assertion adds nothing).

      Reports `assert` and `refute` on `Process.alive?/1`, also negated, compared or matched
      with `true` or `false`, and on a variable bound to it. Another condition (an `if`, a wait helper, a capture `&Process.alive?/1`) is not read.

      Scope it to the test files with Credo's `files:`.
      Marker: `# alive-ok: <reason>` above the assertion or at the end of its line, for a
      process that takes no call. A marker trailing the line before does not count.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Bindings
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @assertions [:assert, :refute]
  @comparisons [:=, :==, :===, :!=, :!==]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    {resolved, bindings} = Bindings.resolve(ast)

    for {kind, line} <- sites(resolved, {bindings, Aliases.aliases(ast)}),
        not Common.marked?(lines, line, ["alive"], previous_line: false) do
      Common.issue(
        issue_meta,
        __MODULE__,
        "TEST-01: no assertion on Process.alive?/1: to wait for the end, Process.monitor/1 " <>
          "and assert_receive {:DOWN, ...}; to show the process runs, a synchronous call to it.",
        line,
        Atom.to_string(kind)
      )
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{:assert | :refute, line}` of every assertion on `alive?`.
  defp sites(ast, ctx) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {kind, meta, [expr | _]} = node, acc when kind in @assertions ->
          if alive?(expr, ctx),
            do: {node, [{kind, meta[:line]} | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    found
  end

  # Whether the truth of `expr` is that of `Process.alive?/1`, also through a variable.
  defp alive?({not_op, _, [expr]}, ctx) when not_op in [:!, :not], do: alive?(expr, ctx)

  defp alive?({op, _, [left, right]}, ctx) when op in @comparisons do
    cond do
      is_boolean(left) -> alive?(right, ctx)
      is_boolean(right) -> alive?(left, ctx)
      true -> false
    end
  end

  defp alive?(expr, {bindings, aliases} = ctx) do
    case bindings[Bindings.id(expr)] do
      %{whole?: true, value: value} -> alive?(value, ctx)
      _other -> Calls.target(expr, aliases) == {"Process", :alive?}
    end
  end
end

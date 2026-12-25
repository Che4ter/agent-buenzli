defmodule Buenzli.Credo.NoBareGetStateSyncInTests do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [barrier: "MyApp.TestSync.settle/2"],
    explanations: [
      check: """
      A LiveView test must not synchronize with a bare `_ = :sys.get_state(view.pid)` (TEST-02).
      It waits for one message only, but a PubSub event a view relays (`send_update`) and
      coalesces (a second `send_update`) takes several hops; under load the assertion then runs
      before the update lands. Use the project's barrier helper (`barrier:`), which waits
      several hops, or `assert_receive`/`render_async/2`.

      One hop is enough when the test says so: `# one-hop-ok: <reason>` on the line or in the
      comment block above (the flow is one message to the view itself, nothing relayed).

      Only a discarded result on a `.pid` field is reported (`_ = …`, `_state = …`, a bare statement, a pipe
      `view.pid |> :sys.get_state()`); the last expression of a block is its value (a helper's return, an
      `fn` result) and is not reported, except at the end of a `test`/`setup` body; reading the state
      (`:sys.get_state(pid).field`) is NoStatePeek's rule (TEST-03).

      Params: `barrier` (the helper named in the message). Scope the check to the test files
      with Credo's `files:`.
      """,
      params: [barrier: "The barrier helper the message names (`Mod.fun/arity`)."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    barrier = Params.get(params, :barrier, __MODULE__)
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)

    ast = source_file |> SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)

    {_ast, issues} =
      Macro.prewalk(ast, [], fn node, acc ->
        new =
          for expr <- discarded(node),
              line = view_get_state_line(expr, aliases),
              not Common.marked?(lines, line, ["one-hop"]),
              do: issue(issue_meta, line, barrier)

        {node, new ++ acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # The expressions whose value is thrown away: `_ = x` and `_name = x`, every statement of a
  # block but the last (that is the block's value: a helper's return, an `fn`'s result), and
  # the last expression of a `test`/`setup` body (its value is dropped by ExUnit).
  defp discarded({:=, _, [{name, _, ctx}, expr]}) when is_atom(name) and is_atom(ctx) do
    if name |> Atom.to_string() |> String.starts_with?("_"), do: [expr], else: []
  end

  defp discarded({:__block__, _, exprs}) when is_list(exprs), do: Enum.drop(exprs, -1)

  defp discarded({kind, _, args}) when kind in [:test, :setup] and is_list(args) do
    case List.last(args) do
      [do: {:__block__, _, exprs}] when is_list(exprs) -> Enum.take(exprs, -1)
      [do: expr] -> [expr]
      _ -> []
    end
  end

  defp discarded(_node), do: []

  # `:sys.get_state(x.pid)` (the pipe form is unpiped before the walk).
  defp view_get_state_line({_, meta, [{{:., _, [_, :pid]}, _, []}]} = expr, aliases) do
    if Calls.target(expr, aliases) == {":sys", :get_state}, do: meta[:line]
  end

  defp view_get_state_line(_expr, _aliases), do: nil

  defp issue(issue_meta, line, barrier) do
    Common.issue(
      issue_meta,
      __MODULE__,
      "TEST-02: sync a LiveView with #{barrier}, not a bare :sys.get_state: " <>
        "relayed updates take several hops",
      line,
      ":sys.get_state"
    )
  end
end

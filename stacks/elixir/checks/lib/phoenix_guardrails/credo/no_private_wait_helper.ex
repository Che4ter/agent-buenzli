defmodule PhoenixGuardrails.Credo.NoPrivateWaitHelper do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      names: ["wait_until", "eventually", "wait_for_*", "await_*", "poll_*", "retry_until*"],
      helper: "MyApp.TestWait.until/2"
    ],
    explanations: [
      check: """
      Tests wait on events (monitors, `assert_receive`, PubSub), never by polling.
      Where a wait is unavoidable it uses the one shared helper (`helper:`) with its
      budget, not a private copy with its own sleep and a 0.5 s budget.

      Flags a `defp`/`def` named like `names:` (`*` is a suffix wildcard) in the
      test files in scope (configure: `test/`, excluding `test/support/`). A function
      whose every clause calls the shared helper is a named wrapper of it, not a copy,
      and is fine. Marker: `# wait-ok: <reason>`.
      """,
      params: [names: "Function names (\"prefix_*\" wildcards).", helper: "The shared helper."]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    names = Params.get(params, :names, __MODULE__)
    helper = Params.get(params, :helper, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    {helper_mod, helper_fun} = helper_name(helper)

    issues =
      for {{name, _arity}, [clause | _] = clauses} <- Calls.functions(ast),
          wait_name?(name, names),
          not Enum.all?(clauses, &calls?(&1.body, aliases, helper_mod, helper_fun)),
          not Common.marked?(lines, clause.line, ["wait"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "private wait helper #{name}: wait on a message, or use #{helper}.",
          clause.line,
          "#{name}"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp wait_name?(name, names) do
    text = Atom.to_string(name)

    Enum.any?(names, fn pattern ->
      if String.ends_with?(pattern, "*"),
        do: String.starts_with?(text, String.trim_trailing(pattern, "*")),
        else: text == pattern
    end)
  end

  defp helper_name(helper) do
    [mod_fun | _] = String.split(helper, "/")
    {mod, [fun]} = mod_fun |> String.split(".") |> Enum.split(-1)
    {Enum.join(mod, "."), String.to_atom(fun)}
  end

  defp calls?(body, aliases, mod, fun) do
    {_ast, found} =
      Macro.prewalk(body, false, fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, ^mod, ^fun, _arity, _line} -> {node, true}
          _ -> {node, acc}
        end
      end)

    found
  end
end

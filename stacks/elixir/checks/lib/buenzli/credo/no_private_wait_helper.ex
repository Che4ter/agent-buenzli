defmodule Buenzli.Credo.NoPrivateWaitHelper do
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
      test files in scope (configure: `test/`, excluding `test/support/`) that polls:
      it sleeps (`Process.sleep`, `:timer.sleep`, a `receive` with only an `after`),
      or it loops (calls itself, also through other local functions, or takes a
      `Stream` generator) without waiting on a message (`assert_receive`, a `receive`
      with a clause). Local functions it calls count. A helper that makes a
      synchronous call, a `:sys.get_state` barrier or one `receive` is fine, and so
      is a named wrapper of the shared helper (every clause calls it). Marker:
      `# wait-ok: <reason>`.
      """,
      params: [names: "Function names (\"prefix_*\" wildcards).", helper: "The shared helper."]
    ]

  @sleeps [{"Process", :sleep}, {":timer", :sleep}]
  @generators for fun <- [:repeatedly, :iterate, :cycle, :interval], do: {"Stream", fun}

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    names = Params.get(params, :names, __MODULE__)
    helper = Params.get(params, :helper, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    funs = Calls.functions(ast)
    aliases = Aliases.aliases(ast)
    {helper_mod, helper_fun} = helper_name(helper)

    issues =
      for {{name, _arity} = key, [clause | _] = clauses} <- funs,
          wait_name?(name, names),
          not Enum.all?(clauses, &calls?(&1.body, aliases, helper_mod, helper_fun)),
          polls?(key, funs, aliases),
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
        case Calls.named_call(node, aliases) do
          {:remote, ^mod, ^fun, _arity, _line} -> {node, true}
          _ -> {node, acc}
        end
      end)

    found
  end

  # A sleep, or a loop that no message drives: `key` and every local function it reaches.
  defp polls?(key, funs, aliases) do
    reached = reach([key], funs, aliases)
    bodies = Enum.flat_map(reached, &bodies(funs, &1))

    any_node?(bodies, &sleep?(&1, aliases)) or
      (loops?(reached, bodies, funs, aliases) and not any_node?(bodies, &message_wait?/1))
  end

  defp loops?(reached, bodies, funs, aliases) do
    any_node?(bodies, &(Calls.target(&1, aliases) in @generators)) or
      Enum.any?(reached, &(&1 in reach(callees(funs, &1, aliases), funs, aliases)))
  end

  defp reach(keys, funs, aliases, seen \\ MapSet.new())
  defp reach([], _funs, _aliases, seen), do: seen

  defp reach([key | rest], funs, aliases, seen) do
    if MapSet.member?(seen, key),
      do: reach(rest, funs, aliases, seen),
      else: reach(callees(funs, key, aliases) ++ rest, funs, aliases, MapSet.put(seen, key))
  end

  defp callees(funs, key, aliases) do
    for body <- bodies(funs, key),
        {:local, name, arity, _line} <- Calls.reached_calls(body, %{}, aliases),
        callee <- Calls.reachable(funs, name, arity),
        do: callee
  end

  defp bodies(funs, key), do: Enum.map(Map.fetch!(funs, key), &Calls.unpipe(&1.body))

  defp any_node?(bodies, match?) do
    {_ast, found} = Macro.prewalk(bodies, false, &{&1, &2 or match?.(&1)})
    found
  end

  # `sleep(:infinity)` parks a process and waits for nothing (TEST-01).
  defp sleep?({:receive, _, [[do: {:__block__, _, []}, after: [{:->, _, [[time], _]}]]]}, _),
    do: time != :infinity

  defp sleep?({_, _, args} = node, aliases),
    do: Calls.target(node, aliases) in @sleeps and args != [:infinity]

  defp sleep?(_node, _aliases), do: false

  defp message_wait?({:assert_receive, _, args}), do: is_list(args)
  defp message_wait?({:receive, _, args}), do: is_list(args)
  defp message_wait?(_node), do: false
end

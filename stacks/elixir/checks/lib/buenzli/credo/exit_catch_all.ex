defmodule Buenzli.Credo.ExitCatchAll do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A `GenServer.call` wrapper in the server's own module turns every exit into a
      tagged error, so callers never crash on a dead, restarting or slow server.
      Catching only `:noproc` and `:timeout` lets `{:shutdown, _}`, `:killed` or a
      crash reason of the callee through.

      In a module with `use GenServer` (or `@behaviour GenServer`), every
      `GenServer.call` must sit inside a `try` (or a function-level `catch`) with a
      clause `:exit, _` / `:exit, reason` without a guard (or `kind, reason`).
      Marker: `# exit-ok: <reason>` (a call that may crash the caller by design,
      such as a test-only helper).
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    found =
      for body <- Calls.module_bodies(ast), owner?(body, aliases), reduce: [] do
        acc ->
          {_ast, {_protected, lines}} = Macro.prewalk(body, {0, []}, &walk(&1, &2, aliases))
          lines ++ acc
      end

    issues =
      for line <- Enum.uniq(found),
          not Common.marked?(lines, line, ["exit"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "GenServer.call without a catch-all `:exit, _` clause around it: turn every exit into `{:error, _}` in the owner's wrapper.",
          line,
          "GenServer.call"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # A protected body is replaced by a marker node so its calls are not seen.
  defp walk({kind, meta, [head, body]}, acc, _aliases)
       when kind in [:def, :defp] and is_list(body) do
    if catches_all_exits?(Keyword.get(body, :catch)),
      do: {{kind, meta, [head, Keyword.delete(body, :do)]}, acc},
      else: {{kind, meta, [head, body]}, acc}
  end

  defp walk({:try, meta, [opts]}, acc, _aliases) when is_list(opts) do
    if catches_all_exits?(Keyword.get(opts, :catch)),
      do: {{:try, meta, [Keyword.delete(opts, :do)]}, acc},
      else: {{:try, meta, [opts]}, acc}
  end

  defp walk({_, meta, _} = node, {p, found} = acc, aliases) do
    if Calls.target(node, aliases) == {"GenServer", :call},
      do: {node, {p, [meta[:line] | found]}},
      else: {node, acc}
  end

  defp walk(node, acc, _aliases), do: {node, acc}

  defp catches_all_exits?(clauses) when is_list(clauses) do
    Enum.any?(clauses, fn
      {:->, _, [[:exit, pattern], _body]} -> var?(pattern)
      {:->, _, [[kind, pattern], _body]} -> var?(kind) and var?(pattern)
      _ -> false
    end)
  end

  defp catches_all_exits?(_), do: false

  defp var?({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: true
  defp var?(_), do: false

  defp owner?(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:defmodule, _, _}, acc ->
          {nil, acc}

        {:use, _, [mod | _]} = node, acc ->
          {node, acc or Calls.module_name(mod, aliases) == "GenServer"}

        {:@, _, [{:behaviour, _, [mod]}]} = node, acc ->
          {node, acc or Calls.module_name(mod, aliases) == "GenServer"}

        node, acc ->
          {node, acc}
      end)

    found
  end
end

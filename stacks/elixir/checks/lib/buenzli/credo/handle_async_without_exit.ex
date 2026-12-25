defmodule Buenzli.Credo.HandleAsyncWithoutExit do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A `start_async/3` task that raises or is killed calls `handle_async/3` with
      `{:exit, reason}` (Phoenix.LiveView, `handle_async/3`). Without a clause for it the
      LiveView crashes, and a loading state never ends (LV-05).

      In a module with `use ..., :live_view` or `:live_component` (or `use Phoenix.LiveView`
      or `Phoenix.LiveComponent`), each task name of the `handle_async/3` clauses needs a
      clause that takes `{:exit, _}`: that pattern, a variable or `_` as the result, or
      such a clause for any name (`handle_async(_name, {:exit, _}, socket)`). Tuple names
      are compared by their first element. One issue per name, on its first clause. Any
      `{:exit, _}` pattern counts, also a narrower one, and a guard is not read. Clauses a
      `use` injects or a `quote` builds are not seen.
      Marker: `# async-exit-ok: <reason>` above the first clause of the name.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @live [:live_view, :live_component, :"Phoenix.LiveView", :"Phoenix.LiveComponent"]

  # `__MODULE__` has the AST shape of a variable and matches one module only.
  defguardp is_variable(name, context)
            when is_atom(name) and is_atom(context) and name != :__MODULE__

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    issues =
      for body <- Calls.module_bodies(ast),
          # quoted code belongs to the module that expands it
          own = Calls.own_body(body, [:quote]),
          Calls.uses?(own, @live, aliases),
          {name, line} <- uncovered(clauses(own)),
          not Common.marked?(lines, line, ["async-exit"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "LV-05: handle_async/3 for #{name} has no `{:exit, reason}` clause: " <>
            "a task that raises or is killed crashes the LiveView.",
          line,
          "handle_async"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp clauses(body) do
    {_ast, found} =
      Macro.prewalk(body, [], fn
        {:def, meta, [head, _body]} = node, acc ->
          case strip_guard(head) do
            {:handle_async, _, [name, result, _socket]} ->
              clause = %{
                line: meta[:line],
                key: key(name),
                name: name,
                exit?: takes_exit?(result)
              }

              {node, [clause | acc]}

            _ ->
              {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(found)
  end

  defp strip_guard({:when, _, [head, _guard]}), do: head
  defp strip_guard(head), do: head

  # `{printed name, line of its first clause}` of every name no clause takes `{:exit, _}` for.
  defp uncovered(clauses) do
    covered = for %{exit?: true, key: key} <- clauses, do: key

    for %{key: key} = clause <- Enum.uniq_by(clauses, & &1.key),
        not Enum.any?(covered, &covers?(&1, key)),
        do: {Macro.to_string(clause.name), clause.line}
  end

  defp covers?(:any, _key), do: true
  defp covers?({:tuple, :any}, {:tuple, _}), do: true
  defp covers?(covered, key), do: covered == key

  # What a name pattern stands for: `:any` (a variable), `{:tuple, tag}` by the first
  # element (`:any` for a variable one), else the pattern with its variables blanked.
  defp key({:=, _, [left, right]}) do
    case key(left) do
      :any -> key(right)
      found -> found
    end
  end

  defp key({first, _second}), do: {:tuple, key(first)}
  defp key({:{}, _, [first | _]}), do: {:tuple, key(first)}
  defp key({name, _, ctx}) when is_variable(name, ctx), do: :any
  defp key(pattern), do: Macro.prewalk(pattern, &blank/1)

  # `@name` is a module attribute, not a variable.
  defp blank({:@, _, [{name, _, _}]}), do: {:attribute, name}
  defp blank({name, _, ctx}) when is_variable(name, ctx), do: :_
  defp blank({form, _, args}), do: {form, [], args}
  defp blank(node), do: node

  # A match (`{:ok, _} = result`) takes `{:exit, _}` only when both sides do.
  defp takes_exit?({:=, _, [left, right]}), do: takes_exit?(left) and takes_exit?(right)
  defp takes_exit?({tag, _reason}), do: tag == :exit or var?(tag)
  defp takes_exit?(pattern), do: var?(pattern)

  defp var?({name, _, ctx}) when is_variable(name, ctx), do: true
  defp var?(_), do: false
end

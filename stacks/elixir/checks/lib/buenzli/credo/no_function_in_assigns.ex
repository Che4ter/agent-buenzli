defmodule Buenzli.Credo.NoFunctionInAssigns do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A closure in an assign is never equal to its previous value, so change tracking
      re-renders everything that reads it on every update, and it cannot be sent to
      a component as data. Assign data; let the component send a message or call a
      named function.

      An `fn` that captures no variable (every variable it uses is bound inside it) is the same
      value on every render and is not flagged. So is one that captures only constants: locals
      the function binds with nothing but `name = <literal>` or `name = @attribute`.

      An assign call that is itself the body of a capture (`&assign(socket, :k, &1)`) stores the
      capture argument, not a function, and is not flagged.

      Flags `assign/3` whose value is an `fn` or a capture `&...`, and `assign/2`
      with a keyword list or map literal containing one. The initializer of
      `assign_new/3` and the updater of `update/3` are fine.
      Marker: `# fn-assign-ok: <reason>`.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Bindings
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    {ast, bindings} =
      source_file |> Credo.SourceFile.ast() |> Calls.unpipe() |> Bindings.resolve()

    constants = Bindings.held(bindings, &(&1.whole? and constant?(&1.value, &2)))

    {_ast, issues} =
      Macro.prewalk(ast, [], fn node, acc ->
        found =
          for {key, value, line} <- assign_values(node),
              function?(value, constants),
              not Common.marked?(lines, line, ["fn-assign"]) do
            Common.issue(
              issue_meta,
              __MODULE__,
              "assign :#{key} stores a function: assign data, never closures.",
              line,
              to_string(key)
            )
          end

        {node, found ++ acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # A name bound in any other way (an argument, a part of a value, a computed value) may differ
  # between renders; one without a value is an argument.
  defp constant?(nil, _constants), do: false
  defp constant?({:@, _, [_attribute]}, _constants), do: true

  defp constant?(value, constants),
    do: Bindings.id(value) in constants or Macro.quoted_literal?(value)

  defp assign_values({:assign, meta, [_socket, key, value]}) when is_atom(key),
    do: [{key, value, meta[:line]}]

  defp assign_values({:assign, meta, [_socket, kw]}) when is_list(kw),
    do: for({k, v} <- kw, is_atom(k), do: {k, v, meta[:line]})

  defp assign_values({:assign, meta, [_socket, {:%{}, _, kv}]}),
    do: for({k, v} <- kv, is_atom(k), do: {k, v, meta[:line]})

  defp assign_values(_), do: []

  # An `fn` captures when it uses a variable that it does not bind itself.
  defp function?({:fn, _, _} = fun, constants),
    do: fun |> Bindings.free() |> Enum.any?(&(Bindings.id(&1) not in constants))

  # `&1` is the argument of an enclosing capture (`&assign(socket, :k, &1)`), not a function.
  defp function?({:&, _, [n]}, _constants) when is_integer(n), do: false
  defp function?({:&, _, _}, _constants), do: true
  defp function?(_value, _constants), do: false
end

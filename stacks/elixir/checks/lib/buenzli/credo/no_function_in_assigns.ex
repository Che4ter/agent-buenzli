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
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    {_ast, {_constants, issues}} =
      source_file
      |> Credo.SourceFile.ast()
      |> Calls.unpipe()
      |> Macro.traverse(
        {MapSet.new(), []},
        fn node, {constants, acc} ->
          constants = enter(node, constants)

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

          {node, {constants, found ++ acc}}
        end,
        fn node, {constants, acc} -> {node, {leave(node, constants), acc}} end
      )

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # The constant locals of the `def` the walk is in; none outside of one.
  defp enter({kind, _, [head, body]}, _outer) when kind in [:def, :defp],
    do: constants(head, body)

  defp enter(_node, constants), do: constants

  defp leave({kind, _, [_head, _body]}, _constants) when kind in [:def, :defp], do: MapSet.new()
  defp leave(_node, constants), do: constants

  # A name bound in any other way anywhere in the clause (head, pattern, `->`, `<-`, a computed
  # value) may differ between renders.
  defp constants(head, body) do
    {_ast, {constant, other}} =
      Macro.prewalk(body, {[], bound_vars(head)}, fn
        {:=, _, [{name, _, ctx}, value]} = node, {constant, other}
        when is_atom(name) and is_atom(ctx) ->
          if constant?(value),
            do: {node, {[name | constant], other}},
            else: {node, {constant, [name | other]}}

        node, {constant, other} ->
          {_node, bound} = collect_bound(node, [])
          {node, {constant, bound ++ other}}
      end)

    MapSet.difference(MapSet.new(constant), MapSet.new(other))
  end

  defp constant?({:@, _, [_attribute]}), do: true
  defp constant?(value), do: Macro.quoted_literal?(value)

  defp assign_values({:assign, meta, [_socket, key, value]}) when is_atom(key),
    do: [{key, value, meta[:line]}]

  defp assign_values({:assign, meta, [_socket, kw]}) when is_list(kw),
    do: for({k, v} <- kw, is_atom(k), do: {k, v, meta[:line]})

  defp assign_values({:assign, meta, [_socket, {:%{}, _, kv}]}),
    do: for({k, v} <- kv, is_atom(k), do: {k, v, meta[:line]})

  defp assign_values(_), do: []

  defp function?({:fn, _, clauses}, constants), do: captures?(clauses, constants)
  # `&1` is the argument of an enclosing capture (`&assign(socket, :k, &1)`), not a function.
  defp function?({:&, _, [n]}, _constants) when is_integer(n), do: false
  defp function?({:&, _, _}, _constants), do: true
  defp function?(_value, _constants), do: false

  # An `fn` captures when it uses a variable that its own clauses do not bind: not in a clause
  # head, not on the left of `=` or `<-`.
  defp captures?(clauses, constants) do
    Enum.any?(clauses, fn
      {:->, _, [head, body]} ->
        Enum.any?(free_vars(head, body), &(not MapSet.member?(constants, &1)))

      _ ->
        true
    end)
  end

  defp free_vars(head, body) do
    {_, inner} = Macro.prewalk(body, [], &collect_bound/2)
    bound = MapSet.new(bound_vars(head_patterns(head)) ++ inner)

    [head, body] |> used_vars() |> Enum.reject(&MapSet.member?(bound, &1))
  end

  defp head_patterns([{:when, _, args}]), do: Enum.drop(args, -1)
  defp head_patterns(head), do: head

  defp collect_bound({op, _, [lhs, _rhs]} = node, acc) when op in [:=, :<-],
    do: {node, bound_vars(lhs) ++ acc}

  defp collect_bound({:->, _, [head, _body]} = node, acc) when is_list(head),
    do: {node, bound_vars(head_patterns(head)) ++ acc}

  defp collect_bound(node, acc), do: {node, acc}

  # Variables a pattern binds (a pinned variable is a use, not a binding).
  defp bound_vars(pattern) do
    {_, found} =
      Macro.prewalk(pattern, [], fn
        {:^, _, _}, acc -> {nil, acc}
        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) -> {node, [name | acc]}
        node, acc -> {node, acc}
      end)

    found
  end

  defp used_vars(ast) do
    {_, found} =
      Macro.prewalk(ast, [], fn
        {:@, _, _}, acc ->
          {nil, acc}

        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) ->
          if String.starts_with?(Atom.to_string(name), "__"),
            do: {node, acc},
            else: {node, [name | acc]}

        node, acc ->
          {node, acc}
      end)

    found
  end
end

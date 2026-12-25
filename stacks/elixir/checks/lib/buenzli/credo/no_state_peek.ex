defmodule Buenzli.Credo.NoStatePeek do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [marker_aliases: [], follow_helpers: true],
    explanations: [
      check: """
      A test asserts through the public interface (a context call, the rendered view,
      a received message), never on a process's private state: `:sys.get_state/1`
      field access couples the test to the implementation, so a refactor breaks it
      and a real regression can pass.

      Flags `:sys.get_state(x).field`, `%{field: _} = :sys.get_state(x)` and
      `:sys.get_state(x)` piped into `Map.get`/`Map.fetch!`/`get_in`. Also tracks a
      variable bound to the state (`state = :sys.get_state(x)`, also through `then/2`)
      within one `def`/`defp`/`test`/`setup` body: `state.field`, `state[:k]`,
      `Map.get(state, ...)`, `get_in(state, ...)` and `%{...} = state` are peeks on the
      use line. Passing the state whole to a helper is not.
      `follow_helpers: true` (the default; `false` turns it off) also counts a call of a
      local function whose last expression is a bare `:sys.get_state/1,2` as a peek at
      the call site (the helper definition itself is reported as before). A marked
      helper (`# state-peek-ok:` on its definition) covers its callers.
      Marker (on the binding line or the use line): `# state-peek-ok: <reason>` (e.g. a
      socket-size budget test); a project's older spelling (say `# internal: <reason>`) is
      accepted when listed in `marker_aliases:` (empty by default).
      """,
      params: [
        marker_aliases: "Legacy marker names read like `state-peek-ok` (default none).",
        follow_helpers: "Follow calls of a local get_state helper (default true)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    marker_aliases = Params.get(params, :marker_aliases, __MODULE__)

    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()

    aliases = Aliases.aliases(ast)

    ast =
      if Params.get(params, :follow_helpers, __MODULE__),
        do: follow(ast, lines, {marker_aliases, aliases}),
        else: ast

    direct = for line <- peek_lines(ast, &peek(&1, aliases)), do: line
    tracked = tracked_peek_lines(ast, lines, {marker_aliases, aliases})

    (direct ++ tracked)
    |> Enum.reject(&Common.marked?(lines, &1, ["state-peek"], aliases: marker_aliases))
    |> Enum.map(fn line ->
      Common.issue(
        issue_meta,
        __MODULE__,
        "test reads private process state (:sys.get_state): assert through the public interface.",
        line,
        ":sys.get_state"
      )
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp follow(ast, lines, {_, aliases} = names) do
    helpers = state_helpers(ast, lines, names)

    if Enum.empty?(helpers),
      do: ast,
      else: inline_state_helpers(ast, helpers, Calls.functions(ast), aliases)
  end

  # {name, arity} of the module's functions whose last expression is a bare
  # :sys.get_state call; a marked helper is left out (its marker covers its callers).
  defp state_helpers(ast, lines, {marker_aliases, aliases}) do
    {_ast, acc} =
      Macro.prewalk(ast, MapSet.new(), fn
        {form, meta, [head, [{:do, body} | _]]} = node, acc when form in [:def, :defp] ->
          with {name, args} <- head_name(head),
               true <- get_state?(last_expression(body), aliases),
               false <-
                 Common.marked?(lines, meta[:line], ["state-peek"], aliases: marker_aliases) do
            {node, MapSet.put(acc, {name, length(args)})}
          else
            _ -> {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp head_name({:when, _, [head | _]}), do: head_name(head)
  defp head_name({name, _, args}) when is_atom(name) and is_list(args), do: {name, args}
  defp head_name(_head), do: nil

  defp last_expression({:__block__, _, [_ | _] = exprs}), do: List.last(exprs)
  defp last_expression(expr), do: expr

  # Calls of a state-returning helper are rewritten to the :sys.get_state call they
  # return, so every read pattern below sees them.
  defp inline_state_helpers(ast, helpers, funs, aliases) do
    Macro.postwalk(ast, fn
      {call, meta, args} = node when call != :& and is_list(args) ->
        with {:local, name, arity, _line} <- Calls.call_of(node, aliases),
             true <- Enum.any?(Calls.reachable(funs, name, arity), &MapSet.member?(helpers, &1)) do
          {{:., meta, [:sys, :get_state]}, meta, args}
        else
          _ -> node
        end

      node ->
        node
    end)
  end

  defp peek_lines(ast, fun) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn node, acc ->
        case fun.(node) do
          nil -> {node, acc}
          line -> {node, [line | acc]}
        end
      end)

    acc
  end

  # Variables bound to the state in one function body, and the lines that read them.
  # A marked binding line exempts every use of that variable.
  defp tracked_peek_lines(ast, lines, {marker_aliases, aliases}) do
    ast
    |> function_bodies()
    |> Enum.flat_map(fn body ->
      body
      |> bindings(aliases)
      |> Enum.reject(fn {_name, line} ->
        Common.marked?(lines, line, ["state-peek"], aliases: marker_aliases)
      end)
      |> Enum.flat_map(fn {name, _line} -> peek_lines(body, &var_peek(&1, name, aliases)) end)
    end)
  end

  @function_forms [:def, :defp, :test, :setup, :setup_all]

  defp function_bodies(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {form, _, [_ | _] = args} = node, acc when form in @function_forms ->
          {node, [List.last(args) | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp bindings(body, aliases) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {:=, meta, [{name, _, ctx}, rhs]} = node, acc when is_atom(name) and is_atom(ctx) ->
          if state_value?(rhs, aliases),
            do: {node, [{name, meta[:line]} | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp state_value?({:then, _, [first | _]}, aliases), do: get_state?(first, aliases)
  defp state_value?(node, aliases), do: get_state?(node, aliases)

  defp var?({name, _, ctx}, name) when is_atom(ctx), do: true
  defp var?(_node, _name), do: false

  defp var_peek({{:., meta, [var, field]}, _, []}, name, _aliases) when is_atom(field) do
    if var?(var, name), do: meta[:line]
  end

  defp var_peek({{:., _, [Access, :get]}, meta, [var, _key]}, name, _aliases) do
    if var?(var, name), do: meta[:line]
  end

  defp var_peek({:=, meta, [{pattern, _, _}, var]}, name, _aliases) when pattern in [:%{}, :%] do
    if var?(var, name), do: meta[:line]
  end

  defp var_peek({:get_in, meta, [first | _]}, name, _aliases) do
    if var?(first, name), do: meta[:line]
  end

  defp var_peek({{:., meta, _}, _, [first | _]} = node, name, aliases) do
    if var?(first, name) and map_read?(node, aliases), do: meta[:line]
  end

  defp var_peek(_node, _name, _aliases), do: nil

  defp peek({{:., meta, [get_state, field]}, _, []}, aliases) when is_atom(field) do
    if get_state?(get_state, aliases), do: meta[:line]
  end

  defp peek({:=, meta, [{:%{}, _, _}, right]}, aliases) do
    if get_state?(right, aliases), do: meta[:line]
  end

  defp peek({:get_in, meta, [first | _]}, aliases) do
    if get_state?(first, aliases), do: meta[:line]
  end

  defp peek({{:., meta, _}, _, [first | _]} = node, aliases) do
    if get_state?(first, aliases) and map_read?(node, aliases), do: meta[:line]
  end

  defp peek(_node, _aliases), do: nil

  defp map_read?(node, aliases),
    do:
      match?({"Map", fun} when fun in [:get, :fetch!, :fetch, :take], Calls.target(node, aliases))

  defp get_state?(node, aliases), do: Calls.target(node, aliases) == {":sys", :get_state}
end

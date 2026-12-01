defmodule PhoenixGuardrails.Credo.ControllerParamGuards do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [router: nil],
    explanations: [
      check: """
      Controller params are untrusted: `%{"id" => id}` matches a list or a map just as
      well as a string, and a request that matches no clause crashes with a 500
      (FunctionClauseError) instead of a 400/404.

      In the files in scope (configure: `lib/my_app_web/controllers/`), for each
      public 2-argument function whose second argument binds variables from a
      string-keyed map: every bound variable needs an `is_*` guard in that clause, and
      the module needs a later clause of the same name and arity whose second argument
      is a bare variable (the fallback). Marker: `# params-ok: <reason>`.

      Not flagged: a route path segment (`/downloads/:token`) of the action, read
      from the router file (`router:`): the router only dispatches when the segment is
      present and it is always a binary, so neither the guard nor a fallback can fire.
      A variable bound to a whole sub-map by a map pattern (`%{"join" => %{...} = p}`)
      is a map by the match and needs no guard.
      """,
      params: [router: "The router source file whose path segments are exempt (nil: none)."]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    path_params = path_params(Params.get(params, :router, __MODULE__), controller_name(ast))

    issues =
      for {{name, 2}, clauses} <- Calls.functions(ast),
          Enum.all?(clauses, &(&1.kind == :def)),
          {clause, index} <- Enum.with_index(clauses),
          segments = Map.get(path_params, name, []),
          vars =
            for(
              {key, var} <- string_key_vars(Enum.at(clause.args, 1)),
              key not in segments,
              do: var
            )
            |> Enum.uniq(),
          vars != [],
          not Common.marked?(lines, clause.line, ["params"]),
          problem <- problems(name, vars, clause, Enum.drop(clauses, index + 1)) do
        Common.issue(issue_meta, __MODULE__, problem, clause.line, "#{name}")
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp problems(name, vars, clause, later) do
    guarded = guarded_vars(clause.guard)
    unguarded = Enum.reject(vars, &(&1 in guarded))

    guard_problem =
      if unguarded == [],
        do: [],
        else: [
          "#{name}/2 binds #{Enum.map_join(unguarded, ", ", &"`#{&1}`")} from params without an is_* guard."
        ]

    fallback_problem =
      if Enum.any?(later, &bare_var?(Enum.at(&1.args, 1))),
        do: [],
        else: [
          "#{name}/2 has no fallback clause with a bare params variable after it (bad input crashes with a 500)."
        ]

    guard_problem ++ fallback_problem
  end

  # [{string_key, var}] for every variable bound under a string key.
  defp string_key_vars(pattern) do
    {_ast, acc} =
      Macro.prewalk(pattern, [], fn
        {:%{}, _, pairs} = node, acc ->
          vars =
            for {key, value} <- pairs,
                is_binary(key),
                var <- Calls.pattern_vars(value) -- map_bound(value),
                do: {key, var}

          {node, vars ++ acc}

        node, acc ->
          {node, acc}
      end)

    Enum.uniq(acc)
  end

  # `%{...} = var` (or `var = %{...}`): the variable is a map by the match.
  defp map_bound({:=, _, [{:%{}, _, _}, {name, _, ctx}]}) when is_atom(ctx), do: [name]
  defp map_bound({:=, _, [{name, _, ctx}, {:%{}, _, _}]}) when is_atom(ctx), do: [name]
  defp map_bound(_), do: []

  defp controller_name(ast) do
    case ast do
      {:defmodule, _, [{:__aliases__, _, parts}, _]} -> List.last(parts)
      _ -> nil
    end
  end

  # action => [path segment names] of the routes to `controller` in the router file.
  defp path_params(nil, _controller), do: %{}
  defp path_params(_router, nil), do: %{}

  defp path_params(router, controller) do
    router
    |> routes()
    |> Enum.filter(fn {ctrl, _action, _segments} -> ctrl == Atom.to_string(controller) end)
    |> Enum.group_by(&elem(&1, 1), &elem(&1, 2))
    |> Map.new(fn {action, segs} -> {action, segs |> List.flatten() |> Enum.uniq()} end)
  end

  @route ~r/^\s*(?:get|post|put|patch|delete|head|options)\s+"([^"]*)",\s*([\w.]+),\s*:(\w+)/m

  defp routes(router) do
    key = {__MODULE__, :routes, router}

    case :persistent_term.get(key, nil) do
      nil ->
        routes =
          case File.read(router) do
            {:ok, text} ->
              for [_, path, ctrl, action] <- Regex.scan(@route, text) do
                segments = for [_, seg] <- Regex.scan(~r/[:*](\w+)/, path), do: seg
                {ctrl |> String.split(".") |> List.last(), String.to_atom(action), segments}
              end

            {:error, _reason} ->
              []
          end

        :persistent_term.put(key, routes)
        routes

      routes ->
        routes
    end
  end

  defp guarded_vars(nil), do: []

  defp guarded_vars(guard) do
    {_ast, acc} =
      Macro.prewalk(guard, [], fn
        {fun, _, [{var, _, ctx} | _]} = node, acc
        when is_atom(fun) and is_atom(var) and is_atom(ctx) ->
          if String.starts_with?(Atom.to_string(fun), "is_"),
            do: {node, [var | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp bare_var?({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: true
  defp bare_var?(_), do: false
end

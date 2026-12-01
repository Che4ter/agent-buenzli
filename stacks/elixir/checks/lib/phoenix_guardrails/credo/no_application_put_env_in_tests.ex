defmodule PhoenixGuardrails.Credo.NoApplicationPutEnvInTests do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [exempt_moduletags: []],
    explanations: [
      check: """
      `Application.put_env/3,4`, `Application.put_all_env/2,3`, `Application.delete_env/2,3` and
      the Erlang `:application.set_env/3,4`, `:application.unset_env/2,3` write global state, which
      forces `async: false` and slows the whole suite (TEST-06). Pass the value into the code
      under test as an argument instead.

      A module that really proves a VM-wide contract can be exempted with a module tag listed
      in `exempt_moduletags:` (`[:integration]`: `@moduletag :integration`,
      `@moduletag integration: true` or `@moduletag [:integration, :slow]`, with its reason in a
      comment); the tag exempts its own module only. `@describetag` exempts its `describe` block
      and `@tag` the next test. The default list is empty.

      Params: `exempt_moduletags`. Scope the check to the test files with Credo's `files:`.
      """,
      params: [
        exempt_moduletags: "Module tags (atoms) whose files may write the application env."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    exempt = Params.get(params, :exempt_moduletags, __MODULE__)
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> SourceFile.ast()
    |> stmts()
    |> scan(exempt, nil, false)
    |> Enum.map(fn {line, call, trigger} -> issue(issue_meta, line, call, trigger) end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp stmts({:__block__, _, list}) when is_list(list), do: list
  defp stmts(nil), do: []
  defp stmts(node), do: [node]

  # The env writes of a list of statements. `exempt?` is inherited from an enclosing describe;
  # a `@moduletag` / `@describetag` (per `scope_tag`) in the statements exempts the whole scope;
  # a `@tag` exempts the next `test`. A nested module does not inherit.
  defp scan(statements, exempt, scope_tag, inherited?) do
    scope? = inherited? or Enum.any?(statements, &tag_stmt?(&1, scope_tag, exempt))

    {calls, _pending} =
      Enum.reduce(statements, {[], false}, fn stmt, {acc, pending?} ->
        case stmt do
          {:@, _, [{:tag, _, [tag]}]} ->
            {acc, pending? or exempt_tag?(tag, exempt)}

          {:@, _, [{tag, _, _}]} when tag in [:moduletag, :describetag] ->
            {acc, pending?}

          {:defmodule, _, [_name, [do: body]]} ->
            {acc ++ scan(stmts(body), exempt, :moduletag, false), pending?}

          {:describe, _, [_name, [do: body]]} ->
            {acc ++ scan(stmts(body), exempt, :describetag, scope?), pending?}

          {:test, _, _} ->
            {acc ++ calls_in(stmt, exempt, scope? or pending?), false}

          _ ->
            {acc ++ calls_in(stmt, exempt, scope?), pending?}
        end
      end)

    calls
  end

  defp tag_stmt?({:@, _, [{kind, _, [tag]}]}, kind, exempt)
       when kind in [:moduletag, :describetag],
       do: exempt_tag?(tag, exempt)

  defp tag_stmt?(_stmt, _kind, _exempt), do: false

  defp exempt_tag?(tag, exempt), do: Enum.any?(tags(tag), &(&1 in exempt))

  # The writes inside one statement (none when it is exempt); a module defined inside it is
  # scanned on its own.
  defp calls_in(node, exempt, exempt?) do
    {_ast, found} =
      Macro.prewalk(node, [], fn
        {:defmodule, _, [_name, [do: body]]}, acc ->
          {nil, scan(stmts(body), exempt, :moduletag, false) ++ acc}

        {{:., _, [{:__aliases__, _, [:Application]}, fun]}, meta, _args} = n, acc
        when fun in [:put_env, :put_all_env, :delete_env] and not exempt? ->
          {n, [{meta[:line], "Application.#{fun}", Atom.to_string(fun)} | acc]}

        {{:., _, [:application, fun]}, meta, _args} = n, acc
        when fun in [:set_env, :unset_env] and not exempt? ->
          {n, [{meta[:line], ":application.#{fun}", Atom.to_string(fun)} | acc]}

        n, acc ->
          {n, acc}
      end)

    Enum.reverse(found)
  end

  # The atoms a tag argument switches on: `:integration`, `integration: true`,
  # `[:integration, :slow]` and `[integration: true, slow: 1]` (a tag set to `false` is off).
  defp tags(tag) when is_atom(tag), do: [tag]
  defp tags(tags) when is_list(tags), do: Enum.flat_map(tags, &tag/1)
  defp tags(_other), do: []

  defp tag(tag) when is_atom(tag), do: [tag]
  defp tag({tag, value}) when is_atom(tag) and value not in [false, nil], do: [tag]
  defp tag(_other), do: []

  defp issue(issue_meta, line, call, trigger) do
    Common.issue(
      issue_meta,
      __MODULE__,
      "TEST-06: pass the value as an argument instead of #{call}, " <>
        "or tag the module with an exempt moduletag and state why",
      line,
      trigger
    )
  end
end

defmodule Buenzli.Credo.NoIoInInit do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      forbidden: [
        "MyApp.Repo.*",
        "Ecto.Adapters.SQL.*",
        "File.*",
        "Req.*",
        ":httpc.*",
        "MyApp.Accounts.*"
      ],
      depth: 4
    ],
    explanations: [
      check: """
      `init/1` runs inside the supervisor's `start_child` call: a slow `init` blocks
      the supervisor (and every other start), and a failing one counts against its
      restart budget. Return `{:ok, state, {:continue, :boot}}` and do database,
      file and network work in `handle_continue/2`.

      In a module with `use GenServer`, flags a `forbidden:` call reached from
      `init/1`, following local functions up to `depth:` levels. A capture stored as
      data (a map, struct or keyword value, or the default of `Keyword.get/3` /
      `Map.get/3`: `sweep_fun: Keyword.get(opts, :sweep_fun, &sweep/1)`) is not a call
      and is not followed.
      Marker: `# init-io-ok: <reason>`.
      """,
      params: [
        forbidden: "Calls that do IO (\"Mod.fun\", \"Mod.prefix*\", \"Mod.*\").",
        depth: "How many local call levels to follow."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do: Common.when_configured(source_file, params, __MODULE__, [:forbidden], &configured_run/2)

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do:
      Common.once_per_run(
        exec,
        source_files,
        params,
        __MODULE__,
        Common.unconfigured(params, __MODULE__, [:forbidden]),
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    forbidden = Params.get(params, :forbidden, __MODULE__)
    depth = Params.get(params, :depth, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    issues =
      for body <- Calls.module_bodies(ast),
          Calls.uses?(body, [:GenServer]),
          funs = Calls.functions(body),
          clause <- Map.get(funs, {:init, 1}, []),
          {:remote, mod, fun, _arity, line} <-
            Calls.reached_calls(clause.body, funs, aliases, depth, prune: &data_captures/1),
          Calls.call_matches?(mod, fun, forbidden),
          not Common.marked?(lines, line, ["init-io"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "init/1 reaches #{mod}.#{fun}: return {:ok, state, {:continue, :boot}} and do IO in handle_continue/2.",
          line,
          "#{fun}"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # Captures that are stored, not invoked, are dropped from the walk.
  defp data_captures({:%{}, meta, pairs}) when is_list(pairs),
    do: {:%{}, meta, Enum.map(pairs, &drop_value_capture/1)}

  defp data_captures({{:., _, [{:__aliases__, _, [mod]}, :get]} = call, meta, [a, b, {:&, _, _}]})
       when mod in [:Keyword, :Map],
       do: {call, meta, [a, b, nil]}

  defp data_captures(list) when is_list(list), do: Enum.map(list, &drop_value_capture/1)
  defp data_captures(node), do: node

  defp drop_value_capture({key, {:&, _, _}}) when is_atom(key), do: {key, nil}
  defp drop_value_capture(other), do: other
end

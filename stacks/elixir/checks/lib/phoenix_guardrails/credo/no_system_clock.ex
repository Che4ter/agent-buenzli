defmodule PhoenixGuardrails.Credo.NoSystemClock do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      calls: [
        "DateTime.utc_now",
        "NaiveDateTime.utc_now",
        "NaiveDateTime.local_now",
        "Date.utc_today",
        "Time.utc_now",
        "System.os_time",
        "System.system_time",
        ":os.system_time",
        ":erlang.system_time",
        ":calendar.universal_time",
        ":calendar.local_time"
      ],
      clock: "MyApp.TimeSource.utc_now/0",
      marker_aliases: []
    ],
    explanations: [
      check: """
      Wall-clock time comes from the injectable clock (`MyApp.TimeSource.utc_now/0`),
      so tests and demo runs control it. A direct `DateTime.utc_now/0`,
      `Date.utc_today/0`, `System.os_time/0` (and the other wall-clock reads) bypasses it.

      `System.monotonic_time/0,1` (durations) is fine. A justified read (an audit
      timestamp that must be real time) carries `# clock-ok: <reason>` on the line or
      in the comment block above; a project's older spelling (say `# system-clock: <reason>`) is
      accepted when listed in `marker_aliases:` (empty by default). The TimeSource implementations are excluded by scope in the config.
      """,
      params: [
        calls: "Wall-clock calls to flag, as \"Mod.fun\".",
        clock: "The function the message points to.",
        marker_aliases: "Legacy marker names read like `clock-ok` (default none)."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    calls = Params.get(params, :calls, __MODULE__)
    clock = Params.get(params, :clock, __MODULE__)
    marker_aliases = Params.get(params, :marker_aliases, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    {_ast, issues} =
      Macro.prewalk(ast, [], fn node, acc ->
        with {:remote, mod, fun, _arity, line} <- Calls.call_of(node, aliases),
             true <- Calls.call_matches?(mod, fun, calls),
             false <- Common.marked?(lines, line, ["clock"], aliases: marker_aliases) do
          message =
            "#{mod}.#{fun} reads the wall clock: use #{clock}, or add `# clock-ok: <reason>`."

          {node, [Common.issue(issue_meta, __MODULE__, message, line, "#{mod}.#{fun}") | acc]}
        else
          _ -> {node, acc}
        end
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end
end

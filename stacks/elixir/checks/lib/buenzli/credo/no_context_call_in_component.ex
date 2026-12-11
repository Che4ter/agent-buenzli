defmodule Buenzli.Credo.NoContextCallInComponent do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      allow: [
        "MyApp.Accounts.User.role_label"
      ],
      pure_names: ["*_label", "*_param", "*_title", "*_variant", "max_*", "*_options"],
      context_prefix: "MyApp.",
      forbidden: ["MyApp.TimeSource.utc_now", "DateTime.utc_now"]
    ],
    explanations: [
      check: """
      A components module renders; it composes no read model. A call into the domain
      layer (`context_prefix:`) from a helper function of a file in scope (configure it
      to `lib/my_app_web/components/`) is flagged unless it is a pure formatter in
      `allow:` or named like one (`pure_names:`). Build the read model in a context (a
      struct) and pass it as an attr. Function components and `render/1` are
      NoWorkInRender's (same allow lists), so a site is reported once.
      Marker: `# render-ok: <reason>`.
      """,
      params: [
        allow: "Pure formatter calls that are fine in a component.",
        pure_names: "Function-name globs of formatters and constants (any domain module).",
        context_prefix: "Module prefix of the domain layer.",
        forbidden: "Other calls never allowed."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Render
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do:
      Common.when_configured(
        source_file,
        params,
        __MODULE__,
        [:context_prefix],
        &configured_run/2
      )

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do:
      Common.once_per_run(
        exec,
        source_files,
        params,
        __MODULE__,
        Common.unconfigured(params, __MODULE__, [:context_prefix]),
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    opts =
      params
      |> Params.get(__MODULE__)
      |> Map.new()
      |> Map.take([:allow, :pure_names, :context_prefix, :forbidden])

    opts = Map.put(opts, :events, false)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    issues =
      for {_key, clauses} <- Calls.functions(ast),
          clause <- clauses,
          not Calls.renders?(clause),
          {trigger, line} <- Render.render_work(clause.body, aliases, opts),
          not Common.marked?(lines, line, ["render"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{trigger} in a components module: components render only; build the read model in a context and pass it as an attr.",
          line,
          trigger
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end
end

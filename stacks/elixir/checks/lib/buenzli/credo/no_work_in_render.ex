defmodule Buenzli.Credo.NoWorkInRender do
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
      `render/1` and function components only format assigns. A context call, a fold
      over the event log or a clock read there runs on every render (each change of
      any assign), outside change tracking. Compute it in the callback that changes
      the data (mount, handle_params, handle_info) and assign the result.

      Flags, in `render/1` and in every function component (`def name(assigns)` that
      renders `~H`): a remote call into `context_prefix:` (non-web modules) unless in
      `allow:` or named like a formatter or constant (`pure_names:`, globs such as
      `*_label`, `max_*`, `*_options`), a `forbidden:` call, and `Enum.*`/`Stream.*`
      over an `@...events` assign. Both the Elixir body and the `{...}` expressions inside `~H` are scanned.

      A call whose function only computes from its arguments is not flagged: the check follows
      it through the files of the run. One that reaches a repo, query, process, clock, file,
      network, ETS or application environment call is flagged, and so is one the check cannot
      follow (a macro, a dependency, a protocol, `apply/3`, a dynamic module, a file outside
      the run). A run on one file knows no other module, so it flags every domain call.
      See "Credo on changed files only" in the package README.
      Marker: `# render-ok: <reason>` (or `<%!-- render-ok: <reason> --%>` in HEEx)
      on the line or the line above.
      """,
      params: [
        allow: "Pure formatter calls that are fine in a template.",
        pure_names: "Function-name globs of formatters and constants (any domain module).",
        context_prefix: "Module prefix of the domain layer.",
        forbidden: "Other calls never allowed in render."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Reads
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
      Reads.run_indexed(
        exec,
        source_files,
        params,
        __MODULE__,
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    opts =
      params
      |> Params.get(__MODULE__)
      |> Map.new()
      |> Map.take([:allow, :pure_names, :context_prefix, :forbidden])
      |> Map.put(:index, Reads.index(params))

    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    issues =
      for {{_name, 1}, clauses} <- Calls.functions(ast),
          clause <- clauses,
          clause.kind == :def or clause.kind == :defp,
          Calls.renders?(clause),
          {trigger, line} <- Render.render_work(clause.body, aliases, opts),
          not Common.marked?(lines, line, ["render"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{trigger} in #{clause.name}/1: render and function components only format assigns; " <>
            "compute it where the data changes and assign the result.",
          line,
          trigger
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end
end

defmodule Buenzli.Credo.HelperWriteRecheck do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      authorize: ["MyAppWeb.Actor.authorize"],
      context_prefix: "MyApp.",
      # Its own, shorter list (with `claim` and `release`): a security check, not the shared default.
      write_prefixes:
        ~w(create update delete put set insert save reorder pick leave mark copy duplicate move add remove replace attach fire send reply close claim release),
      depth: 4
    ],
    explanations: [
      check: """
      Access checked at mount is not enough: a revoked delegate (a helper, a support
      user acting for someone) keeps the open socket. Every `handle_event/3` of such a
      LiveView that reaches a domain write
      must reach the actor re-check (`authorize:`) before it, on every path that leads to the
      write: a re-check in another branch, or after the write, does not count.

      Configure the files to those LiveViews (e.g. `lib/my_app_web/live/delegate_live/`). Local functions
      are followed up to `depth:` levels. Marker: `# recheck-ok: <reason>` on the
      handle_event line.
      """,
      params: [
        authorize: "The re-check calls (\"Mod.fun\").",
        context_prefix: "Module prefix of the domain layer.",
        write_prefixes: "Function name prefixes that write.",
        depth: "How many local call levels to follow."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Paths
  alias Buenzli.Credo.Common.Writes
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
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    funs = Calls.functions(ast)
    authorize = Params.get(params, :authorize, __MODULE__)
    depth = Params.get(params, :depth, __MODULE__)

    ctx = %{
      aliases: aliases,
      prefix: Params.get(params, :context_prefix, __MODULE__),
      writes: Params.get(params, :write_prefixes, __MODULE__)
    }

    paths = %{
      funs: funs,
      aliases: aliases,
      depth: depth,
      required?: fn node ->
        Enum.any?(Calls.readings(node, aliases), &authorize?(&1, authorize))
      end,
      wanted: fn node -> node |> Calls.readings(aliases) |> Enum.find_value(&write(&1, ctx)) end,
      closures: true
    }

    issues =
      for clause <- Map.get(funs, {:handle_event, 3}, []),
          not Common.marked?(lines, clause.line, ["recheck"]),
          write <- clause.body |> Paths.before(paths) |> Enum.take(1) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "handle_event reaches #{write} without the actor re-check (`authorize:`) before it on every path: re-check on every write.",
          clause.line,
          "handle_event"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp write({:remote, mod, fun, _arity, _line}, ctx) do
    if Writes.domain_write?(mod, fun, ctx), do: "#{mod}.#{fun}"
  end

  defp write(_call, _ctx), do: nil

  defp authorize?({:remote, mod, fun, _arity, _line}, authorize),
    do: Calls.call_matches?(mod, fun, authorize)

  defp authorize?(_, _), do: false
end

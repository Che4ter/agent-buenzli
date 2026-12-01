defmodule PhoenixGuardrails.Credo.OneWritePerEvent do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      context_prefix: "MyApp.",
      write_prefixes:
        ~w(create update delete put set insert save reorder pick leave mark copy duplicate move add remove replace attach apply reply resolve reopen open close start end fire send schedule register deliver request join submit approve reject revoke rename merge issue ask),
      depth: 4
    ],
    explanations: [
      check: """
      One user action is one context write in one `Repo.transact/2`. Two context
      writes sequenced in a `handle_event` are not atomic: when the second fails,
      the first stays committed, and a retry repeats it.

      Counts, per `handle_event/3` clause, the calls into the domain layer
      (`context_prefix:`) whose function name starts with one of `write_prefixes:`
      followed by `_` (or equals it), following local functions up to `depth:`
      levels. Mutually exclusive branches (`case`, `if`, `cond`, `with` else) count
      as the maximum of their branches. Two or more on one path is an issue: move
      the sequence into one context function.
      Marker: `# multi-write-ok: <reason>` on the handle_event line.
      """,
      params: [
        context_prefix: "Module prefix of the domain layer.",
        write_prefixes: "Function name prefixes that write.",
        depth: "How many local call levels to follow."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls
  alias PhoenixGuardrails.Credo.Common.Writes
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

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)

    ctx = %{
      aliases: Aliases.aliases(ast),
      funs: Calls.functions(ast),
      prefix: Params.get(params, :context_prefix, __MODULE__),
      writes: Params.get(params, :write_prefixes, __MODULE__)
    }

    depth = Params.get(params, :depth, __MODULE__)

    issues =
      for {{:handle_event, 3}, clauses} <- ctx.funs,
          clause <- clauses,
          not Common.marked_between?(lines, clause.line, clause.line, ["multi-write"]),
          {count, names} = Writes.max_writes(clause.body, ctx, depth, MapSet.new()),
          count >= 2 do
        Common.issue(
          issue_meta,
          __MODULE__,
          "handle_event #{event_name(clause)} makes #{count} context writes on one path (#{Enum.join(names, ", ")}): " <>
            "sequence them in one context function in one Repo.transact/2.",
          clause.line,
          "handle_event"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp event_name(%{args: [name | _]}) when is_binary(name), do: inspect(name)
  defp event_name(_), do: "(pattern)"
end

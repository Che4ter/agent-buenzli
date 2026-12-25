defmodule Buenzli.Credo.OneWritePerEvent do
  alias Buenzli.Credo.Common.Writes

  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      context_prefix: "MyApp.",
      write_prefixes: Writes.default_write_prefixes(),
      depth: 4
    ],
    explanations: [
      check: """
      One user action is one context write in one `Repo.transact/2`. Two context
      writes sequenced in a `handle_event` are not atomic: when the second fails,
      the first stays committed, and a retry repeats it.

      Counts, per `handle_event/3` clause (and `handle_progress/3` clause: a finished
      upload is one user action too), the calls into the domain layer
      (`context_prefix:`) whose function name starts with one of `write_prefixes:`
      followed by `_` (or equals it), following local functions up to `depth:`
      levels. Mutually exclusive branches (`case`, `if`, `cond`, `receive`, `with` else, the
      `rescue`, `catch` and `else` clauses of a `try` or function) count as the maximum of
      their branches; what a `try` did before its `rescue` is added. A capture
      (`&Ctx.delete_x/1`, `&Ctx.delete_x(&1)`) counts like the `fn` it stands for. Two or more
      on one path is an issue: move the sequence into one context function.
      Not a write: a callee that, over the files of the run, reaches no repo write or
      transaction, no message to a process, no broadcast and no ETS, file or network write
      (a function that only builds a changeset or struct), a name ending in `_changeset` (a
      changeset builder), and a call into a schema module of the `mix credo` run: a module with `use Ecto.Schema`, or with `use`
      of a project module whose `defmacro __using__` brings it in (quotes it outside any
      branch, or, for `use Mod, :which`, selects a function `which` that quotes it). A
      quote outside `__using__` does not count. Hook limit: a one-file run (the Credo hook after an edit)
      sees no schema module or callee of another file, so it can count a call that a full
      run skips.
      See "Credo on changed files only" in the package README.
      Marker: `# multi-write-ok: <reason>` on the callback line.
      """,
      params: [
        context_prefix: "Module prefix of the domain layer.",
        write_prefixes: "Function name prefixes that write.",
        depth: "How many local call levels to follow."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Reads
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
      Reads.run_indexed_with_schemas(
        exec,
        source_files,
        params,
        __MODULE__,
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)

    ctx = %{
      aliases: Aliases.aliases(ast),
      funs: Calls.functions(ast),
      prefix: Params.get(params, :context_prefix, __MODULE__),
      writes: Params.get(params, :write_prefixes, __MODULE__),
      schemas: Writes.schema_index(params),
      index: Reads.index(params)
    }

    depth = Params.get(params, :depth, __MODULE__)

    issues =
      for {{callback, 3}, clauses} <- ctx.funs,
          callback in [:handle_event, :handle_progress],
          clause <- clauses,
          not Common.marked_between?(lines, clause.line, clause.line, ["multi-write"]),
          {count, names} = Writes.max_writes(clause.body, ctx, depth, MapSet.new()),
          count >= 2 do
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{callback} #{event_name(clause)} makes #{count} context writes on one path (#{Enum.join(names, ", ")}): " <>
            "sequence them in one context function in one Repo.transact/2.",
          clause.line,
          Atom.to_string(callback)
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp event_name(%{args: [name | _]}) when is_binary(name) or is_atom(name), do: inspect(name)
  defp event_name(_), do: "(pattern)"
end

defmodule Buenzli.Credo.CatchAllElse do
  alias Buenzli.Credo.Common.Writes

  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      scope: :writing,
      placeholders: :error,
      context_prefix: "MyApp.",
      write_prefixes: Writes.default_write_prefixes(),
      write_calls: [],
      depth: 4
    ],
    explanations: [
      check: """
      A `with` whose `else` ends in `_ ->` (or `{:error, _} ->`) cannot tell which step
      failed and drops the reason. Let each step return a named reason
      (`{:error, :not_found}`, `{:error, %Ecto.Changeset{}}`, `{:error, :unauthorized}`)
      and match those in `else`, or pass the unmatched value through with a bound variable.

      Flags every `else` clause that drops the reason: the pattern `_`, a variable the
      clause body does not use (`_err`, `err -> :error`) or `{:error, <such a variable>}`,
      without a guard, wherever it stands among the clauses. A deliberate fallback (e.g. an
      untrusted-input parser) carries `# else-ok: <reason>` on the clause line or in the
      comment block above it.

      Scope (FP-03): by default (`scope: :writing`) only a `with` whose head performs a write
      is reported: a head clause that calls a domain function (`context_prefix:`) named like a
      write (`write_prefixes:`) or one of `write_calls:` (`{Module, :fun}`), directly or through
      local functions up to `depth:` levels. A read-only `with` is left alone. `scope: :any` reports
      every `with` (the 0.4 behaviour).

      In the writing scope, not a write: a name ending in `_changeset` (a changeset builder),
      and a call into a schema module of the `mix credo` run: a module with
      `use Ecto.Schema`, or with `use` of a project module whose `defmacro __using__` brings
      it in (quotes it outside any branch, or, for `use Mod, :which`, selects a function
      `which` that quotes it). A quote outside `__using__` does not count. Hook limit: a one-file run (the Credo
      hook after an edit) sees no schema module of another file, so it can report a `with`
      that a full run leaves alone.

      Upgrade from 0.4: the default scope needs `context_prefix:` (and `write_prefixes:`) like
      OneWritePerEvent; until set, the check reports one issue on line 1 of every file in scope.
      `scope: :any` keeps the old reach and needs neither.

      Limit: it does not see a catch-all moved into a helper or into a `case` after the
      `with`. Those are left to review.
      """,
      params: [
        scope: "`:writing` (default) or `:any`.",
        context_prefix: "Module prefix of the domain layer (`:writing`).",
        write_prefixes: "Function name prefixes that write (`:writing`).",
        write_calls: "Extra writes as `{Module, :fun}` (`:writing`).",
        depth: "How many local call levels to follow (`:writing`)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    if Params.get(params, :scope, __MODULE__) == :any do
      configured_run(source_file, params, nil)
    else
      Common.when_configured(source_file, params, __MODULE__, [:context_prefix], &writing_run/2)
    end
  end

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    writing? = Params.get(params, :scope, __MODULE__) != :any

    problem =
      writing? and
        (Common.unconfigured(params, __MODULE__, [:context_prefix]) ||
           bad_write_call(Params.get(params, :write_calls, __MODULE__)))

    Common.once_per_run(exec, source_files, params, __MODULE__, problem, fn run_params ->
      Writes.with_schema_index(
        exec,
        source_files,
        run_params,
        writing?,
        &super(exec, source_files, &1)
      )
    end)
  end

  defp writing_run(source_file, params) do
    case bad_write_call(Params.get(params, :write_calls, __MODULE__)) do
      nil ->
        configured_run(source_file, params, writing_ctx(source_file, params))

      entry ->
        [
          Common.issue(
            IssueMeta.for(source_file, params),
            __MODULE__,
            "#{inspect(__MODULE__)}: param :write_calls entry #{inspect(entry)} is not " <>
              "`{Module, :fun}` (a module atom or string and a function atom).",
            1
          )
        ]
    end
  end

  defp bad_write_call(entries) when is_list(entries),
    do: Enum.find(entries, &(not valid_write_call?(&1)))

  defp bad_write_call(other), do: other

  defp valid_write_call?({mod, fun}) when (is_atom(mod) or is_binary(mod)) and is_atom(fun),
    do: true

  defp valid_write_call?(_), do: false

  defp configured_run(source_file, params, ctx) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, {issue_meta, lines}, ctx))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp writing_ctx(source_file, params) do
    ast = Credo.SourceFile.ast(source_file)

    %{
      aliases: Aliases.aliases(ast),
      funs: Calls.functions(ast),
      prefix: Params.get(params, :context_prefix, __MODULE__),
      writes: Params.get(params, :write_prefixes, __MODULE__),
      write_calls: params |> Params.get(:write_calls, __MODULE__) |> Enum.map(&call_name/1),
      schemas: Writes.schema_index(params),
      depth: Params.get(params, :depth, __MODULE__)
    }
  end

  defp call_name({mod, fun}) when is_binary(mod), do: {mod, fun}
  defp call_name({mod, fun}), do: {inspect(mod), fun}

  defp walk({:with, _meta, args} = ast, issues, {issue_meta, lines}, ctx) when is_list(args) do
    lines_of =
      for {:->, meta, [[pattern], body]} <- else_clauses(List.last(args)),
          discards_reason?(pattern, body),
          not Common.marked?(lines, meta[:line], ["else"]),
          do: meta[:line]

    found =
      if lines_of != [] and in_scope?(args, ctx),
        do: Enum.map(lines_of, &issue(issue_meta, &1)),
        else: []

    {ast, Enum.reverse(found, issues)}
  end

  defp walk(ast, issues, _issue_meta, _ctx), do: {ast, issues}

  defp in_scope?(_args, nil), do: true

  defp in_scope?(args, ctx) do
    heads = Enum.slice(args, 0, max(length(args) - 1, 0))

    heads
    |> Calls.reached_calls(ctx.funs, ctx.aliases, ctx.depth, prune: &drop_remote_capture/1)
    |> Enum.any?(fn
      {:remote, mod, fun, _arity, _line} ->
        Writes.domain_write?(mod, fun, ctx) or {mod, fun} in ctx.write_calls

      _ ->
        false
    end)
  end

  # A capture `&Mod.fun/1` that is returned or passed is a value, not a call of `Mod.fun`.
  defp drop_remote_capture({:&, _, [{:/, _, [{{:., _, _}, _, []}, _arity]}]}), do: nil
  defp drop_remote_capture(node), do: node

  defp else_clauses(opts) when is_list(opts) do
    case Keyword.fetch(opts, :else) do
      {:ok, clauses} when is_list(clauses) -> clauses
      _ -> []
    end
  end

  defp else_clauses(_), do: []

  defp discards_reason?({:_, _, context}, _body) when is_atom(context), do: true

  defp discards_reason?({name, _, context}, body) when is_atom(name) and is_atom(context),
    do: String.starts_with?(Atom.to_string(name), "_") or not Calls.uses_var?(body, name)

  defp discards_reason?({:error, reason}, body), do: discards_reason?(reason, body)
  defp discards_reason?(_pattern, _body), do: false

  defp issue(issue_meta, line) do
    format_issue(issue_meta,
      message:
        "catch-all `else` in `with`: let each step return a named reason and match it, or bind and pass the value on.",
      trigger: "else",
      line_no: line
    )
  end
end

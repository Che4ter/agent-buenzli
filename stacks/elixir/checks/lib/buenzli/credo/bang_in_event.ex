defmodule Buenzli.Credo.BangInEvent do
  alias Buenzli.Credo.Common.Writes

  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      context_prefix: "MyApp.",
      contexts: [],
      bang_prefixes: ~w(get fetch lock),
      write_prefixes: Writes.default_write_prefixes(),
      depth: 4,
      helper_modules: [],
      wrapper_modules: []
    ],
    explanations: [
      check: """
      An event handler must not crash on a race. An id from the page may be gone by the
      time the event arrives, and a write may be refused: `Ctx.get_x!/1` raises and
      `{:ok, _} = Ctx.write(...)` raises a MatchError, both end the LiveView process
      and show the user a crash page.

      In `handle_event/3` clauses, in every public function of `helper_modules:` (they
      are called from other modules' handlers), and in the local functions these reach
      (`depth:` levels), flags a call `Ctx.<bang_prefix>_*!(...)` on a module of
      `contexts:` or `wrapper_modules:` and a bare match `{:ok, _} = ...`, `:ok = ...`, `%{} = ...` or `%Struct{} = ...` whose right side is a
      context call with a `write_prefixes:` name. Match the error tuple and show a message.
      No failing path, so no issue: a bang whose ids all come from `socket.assigns` (literal
      arguments beside them count for nothing); code inside a `try` or function body whose
      `rescue` handles the error (the first clause that catches it, a catch-all,
      `Ecto.NoResultsError` for a bang or `MatchError` for a match, has no `raise` or `reraise`), and a function only reached from there; a
      `:ok = ...` on a callee of the run whose every clause ends in `:ok`
      or calls the same function again.
      Not a write: a name ending in `_changeset` (a changeset builder), and a call into a
      schema module of the `mix credo` run: a module with `use Ecto.Schema`, or with `use`
      of a project module whose `defmacro __using__` brings it in (quotes it outside any
      branch, or, for `use Mod, :which`, selects a function `which` that quotes it). A
      quote outside `__using__` does not count. Hook limit: a one-file run (the Credo hook after an edit)
      sees no schema module of another file, so it can count a call into one that a full
      run skips.
      See "Credo on changed files only" in the package README.
      Marker: `# bang-ok: <reason>` on the line or the comment block above it.
      """,
      params: [
        context_prefix: "Module prefix of the domain layer.",
        contexts:
          "Contexts (under the prefix) whose bangs and bare matches count; empty: every module under the prefix.",
        bang_prefixes: "Name prefixes of the flagged bang functions.",
        write_prefixes: "Function name prefixes that write.",
        depth: "How many local call levels to follow.",
        helper_modules: "Modules whose public functions count as event bodies.",
        wrapper_modules:
          "Web-layer wrapper modules (full names) whose bangs count like context bangs."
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
    aliases = Aliases.aliases(ast)
    funs = Calls.functions(ast)

    ctx = %{
      aliases: aliases,
      funs: funs,
      contexts: contexts(params),
      bangs: Params.get(params, :bang_prefixes, __MODULE__),
      writes: Params.get(params, :write_prefixes, __MODULE__),
      schemas: Writes.schema_index(params),
      index: Reads.index(params)
    }

    depth = Params.get(params, :depth, __MODULE__)
    # the first module of the file
    module = Aliases.full_name([{:__MODULE__, [], nil}], aliases)
    helper? = module in Params.get(params, :helper_modules, __MODULE__)

    entries = entry_clauses(funs, helper?)

    issues =
      [{"MatchError", &match_hit/2}, {"Ecto.NoResultsError", &bang_hit/2}]
      |> Enum.flat_map(fn {error, hit} ->
        unprotected = &drop_rescued(&1, error, aliases)

        entries
        |> Enum.flat_map(&reached_clauses(&1, ctx, depth, unprotected))
        |> Enum.uniq_by(& &1.line)
        |> Enum.flat_map(&hits(&1.body, ctx, unprotected, hit))
      end)
      |> Enum.uniq_by(fn {line, _what} -> line end)
      |> Enum.reject(fn {line, _what} -> Common.marked?(lines, line, ["bang"]) end)
      |> Enum.map(fn {line, what} ->
        Common.issue(
          issue_meta,
          __MODULE__,
          "handle_event reaches #{what}: an id from the page or a write may fail on a race; " <>
            "match the error tuple and show a message.",
          line,
          what
        )
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp contexts(params) do
    prefix = Params.get(params, :context_prefix, __MODULE__)

    domain =
      case Params.get(params, :contexts, __MODULE__) do
        [] -> [String.trim_trailing(prefix, ".")]
        names -> for name <- names, do: prefix <> name
      end

    domain ++ Params.get(params, :wrapper_modules, __MODULE__)
  end

  defp entry_clauses(funs, helper?) do
    for {{name, _arity}, clauses} <- funs,
        clause <- clauses,
        (name == :handle_event and length(clause.args) == 3) or (helper? and clause.kind == :def),
        do: clause
  end

  # The entry clause plus the clauses of every local function it reaches.
  defp reached_clauses(clause, ctx, depth, unprotected) do
    locals =
      for {:local, name, arity, _line} <-
            Calls.reached_calls(clause.body, ctx.funs, ctx.aliases, depth, prune: unprotected),
          key <- Calls.reachable(ctx.funs, name, arity),
          reached <- Map.fetch!(ctx.funs, key),
          do: reached

    [clause | locals]
  end

  # The `do` part of a `try` or function body whose `rescue` handles `error` cannot crash.
  defp drop_rescued(node, error, aliases) do
    if Keyword.keyword?(node) and handles?(node[:rescue], error, aliases),
      do: Keyword.delete(node, :do),
      else: node
  end

  # Elixir runs the first clause that catches the error, so that one decides.
  defp handles?(clauses, error, aliases) when is_list(clauses) do
    case Enum.find(clauses, fn {:->, _, [[head], _body]} -> catches?(head, error, aliases) end) do
      {:->, _, [_head, body]} -> not raises?(body)
      nil -> false
    end
  end

  defp handles?(_clauses, _error, _aliases), do: false

  defp catches?({name, _, context}, _error, _aliases) when is_atom(name) and is_atom(context),
    do: true

  defp catches?({:in, _, [_variable, types]}, error, aliases),
    do: types |> List.wrap() |> Enum.any?(&(Calls.module_name(&1, aliases) == error))

  defp catches?(type, error, aliases), do: Calls.module_name(type, aliases) == error

  defp raises?(body) do
    {_ast, found} =
      Macro.prewalk(body, false, fn
        {kind, _, args} = node, _acc when kind in [:raise, :reraise] and is_list(args) ->
          {node, true}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp hits(body, ctx, unprotected, hit) do
    {_ast, acc} =
      body
      |> Calls.unpipe()
      |> Macro.prewalk(unprotected)
      |> Macro.prewalk([], fn node, acc -> {node, hit.(node, ctx) ++ acc} end)

    acc
  end

  defp match_hit({:=, meta, [pattern, rhs]}, ctx) do
    if ok_pattern?(pattern) and write_call?(rhs, ctx) and not cannot_fail?(pattern, rhs, ctx),
      do: [{meta[:line], "a bare match on #{call_name(rhs, ctx)}"}],
      else: []
  end

  defp match_hit(_node, _ctx), do: []

  defp cannot_fail?(:ok, rhs, ctx) do
    {:remote, mod, fun, arity, _line} = Calls.named_call(rhs, ctx.aliases)
    Reads.always_ok?(ctx.index, mod, fun, arity)
  end

  defp cannot_fail?(_pattern, _rhs, _ctx), do: false

  defp bang_hit({{:., _, [_mod, fun]}, meta, args} = node, ctx) when is_list(args) do
    with {:remote, mod, ^fun, _arity, _line} <- Calls.named_call(node, ctx.aliases),
         true <- context?(mod, ctx),
         true <- bang?(fun, ctx.bangs),
         false <- ids_from_assigns?(args) do
      [{meta[:line], "#{mod}.#{fun}"}]
    else
      _ -> []
    end
  end

  defp bang_hit(_node, _ctx), do: []

  # Every argument is a literal or a field of `socket.assigns`, one at least the latter: the
  # page chose none of the ids.
  defp ids_from_assigns?(args),
    do:
      Enum.any?(args, &assigned?/1) and
        Enum.all?(args, &(assigned?(&1) or Macro.quoted_literal?(&1)))

  # `socket.assigns.field`, and fields of it.
  defp assigned?({{:., _, [{{:., _, [_socket, :assigns]}, _, []}, _field]}, _, []}), do: true
  defp assigned?({{:., _, [inner, _field]}, _, []}), do: assigned?(inner)
  defp assigned?(_node), do: false

  defp ok_pattern?(:ok), do: true
  defp ok_pattern?({:ok, _}), do: true
  defp ok_pattern?({:{}, _, [:ok | _]}), do: true
  # `%{} = ` and `%Struct{} = ` assume success the same way.
  defp ok_pattern?({:%{}, _, _}), do: true
  defp ok_pattern?({:%, _, [_struct, {:%{}, _, _}]}), do: true
  defp ok_pattern?(_), do: false

  defp write_call?(rhs, ctx) do
    case Calls.named_call(rhs, ctx.aliases) do
      {:remote, mod, fun, _arity, _line} ->
        context?(mod, ctx) and Writes.write_name?(fun, ctx.writes) and
          not Writes.schema_module?(ctx, mod)

      _ ->
        false
    end
  end

  defp call_name(rhs, ctx) do
    {:remote, mod, fun, _arity, _line} = Calls.named_call(rhs, ctx.aliases)
    "#{mod}.#{fun}"
  end

  defp context?(mod, ctx),
    do: Enum.any?(ctx.contexts, &(mod == &1 or String.starts_with?(mod, &1 <> ".")))

  defp bang?(fun, prefixes) do
    name = Atom.to_string(fun)
    String.ends_with?(name, "!") and prefixed?(fun, prefixes)
  end

  defp prefixed?(fun, prefixes) do
    name = Atom.to_string(fun)
    Enum.any?(prefixes, &(name == &1 or String.starts_with?(name, &1 <> "_")))
  end
end

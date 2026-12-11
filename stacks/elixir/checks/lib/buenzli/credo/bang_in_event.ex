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
      Not a write: a name ending in `_changeset` (a changeset builder), and a call into a
      schema module of the `mix credo` run: a module with `use Ecto.Schema`, or with `use`
      of a project module whose `defmacro __using__` brings it in (quotes it outside any
      branch, or, for `use Mod, :which`, selects a function `which` that quotes it). A
      quote outside `__using__` does not count. Hook limit: a one-file run (the Credo hook after an edit)
      sees no schema module of another file, so it can count a call into one that a full
      run skips.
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
        fn run_params ->
          Writes.with_schema_index(
            exec,
            source_files,
            run_params,
            true,
            &super(exec, source_files, &1)
          )
        end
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
      schemas: Writes.schema_index(params)
    }

    depth = Params.get(params, :depth, __MODULE__)
    helper? = module_name(ast) in Params.get(params, :helper_modules, __MODULE__)

    issues =
      funs
      |> entry_clauses(helper?)
      |> Enum.flat_map(&reached_clauses(&1, ctx, depth))
      |> Enum.uniq_by(& &1.line)
      |> Enum.flat_map(&hits(&1.body, ctx))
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

  defp module_name(ast) do
    {_ast, name} =
      Macro.prewalk(ast, nil, fn
        {:defmodule, _, [{:__aliases__, _, parts} | _]} = node, nil ->
          {node, Enum.join(parts, ".")}

        node, acc ->
          {node, acc}
      end)

    name
  end

  defp entry_clauses(funs, helper?) do
    for {{name, _arity}, clauses} <- funs,
        clause <- clauses,
        (name == :handle_event and length(clause.args) == 3) or (helper? and clause.kind == :def),
        do: clause
  end

  # The entry clause plus the clauses of every local function it reaches.
  defp reached_clauses(clause, ctx, depth) do
    locals =
      for {:local, name, arity, _line} <-
            Calls.reached_calls(clause.body, ctx.funs, ctx.aliases, depth),
          reached <- Map.get(ctx.funs, {name, arity}, []),
          do: reached

    [clause | locals]
  end

  defp hits(body, ctx) do
    {_ast, acc} =
      body
      |> Calls.unpipe()
      |> Macro.prewalk([], fn node, acc -> {node, hit(node, ctx) ++ acc} end)

    acc
  end

  defp hit({:=, meta, [pattern, rhs]}, ctx) do
    if ok_pattern?(pattern) and write_call?(rhs, ctx),
      do: [{meta[:line], "a bare match on #{call_name(rhs, ctx)}"}],
      else: []
  end

  defp hit({{:., _, [{:__aliases__, _, _}, fun]}, meta, args} = node, ctx) when is_list(args) do
    with {:remote, mod, ^fun, _arity, _line} <- Calls.call_of(node, ctx.aliases),
         true <- context?(mod, ctx),
         true <- bang?(fun, ctx.bangs) do
      [{meta[:line], "#{mod}.#{fun}"}]
    else
      _ -> []
    end
  end

  defp hit(_node, _ctx), do: []

  defp ok_pattern?(:ok), do: true
  defp ok_pattern?({:ok, _}), do: true
  defp ok_pattern?({:{}, _, [:ok | _]}), do: true
  # `%{} = ` and `%Struct{} = ` assume success the same way.
  defp ok_pattern?({:%{}, _, _}), do: true
  defp ok_pattern?({:%, _, [_struct, {:%{}, _, _}]}), do: true
  defp ok_pattern?(_), do: false

  defp write_call?(rhs, ctx) do
    case Calls.call_of(rhs, ctx.aliases) do
      {:remote, mod, fun, _arity, _line} ->
        context?(mod, ctx) and Writes.write_name?(fun, ctx.writes) and
          not Writes.schema_module?(ctx, mod)

      _ ->
        false
    end
  end

  defp call_name(rhs, ctx) do
    {:remote, mod, fun, _arity, _line} = Calls.call_of(rhs, ctx.aliases)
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

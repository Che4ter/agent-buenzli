defmodule Buenzli.Credo.Common.Calls do
  @moduledoc false
  # Function clauses, call resolution and call-graph walking over quoted code.

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.ProjectIndex

  @doc """
  Every `def`/`defp` (also `defmacro`) clause of the source, keyed by `{name, arity}`.
  Each clause is `%{kind:, name:, args:, guard:, body:, line:, end_line:}`.
  """
  def functions(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, %{}, fn
        {kind, meta, [head, body]} = node, acc when kind in [:def, :defp] ->
          case split_head(head) do
            {name, args, guard} when is_atom(name) and is_list(args) ->
              clause = %{
                kind: kind,
                name: name,
                args: args,
                guard: guard,
                body: body,
                line: meta[:line],
                end_line: end_line(meta, body)
              }

              {node, Map.update(acc, {name, length(args)}, [clause], &(&1 ++ [clause]))}

            _ ->
              {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp split_head({:when, _, [head, guard]}), do: head |> split_head() |> put_guard(guard)
  defp split_head({name, _, args}) when is_atom(name) and is_list(args), do: {name, args, nil}
  defp split_head({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: {name, [], nil}
  defp split_head(_), do: nil

  defp put_guard({name, args, _}, guard), do: {name, args, guard}
  defp put_guard(other, _guard), do: other

  defp end_line(meta, body) do
    case meta[:end] do
      [line: l] ->
        l

      kw when is_list(kw) ->
        kw[:line] || max_line(body, meta[:line])

      _ ->
        max_line(body, meta[:line])
    end
  end

  @doc "The largest line number in the AST (at least `min`)."
  def max_line(ast, min) do
    {_ast, max} =
      Macro.prewalk(ast, min || 0, fn
        {_, meta, _} = node, acc when is_list(meta) ->
          {node, max3(acc, Keyword.get(meta, :line, 0), closing_line(meta))}

        node, acc ->
          {node, acc}
      end)

    max
  end

  defp max3(a, b, c), do: a |> max(b) |> max(c)

  defp closing_line(meta) do
    case Keyword.get(meta, :closing) do
      kw when is_list(kw) -> Keyword.get(kw, :line, 0)
      _ -> 0
    end
  end

  @doc """
  Rewrites `a |> f(b)` into `f(a, b)` everywhere, so call arities are exact.
  """
  def unpipe(ast) do
    Macro.prewalk(ast, fn
      {:|>, _, [lhs, {fun, meta, args}]} when is_list(args) -> {fun, meta, [lhs | args]}
      node -> node
    end)
  end

  @doc """
  Every call reached from `body`: remote calls `{:remote, "Mod.Name", fun, arity, origin_line}`,
  following local calls into `funs` (from `functions/1`) up to `depth` levels, cycle safe.
  `origin_line` is the line of the call in `body` itself (where a marker would go).

  Options: `prune: fun` rewrites every walked body first (return `nil` for a subtree
  that is not walked, e.g. a guarded branch); `skip_function: fun` gets the clause
  list of a local function and returns true to not follow it (it applies in every module
  walked, followed callees included); `skip_clause: fun`
  gets one clause of a followed function and returns true to not walk that clause.

  Across modules: `index:` (a `ProjectIndex.t()` or its ETS `handle()`, default empty) with `remote_depth: n`
  (default 0) also follows a remote call to a public function of an indexed module, `n` hops
  deep, unless `stop_remote: fn mod, fun -> boolean end` is true for it (the call itself is
  still reported). A followed function is walked with its own module's `funs` and aliases,
  its clauses filtered by the index entry's `skip` set (never by `skip_clause`), the full
  local `depth` and the call site in `body` as origin. `module:` names the module that holds
  `body`; seen-keys are `{module, name, arity}`, so a cycle across modules ends and a local
  function of the same name in two modules is two functions.
  """
  def reached_calls(body, funs, aliases, depth \\ 4, opts \\ []) do
    ctx = %{
      funs: funs,
      aliases: aliases,
      depth: depth,
      max_depth: depth,
      seen: MapSet.new(),
      origin: nil,
      module: Keyword.get(opts, :module),
      prune: Keyword.get(opts, :prune, & &1),
      skip: Keyword.get(opts, :skip_function, fn _clauses -> false end),
      skip_clause: Keyword.get(opts, :skip_clause, fn _clause -> false end),
      index: Keyword.get_lazy(opts, :index, &ProjectIndex.empty/0),
      remote_depth: Keyword.get(opts, :remote_depth, 0),
      stop_remote: Keyword.get(opts, :stop_remote, fn _mod, _fun -> false end)
    }

    walk_calls(body, ctx)
  end

  defp walk_calls(body, ctx) do
    {_ast, acc} =
      body
      |> unpipe()
      |> Macro.prewalk(ctx.prune)
      |> Macro.prewalk([], fn node, acc ->
        walk_node(node, acc, call_of(node, ctx.aliases), ctx)
      end)

    acc
  end

  defp walk_node(node, acc, {:remote, mod, fun, arity, line}, ctx) do
    call = {:remote, mod, fun, arity, ctx.origin || line}

    case remote_target(ctx, mod, fun, arity) do
      {:ok, entry} -> {node, [call | followed_remote(entry, {mod, fun, arity}, line, ctx)] ++ acc}
      :error -> {node, [call | acc]}
    end
  end

  defp walk_node(node, acc, {:local, name, arity, line}, ctx) do
    call = {:local, name, arity, ctx.origin || line}

    if followable?({name, arity}, ctx) do
      {node, [call | followed_calls({name, arity}, line, ctx)] ++ acc}
    else
      {node, [call | acc]}
    end
  end

  defp walk_node(node, acc, nil, _ctx), do: {node, acc}

  defp followable?(key, ctx) do
    ctx.depth > 0 and Map.has_key?(ctx.funs, key) and
      not MapSet.member?(ctx.seen, seen_key(ctx, key)) and
      not ctx.skip.(Map.fetch!(ctx.funs, key))
  end

  defp seen_key(ctx, {name, arity}), do: {ctx.module, name, arity}

  defp followed_calls(key, line, ctx) do
    seen = MapSet.put(ctx.seen, seen_key(ctx, key))

    ctx.funs
    |> Map.fetch!(key)
    |> Enum.reject(ctx.skip_clause)
    |> Enum.flat_map(fn c ->
      walk_calls(c.body, %{ctx | depth: ctx.depth - 1, seen: seen, origin: ctx.origin || line})
    end)
  end

  defp remote_target(%{remote_depth: n} = ctx, mod, fun, arity) when is_integer(n) and n > 0 do
    with false <- ctx.stop_remote.(mod, fun),
         false <- MapSet.member?(ctx.seen, {mod, fun, arity}),
         {:ok, _entry} = found <- ProjectIndex.public_function(ctx.index, mod, {fun, arity}) do
      found
    else
      _ -> :error
    end
  end

  defp remote_target(_ctx, _mod, _fun, _arity), do: :error

  # The callee's clauses, walked with its own funs and aliases; only its own `skip` set filters
  # them, and the hop budget drops by one.
  defp followed_remote(entry, {mod, fun, arity} = key, line, ctx) do
    callee = %{
      ctx
      | funs: entry.funs,
        aliases: entry.aliases,
        depth: ctx.max_depth,
        seen: MapSet.put(ctx.seen, key),
        origin: ctx.origin || line,
        module: mod,
        skip_clause: &MapSet.member?(entry.skip, {&1.name, &1.line}),
        remote_depth: ctx.remote_depth - 1
    }

    entry.funs
    |> Map.fetch!({fun, arity})
    |> Enum.reject(callee.skip_clause)
    |> Enum.flat_map(&walk_calls(&1.body, callee))
  end

  @doc "Classifies one AST node as a remote call, a local call (or capture), or nil."
  def call_of({{:., _, [{:__aliases__, ameta, parts}, fun]}, meta, args}, aliases)
      when is_atom(fun) and is_list(args),
      do:
        {:remote, Aliases.full_name(parts, aliases, ameta[:line]), fun, length(args), meta[:line]}

  def call_of({{:., _, [mod, fun]}, meta, args}, _aliases)
      when is_atom(mod) and is_atom(fun) and is_list(args),
      do: {:remote, inspect(mod), fun, length(args), meta[:line]}

  def call_of(
        {:&, meta, [{:/, _, [{{:., _, [{:__aliases__, ameta, parts}, fun]}, _, _}, arity]}]},
        aliases
      )
      when is_integer(arity),
      do: {:remote, Aliases.full_name(parts, aliases, ameta[:line]), fun, arity, meta[:line]}

  def call_of({:&, meta, [{:/, _, [{name, _, ctx}, arity]}]}, _aliases)
      when is_atom(name) and is_atom(ctx) and is_integer(arity),
      do: {:local, name, arity, meta[:line]}

  def call_of({name, meta, args}, _aliases) when is_atom(name) and is_list(args) do
    if special?(name), do: nil, else: {:local, name, length(args), meta[:line]}
  end

  def call_of(_node, _aliases), do: nil

  @special ~w(def defp defmodule defmacro defmacrop defstruct defimpl defprotocol defdelegate
              alias import require use quote unquote case cond if unless with for fn try receive
              when and or not in __block__ __aliases__ __MODULE__ __ENV__ __CALLER__ sigil_H sigil_r
              sigil_s sigil_S sigil_w sigil_p raise reraise throw super & = <- -> :: | ^ . {} %{} %
              <<>> @ ! != !== == === < > <= >= + - * / ++ -- <> .. || && |> => \\\\)a

  defp special?(name), do: name in @special

  @doc """
  Matches a dotted call name (`"MyApp.Repo.all"`) against patterns:
  `"Mod.fun"` (exact), `"Mod.prefix*"` (function prefix), `"Mod.*"` (any function
  of `Mod` or a sub-module), or a glob with `*` inside (`"MyApp.*.get_*"`: `*` matches
  any run of characters, dots included).
  """
  def call_matches?(mod, fun, patterns) when is_binary(mod) do
    name = mod <> "." <> Atom.to_string(fun)

    Enum.any?(patterns, fn pattern ->
      cond do
        pattern |> String.trim_trailing("*") |> String.contains?("*") ->
          regex = pattern |> String.split("*") |> Enum.map_join(".*", &Regex.escape/1)
          Regex.match?(~r/\A#{regex}\z/, name)

        String.ends_with?(pattern, ".*") ->
          base = String.trim_trailing(pattern, ".*")
          mod == base or String.starts_with?(mod, base <> ".")

        String.ends_with?(pattern, "*") ->
          String.starts_with?(name, String.trim_trailing(pattern, "*"))

        true ->
          name == pattern
      end
    end)
  end

  def call_matches?(_mod, _fun, _patterns), do: false

  @doc "True when the module source has `use <Mod>, :<kind>` (e.g. `use MyAppWeb, :live_view`)."
  def uses?(ast, kinds) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:use, _, [_mod, kind | _]} = node, acc when is_atom(kind) ->
          {node, acc or kind in kinds}

        {:use, _, [{:__aliases__, _, parts} | _]} = node, acc ->
          {node, acc or Enum.join(parts, ".") in Enum.map(kinds, &to_string/1)}

        node, acc ->
          {node, acc}
      end)

    found
  end

  @doc "First element key of a message pattern: an atom, or the first atom of a tuple."
  def message_key(atom) when is_atom(atom), do: atom
  def message_key({first, _second}) when is_atom(first), do: first
  def message_key({:{}, _, [first | _]}) when is_atom(first), do: first
  def message_key({:=, _, [left, right]}), do: message_key(left) || message_key(right)
  def message_key(_), do: nil

  @doc "Names of the variables bound by a pattern."
  def pattern_vars(pattern) do
    {_ast, acc} =
      Macro.prewalk(pattern, [], fn
        {:^, _, _}, acc ->
          {:pinned, acc}

        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) ->
          if name |> Atom.to_string() |> String.starts_with?("_"),
            do: {node, acc},
            else: {node, [name | acc]}

        node, acc ->
          {node, acc}
      end)

    Enum.uniq(acc)
  end

  @doc "True when `ast` references the variable `name`."
  def uses_var?(ast, name) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {^name, _, ctx} = node, _acc when is_atom(ctx) -> {node, true}
        node, acc -> {node, acc}
      end)

    found
  end

  @doc """
  True when a function clause renders: `render/1`, or a 1-arity function whose
  argument is `assigns` and whose body has a `~H` sigil (a function component).
  """
  def renders?(%{name: :render, args: [_]}), do: true

  def renders?(%{args: [{:assigns, _, ctx}], body: body}) when is_atom(ctx),
    do: has_sigil_h?(body)

  def renders?(_), do: false

  @doc "True when the AST contains a `~H` sigil."
  def has_sigil_h?(ast) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:sigil_H, _, _} = node, _acc -> {node, true}
        node, acc -> {node, acc}
      end)

    found
  end

  @doc "The body of every `defmodule` in the AST (nested modules also appear in their parent's body)."
  def module_bodies(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {:defmodule, _, [_name, [do: body]]} = node, acc -> {node, [body | acc]}
        node, acc -> {node, acc}
      end)

    Enum.reverse(acc)
  end
end

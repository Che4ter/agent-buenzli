defmodule Buenzli.Credo.Common.Calls do
  @moduledoc false
  # Function clauses, call resolution and call-graph walking over quoted code.

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.ProjectIndex

  @doc """
  Every `def`/`defp` clause with a body, keyed by `{name, arity}`. Each clause is
  `%{kind:, name:, args:, guard:, body:, line:, end_line:, defaults:, default_values:,
  default_places:}`; `defaults` is the number of default arguments of the definition, also when a
  head without a body declares them, `default_values` their values and `default_places` their
  places (from 0), both in argument order.
  """
  def functions(ast) do
    {_ast, {clauses, defaults}} =
      Macro.prewalk(ast, {%{}, %{}}, fn
        {kind, _, [head]} = node, {clauses, defaults} when kind in [:def, :defp] ->
          {node, {clauses, put_defaults(defaults, split_head(head))}}

        {kind, meta, [head, body]} = node, {clauses, defaults} = acc when kind in [:def, :defp] ->
          case split_head(head) do
            {name, args, guard} = split when is_atom(name) and is_list(args) ->
              clause = %{
                kind: kind,
                name: name,
                args: args,
                guard: guard,
                body: body,
                line: meta[:line],
                end_line: end_line(meta, body)
              }

              {node,
               {Map.update(clauses, {name, length(args)}, [clause], &(&1 ++ [clause])),
                put_defaults(defaults, split)}}

            _ ->
              {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    Map.new(clauses, fn {key, list} ->
      {places, values} = defaults |> Map.fetch!(key) |> Enum.unzip()
      more = %{defaults: length(values), default_values: values, default_places: places}
      {key, Enum.map(list, &Map.merge(&1, more))}
    end)
  end

  defp put_defaults(defaults, {name, args, _guard}) do
    values = for {{:\\, _, [_arg, value]}, place} <- Enum.with_index(args), do: {place, value}
    Map.update(defaults, {name, length(args)}, values, &if(&1 == [], do: values, else: &1))
  end

  defp put_defaults(defaults, _head), do: defaults

  @doc """
  The definitions in `funs` (from `functions/1`) a call `name/arity` can reach: the one of that
  arity, and each larger one whose default arguments the call can leave out.
  """
  @spec reachable(map(), atom(), arity()) :: [{atom(), arity()}]
  def reachable(funs, name, arity) do
    for {{^name, n} = key, [%{defaults: defaults} | _]} <- funs,
        n >= arity and n - defaults <= arity,
        do: key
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

  @doc """
  The largest line number in the AST (at least `min`), the lines inside a `~H` template
  included: it is one node, which names only the line it begins on.
  """
  def max_line(ast, min) do
    {_ast, max} =
      Macro.prewalk(ast, min || 0, fn
        {:sigil_H, meta, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          {node, max(acc, Keyword.get(meta, :line, 0) + length(:binary.matches(text, "\n")))}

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
  A call of the own module by its name (`__MODULE__.load(s)`, `MyApp.Page.load(s)`) is
  listed twice, as the local call it is and under the full name, which a pattern may name.

  Options: `prune: fun` rewrites every walked body first (return `nil` for a subtree
  that is not walked, e.g. a guarded branch); `skip_function: fun` gets the clause
  list of a local function and returns true to not follow it (it applies in every module
  walked, followed callees included); `skip_clause: fun`
  gets one clause of a followed function and returns true to not walk that clause.

  Across modules: `index:` (a `ProjectIndex.t()` or its ETS `handle()`, default empty) with `remote_depth: n`
  (default 0) also follows a remote call to a public function of an indexed module, `n` hops
  deep, unless `stop_remote: fn mod, fun -> boolean end` is true for it (the call itself is
  still reported). A followed function is walked with its own module's `funs` and aliases,
  its clauses filtered by `remote_skip: fun` (never by `skip_clause`), which gets that
  module's `funs` and returns the `{name, line}` keys of the clauses not to walk, the full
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
      remote_skip: Keyword.get(opts, :remote_skip, fn _funs -> MapSet.new() end),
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
        call = call_of(node, ctx.aliases)
        {walk_into(node, call), walk_node(node, call, ctx) ++ acc}
      end)

    acc
  end

  @doc """
  The node a walk goes on into after it read `call` (or nil) from `node`. The function a
  capture `&Mod.fun/1` names is read with the capture: walked again, it would be a call
  `Mod.fun()`.
  """
  def walk_into({:&, meta, _}, call) when call != nil, do: {:&, meta, []}
  def walk_into(node, _call), do: node

  defp walk_node(_node, {:remote, mod, fun, arity, line}, ctx) do
    call = {:remote, mod, fun, arity, ctx.origin || line}

    case remote_target(ctx, mod, fun, arity) do
      {:ok, entry, keys} -> [call | followed_remote(entry, mod, keys, line, ctx)]
      :error -> [call]
    end
  end

  defp walk_node(node, {:local, name, arity, line}, ctx) do
    [{:local, name, arity, ctx.origin || line} | own_name(node, line, ctx)] ++
      followed_calls(followable(name, arity, ctx), line, ctx)
  end

  defp walk_node(_node, nil, _ctx), do: []

  defp own_name(node, line, ctx) do
    case named_call(node, ctx.aliases) do
      {:remote, mod, fun, arity, _line} -> [{:remote, mod, fun, arity, ctx.origin || line}]
      nil -> []
    end
  end

  defp followable(_name, _arity, %{depth: 0}), do: []

  defp followable(name, arity, ctx) do
    for key <- reachable(ctx.funs, name, arity),
        not MapSet.member?(ctx.seen, seen_key(ctx.module, key)),
        not ctx.skip.(Map.fetch!(ctx.funs, key)),
        do: key
  end

  defp seen_key(module, {name, arity}), do: {module, name, arity}

  defp seen_keys(seen, module, keys),
    do: Enum.reduce(keys, seen, &MapSet.put(&2, seen_key(module, &1)))

  defp followed_calls(keys, line, ctx) do
    seen = seen_keys(ctx.seen, ctx.module, keys)
    ctx = %{ctx | depth: ctx.depth - 1, seen: seen, origin: ctx.origin || line}
    walk_clauses(keys, ctx)
  end

  defp walk_clauses(keys, ctx) do
    for key <- keys,
        clause <- Map.fetch!(ctx.funs, key),
        not ctx.skip_clause.(clause),
        call <- walk_calls(clause.body, ctx),
        do: call
  end

  defp remote_target(%{remote_depth: n} = ctx, mod, fun, arity) when is_integer(n) and n > 0 do
    with false <- ctx.stop_remote.(mod, fun),
         {:ok, entry} <- ProjectIndex.public_function(ctx.index, mod, {fun, arity}),
         keys = reachable(entry.funs, fun, arity),
         [_ | _] = keys <- Enum.reject(keys, &MapSet.member?(ctx.seen, seen_key(mod, &1))) do
      {:ok, entry, keys}
    else
      _ -> :error
    end
  end

  defp remote_target(_ctx, _mod, _fun, _arity), do: :error

  # The callee's clauses, walked with its own funs and aliases; only `remote_skip` of its own
  # funs filters them, and the hop budget drops by one.
  defp followed_remote(entry, mod, keys, line, ctx) do
    skip = ctx.remote_skip.(entry.funs)

    walk_clauses(keys, %{
      ctx
      | funs: entry.funs,
        aliases: entry.aliases,
        depth: ctx.max_depth,
        seen: seen_keys(ctx.seen, mod, keys),
        origin: ctx.origin || line,
        module: mod,
        skip_clause: &MapSet.member?(skip, {&1.name, &1.line}),
        remote_depth: ctx.remote_depth - 1
    })
  end

  @doc """
  Classifies one AST node as a remote call, a local call, or nil; a capture `&fun/1` or
  `&Mod.fun/1` is the call it names. A call of the own module by its name (`__MODULE__.fun()`,
  or the full name of the module around the line) is a local call; a check that matches
  names against patterns reads it through `named_call/2`. A remote call on a module whose name
  cannot be known (`unquote(mod).Store.get()`) is nil: no pattern names it.
  """
  def call_of({{:., _, [{:__MODULE__, _, ctx}, fun]}, meta, args}, _aliases)
      when is_atom(ctx) and is_atom(fun) and is_list(args),
      do: {:local, fun, length(args), meta[:line]}

  def call_of(
        {:&, meta, [{:/, _, [{{:., _, [{:__MODULE__, _, ctx}, fun]}, _, []}, arity]}]},
        _aliases
      )
      when is_atom(ctx) and is_atom(fun) and is_integer(arity),
      do: {:local, fun, arity, meta[:line]}

  def call_of({:&, meta, [{:/, _, [{name, _, ctx}, arity]}]}, _aliases)
      when is_atom(name) and is_atom(ctx) and is_integer(arity),
      do: {:local, name, arity, meta[:line]}

  def call_of({name, meta, args}, _aliases)
      when is_atom(name) and name != :& and is_list(args) do
    if special?(name), do: nil, else: {:local, name, length(args), meta[:line]}
  end

  def call_of(node, aliases) do
    with {:remote, mod, fun, arity, line} = call <- named_call(node, aliases) do
      if mod == Aliases.full_name([{:__MODULE__, [line: line], nil}], aliases),
        do: {:local, fun, arity, line},
        else: call
    end
  end

  @doc """
  The call or capture `Mod.fun` under its full name, `{:remote, "Mod", fun, arity, line}`, the
  own module and `__MODULE__` included; nil for any other node and for an unknown name.
  """
  def named_call({{:., _, [mod, fun]}, meta, args}, aliases) when is_atom(fun) and is_list(args),
    do: remote(module_name(mod, aliases), fun, length(args), meta[:line])

  # `&:erlang.fun/1` is left to its inner node.
  def named_call({:&, meta, [{:/, _, [{{:., _, [mod, fun]}, _, []}, arity]}]}, aliases)
      when is_tuple(mod) and is_atom(fun) and is_integer(arity),
      do: remote(module_name(mod, aliases), fun, arity, meta[:line])

  def named_call(_node, _aliases), do: nil

  @doc """
  `{module, fun}` of a remote call `Mod.fun(...)` under the module's full name (`"Logger"`,
  `":timer"`), nil for any other node, a capture's `&` included. A check that names a module
  matches this, never the written `__aliases__`: a renamed alias is the module it names, and
  an alias that shadows the name is another one.
  """
  def target({{:., _, [_, _]}, _, _} = node, aliases) do
    with {:remote, mod, fun, _arity, _line} <- named_call(node, aliases), do: {mod, fun}
  end

  def target(_node, _aliases), do: nil

  @doc "The full name of the module a node names (an alias, `__MODULE__`, an atom), else nil."
  def module_name({:__aliases__, meta, parts}, aliases),
    do: Aliases.full_name(parts, aliases, meta[:line])

  def module_name({:__MODULE__, _, ctx} = own, aliases) when is_atom(ctx),
    do: Aliases.full_name([own], aliases)

  def module_name(mod, _aliases) when is_atom(mod), do: inspect(mod)
  def module_name(_node, _aliases), do: nil

  @doc """
  The calls a node can be matched as, for a check that names functions by module and by bare
  name: `named_call/2` and `call_of/2`, which differ for a call of the own module by its name.
  """
  def readings(node, aliases) do
    [named_call(node, aliases), call_of(node, aliases)]
    |> Enum.reject(&is_nil/1)
    |> Enum.uniq()
  end

  defp remote(nil, _fun, _arity, _line), do: nil
  defp remote(mod, fun, arity, line), do: {:remote, mod, fun, arity, line}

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

  @doc """
  True when `ast` has `use <Mod>, :<kind>` (e.g. `use MyAppWeb, :live_view`) for an atom of
  `kinds`, or `use <Mod>` of a module named in `kinds`. `aliases` is the file's table.
  """
  def uses?(ast, kinds, aliases) do
    names = Enum.map(kinds, &to_string/1)

    {_ast, found} =
      Macro.prewalk(ast, false, fn
        {:use, _, [_mod, kind | _]} = node, acc when is_atom(kind) ->
          {node, acc or kind in kinds}

        {:use, _, [{:__aliases__, meta, parts} | _]} = node, acc ->
          {node, acc or Aliases.full_name(parts, aliases, meta[:line]) in names}

        node, acc ->
          {node, acc}
      end)

    found
  end

  @doc """
  The modules `ast` imports, `{full name, names}`: `names` the `{name, arity}` list of an `only:`,
  else `:all`. An `except:` or an `only:` that is no such list gives `{module, []}`.
  """
  def imports(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:import, _, [mod | opts]} = node, acc ->
          {node, [{module_name(mod, aliases), import_names(opts)} | acc]}

        node, acc ->
          {node, acc}
      end)

    for {mod, names} <- Enum.reverse(found), is_binary(mod), do: {mod, names}
  end

  defp import_names([]), do: :all

  defp import_names([opts]) do
    with [only: [_ | _] = names] <- opts,
         true <- Keyword.keyword?(names),
         do: names,
         else: (_ -> [])
  end

  @doc "First element key of a message pattern: an atom, or the first atom of a tuple."
  def message_key(atom) when is_atom(atom), do: atom
  def message_key({first, _second}) when is_atom(first), do: first
  def message_key({:{}, _, [first | _]}) when is_atom(first), do: first
  def message_key({:=, _, [left, right]}), do: message_key(left) || message_key(right)
  def message_key(_), do: nil

  @doc "Names of the variables bound by a pattern (`size(n)` of a bitstring segment reads `n`)."
  def pattern_vars(pattern) do
    {_ast, acc} =
      Macro.prewalk(pattern, [], fn
        {:^, _, _}, acc ->
          {:pinned, acc}

        {:"::", _, [value, _specifier]}, acc ->
          {[value], acc}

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

  @doc """
  `%{name:, body:}` per `defmodule` with a block body, nested ones included, under its full
  name (`aliases` is the file's table); a module whose name cannot be known is left out.
  """
  def modules(ast, aliases) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:defmodule, meta, [_, [do: body]]} = node, acc ->
          case module_name({:__MODULE__, meta, nil}, aliases) do
            nil -> {node, acc}
            name -> {node, [%{name: name, body: body} | acc]}
          end

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(found)
  end

  @doc """
  A module's own code: `body` with every nested `defmodule` replaced by nil, and every node of
  the other forms in `also` (`:quote`).
  """
  def own_body(body, also \\ []) do
    left_out = [:defmodule | also]

    Macro.prewalk(body, fn
      {form, _, _} = node -> if form in left_out, do: nil, else: node
      node -> node
    end)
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

defmodule Buenzli.Credo.ControllerParamGuards do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [router: nil],
    explanations: [
      check: """
      Controller params are untrusted: `%{"id" => id}` matches a list or a map just as
      well as a string, and the code behind it then crashes (a 500) or misbehaves. A
      request that matches no clause needs no fallback: Phoenix raises
      `Phoenix.ActionClauseError`, whose `Plug.Exception` status is 400.

      In the files in scope (configure: `lib/my_app_web/controllers/`), for each
      public 2-argument function whose second argument binds variables from a
      string-keyed map: every bound variable needs an `is_*` guard in that clause.
      Marker: `# params-ok: <reason>`.

      Not flagged: a route path segment (`/downloads/:token`) of the action, read
      from the router file (`router:`): the router only dispatches when the segment is
      present and it is always a binary. Read are the verb macros and `match`, `resources`
      (`only:`, `except:`, `param:`, `name:`, `singleton:`, nested blocks) and `scope`
      paths, written as literal or interpolated strings (the segments of the literal
      parts), or as a variable of a `for` over literal paths. A route counts for the controller of its full module name: the router's
      `alias` lines and the alias of every enclosing `scope` (`alias: false` resets it, on a
      route it leaves the scope's alias out). Where the file does not say the full name (a
      route inside a macro or inside the block of an unknown call, a scope alias that is no
      literal module), it counts for every controller of that last name. A router file that
      cannot be read or parsed exempts nothing and is reported once per run.
      A variable whose type the pattern fixes needs no guard: `%{"join" => %{...} = p}` is a map,
      `%{"file" => %Plug.Upload{} = f}` a struct, `"abc-" <> rest` a string.
      """,
      params: [router: "The router source file whose path segments are exempt (nil: none)."]
    ]

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  # Verb macros and `resources` actions as `Phoenix.Router` (1.8.19) defines them.
  @verbs [:get, :post, :put, :patch, :delete, :options, :connect, :trace, :head]
  @actions [:index, :edit, :new, :show, :create, :update, :delete]
  @member_actions [:show, :edit, :update, :delete]
  # Blocks that add no scope alias; any other call with a `do:` block may (a router macro).
  @transparent [:defmodule, :if, :unless, :for, :case, :cond, :with, :live_session]

  # An unreadable router joins the findings: the first file carries the notice.
  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    Common.notice_once(
      exec,
      source_files,
      params,
      __MODULE__,
      match?({:error, _}, routes(Params.get(params, :router, __MODULE__))),
      Keyword.put(params, :config_notice, false),
      &super(exec, &1, &2)
    )
  end

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    router = Params.get(params, :router, __MODULE__)
    routes = routes(router)

    issues =
      for module <- top_modules(ast),
          path_params = path_params(routes, controller_name(module)),
          {{name, 2}, clauses} <- Calls.functions(module),
          Enum.all?(clauses, &(&1.kind == :def)),
          clause <- clauses,
          segments = Map.get(path_params, name, []),
          vars =
            for(
              {key, var} <- string_key_vars(Enum.at(clause.args, 1)),
              key not in segments,
              do: var
            )
            |> Enum.uniq(),
          vars != [],
          not Common.marked?(lines, clause.line, ["params"]),
          problem <- problems(name, vars, clause) do
        Common.issue(issue_meta, __MODULE__, problem, clause.line, "#{name}")
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta) ++
      router_notice(routes, router, params, issue_meta)
  end

  defp router_notice({:error, reason}, router, params, issue_meta) do
    if Keyword.get(params, :config_notice, true) do
      message =
        "#{inspect(__MODULE__)}: the router file #{inspect(router)} (param :router) #{reason}, " <>
          "so no path segment is exempt; point router: at your router or set it to nil."

      [Common.issue(issue_meta, __MODULE__, message, 1)]
    else
      []
    end
  end

  defp router_notice(_routes, _router, _params, _issue_meta), do: []

  defp problems(name, vars, clause) do
    guarded = guarded_vars(clause.guard)

    case Enum.reject(vars, &(&1 in guarded)) do
      [] ->
        []

      unguarded ->
        [
          "#{name}/2 binds #{Enum.map_join(unguarded, ", ", &"`#{&1}`")} from params without " <>
            "an is_* guard (a list or map reaches the code that expects a string)."
        ]
    end
  end

  # [{string_key, var}] for every variable bound under a string key.
  defp string_key_vars(pattern) do
    {_ast, acc} =
      Macro.prewalk(pattern, [], fn
        {:%{}, _, pairs} = node, acc ->
          vars =
            for {key, value} <- pairs,
                is_binary(key),
                var <- open_vars(value),
                do: {key, var}

          {node, vars ++ acc}

        node, acc ->
          {node, acc}
      end)

    Enum.uniq(acc)
  end

  # The variables of a value pattern that can hold any type: not `var = <pattern>` (the other side
  # fixes it), not what a binary or a struct pattern binds, not the tail of a list. A string-keyed
  # map in it is a node of its own (`string_key_vars/1`).
  defp open_vars({:=, _, [left, right]}) do
    case {variable?(left), variable?(right)} do
      {true, false} -> open_vars(right)
      {false, true} -> open_vars(left)
      _ -> open_vars(left) ++ open_vars(right)
    end
  end

  defp open_vars(list) when is_list(list), do: Enum.flat_map(list, &open_vars/1)
  defp open_vars({:|, _, [head, _tail]}), do: open_vars(head)
  defp open_vars(value), do: if(variable?(value), do: Calls.pattern_vars(value), else: [])

  defp variable?({name, _, ctx}), do: is_atom(name) and is_atom(ctx)
  defp variable?(_), do: false

  # A file with several modules: each has its own routes.
  defp top_modules({:__block__, _, statements}), do: Enum.flat_map(statements, &top_modules/1)
  # Any other root (a module inside an `if`) has no route exemption.
  defp top_modules(root), do: [root]

  defp controller_name(ast) do
    case ast do
      {:defmodule, _, [{:__aliases__, _, parts}, _]} -> unprefixed(Aliases.full_name(parts, %{}))
      _ -> nil
    end
  end

  # action => [path segment names] of the routes to the module `controller`.
  defp path_params(_routes, nil), do: %{}

  defp path_params({:ok, routes}, controller) do
    last = controller |> String.split(".") |> List.last()

    routes
    |> Enum.filter(fn {ctrl, _action, _segments} ->
      ctrl == controller or ctrl == {:last, last}
    end)
    |> Enum.group_by(&elem(&1, 1), &elem(&1, 2))
    |> Map.new(fn {action, segs} -> {action, segs |> List.flatten() |> Enum.uniq()} end)
  end

  defp path_params(_no_routes, _controller), do: %{}

  # `{:ok, [{controller, action, segments}]}` or `{:error, what is wrong}`, read once per
  # version of the file. `controller` is the full module name, or `{:last, last name}` where
  # the file does not say the full one.
  defp routes(nil), do: {:ok, []}

  defp routes(router) do
    key = {__MODULE__, :routes, Path.expand(router)}
    stamp = Baseline.file_stamp(router)

    case :persistent_term.get(key, nil) do
      {^stamp, routes} ->
        routes

      _stale ->
        routes = read_routes(router)
        :persistent_term.put(key, {stamp, routes})
        routes
    end
  end

  defp read_routes(router) do
    with {:ok, text} <- File.read(router),
         # `string_to_quoted` raises on text that is not UTF-8.
         true <- String.valid?(text),
         {:ok, ast} <- Code.string_to_quoted(text) do
      context = %{path: [], scope: [], paths: %{}, aliases: Aliases.aliases(ast)}
      {:ok, routes_in(ast, context)}
    else
      {:error, reason} when is_atom(reason) -> {:error, "cannot be read (#{reason})"}
      _unparsable -> {:error, "does not parse"}
    end
  end

  # The routes below `ast`. `context` holds what the enclosing scopes add: `path` their path
  # segments, `scope` their controller aliases (:unknown when the file does not say them),
  # `paths` the literal paths a variable of an enclosing `for` stands for.
  defp routes_in({:scope, _, args}, context) when is_list(args) do
    {positional, opts} = arguments(args)

    {path, scope} =
      case positional do
        [] -> {opts[:path], option_scope(context, opts)}
        [path] -> {path, path_scope(context, path, opts)}
        [path, scope | _] -> {path, join_scope(context, scope)}
      end

    routes_in(opts[:do], %{context | path: context.path ++ segments(path, context), scope: scope})
  end

  defp routes_in({:resources, _, [path, {:__aliases__, _, _} = plug | rest]}, context) do
    {_positional, opts} = arguments(rest)
    # Phoenix names the parameter after the module, not after an alias of it.
    ctrl = (module_name(context, plug) || last_name(plug)) |> String.split(".") |> List.last()
    name = controller(context, plug, true)
    singleton? = opts[:singleton] == true
    param = string_option(opts, :param, "id")
    base = context.path ++ segments(path, context)

    routes =
      for action <- resource_actions(opts, singleton?) do
        member = if action in @member_actions and not singleton?, do: [param], else: []
        {name, action, base ++ member}
      end

    nested =
      if singleton?,
        do: [],
        else: ["#{string_option(opts, :name, resource_name(ctrl))}_#{param}"]

    # `alias:` of `resources` is the scope of its block, not of its own routes.
    inner = %{context | path: base ++ nested, scope: option_scope(context, opts)}
    routes ++ routes_in(opts[:do], inner)
  end

  defp routes_in({:match, _, [_verb | args]}, context), do: route(args, context)

  defp routes_in({verb, _, args}, context) when verb in @verbs and is_list(args),
    do: route(args, context)

  defp routes_in({:for, _, args}, context) when is_list(args) do
    {_ast, context} =
      Macro.prewalk(args |> arguments() |> elem(0), context, fn
        {op, _, [lhs, rhs]} = node, acc when op in [:<-, :=] ->
          {node, %{acc | paths: bind_paths(acc.paths, op, lhs, rhs)}}

        node, acc ->
          {node, acc}
      end)

    routes_in(args, context)
  end

  # What a statement binds holds for those after it, what a clause binds for its body.
  defp routes_in({:__block__, _, statements}, context) when is_list(statements) do
    {routes, _context} =
      Enum.flat_map_reduce(statements, context, fn statement, acc ->
        {routes_in(statement, acc), after_statement(acc, statement)}
      end)

    routes
  end

  defp routes_in({:->, _, [patterns, body]}, context),
    do: routes_in(body, %{context | paths: Map.drop(context.paths, Calls.pattern_vars(patterns))})

  # A `quote` too: its routes land where the macro is called.
  defp routes_in({form, _, args}, context) do
    context =
      if form not in @transparent and block_call?(args),
        do: %{context | scope: :unknown},
        else: context

    routes_in(form, context) ++ routes_in(args, context)
  end

  defp routes_in({left, right}, context),
    do: routes_in(left, context) ++ routes_in(right, context)

  defp routes_in(list, context) when is_list(list),
    do: Enum.flat_map(list, &routes_in(&1, context))

  defp routes_in(_literal, _context), do: []

  defp after_statement(context, {:=, _, [lhs, rhs]}),
    do: %{context | paths: bind_paths(context.paths, :=, lhs, rhs)}

  defp after_statement(context, _statement), do: context

  # `prefix <- ["/", "/orgs/:org"]`; any other binding of a name ends what it stood for.
  defp bind_paths(paths, :<-, {name, _, ctx}, list) when is_atom(name) and is_atom(ctx) do
    case literal_strings(list) do
      nil -> Map.delete(paths, name)
      strings -> Map.put(paths, name, strings)
    end
  end

  defp bind_paths(paths, _op, lhs, _rhs), do: Map.drop(paths, Calls.pattern_vars(lhs))

  defp literal_strings(list) when is_list(list),
    do: if(Enum.all?(list, &is_binary/1), do: list)

  defp literal_strings({sigil, _, [{:<<>>, _, [text]}, []]})
       when sigil in [:sigil_w, :sigil_W] and is_binary(text),
       do: String.split(text)

  defp literal_strings(_list), do: nil

  defp block_call?(args) when is_list(args), do: Keyword.has_key?(arguments(args) |> elem(1), :do)
  defp block_call?(_context), do: false

  defp route([path, {:__aliases__, _, _} = plug, action | rest], context) when is_atom(action) do
    {_positional, opts} = arguments(rest)
    name = controller(context, plug, Keyword.get(opts, :alias, true))
    [{name, action, context.path ++ segments(path, context)}]
  end

  defp route(_args, _context), do: []

  # The module a route dispatches to; `apply?` is the route's `alias:` option.
  defp controller(context, plug, apply?) do
    scope = if apply? in [false, nil], do: [], else: context.scope
    name = module_name(context, plug)

    cond do
      name == nil or apply? not in [true, false, nil] -> {:last, last_name(plug)}
      scope == :unknown -> {:last, last_name(plug)}
      true -> Enum.join(scope ++ [name], ".")
    end
  end

  defp module_name(context, {:__aliases__, meta, parts}),
    do: unprefixed(Aliases.full_name(parts, context.aliases, meta[:line]))

  # `Elixir.MyAppWeb` and `MyAppWeb` are one module (`Module.concat/2` drops the prefix).
  defp unprefixed(nil), do: nil
  defp unprefixed(name), do: String.replace_prefix(name, "Elixir.", "")

  defp last_name({:__aliases__, _, parts}), do: Atom.to_string(List.last(parts))

  # `scope path: p, alias: a` and the options of a positional form: no `alias:` keeps the
  # outer scope.
  defp option_scope(context, opts), do: join_scope(context, opts[:alias])

  # `scope x do`: a literal path keeps the scope; anything else may hold the options.
  defp path_scope(context, path, opts) do
    if path?(path, context) or Keyword.keys(opts) != [:do],
      do: option_scope(context, opts),
      else: :unknown
  end

  # What `Phoenix.Router.Scope` does with an alias: false resets, nil keeps, else appends.
  defp join_scope(_context, false), do: []
  defp join_scope(context, nil), do: context.scope
  defp join_scope(%{scope: :unknown}, _alias), do: :unknown

  defp join_scope(context, {:__aliases__, _, _} = alias_ast) do
    case module_name(context, alias_ast) do
      nil -> :unknown
      name -> context.scope ++ [name]
    end
  end

  defp join_scope(_context, _not_literal), do: :unknown

  # `{positional arguments, keyword arguments (the `do:` block included)}` of a router macro.
  defp arguments(args) do
    {keywords, positional} = Enum.split_with(args, &Keyword.keyword?/1)
    {positional, Enum.concat(keywords)}
  end

  defp path?({:<<>>, _, _}, _context), do: true
  defp path?({name, _, ctx}, context) when is_atom(ctx), do: is_map_key(context.paths, name)
  defp path?(path, _context), do: is_binary(path)

  # A variable of a `for` over literal paths has the segments of each: which of the routes was
  # taken is not known, as for two routes to one action.
  defp segments({name, _, ctx}, context) when is_atom(name) and is_atom(ctx),
    do: context.paths |> Map.get(name, []) |> Enum.flat_map(&segments/1) |> Enum.uniq()

  defp segments(path, _context), do: segments(path)

  defp segments(path) when is_binary(path),
    do: for([_, segment] <- Regex.scan(~r/[:*](\w+)/, path), do: segment)

  # An interpolated path: its literal parts, kept apart so that no name spans a `#{}`.
  defp segments({:<<>>, _, parts}),
    do: parts |> Enum.map_join(&if(is_binary(&1), do: &1, else: "#")) |> segments()

  defp segments(_not_literal), do: []

  # A list that is not a literal keeps every action: an action without a route is never
  # dispatched, so its exemption changes nothing that runs.
  defp resource_actions(opts, singleton?) do
    all = if singleton?, do: @actions -- [:index], else: @actions

    case {opts[:only], opts[:except]} do
      {only, _} when is_list(only) -> Enum.filter(all, &(&1 in only))
      {nil, except} when is_list(except) -> all -- except
      _ -> all
    end
  end

  defp string_option(opts, key, default) do
    case opts[key] do
      value when is_binary(value) -> value
      _ -> default
    end
  end

  # `Phoenix.Naming.resource_name(controller, "Controller")`.
  defp resource_name(ctrl),
    do: ctrl |> String.replace_suffix("Controller", "") |> Macro.underscore()

  defp guarded_vars(nil), do: []

  defp guarded_vars(guard) do
    {_ast, acc} =
      Macro.prewalk(guard, [], fn
        {fun, _, [{var, _, ctx} | _]} = node, acc
        when is_atom(fun) and is_atom(var) and is_atom(ctx) ->
          if String.starts_with?(Atom.to_string(fun), "is_"),
            do: {node, [var | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end
end

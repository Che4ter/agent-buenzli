defmodule Buenzli.Credo.ForbiddenLocalHelper do
  alias Buenzli.Credo.Common.Writes

  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      shapes: [],
      write_prefixes: Writes.default_write_prefixes() ++ ["invite"],
      placeholders: :error,
      web_path: "lib/my_app_web/",
      names: [
        blank_to_nil:
          {"MyApp.EctoHelpers",
           "cast/4 empty_values or EctoHelpers.blank_to_nil/2 in the changeset"},
        time_text:
          {nil, "the shared HH:MM formatter (MyAppWeb.TimeFormat)",
           body: ["Calendar.strftime"], except_paths: ["lib/my_app/core/"]},
        schedule_reload: {"MyAppWeb.PubSubTopic", "MyAppWeb.PubSubTopic.schedule_reload/1"},
        trim_blank: {nil, "update_change/3 in the changeset"}
      ]
    ],
    explanations: [
      check: """
      A helper that exists once must not be copied into views. `names:` maps a function
      name to `{owning_module_or_nil, hint}` or `{owner, hint, opts}`; a `def`/`defp` of
      that name in any other module is flagged. `opts`: `body:` (call patterns, the
      clause must make one of them: a different function that only shares the name,
      e.g. a `time_text/4` that picks a label, is not a copy) and `except_paths:` (path
      prefixes where the copy is required, e.g. a pure domain core, which may not call
      the web formatter). Normalising input (trim, blank to nil) belongs in the
      changeset (`cast/4` `empty_values:`, `update_change/3`), never in a view.
      `shapes:` (default `[]`, opt-in, advisory: below the bar, see the README Precision table) flags two normalising
      shapes in the web layer (the files under the `web_path:` prefix, default
      `"lib/my_app_web/"` as in SizeGuard; set it for an umbrella or another layout; with `shapes:` on
      and `web_path:` still at the `MyApp` placeholder the check gives one issue on line 1, like
      SizeGuard, and `placeholders: :allow` skips that) whatever the function is called:
      `:blank_to_nil` is a function that turns blank text into nil (`def f("")` returning
      nil next to a clause that returns that argument's text; or `if String.trim(x) == "",
      do: nil, else: x`, `case String.trim(x) do "" -> nil; t -> t end`, whose other branch
      gives the text back, as is or trimmed or recased);
      `:trim_params` is a `handle_event` that trims one of its own params
      (`String.trim(text)`, `text |> String.trim()`) outside a parse or a comparison.
      Both belong in the changeset (ECTO-02). They are read only in a module with a write
      path of its own: a call of another module named like a write (`write_prefixes:`), not
      counting the standard library, `Phoenix`, `Plug` and `JS`; a module that only searches
      or filters is left alone, and so is a helper module without such a call. A function
      that maps blank to another default, turns the text into something else (a parser, a
      display formatter), or trims a local literal, is not reported.
      Marker: `# local-helper-ok: <reason>`.
      """,
      params: [
        names: "Function name => {owner module (string) or nil, hint[, opts]}.",
        web_path: "Path prefix of the web layer, where `shapes:` are read.",
        placeholders: "`:error` (default) or `:allow` a `web_path:` still at the placeholder.",
        shapes:
          "Shapes reported whatever the name: `:blank_to_nil`, `:trim_params` (default none).",
        write_prefixes: "Function name prefixes that make a module's write path (`shapes:`)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Reads
  alias Credo.IssueMeta

  # Dependencies whose write-like names change no data (`JS.add_class`, `put_session`).
  @no_data ~w(Phoenix Plug JS)

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    if params |> Params.get(:shapes, __MODULE__) |> List.wrap() == [] do
      configured_run(source_file, params)
    else
      case Common.unconfigured(params, __MODULE__, [:web_path]) do
        nil ->
          configured_run(source_file, params)

        message ->
          # The `names:` part needs no web path: it runs, and the placeholder issue joins it.
          [Common.issue(Credo.IssueMeta.for(source_file, params), __MODULE__, message, 1)] ++
            configured_run(source_file, Keyword.put(params, :shapes, []))
      end
    end
  end

  # The placeholder `web_path:` notice joins the `names:` findings: the first file carries it,
  # the others run without the `shapes:` part, which the notice turns off anyway.
  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    notice? =
      params |> Params.get(:shapes, __MODULE__) |> List.wrap() != [] and
        Common.unconfigured(params, __MODULE__, [:web_path]) != nil

    Common.notice_once(
      exec,
      source_files,
      params,
      __MODULE__,
      notice?,
      Keyword.put(params, :shapes, []),
      &super(exec, &1, &2)
    )
  end

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)

    names =
      for {name, spec} <- Params.get(params, :names, __MODULE__),
          {owner, hint, opts} = normalize(spec),
          not excluded?(source_file.filename, opts),
          do: {name, {owner, hint, opts}}

    shapes = params |> Params.get(:shapes, __MODULE__) |> List.wrap()

    c = %{
      names: names,
      lines: lines,
      issue_meta: issue_meta,
      aliases: Aliases.aliases(ast),
      funs: if(shapes == [], do: %{}, else: Calls.functions(ast)),
      shapes: shapes,
      write_prefixes: Params.get(params, :write_prefixes, __MODULE__),
      web?: shapes != [] and web?(source_file.filename, Params.get(params, :web_path, __MODULE__))
    }

    {_ast, {_stack, issues}} = Macro.traverse(ast, {[], []}, &pre(&1, &2, c), &post/2)

    # one issue per copied function, not per clause
    issues
    |> Enum.reverse()
    |> Enum.uniq_by(& &1.message)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp normalize({owner, hint}), do: {owner, hint, []}
  defp normalize({owner, hint, opts}) when is_list(opts), do: {owner, hint, opts}

  defp excluded?(filename, opts) do
    file = filename |> to_string() |> Path.relative_to_cwd()
    Enum.any?(Keyword.get(opts, :except_paths, []), &String.starts_with?(file, &1))
  end

  # One entry per `defmodule`, as `post/2` drops one: {name, has a write path}; the name is
  # nil where the source does not spell it.
  defp pre({:defmodule, meta, args} = node, {stack, issues}, c) do
    name =
      case args do
        [{:__aliases__, _, _} | _] -> Aliases.full_name([{:__MODULE__, meta, nil}], c.aliases)
        _ -> nil
      end

    {node, {[{name, c.web? and write_path?(args, c)} | stack], issues}}
  end

  defp pre({kind, meta, [head | rest]} = node, {stack, issues}, c)
       when kind in [:def, :defp] do
    fname = fun_name(head)

    shapes =
      if match?([{_, true} | _], stack),
        do: shape_issues(c, kind, fname, meta[:line], head, rest),
        else: []

    {node, {stack, named_copy(c, stack, fname, meta, rest) ++ shapes ++ issues}}
  end

  defp pre(node, acc, _c), do: {node, acc}

  # The by-name copy of a helper that exists once (`names:`).
  defp named_copy(c, stack, fname, meta, rest) do
    with true <- is_atom(fname),
         {owner, hint, opts} <- Keyword.get(c.names, fname),
         false <- owner != nil and match?([{^owner, _} | _], stack),
         true <- body_matches?(rest, Keyword.get(opts, :body), c.aliases),
         false <- Common.marked?(c.lines, meta[:line], ["local-helper"]) do
      [
        Common.issue(
          c.issue_meta,
          __MODULE__,
          "local copy of #{fname}: use #{hint}.",
          meta[:line],
          to_string(fname)
        )
      ]
    else
      _ -> []
    end
  end

  # A call of another module named like a write, in the module or one nested in it.
  defp write_path?(module_ast, c) do
    {_ast, found} =
      Macro.prewalk(module_ast, false, fn node, acc ->
        case Calls.named_call(node, c.aliases) do
          {:remote, mod, fun, _arity, _line} -> {node, acc or write?(mod, fun, c)}
          _ -> {node, acc}
        end
      end)

    found
  end

  defp write?(mod, fun, c) do
    not Reads.library?(mod) and hd(String.split(mod, ".")) not in @no_data and
      Writes.write_name?(fun, c.write_prefixes)
  end

  # The opt-in normalising shapes, whatever the function is called (web layer only, in a
  # module with a write path). With no shape on (the default) nothing below runs.
  defp shape_issues(c, kind, fname, line, head, rest) do
    if Common.marked?(c.lines, line, ["local-helper"]),
      do: [],
      else: unmarked_shapes(c, kind, fname, line, head, rest)
  end

  # One issue per def: when both shapes match, :trim_params wins and :blank_to_nil is not read.
  defp unmarked_shapes(c, kind, fname, line, head, rest) do
    trim_params =
      if :trim_params in c.shapes, do: trimmed_param(c, kind, fname, line, head, rest), else: []

    cond do
      trim_params != [] -> trim_params
      :blank_to_nil in c.shapes -> blank_to_nil_shape(c, fname, line, head, rest)
      true -> []
    end
  end

  defp web?(filename, web_path) do
    filename |> to_string() |> Path.relative_to_cwd() |> String.starts_with?(web_path)
  end

  defp blank_to_nil_shape(c, fname, line, head, [first | _] = body) do
    if (blank_clause?(head, first) and text_sibling?(c, fname, head)) or
         blank_body?(body, c.aliases) do
      [
        Common.issue(
          c.issue_meta,
          __MODULE__,
          "#{fname} (line #{line}) turns blank text into nil: " <>
            "cast/4 empty_values or a shared blank_to_nil in the changeset.",
          line,
          to_string(fname)
        )
      ]
    else
      []
    end
  end

  defp blank_to_nil_shape(_c, _fname, _line, _head, _body), do: []

  # `defp f(""), do: nil` (one clause of a pair).
  defp blank_clause?(head, [{:do, nil}]), do: Enum.any?(head_args(head), &(&1 == ""))
  defp blank_clause?(_head, _body), do: false

  # A blank clause is a blank-to-nil copy only when a sibling clause returns the text at
  # that argument (as is or trimmed); a parse that returns something else is not one.
  defp text_sibling?(c, fname, head) do
    args = head_args(head)
    positions = for {"", i} <- Enum.with_index(args), do: i

    c.funs
    |> Map.get({fname, length(args)}, [])
    |> Enum.any?(fn clause ->
      Enum.any?(positions, fn i ->
        returns_text?(Enum.at(clause.args, i), clause.body, c.aliases)
      end)
    end)
  end

  defp returns_text?({name, _, ctx}, [{:do, expr} | _], aliases)
       when is_atom(name) and is_atom(ctx),
       do: text_of?(expr, {[name], [], aliases})

  defp returns_text?(_arg, _body, _aliases), do: false

  # True when `expr` is the text itself: a variable or source of `text` = {names, sources,
  # aliases}, as is or through a String function that returns text, at the end of a block.
  defp text_of?({:__block__, _, [_ | _] = exprs}, text), do: text_of?(List.last(exprs), text)

  defp text_of?({:|>, _, [arg, {_, _, []} = call]}, {_, _, aliases} = text),
    do: transform?(call, aliases) and text_of?(arg, text)

  defp text_of?({_, _, [arg | _]} = expr, {_, _, aliases} = text),
    do: (transform?(expr, aliases) and text_of?(arg, text)) or source?(expr, text)

  defp text_of?({name, _, ctx} = expr, {names, _, _} = text) when is_atom(ctx),
    do: name in names or source?(expr, text)

  defp text_of?(expr, text), do: source?(expr, text)

  defp source?(expr, {_names, sources, _aliases}), do: strip(expr) in sources

  defp strip(ast), do: Macro.prewalk(ast, &Macro.update_meta(&1, fn _ -> [] end))

  @transforms [
    :trim,
    :trim_leading,
    :trim_trailing,
    :downcase,
    :upcase,
    :capitalize,
    :replace,
    :slice
  ]

  defp transform?(node, aliases),
    do: match?({"String", fun} when fun in @transforms, Calls.target(node, aliases))

  defp trim?(node, aliases), do: Calls.target(node, aliases) == {"String", :trim}

  defp head_args({:when, _, [head | _]}), do: head_args(head)
  defp head_args({_name, _, args}) when is_list(args), do: args
  defp head_args(_head), do: []

  defp blank_body?(body, aliases) do
    trimmed = {trimmed_vars(body, aliases), aliases}

    {_ast, found} =
      Macro.prewalk(body, false, fn node, acc -> {node, acc or blank_to_nil?(node, trimmed)} end)

    found
  end

  # Variables bound to a trim call (`t = String.trim(x)`), with what was trimmed.
  defp trimmed_vars(body, aliases) do
    {_ast, vars} =
      Macro.prewalk(body, %{}, fn
        {:=, _, [{name, _, ctx}, rhs]} = node, acc when is_atom(name) and is_atom(ctx) ->
          case trim_source(rhs, aliases) do
            nil -> {node, acc}
            source -> {node, Map.put(acc, name, source)}
          end

        node, acc ->
          {node, acc}
      end)

    vars
  end

  # What a trim call, or a variable bound to one, trims: {names, sources} of the text, else nil.
  defp trimmed({name, _, ctx}, {vars, _aliases}) when is_atom(name) and is_atom(ctx) do
    case Map.fetch(vars, name) do
      {:ok, source} -> {[name], [source]}
      :error -> nil
    end
  end

  defp trimmed(call, {_vars, aliases}) do
    case trim_source(call, aliases) do
      nil -> nil
      source -> {[], [source]}
    end
  end

  # `if String.trim(x) == "", do: nil, else: x` and `case String.trim(x) do "" -> nil; t -> t end`,
  # also on a variable bound to a trim call. The other branch must give the text back.
  defp blank_to_nil?({:if, _, [{:==, _, [call, ""]}, opts]}, vars) when is_list(opts),
    do: Keyword.get(opts, :do) == nil and gives_back?(call, Keyword.get(opts, :else), vars)

  defp blank_to_nil?({:if, _, [{:!=, _, [call, ""]}, opts]}, vars) when is_list(opts),
    do: Keyword.get(opts, :else) == nil and gives_back?(call, Keyword.get(opts, :do), vars)

  defp blank_to_nil?({:case, _, [call, [do: clauses]]}, {_, aliases} = vars)
       when is_list(clauses) do
    case trimmed(call, vars) do
      nil ->
        false

      {names, sources} ->
        Enum.any?(clauses, &match?({:->, _, [[""], nil]}, &1)) and
          Enum.any?(clauses, fn
            {:->, _, [[pattern], body]} ->
              text_of?(body, {bound_name(pattern) ++ names, sources, aliases})

            _ ->
              false
          end)
    end
  end

  defp blank_to_nil?(_node, _vars), do: false

  defp gives_back?(call, expr, {_, aliases} = vars) do
    case trimmed(call, vars) do
      {names, sources} -> text_of?(expr, {names, sources, aliases})
      nil -> false
    end
  end

  defp bound_name({:when, _, [pattern | _]}), do: bound_name(pattern)
  defp bound_name({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: [name]
  defp bound_name(_pattern), do: []

  # The argument of a trim call (`String.trim(x)`, `x |> String.trim()`), without metadata.
  defp trim_source({:|>, _, [arg, call]}, aliases),
    do: if(trim?(call, aliases), do: strip(arg))

  defp trim_source({_, _, [arg | _]} = call, aliases),
    do: if(trim?(call, aliases), do: strip(arg))

  defp trim_source(_node, _aliases), do: nil

  # `handle_event` params trimmed outside a parse or a comparison.
  defp trimmed_param(c, kind, :handle_event, line, head, body) when kind in [:def, :defp] do
    params = head_vars(head)
    # Unpiped, so `String.trim(n) |> Integer.parse()` is read like the nested call.
    body = Calls.unpipe(body)
    skip = skipped_trims(body, c.aliases)

    {_ast, hit} =
      Macro.prewalk(body, nil, fn node, acc ->
        if is_nil(acc) and trim_of_param?(node, params, c.aliases) and node not in skip,
          do: {node, node},
          else: {node, acc}
      end)

    if hit,
      do: [
        Common.issue(
          c.issue_meta,
          __MODULE__,
          "handle_event (line #{line}) trims a param: pass the raw text; " <>
            "the write path (changeset or command) trims and refuses blank.",
          line,
          "String.trim"
        )
      ],
      else: []
  end

  defp trimmed_param(_c, _kind, _fname, _line, _head, _body), do: []

  defp head_vars(head) do
    {_ast, vars} =
      Macro.prewalk(head, MapSet.new(), fn
        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node,
           if(String.starts_with?(to_string(name), "_"), do: acc, else: MapSet.put(acc, name))}

        node, acc ->
          {node, acc}
      end)

    vars
  end

  defp trim_of_param?({_, _, [arg | _]} = call, params, aliases),
    do: trim?(call, aliases) and param_var?(arg, {params, aliases})

  defp trim_of_param?(_node, _params, _aliases), do: false

  # The param itself, or a read from it (`params["x"]`, `Map.get(params, "x")`,
  # `to_string(...)` of either).
  defp param_var?({name, _, ctx}, {params, _aliases}) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(params, name)

  defp param_var?({{:., _, [Access, :get]}, _, [source | _]}, names),
    do: param_var?(source, names)

  defp param_var?({:to_string, _, [arg]}, names), do: param_var?(arg, names)

  defp param_var?({_, _, [source | _]} = node, {_, aliases} = names),
    do:
      match?({"Map", fun} when fun in [:get, :fetch!], Calls.target(node, aliases)) and
        param_var?(source, names)

  defp param_var?(_node, _names), do: false

  @parsers %{
    "Integer" => [:parse],
    "Float" => [:parse],
    "Decimal" => [:parse],
    "Date" => [:from_iso8601, :from_iso8601!],
    "Time" => [:from_iso8601, :from_iso8601!],
    "DateTime" => [:from_iso8601],
    "NaiveDateTime" => [:from_iso8601, :from_iso8601!],
    "String" => [:to_integer, :to_float]
  }

  defp parser?({mod, fun}), do: fun in Map.get(@parsers, mod, [])
  defp parser?(nil), do: false

  # Trims whose result is only parsed or compared are not normalising.
  defp skipped_trims(body, aliases) do
    {_ast, skip} =
      Macro.prewalk(body, [], fn
        {op, _, [left, right]} = node, acc when op in [:==, :!=, :===, :!==] ->
          {node, [left, right | acc]}

        {_, _, [arg | _]} = node, acc ->
          {node, if(parser?(Calls.target(node, aliases)), do: [arg | acc], else: acc)}

        node, acc ->
          {node, acc}
      end)

    skip
  end

  defp body_matches?(_body, nil, _aliases), do: true

  defp body_matches?(body, patterns, aliases) do
    {_ast, found} =
      Macro.prewalk(body, false, fn node, acc ->
        case Calls.named_call(node, aliases) do
          {:remote, mod, fun, _arity, _line} ->
            {node, acc or Calls.call_matches?(mod, fun, patterns)}

          _ ->
            {node, acc}
        end
      end)

    found
  end

  defp post({:defmodule, _, _} = node, {[_ | stack], issues}), do: {node, {stack, issues}}
  defp post(node, acc), do: {node, acc}

  defp fun_name({:when, _, [head | _]}), do: fun_name(head)
  defp fun_name({name, _, _}) when is_atom(name), do: name
  defp fun_name(_), do: nil
end

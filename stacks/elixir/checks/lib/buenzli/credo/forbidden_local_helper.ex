defmodule Buenzli.Credo.ForbiddenLocalHelper do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      shapes: [],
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
      `shapes:` (default `[]`, opt-in, advisory until measured) flags two normalising
      shapes in the web layer (the files under the `web_path:` prefix, default
      `"lib/my_app_web/"` as in SizeGuard; set it for an umbrella or another layout; with `shapes:` on
      and `web_path:` still at the `MyApp` placeholder the check gives one issue on line 1, like
      SizeGuard, and `placeholders: :allow` skips that) whatever the function is called:
      `:blank_to_nil` is a function that turns blank text into nil (`def f("")` returning
      nil next to a clause that returns that argument's text, as is or trimmed; a parse
      whose other clause returns something else is not one, `if String.trim(x) == "", do: nil, ...`, `case String.trim(x) do "" -> nil`);
      `:trim_params` is a `handle_event` that trims one of its own params
      (`String.trim(text)`, `text |> String.trim()`) outside a parse or a comparison.
      Both belong in the changeset (ECTO-02). A function that maps blank to another
      default, or trims a local literal, is not reported.
      Marker: `# local-helper-ok: <reason>`.
      """,
      params: [
        names: "Function name => {owner module (string) or nil, hint[, opts]}.",
        web_path: "Path prefix of the web layer, where `shapes:` are read.",
        placeholders: "`:error` (default) or `:allow` a `web_path:` still at the placeholder.",
        shapes:
          "Shapes reported whatever the name: `:blank_to_nil`, `:trim_params` (default none)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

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

  defp pre({:defmodule, _, [{:__aliases__, _, parts}, _]} = node, {stack, issues}, _c) do
    outer = List.first(stack)
    own = Enum.join(parts, ".")
    name = if outer, do: outer <> "." <> own, else: own
    {node, {[name | stack], issues}}
  end

  defp pre({kind, meta, [head | rest]} = node, {stack, issues}, c)
       when kind in [:def, :defp] do
    fname = fun_name(head)
    shapes = shape_issues(c, kind, fname, meta[:line], head, rest)
    {node, {stack, named_copy(c, stack, fname, meta, rest) ++ shapes ++ issues}}
  end

  defp pre(node, acc, _c), do: {node, acc}

  # The by-name copy of a helper that exists once (`names:`).
  defp named_copy(c, stack, fname, meta, rest) do
    with true <- is_atom(fname),
         {owner, hint, opts} <- Keyword.get(c.names, fname),
         false <- owner != nil and List.first(stack) == owner,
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

  # The opt-in normalising shapes, whatever the function is called (web layer only).
  # With no shape on (the default) nothing below runs.
  defp shape_issues(%{web?: false}, _kind, _fname, _line, _head, _rest), do: []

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
    if (blank_clause?(head, first) and text_sibling?(c, fname, head)) or blank_body?(body) do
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
      Enum.any?(positions, fn i -> returns_text?(Enum.at(clause.args, i), clause.body) end)
    end)
  end

  defp returns_text?({name, _, ctx}, [{:do, expr} | _]) when is_atom(name) and is_atom(ctx),
    do: text_of?(expr, name)

  defp returns_text?(_arg, _body), do: false

  defp text_of?({name, _, ctx}, name) when is_atom(ctx), do: true

  defp text_of?({{:., _, [{:__aliases__, _, [:String]}, :trim]}, _, [arg]}, name),
    do: text_of?(arg, name)

  defp text_of?({:|>, _, [arg, {{:., _, [{:__aliases__, _, [:String]}, :trim]}, _, []}]}, name),
    do: text_of?(arg, name)

  defp text_of?(_expr, _name), do: false

  defp head_args({:when, _, [head | _]}), do: head_args(head)
  defp head_args({_name, _, args}) when is_list(args), do: args
  defp head_args(_head), do: []

  defp blank_body?(body) do
    trimmed = trimmed_vars(body)

    {_ast, found} =
      Macro.prewalk(body, false, fn node, acc -> {node, acc or blank_to_nil?(node, trimmed)} end)

    found
  end

  # Variables bound to a trim call (`t = String.trim(x)`), for the two-step form.
  defp trimmed_vars(body) do
    {_ast, vars} =
      Macro.prewalk(body, MapSet.new(), fn
        {:=, _, [{name, _, ctx}, rhs]} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node, if(trim_call?(rhs), do: MapSet.put(acc, name), else: acc)}

        node, acc ->
          {node, acc}
      end)

    vars
  end

  defp trimmed?({name, _, ctx}, vars) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(vars, name)

  defp trimmed?(call, _vars), do: trim_call?(call)

  # `if String.trim(x) == "", do: nil, ...` and `case String.trim(x) do "" -> nil`,
  # also on a variable bound to a trim call.
  defp blank_to_nil?({:if, _, [{:==, _, [call, ""]}, opts]}, vars) when is_list(opts),
    do: trimmed?(call, vars) and Keyword.get(opts, :do) == nil

  defp blank_to_nil?({:if, _, [{:!=, _, [call, ""]}, opts]}, vars) when is_list(opts),
    do: trimmed?(call, vars) and Keyword.has_key?(opts, :else) and Keyword.get(opts, :else) == nil

  defp blank_to_nil?({:case, _, [call, [do: clauses]]}, vars) when is_list(clauses),
    do: trimmed?(call, vars) and Enum.any?(clauses, &match?({:->, _, [[""], nil]}, &1))

  defp blank_to_nil?(_node, _vars), do: false

  defp trim_call?({{:., _, [{:__aliases__, _, [:String]}, :trim]}, _, [_ | _]}), do: true

  defp trim_call?({:|>, _, [_, {{:., _, [{:__aliases__, _, [:String]}, :trim]}, _, []}]}),
    do: true

  defp trim_call?({:|>, _, [_, call]}), do: trim_call?(call)
  defp trim_call?(_node), do: false

  # `handle_event` params trimmed outside a parse or a comparison.
  defp trimmed_param(c, kind, :handle_event, line, head, body) when kind in [:def, :defp] do
    params = head_vars(head)
    skip = skipped_trims(body)

    {_ast, hit} =
      Macro.prewalk(body, nil, fn node, acc ->
        if is_nil(acc) and trim_of_param?(node, params) and node not in skip,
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

  defp trim_of_param?({{:., _, [{:__aliases__, _, [:String]}, :trim]}, _, [arg | _]}, params),
    do: param_var?(arg, params)

  defp trim_of_param?({:|>, _, [arg, call]}, params),
    do:
      match?({{:., _, [{:__aliases__, _, [:String]}, :trim]}, _, []}, call) and
        param_var?(arg, params)

  defp trim_of_param?(_node, _params), do: false

  # The param itself, or a read from it (`params["x"]`, `Map.get(params, "x")`,
  # `to_string(...)` of either, a pipe that starts there).
  defp param_var?({name, _, ctx}, params) when is_atom(name) and is_atom(ctx),
    do: MapSet.member?(params, name)

  defp param_var?({{:., _, [Access, :get]}, _, [source | _]}, params),
    do: param_var?(source, params)

  defp param_var?({{:., _, [{:__aliases__, _, [:Map]}, fun]}, _, [source | _]}, params)
       when fun in [:get, :fetch!],
       do: param_var?(source, params)

  defp param_var?({:to_string, _, [arg]}, params), do: param_var?(arg, params)
  defp param_var?({:|>, _, [left, _call]}, params), do: param_var?(left, params)
  defp param_var?(_node, _params), do: false

  # Trims whose result is only parsed or compared are not normalising.
  defp skipped_trims(body) do
    {_ast, skip} =
      Macro.prewalk(body, [], fn
        {{:., _, [{:__aliases__, _, [mod]}, :parse]}, _, [arg | _]} = node, acc
        when mod in [:Integer, :Float] ->
          {node, [arg | acc]}

        {op, _, [left, right]} = node, acc when op in [:==, :!=, :===, :!==] ->
          {node, [left, right | acc]}

        node, acc ->
          {node, acc}
      end)

    skip
  end

  defp body_matches?(_body, nil, _aliases), do: true

  defp body_matches?(body, patterns, aliases) do
    {_ast, found} =
      Macro.prewalk(body, false, fn node, acc ->
        case Calls.call_of(node, aliases) do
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

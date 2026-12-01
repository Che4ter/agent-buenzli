defmodule PhoenixGuardrails.Credo.UnsafeApi do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [categories: [], sobelow: %{}, placeholders: :error],
    explanations: [
      check: """
      Unsafe APIs (UNSAFE-01): every call of an unsafe API carries
      `# unsafe-ok: <category>: <reason>` (UNSAFE-02) on its line or in the comment block
      directly above it. A marker of another category, an empty reason or a marker cut off
      by code or a blank line does not exempt. Existing sites are held by the per-file count
      in `config/guardrails_baseline.exs` (key `UnsafeApi`), which only falls.

      A SQL string that is not a compile-time literal (interpolation of anything but a module
      attribute, `<>` with a non-constant operand, a variable or a call) is reported in every
      file and no marker exempts it (UNSAFE-03). Raw SQL through a variable repo
      (`repo.query!`, as in `Ecto.Multi.run` callbacks) is seen like `Repo.query!`. `fragment/1`
      takes only a literal (the compiler enforces it, UNSAFE-04), so it is never escalated; it
      still needs its `sql` marker. Calls inside a module attribute body run at compile time
      and are skipped (UNSAFE-06: compile-time conversion of static data needs no marker).

      Every `# sobelow_skip [...]` comment line and every `@sobelow_skip [...]` module
      attribute needs the matching `unsafe-ok` marker in the same comment block (UNSAFE-19):
      the skip says that a site is exempt, the marker says why.

      The default `categories:` table is empty, so without it the check reads only the
      Sobelow skips. A table still holding the `MyApp` placeholder (a call pattern or a path
      the example config carries) reports once on line 1; `placeholders: :allow` skips that
      for an app really named `MyApp`; `config.credo.exs.example` carries a table to copy. Scope the check with
      Credo's `files:`.

      Params:

        * `categories`: a list of maps, one row per rule id and call set:
          * `name` (the marker category, UNSAFE-02 names), `id` (the rule id cited in the
            message)
          * `calls`: remote-call patterns (`Calls.call_matches?/3` grammar after alias
            resolution), each a string or `{pattern, sql_arg}` naming the argument that holds
            the SQL string (default 0)
          * `receivers` and `receiver_calls`: calls on a variable of that name
            (`repo.query!(sql, ...)`), each function a string or `{name, sql_arg}`
          * `locals`: unqualified call names (`fragment`); `inside`: count the locals only
            inside one of these calls (`identifier` inside `fragment`)
          * `hard_when: :interpolated | nil`, `hard_except` (paths where an interpolated
            string is an ordinary site that takes the marker)
          * `non_literal_arg`: report only when that argument is not a compile-time literal
          * `uses`: only in modules with `use <Module>`; `paths`, `except`: path prefixes
        * `sobelow`: Sobelow finding class (or class prefix) => category of its marker; a
          class not in the map accepts a reasoned marker of any category
      """,
      params: [
        categories: "The category table, see above.",
        sobelow: "Sobelow class => marker category."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params),
    do: Common.when_configured(source_file, params, __MODULE__, [:categories], &configured_run/2)

  defp configured_run(%SourceFile{} = source_file, params) do
    file = source_file.filename |> Path.expand() |> Path.relative_to_cwd()
    issue_meta = IssueMeta.for(source_file, params)
    ast = SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    lines = SourceFile.lines(source_file)

    categories =
      params
      |> Params.get(:categories, __MODULE__)
      |> Enum.filter(&applies?(&1, file, ast))

    ast = Calls.unpipe(ast)
    anchors = match_anchors(ast)

    {hard, ratchet} =
      ast
      |> hits(categories, aliases)
      |> Enum.uniq_by(fn {cat, line, trigger, hard?} -> {cat.name, line, trigger, hard?} end)
      |> Enum.map(fn {cat, line, trigger, hard?} ->
        {cat, line, trigger, hard?(cat, hard?, file)}
      end)
      |> Enum.reject(fn {cat, line, _trigger, hard?} ->
        not hard? and marked_at?(lines, line, Map.get(anchors, line), cat.name)
      end)
      |> Enum.split_with(fn {_cat, _line, _trigger, hard?} -> hard? end)

    hard =
      for {cat, line, trigger, _} <- hard,
          do: issue(issue_meta, hard_message(cat, trigger), line, trigger)

    skips = sobelow_skips(source_file, lines)

    ratchet =
      for(
        {cat, line, trigger, _} <- ratchet,
        do: issue(issue_meta, message(cat, trigger), line, trigger)
      ) ++ sobelow_issues(skips, lines, Params.get(params, :sobelow, __MODULE__), issue_meta)

    # A hard site is outside the baseline: no allowance covers it.
    Enum.sort_by(
      hard ++ Common.finish(ratchet, __MODULE__, source_file, issue_meta),
      & &1.line_no
    )
  end

  defp issue(issue_meta, message, line, trigger),
    do: Common.issue(issue_meta, __MODULE__, message, line, trigger)

  # `# unsafe-ok: sql: why`: the category and the reason are read by `Common.marked?/3`
  # (marker `"unsafe:sql"`).
  defp marked?(lines, line, category), do: Common.marked?(lines, line, ["unsafe:" <> category])

  # `mix format` moves a comment above `x =\n  call(...)` to the line of the match, so a
  # call on the right side of a multi-line match also takes the marker above the match.
  defp marked_at?(lines, line, nil, category), do: marked?(lines, line, category)

  defp marked_at?(lines, line, anchor, category),
    do: marked?(lines, line, category) or marked?(lines, anchor, category)

  # Line of each right-hand side's first line => line of its `=` match, when they differ.
  defp match_anchors(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, %{}, fn
        {:=, meta, [_lhs, rhs]} = node, acc ->
          line = meta[:line]
          rhs_line = rhs_line(rhs)

          if is_integer(line) and is_integer(rhs_line) and rhs_line > line,
            do: {node, Map.put_new(acc, rhs_line, line)},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp rhs_line({{:., meta, _}, _, _}), do: meta[:line]
  defp rhs_line({_, meta, _}) when is_list(meta), do: meta[:line]
  defp rhs_line(_rhs), do: nil

  defp applies?(cat, file, ast) do
    in_paths?(file, Map.get(cat, :paths)) and
      not Enum.any?(Map.get(cat, :except, []), &String.starts_with?(file, &1)) and
      (is_nil(cat[:uses]) or Calls.uses?(ast, [cat.uses]))
  end

  defp in_paths?(_file, nil), do: true
  defp in_paths?(file, paths), do: Enum.any?(paths, &String.starts_with?(file, &1))

  defp hard?(cat, interpolated?, file) do
    interpolated? and cat[:hard_when] == :interpolated and
      not Enum.any?(Map.get(cat, :hard_except, []), &String.starts_with?(file, &1))
  end

  defp message(cat, trigger),
    do:
      "#{cat.id}: #{trigger} is an unsafe API (#{cat.name}); use the safe API, or mark the " <>
        "site `# unsafe-ok: #{cat.name}: <reason>`"

  defp hard_message(cat, trigger),
    do:
      "#{cat.id}: #{trigger} gets a SQL string built at runtime; no marker exempts it: " <>
        "keep the SQL a literal and pass values as $n parameters"

  ## Calls

  defp hits(ast, categories, aliases) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        # A module attribute body is evaluated at compile time.
        {:@, _, [{name, _, [_value]}]}, acc when is_atom(name) ->
          {:compile_time, acc}

        node, acc ->
          {node, Enum.flat_map(categories, &node_hits(node, &1, aliases)) ++ acc}
      end)

    acc
  end

  defp node_hits(node, cat, aliases) do
    case Calls.call_of(node, aliases) do
      {:remote, mod, fun, _arity, line} when is_binary(mod) ->
        remote_hits(node, cat, mod, fun, line)

      {:local, name, _arity, line} ->
        local_hits(node, cat, Atom.to_string(name), line, aliases)

      nil ->
        receiver_hits(node, cat)

      _ ->
        []
    end
  end

  defp remote_hits(node, cat, mod, fun, line) do
    case Enum.find(Map.get(cat, :calls, []), &Calls.call_matches?(mod, fun, [pattern(&1)])) do
      nil ->
        []

      call ->
        if wanted?(node, cat),
          do: [{cat, line, "#{mod}.#{fun}", not_literal?(arg(node, sql_arg(call)))}],
          else: []
    end
  end

  # `repo.query!(...)`: a remote call on a variable, which `Calls.call_of/2` does not see.
  defp receiver_hits({{:., _, [{var, _, ctx}, fun]}, meta, args} = node, cat)
       when is_atom(var) and is_atom(ctx) and is_atom(fun) and is_list(args) do
    with true <- Atom.to_string(var) in Map.get(cat, :receivers, []),
         call when not is_nil(call) <-
           Enum.find(Map.get(cat, :receiver_calls, []), &(pattern(&1) == Atom.to_string(fun))) do
      [{cat, meta[:line], "#{var}.#{fun}", not_literal?(arg(node, sql_arg(call)))}]
    else
      _ -> []
    end
  end

  defp receiver_hits(_node, _cat), do: []

  defp pattern({pattern, _sql_arg}), do: pattern
  defp pattern(pattern), do: pattern

  defp sql_arg({_pattern, sql_arg}), do: sql_arg
  defp sql_arg(_pattern), do: 0

  defp local_hits(node, cat, name, line, aliases) do
    locals = Map.get(cat, :locals, [])

    cond do
      cat[:inside] && name in cat.inside ->
        node |> args() |> nested_hits(%{cat | inside: nil}, aliases)

      cat[:inside] ->
        []

      name in locals and wanted?(node, cat) ->
        [{cat, line, name, false}]

      true ->
        []
    end
  end

  # The locals of an `inside` row, reached through the arguments of the enclosing call.
  defp nested_hits(args, cat, aliases) do
    {_ast, acc} =
      Macro.prewalk(args, [], fn node, acc -> {node, nested_hit(node, cat, aliases) ++ acc} end)

    acc
  end

  defp nested_hit(node, cat, aliases) do
    with {:local, name, _arity, line} <- Calls.call_of(node, aliases),
         name = Atom.to_string(name),
         true <- name in cat.locals do
      [{cat, line, name, false}]
    else
      _ -> []
    end
  end

  defp wanted?(node, %{non_literal_arg: index}), do: literal(arg(node, index)) != :literal
  defp wanted?(_node, _cat), do: true

  defp args({_, _, args}) when is_list(args), do: args
  defp args(_node), do: []

  defp arg(node, index), do: node |> args() |> Enum.at(index)

  # UNSAFE-03: anything not shown to be a compile-time literal, a variable included.
  defp not_literal?(ast), do: literal(ast) != :literal

  # :literal (a compile-time constant: binary, module attribute, a `<>` chain or an
  # interpolation of those), :interpolated (built at runtime from a non-constant part),
  # or :unknown (a variable or a call: not shown to be a literal).
  defp literal(ast) when is_binary(ast), do: :literal
  defp literal({:@, _, [{name, _, ctx}]}) when is_atom(name) and is_atom(ctx), do: :literal

  defp literal({:<>, _, [left, right]}),
    do:
      if(literal(left) == :literal and literal(right) == :literal,
        do: :literal,
        else: :interpolated
      )

  defp literal({:<<>>, _, parts}) when is_list(parts),
    do: if(Enum.all?(parts, &constant_part?/1), do: :literal, else: :interpolated)

  defp literal({sigil, _, [{:<<>>, _, _} = string, _mods]}) when sigil in [:sigil_s, :sigil_S],
    do: literal(string)

  defp literal(_ast), do: :unknown

  defp constant_part?(part) when is_binary(part), do: true

  defp constant_part?({:"::", _, [{{:., _, [Kernel, :to_string]}, _, [expr]}, _type]}),
    do: literal(expr) == :literal

  defp constant_part?(_part), do: false

  ## Sobelow skips (UNSAFE-19)

  # A comment line of its own: prose in a docstring or a trailing comment is not a skip.
  @sobelow ~r/^\s*#\s*sobelow_skip\s*\[([^\]]*)\]/

  # `{line, [class]}` per `# sobelow_skip [...]` comment and per `@sobelow_skip [...]`
  # module attribute.
  defp sobelow_skips(source_file, lines) do
    comments =
      for {no, text} <- lines, [_, list] <- [Regex.run(@sobelow, text)] do
        {no, ~r/"([^"]+)"/ |> Regex.scan(list) |> Enum.map(&Enum.at(&1, 1))}
      end

    {_ast, attrs} =
      source_file
      |> SourceFile.ast()
      |> Macro.prewalk([], fn
        {:@, meta, [{:sobelow_skip, _, [list]}]} = node, acc when is_list(list) ->
          {node, [{meta[:line], Enum.filter(list, &is_binary/1)} | acc]}

        node, acc ->
          {node, acc}
      end)

    comments ++ Enum.reverse(attrs)
  end

  defp sobelow_issues(skips, lines, classes, issue_meta) do
    by_no = Map.new(lines)

    for {no, skip_classes} <- skips,
        categories = Enum.map(skip_classes, &category(&1, classes)),
        not block_marked?(lines, by_no, no, categories) do
      issue(issue_meta, sobelow_message(Map.get(by_no, no, ""), categories), no, "sobelow_skip")
    end
  end

  # Exact class, else the longest prefix class (`Traversal` for `Traversal.FileModule`).
  defp category(class, classes) do
    classes
    |> Enum.filter(fn {key, _} -> class == key or String.starts_with?(class, key <> ".") end)
    |> Enum.max_by(fn {key, _} -> String.length(key) end, fn -> {nil, nil} end)
    |> elem(1)
  end

  # The marker may sit above or below the skip line in its comment block: the shared parser
  # is asked at the first line after the block, so the whole block is "the block above".
  defp block_marked?(lines, by_no, no, categories) do
    after_block =
      no |> Stream.iterate(&(&1 + 1)) |> Enum.find(&(not comment?(Map.get(by_no, &1))))

    Enum.all?(categories, fn
      nil -> Common.marked?(lines, after_block, ["unsafe:*"])
      category -> marked?(lines, after_block, category)
    end)
  end

  defp comment?(text) when is_binary(text), do: Regex.match?(~r/^\s*#/, text)
  defp comment?(_text), do: false

  defp sobelow_message(text, categories) do
    named = categories |> Enum.map(&(&1 || "<category>")) |> Enum.uniq() |> Enum.join(", ")

    "UNSAFE-19: `#{String.trim(text)}` needs `# unsafe-ok: #{named}: <reason>` in the same " <>
      "comment block: the skip says that the site is exempt, the marker says why"
  end
end

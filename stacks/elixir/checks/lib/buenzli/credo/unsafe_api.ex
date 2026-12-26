defmodule Buenzli.Credo.UnsafeApi do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      categories: [],
      sobelow: %{},
      detectors: [:weak_hash, :ssrf, :redirect, :html],
      placeholders: :error
    ],
    explanations: [
      check: """
      Unsafe APIs (UNSAFE-01): every call of an unsafe API carries
      `# unsafe-ok: <category>: <reason>` (UNSAFE-02) on its line or in the comment block
      directly above it. A marker of another category, an empty reason or a marker cut off
      by code or a blank line does not exempt. Existing sites are held by the per-file count
      in `config/buenzli_baseline.exs` (key `UnsafeApi`), which only falls.

      A SQL string that is not a compile-time literal (interpolation of anything but a module
      attribute, `<>` with a non-constant operand, a variable or a call) is reported in every
      file and no marker exempts it (UNSAFE-03). Raw SQL through a variable repo
      (`repo.query!`, as in `Ecto.Multi.run` callbacks) is seen like `Repo.query!`. `fragment/1`
      takes only a literal (the compiler enforces it, UNSAFE-04), so it is never escalated; it
      still needs its `sql` marker. Calls inside a module attribute body run at compile time
      and are skipped (UNSAFE-06: compile-time conversion of static data needs no marker).
      A row named `atom` also skips compile-time code: a macro body outside `quote`, function
      heads, and module-body code outside a function or test (the `def`s and tests inside a
      module-level `if`, `for` or `case` are still runtime); inside a `quote` only a
      conversion of a literal (or `unquote` of one) is skipped, since the quoted code runs in
      the caller. It also skips a conversion of a variable bounded by `x in [literals]`
      (`~w[...]` or `@attr` too) in a clause guard, an enclosing `if` or a `case` clause
      guard, until the variable is rebound.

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
          * `except_calls`: call patterns of the same grammar that the row never reports
            (`:zlib.gzip` in a `:zlib.*` decompression row)
          * `receivers` and `receiver_calls`: calls on a variable of that name
            (`repo.query!(sql, ...)`), each function a string or `{name, sql_arg}`
          * `locals`: unqualified call names (`fragment`; a sigil by its function name,
            `sigil_r` with `non_literal_arg: 0` for a `~r` with interpolation); `inside`: count the locals only
            inside one of these calls (`identifier` inside `fragment`)
          * `hard_when: :interpolated | nil`, `hard_except` (paths where an interpolated
            string is an ordinary site that takes the marker)
          * `non_literal_arg`: report only when that argument is not a compile-time literal
          * `uses`: only in modules with `use <Module>`; `paths`, `except`: path prefixes
        * `sobelow`: Sobelow finding class (or class prefix) => category of its marker; a
          class not in the map accepts a reasoned marker of any category
        * `detectors`: shapes a call table cannot express, each reported in the UNSAFE-02
          category of its name (default `[:weak_hash, :ssrf, :redirect, :html]`, measured
          at 80% or more in every project with hits; `:timing` and `:path` are opt-in;
          `[]` turns all off):
          * `:redirect`: `redirect`/`push_navigate` with an `external:` that is not a literal
          * `:ssrf`: `Req.get/post/.../request/run` (bang forms too), `Finch.build`,
            `:httpc.request` with a URL (or `url:`/`base_url:`) that is not a literal; a
            request on a client variable (`Req.get(client, url: "/x")`) is reported, since its
            base is unknown
          * redirect and ssrf: a URL whose scheme and host are literal and end in `/` before
            the first data part (`"https://host/items/\#{id}"`, `"\#{@base}/items"`) is fixed,
            and so is a variable its function clause binds only by `url = <such a URL>`
          * `:timing`: `==`, `!=`, `===`, `!==` between a name with a `token`, `secret`,
            `signature` or `hmac` word (not `token_id`, `_count`, `_kind`, `_type`; a
            `digest` is a content hash, no secret) and a non-literal, outside Ecto queries;
            a side named like an identifier (`*_name`, `*_slug`, `*_id`, `.name`, `.slug`)
            against a side not named like a secret compares identifiers and is not reported
          * `:path`: a `File` call with a path argument that traces to outside data within its
            function clause: the params of `handle_event/3`, `handle_params/3`, `mount/3` or a
            controller action `(conn, params)`, a variable named `params` or `*_params`,
            `conn.params`/`path_params`/`query_params`/`body_params`, or a variable bound from
            those; `Path.safe_relative/2` ends the trace, and so does `Path.safe_join/2`
            (Elixir 1.21) unless its first argument, the root, traces to outside data;
            a server-built path is no site
          * `:html`: `raw/1`, `Phoenix.HTML.raw/1` or `{:safe, _}` of a non-literal (not the
            keyword pair `safe: v`; not a bare `raw/1` when the module defines its own `raw/1`),
            also in `~H` and, from 0.9.0, in `.heex` files (there with `:redirect`; the
            `categories:` rows and the other detectors read Elixir code only). The marker in a
            template is `<%!-- unsafe-ok: html: <reason> --%>`
          * `:weak_hash`: `:crypto.hash`/`hash_init` with `:md5` or `:sha` (a module attribute
            is judged by its value), `:crypto.mac(:hmac, :md5 | :sha, ...)`, `:erlang.md5`
          A pattern, a module attribute body and an Ecto query are not sites. The marker is
          `# unsafe-ok: <category>: <reason>` (`weak-hash` for `:weak_hash`). A site that a
          `categories:` row of the same category reports, or that a `sobelow_skip` of that
          category covers (in the comment block above the site or above its function, or
          `@sobelow_skip` on its function), is reported once, by that reporter. A
          `detectors:` value that is not a list of known names is one issue on line 1.
        * `sobelow`: Sobelow class (or class prefix) => the marker category a skip of it
          needs. Keys are classes of Sobelow 0.19.0 (`lib/sobelow.ex`, `get_mod/1`); the example
          config's map names each one it maps. A class not in the map accepts a marker of any
          category. A config notice (the placeholder table, `detectors:`) is
          reported once per run, on the first file whose Credo config comments do not drop it (for
          example a `credo:disable-for-this-file` with no check list, or with a list
          naming this check, also as a trailing comment), not per file.
      """,
      params: [
        categories: "The category table, see above.",
        sobelow: "Sobelow class => marker category.",
        detectors: "Detectors, see above (default weak_hash, ssrf, redirect, html)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Templates
  alias Buenzli.Credo.Common.UnsafeDetectors

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    case detectors_problem(Params.get(params, :detectors, __MODULE__)) do
      nil ->
        Common.when_configured(source_file, params, __MODULE__, [:categories], &configured_run/2)

      message ->
        [issue(IssueMeta.for(source_file, params), message, 1, "detectors")]
    end
  end

  # A config issue is one per run (`Common.report_once/4`), not one per file.
  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem =
      detectors_problem(Params.get(params, :detectors, __MODULE__)) ||
        Common.unconfigured(params, __MODULE__, [:categories])

    Common.once_per_run(
      exec,
      source_files,
      params,
      __MODULE__,
      problem,
      fn params ->
        Templates.run(exec, source_files, params, __MODULE__, &super(exec, &1, params))
      end
    )
  end

  # A config issue on line 1 (like a placeholder param) instead of a crash per file.
  defp detectors_problem(detectors) when is_list(detectors) do
    case Enum.reject(detectors, &(&1 in UnsafeDetectors.known())) do
      [] ->
        nil

      unknown ->
        "UnsafeApi: param :detectors names unknown detectors #{inspect(unknown)}; known: " <>
          known_detectors()
    end
  end

  defp detectors_problem(detectors),
    do:
      "UnsafeApi: param :detectors must be a list, got #{inspect(detectors)}; known: " <>
        known_detectors()

  defp known_detectors, do: UnsafeDetectors.known() |> Enum.sort() |> inspect()

  defp configured_run(%SourceFile{} = source_file, params) do
    file = source_file.filename |> Path.expand() |> Path.relative_to_cwd()
    issue_meta = IssueMeta.for(source_file, params)
    ast = SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    lines = SourceFile.lines(source_file)

    categories =
      params
      |> Params.get(:categories, __MODULE__)
      |> Enum.filter(&applies?(&1, file, ast, aliases))

    marker_text? = marker_text?(lines)
    bindings = if marker_text?, do: pipeline_bindings(ast), else: []
    ast = Calls.unpipe(ast)
    anchors = Heex.attr_anchor_lines(source_file)
    skips = sobelow_skips(source_file, lines)
    classes = Params.get(params, :sobelow, __MODULE__)

    with_spans = hits(ast, categories, aliases)
    spans = if marker_text?, do: call_spans(with_spans), else: %{}

    table =
      with_spans
      |> Enum.map(fn {cat, line, trigger, hard?, _last} -> {cat, line, trigger, hard?} end)
      |> Enum.uniq_by(fn {cat, line, trigger, hard?} -> {cat.name, line, trigger, hard?} end)

    detected =
      source_file
      |> UnsafeDetectors.hits(ast, Params.get(params, :detectors, __MODULE__), aliases)
      |> one_reporter(table, skips, classes, lines, ast)

    {hard, ratchet} =
      (table ++ detected)
      |> Enum.map(fn {cat, line, trigger, hard?} ->
        {cat, line, trigger, hard?(cat, hard?, file)}
      end)
      |> Enum.reject(fn {cat, line, trigger, hard?} ->
        not hard? and
          (marked_at?(lines, line, Map.get(anchors, line), cat.name) or
             marked_in_span?(lines, {line, trigger}, cat.name, spans, bindings))
      end)
      |> Enum.split_with(fn {_cat, _line, _trigger, hard?} -> hard? end)

    hard =
      for {cat, line, trigger, _} <- hard,
          do: issue(issue_meta, hard_message(cat, trigger), line, trigger)

    heex = heex_block_lines(source_file)

    ratchet =
      for(
        {cat, line, trigger, _} <- ratchet,
        do: issue(issue_meta, message(cat, trigger, line in heex), line, trigger)
      ) ++ sobelow_issues(skips, lines, classes, issue_meta)

    # A hard site is outside the baseline: no allowance covers it.
    Enum.sort_by(
      hard ++ Common.finish(ratchet, __MODULE__, source_file, issue_meta),
      & &1.line_no
    )
  end

  # One reporter per site: a detector site is dropped when a table row of its category
  # reports the same line, or a `sobelow_skip` of its category covers it (the skip is
  # reported, or its marker already says why).
  defp one_reporter([], _table, _skips, _classes, _lines, _ast), do: []

  defp one_reporter(detected, table, skips, classes, lines, ast) do
    taken = MapSet.new(table, fn {cat, line, _trigger, _hard?} -> {cat.name, line} end)
    by_no = Map.new(lines)

    clauses =
      if skips == [], do: [], else: ast |> Calls.functions() |> Map.values() |> List.flatten()

    for {cat, line, trigger} <- detected,
        not MapSet.member?(taken, {cat.name, line}),
        not Enum.any?(skips, &skip_covers?(&1, cat.name, line, by_no, clauses, classes)),
        do: {cat, line, trigger, false}
  end

  defp skip_covers?({no, skip_classes}, name, line, by_no, clauses, classes) do
    Enum.any?(skip_classes, &(category(&1, classes) == name)) and
      if(comment?(Map.get(by_no, no)),
        do: no in block_above(line, by_no) or above_function?(no, line, by_no, clauses),
        else: in_next_function?(no, line, clauses)
      )
  end

  # A `# sobelow_skip` comment whose block runs straight into a function head covers that
  # function, like `@sobelow_skip`.
  defp above_function?(no, line, by_no, clauses) do
    head = no |> Stream.iterate(&(&1 + 1)) |> Enum.find(&(not comment?(Map.get(by_no, &1))))
    Enum.any?(clauses, &(&1.line == head)) and in_next_function?(no, line, clauses)
  end

  # Line numbers of the contiguous comment block directly above `line`.
  defp block_above(line, by_no) do
    (line - 1) |> Stream.iterate(&(&1 - 1)) |> Enum.take_while(&comment?(Map.get(by_no, &1)))
  end

  # `@sobelow_skip` covers the first function clause after it.
  defp in_next_function?(no, line, clauses) do
    case clauses
         |> Enum.filter(&(is_integer(&1.line) and &1.line > no))
         |> Enum.min_by(& &1.line, fn -> nil end) do
      nil -> false
      clause -> clause.line <= line and line <= clause.end_line
    end
  end

  defp issue(issue_meta, message, line, trigger),
    do: Common.issue(issue_meta, __MODULE__, message, line, trigger)

  # `# unsafe-ok: sql: why`: the category and the reason are read by `Common.marked?/3`
  # (marker `"unsafe:sql"`).
  defp marked?(lines, line, category), do: Common.marked?(lines, line, ["unsafe:" <> category])

  # Common.marked? also reads the marker `mix format` moved above the enclosing element
  # (`x =\n  call(...)`, a multi-line keyword value). An attribute value of a multi-line
  # tag takes the HEEx marker above its tag (`Heex.attr_anchor_lines/1`).
  defp marked_at?(lines, line, nil, category), do: marked?(lines, line, category)

  defp marked_at?(lines, line, anchor, category),
    do: marked?(lines, line, category) or marked?(lines, anchor, category)

  # A marker is a comment: a file without one needs no span work.
  defp marker_text?(lines), do: Enum.any?(lines, fn {_no, text} -> text =~ "-ok:" end)

  # The flagged call's own span counts too: a marker above any line from the call's line to
  # its closing paren (`fragment(` with the marker above its string line), and, for a call
  # in a pipeline that starts on the line after its binding (`x =` then `|>` stages), the
  # marker above the binding line. `previous_line: false`: a trailing marker of the line
  # before belongs to that line.
  defp marked_in_span?(lines, {line, trigger}, category, spans, bindings) do
    last = Map.get(spans, {line, trigger}, line)
    markers = ["unsafe:" <> category]

    Enum.any?(line..last//1, &Common.marked?(lines, &1, markers, previous_line: false)) or
      Enum.any?(bindings, fn {bind, stage_lines} ->
        MapSet.member?(stage_lines, line) and
          Common.marked?(lines, bind, markers, previous_line: false)
      end)
  end

  # `{line, trigger} => last line` of each hit's call: its closing paren, else the last
  # line of its arguments. Calls with the same trigger on one line are one issue: the
  # narrowest span counts, so a marker inside one call's span does not cover the others.
  defp call_spans(hits) do
    Enum.reduce(hits, %{}, fn {_cat, line, trigger, _hard?, last}, acc ->
      Map.update(acc, {line, trigger}, last, &min(&1, last))
    end)
  end

  defp last_line(node) do
    {_node, last} =
      Macro.prewalk(node, 0, fn
        {_, meta, _} = n, acc when is_list(meta) ->
          {n, Enum.max([acc, meta[:line] || 0, get_in(meta, [:closing, :line]) || 0])}

        n, acc ->
          {n, acc}
      end)

    last
  end

  # `{binding line, stage lines}` of each `x =` whose pipeline starts on a later line. The
  # stage lines are the lines of the pipeline's own calls and arguments; the body of an `fn`
  # in a stage is not one (its sites are not the pipeline's: one marker must not cover them).
  defp pipeline_bindings(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {:=, meta, [_lhs, {:|>, _, _} = rhs]} = node, acc when is_list(meta) ->
          first = first_line(rhs)

          if is_integer(meta[:line]) and first > meta[:line],
            do: {node, [{meta[:line], stage_lines(rhs)} | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp stage_lines(rhs) do
    {_node, lines} =
      Macro.prewalk(rhs, MapSet.new(), fn
        {:fn, meta, _}, acc when is_list(meta) ->
          {nil, put_line(acc, meta[:line])}

        {_, meta, _} = n, acc when is_list(meta) ->
          acc = acc |> put_line(meta[:line]) |> put_line(get_in(meta, [:closing, :line]))
          {n, acc}

        n, acc ->
          {n, acc}
      end)

    lines
  end

  defp put_line(set, line) when is_integer(line), do: MapSet.put(set, line)
  defp put_line(set, _line), do: set

  defp first_line(node) do
    {_node, first} =
      Macro.prewalk(node, nil, fn
        {_, meta, _} = n, acc when is_list(meta) ->
          line = meta[:line]
          {n, if(is_integer(line), do: min(acc || line, line), else: acc)}

        n, acc ->
          {n, acc}
      end)

    first || 0
  end

  defp applies?(cat, file, ast, aliases) do
    in_paths?(file, Map.get(cat, :paths)) and
      not Enum.any?(Map.get(cat, :except, []), &String.starts_with?(file, &1)) and
      (is_nil(cat[:uses]) or Calls.uses?(ast, [cat.uses], aliases))
  end

  defp in_paths?(_file, nil), do: true
  defp in_paths?(file, paths), do: Enum.any?(paths, &String.starts_with?(file, &1))

  defp hard?(cat, interpolated?, file) do
    interpolated? and cat[:hard_when] == :interpolated and
      not Enum.any?(Map.get(cat, :hard_except, []), &String.starts_with?(file, &1))
  end

  # In a template a `#` is text on the page, so a hit there names the HEEx comment.
  defp message(cat, trigger, heex?) do
    marker = "unsafe-ok: #{cat.name}: <reason>"
    marker = if heex?, do: "<%!-- #{marker} --%>", else: "# #{marker}"

    "#{cat.id}: #{trigger} is an unsafe API (#{cat.name}); use the safe API, or mark the " <>
      "site `#{marker}`"
  end

  # The lines of a `.heex` file and of the `~H` sigils with lines of their own; a `~H` inside a
  # line of code takes the `#` marker above that line.
  defp heex_block_lines(%SourceFile{filename: filename} = source_file) do
    for {first, text} <- Common.heex_texts(source_file),
        String.ends_with?(filename, ".heex") or text =~ "\n",
        line <- first..(first + length(String.split(text, "\n")) - 1),
        into: MapSet.new(),
        do: line
  end

  defp hard_message(cat, trigger),
    do:
      "#{cat.id}: #{trigger} gets a SQL string built at runtime; no marker exempts it: " <>
        "keep the SQL a literal and pass values as $n parameters"

  ## Calls

  # Atom rows (UNSAFE-06) read an AST without its compile-time parts and its bounded
  # conversions; the other rows read the whole AST.
  defp hits(ast, categories, aliases) do
    {atom, other} = Enum.split_with(categories, &(&1.name == "atom"))

    walk_hits(ast, other, aliases) ++
      if(atom == [], do: [], else: walk_hits(runtime_only(ast), atom, aliases))
  end

  defp walk_hits(_ast, [], _aliases), do: []

  defp walk_hits(ast, categories, aliases) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        # A module attribute body is evaluated at compile time.
        {:@, _, [{name, _, [_value]}]}, acc when is_atom(name) ->
          {:compile_time, acc}

        node, acc ->
          case Enum.flat_map(categories, &node_hits(node, &1, aliases)) do
            [] ->
              {node, acc}

            found ->
              last = last_line(node)

              {node,
               Enum.map(found, fn {cat, line, trigger, hard?} ->
                 {cat, line, trigger, hard?, last}
               end) ++ acc}
          end
      end)

    acc
  end

  ## Compile-time and bounded atom conversions (UNSAFE-06)

  @runtime_defs [:def, :defp]
  @runtime_blocks [:test, :setup, :setup_all]
  @nested_modules [:defmodule, :defimpl, :defprotocol, :describe]

  # Outside a module (a script) the code is runtime; a module body is compile time except
  # for its function and test bodies.
  defp runtime_only({:defmodule, _, _} = node), do: module_body(node)

  defp runtime_only({:__block__, meta, exprs}) when is_list(exprs),
    do: {:__block__, meta, Enum.map(exprs, &runtime_only/1)}

  defp runtime_only(ast), do: runtime(ast, MapSet.new())

  defp module_body({kind, meta, args}) when kind in @nested_modules and is_list(args) do
    {kind, meta,
     Enum.map(args, fn
       [{:do, body} | rest] -> [{:do, module_exprs(body)} | rest]
       arg -> arg
     end)}
  end

  defp module_exprs({:__block__, meta, exprs}) when is_list(exprs),
    do: {:__block__, meta, Enum.map(exprs, &module_expr/1)}

  defp module_exprs(expr), do: module_expr(expr)

  defp module_expr({kind, _, args} = node) when kind in @nested_modules and is_list(args),
    do: module_body(node)

  # A function head is compile time (`def unquote(name)(x)`); the body is runtime.
  defp module_expr({kind, meta, [{:when, _, [_head, guard]} | rest]})
       when kind in @runtime_defs,
       do: {kind, meta, [:compile_time | runtime(rest, guard_bounded(guard))]}

  defp module_expr({kind, meta, [_head | rest]}) when kind in @runtime_defs,
    do: {kind, meta, [:compile_time | runtime(rest, MapSet.new())]}

  defp module_expr({kind, _, args} = node) when kind in @runtime_blocks and is_list(args),
    do: runtime(node, MapSet.new())

  # A macro body runs at expansion time; only its `quote` blocks become the caller's code.
  defp module_expr({kind, _, args}) when kind in [:defmacro, :defmacrop] and is_list(args),
    do:
      args
      |> nested(&match?({:quote, _, quote_args} when is_list(quote_args), &1))
      |> Enum.map(&quoted/1)
      |> block()

  # Other module-body code (`if`, `unless`, `for`, `case`, a macro call) runs at compile
  # time, but the functions and tests it defines run at runtime.
  defp module_expr(expr),
    do: expr |> nested(&definition?/1) |> Enum.map(&module_expr/1) |> block()

  @definitions @runtime_defs ++ @runtime_blocks ++ @nested_modules ++ [:defmacro, :defmacrop]

  defp definition?({kind, _, args}) when kind in @definitions and is_list(args), do: true
  defp definition?(_node), do: false

  # The outermost subtrees of `ast` that satisfy `pred?`.
  defp nested(ast, pred?) do
    cond do
      pred?.(ast) -> [ast]
      is_list(ast) -> Enum.flat_map(ast, &nested(&1, pred?))
      is_tuple(ast) -> ast |> Tuple.to_list() |> Enum.flat_map(&nested(&1, pred?))
      true -> []
    end
  end

  defp block([]), do: :compile_time
  defp block(nodes), do: {:__block__, [], nodes}

  # Code inside `quote` runs in the caller at runtime: a conversion is reported unless its
  # argument is a literal (or `unquote` of one).
  defp quoted({:quote, _, args}) when is_list(args) do
    Macro.prewalk(args, fn
      {{:., _, [_mod, _fun]}, _, [arg | rest]} = node ->
        if literal_arg?(arg), do: block(rest), else: node

      node ->
        node
    end)
  end

  defp literal_arg?({:unquote, _, [arg]}), do: literal_arg?(arg)
  defp literal_arg?(arg), do: is_binary(arg) or is_atom(arg) or is_number(arg)

  # Function and test bodies: a `quote` is read as the caller's code (above); a conversion of
  # a variable that a guard, `if` or `case` clause bounds by `in` a literal list is bounded,
  # until the variable is rebound.
  defp runtime({:quote, _, args} = node, _bounded) when is_list(args), do: quoted(node)

  defp runtime({:__block__, meta, exprs}, bounded) when is_list(exprs) do
    {exprs, _bounded} =
      Enum.map_reduce(exprs, bounded, fn expr, acc ->
        {runtime(expr, acc), MapSet.difference(acc, MapSet.new(rebound(expr)))}
      end)

    {:__block__, meta, exprs}
  end

  defp runtime({:if, meta, [condition, clauses]}, bounded) when is_list(clauses) do
    inner = MapSet.union(bounded, guard_bounded(condition))

    {:if, meta,
     [
       runtime(condition, bounded),
       Enum.map(clauses, fn
         {:do, body} -> {:do, runtime(body, inner)}
         {key, body} -> {key, runtime(body, bounded)}
       end)
     ]}
  end

  defp runtime({:->, meta, [[{:when, wmeta, [pattern, guard]}], body]}, bounded),
    do:
      {:->, meta,
       [
         [{:when, wmeta, [pattern, guard]}],
         runtime(body, MapSet.union(bounded, guard_bounded(guard)))
       ]}

  defp runtime({form, meta, args} = node, bounded) when is_list(args) do
    if bounded_call?(node, bounded),
      do: runtime(block(tl(args)), bounded),
      else: {runtime(form, bounded), meta, runtime(args, bounded)}
  end

  defp runtime(list, bounded) when is_list(list), do: Enum.map(list, &runtime(&1, bounded))

  defp runtime({left, right}, bounded), do: {runtime(left, bounded), runtime(right, bounded)}

  defp runtime(other, _bounded), do: other

  defp rebound({:=, _, [lhs, _rhs]}), do: Calls.pattern_vars(lhs)
  defp rebound(_expr), do: []

  # A remote call whose first argument is a bounded variable.
  defp bounded_call?({{:., _, [_mod, _fun]}, _, [{var, _, ctx} | _]}, bounded)
       when is_atom(var) and is_atom(ctx),
       do: MapSet.member?(bounded, var)

  defp bounded_call?(_node, _bounded), do: false

  # Variables a guard or condition bounds: `x in [literals]`, `x in ~w[...]` or
  # `x in @attr`, alone or joined by `and` (an `or` bounds nothing).
  defp guard_bounded({:and, _, [left, right]}),
    do: MapSet.union(guard_bounded(left), guard_bounded(right))

  defp guard_bounded({:in, _, [{var, _, ctx}, list]}) when is_atom(var) and is_atom(ctx),
    do: if(literal_list?(list), do: MapSet.new([var]), else: MapSet.new())

  defp guard_bounded(_guard), do: MapSet.new()

  defp literal_list?(list) when is_list(list),
    do: Enum.all?(list, &(is_binary(&1) or is_atom(&1) or is_number(&1)))

  defp literal_list?({sigil, _, [{:<<>>, _, [text]}, _mods]})
       when sigil in [:sigil_w, :sigil_W] and is_binary(text),
       do: true

  defp literal_list?({:@, _, [{name, _, ctx}]}) when is_atom(name) and is_atom(ctx), do: true
  defp literal_list?(_list), do: false

  defp node_hits(node, cat, aliases) do
    case Calls.readings(node, aliases) do
      [] -> sigil_hits(node, cat, aliases) ++ receiver_hits(node, cat)
      calls -> first_hits(calls, node, cat, aliases)
    end
  end

  # One site, one reading: a row may name an own function in `calls:` and in `locals:`.
  defp first_hits(calls, node, cat, aliases) do
    Enum.find_value(calls, [], fn call ->
      case call_hits(call, node, cat, aliases) do
        [] -> nil
        hits -> hits
      end
    end)
  end

  defp call_hits({:remote, mod, fun, _arity, line}, node, cat, _aliases),
    do: remote_hits(node, cat, mod, fun, line)

  defp call_hits({:local, name, _arity, line}, node, cat, aliases),
    do: local_hits(node, cat, Atom.to_string(name), line, aliases)

  # A sigil (`~r/.../`) is a special form for `Calls.call_of/2`; a row names it in
  # `locals:` by its function name (`sigil_r`).
  defp sigil_hits({name, meta, [{:<<>>, _, _}, mods]} = node, cat, aliases)
       when is_atom(name) and is_list(mods) do
    if String.starts_with?(Atom.to_string(name), "sigil_"),
      do: local_hits(node, cat, Atom.to_string(name), meta[:line], aliases),
      else: []
  end

  defp sigil_hits(_node, _cat, _aliases), do: []

  defp remote_hits(node, cat, mod, fun, line) do
    case find_call(cat, mod, fun) do
      nil ->
        []

      call ->
        if wanted?(node, cat),
          do: [{cat, line, "#{mod}.#{fun}", not_literal?(arg(node, sql_arg(call)))}],
          else: []
    end
  end

  defp find_call(cat, mod, fun) do
    if Calls.call_matches?(mod, fun, Map.get(cat, :except_calls, [])),
      do: nil,
      else: Enum.find(Map.get(cat, :calls, []), &Calls.call_matches?(mod, fun, [pattern(&1)]))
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
    named = categories |> Enum.uniq() |> Enum.map(&marker_line/1)

    "UNSAFE-19: `#{String.trim(text)}` needs #{marker_lines(named)} in the same comment " <>
      "block: the skip says that the site is exempt, the marker says why" <>
      unmapped_hint(categories)
  end

  defp marker_line(nil), do: "`# unsafe-ok: <category>: <reason>`"
  defp marker_line(category), do: "`# unsafe-ok: #{category}: <reason>`"

  defp marker_lines([one]), do: one
  defp marker_lines(many), do: "one marker line per category (#{Enum.join(many, ", ")})"

  defp unmapped_hint(categories) do
    if nil in categories,
      do:
        " (a class missing from the `sobelow:` param accepts a marker of any category; add " <>
          "the class there to pin its category)",
      else: ""
  end
end

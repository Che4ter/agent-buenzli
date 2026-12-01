defmodule PhoenixGuardrails.Credo.Common do
  @moduledoc false
  # Shared AST helpers for the guardrail checks (`PhoenixGuardrails.Credo.*`). Pure
  # functions over quoted code; no project modules are loaded.

  alias PhoenixGuardrails.Credo.Baseline

  @doc "Builds one issue for `check`."
  def issue(issue_meta, check, message, line, trigger \\ nil) do
    opts = [message: message, line_no: line]
    opts = if trigger, do: Keyword.put(opts, :trigger, trigger), else: opts
    Credo.Check.format_issue(issue_meta, opts, check)
  end

  @doc "Sorts the issues by line and applies the per-file baseline."
  def finish(issues, check, source_file, issue_meta) do
    issues
    |> Enum.uniq_by(&{&1.line_no, &1.message})
    |> Enum.sort_by(& &1.line_no)
    |> Baseline.apply(check, source_file, &issue(issue_meta, check, &1, 1))
  end

  # Word-bounded, so an app named `MyAppointments` or `my_application` is not a placeholder.
  @placeholder ~r/\bMyApp(Web)?\b|\bmy_app(_web)?\b/

  @doc "True when `value` (a string, atom, tuple, list or map) names the `MyApp`/`my_app` placeholder."
  def placeholder?(value), do: Regex.match?(@placeholder, inspect(value))

  @doc """
  The message for the first param of `keys` that is still at its `MyApp` placeholder (the
  default, or the example config's value the consumer forgot to replace), else `nil`. The
  check would match nothing in a real app (or, for a `forbidden:` list, nothing of the
  app's own reads) and report a clean run. `placeholders: :allow` (a per-check param,
  declared in each affected check's `param_defaults`) skips it, for an app genuinely named
  `MyApp`.
  """
  def unconfigured(params, check, keys) do
    if Credo.Check.Params.get(params, :placeholders, check) == :allow do
      nil
    else
      Enum.find_value(keys, fn key ->
        value = Credo.Check.Params.get(params, key, check)

        if placeholder?(value) do
          "#{inspect(check)}: param #{inspect(key)} is still the placeholder #{inspect(value)}; " <>
            "this check reports nothing until you set it to your app's value in " <>
            "config/.credo.exs (see config.credo.exs.example)."
        end
      end)
    end
  end

  @doc """
  Runs `fun.(source_file, params)` when the app-specific `keys` are configured. Otherwise
  returns one issue on line 1 of the file, so the run fails with a readable message
  instead of a crash per file (a raise inside a check prints "Error while running ..."
  for every file in scope).
  """
  def when_configured(source_file, params, check, keys, fun) do
    case unconfigured(params, check, keys) do
      nil ->
        fun.(source_file, params)

      message ->
        [issue(Credo.IssueMeta.for(source_file, params), check, message, 1)]
    end
  end

  # The one marker grammar (README.md, "Markers"):
  #
  #   # <name>-ok: <reason>          (HEEx: <%!-- <name>-ok: <reason> --%>)
  #
  # on the flagged line, or anywhere in the comment block directly above it. A
  # reason is required: a bare `# x-ok:` does not exempt. A marker counts only in a real
  # comment: the same text inside a string, a charlist or a heredoc does not. A name can have aliases:
  # the one below, and the legacy spellings a project lists in a check's `marker_aliases:`
  # param (passed as `marked?(..., aliases: [...])`; empty by default).
  @aliases %{
    # a `:for` over a list fixed at compile time (a closed set of reasons, ForWithoutKey)
    "for-key" => [{"static-for", ~S"(?:declaration|slot entries|fixed options|stream)\b"}]
  }

  @doc "The built-in accepted spellings of a marker name besides the canonical `<name>-ok:`."
  def marker_aliases, do: @aliases

  @doc """
  True when `line` or the comment block directly above it carries a reasoned marker
  for one of `markers` (see the grammar above). By default a marker trailing the
  previous code line counts too; `previous_line: false` drops that placement, for a
  check whose flagged lines can follow each other (a trailing marker would exempt
  the next site as well). `aliases: ["old-name"]` adds legacy spellings (`# old-name:
  <reason>`) for the markers of this call.
  """
  def marked?(lines, line, markers, opts \\ [])

  def marked?(lines, line, markers, opts) when is_integer(line) do
    previous? = Keyword.get(opts, :previous_line, true)
    extra = Keyword.get(opts, :aliases, [])
    any_marker?(lines, markers, extra, &texts_at(lines, line, previous?, &1))
  end

  def marked?(_lines, _line, _markers, _opts), do: false

  @doc """
  True when any line between `from` and `to` (inclusive), or the comment block directly
  above `from`, carries a reasoned marker.
  """
  def marked_between?(lines, from, to, markers) when is_integer(from) and is_integer(to) do
    any_marker?(lines, markers, [], fn comment? ->
      for({no, _} = entry <- lines, no >= from - 1 and no <= to, do: entry) ++
        comment_block_above(lines, from, comment?)
    end)
  end

  def marked_between?(_lines, _from, _to, _markers), do: false

  # `texts_fun.(comment?)` collects the candidate `{no, text}` lines, given the test for a
  # comment-only line. A cheap pass on the raw text rejects most calls; only a candidate hit is
  # checked against the source with strings, charlists and heredocs blanked, where a `#` or a
  # `<%!--` that is not a comment disappears. A HEEx comment lives in a `~H` sigil or a
  # `.heex` file, which that blanking leaves alone; one inside an Elixir string is blanked.
  defp any_marker?(lines, markers, extra, texts_fun) do
    raw = texts_fun.(&raw_comment?/2)

    cond do
      not hit?(raw, markers, extra, "(#|<%!--)") ->
        false

      # a `.heex` file is no Elixir: an apostrophe in its text would blank the lines below it
      hit?(raw, markers, extra, "<%!--") and not elixir_source?(lines) ->
        true

      true ->
        blanked = blanked_lines(lines)

        comment? = fn no, text ->
          raw_heex_comment?(blanked[no] || text) or hash_comment?(blanked[no])
        end

        real =
          for {no, _} = entry <- texts_fun.(comment?), do: {no, blanked[no] || elem(entry, 1)}

        hit?(real, markers, extra, "(#|<%!--)")
    end
  end

  defp elixir_source?(lines) do
    source = lines |> Enum.sort_by(&elem(&1, 0)) |> Enum.map_join("\n", &elem(&1, 1))
    match?({:ok, _ast}, Code.string_to_quoted(source))
  end

  defp hit?(texts, markers, extra, prefix) do
    Enum.any?(markers, fn m ->
      Enum.any?(texts, fn {_no, text} -> marker_text?(text, m, extra, prefix) end)
    end)
  end

  # The source with the content of strings, charlists, heredocs and sigils replaced by spaces
  # (comments kept), as `line number => text`. Falls back to the raw lines when the line
  # count changed.
  defp blanked_lines(lines) do
    sorted = Enum.sort_by(lines, &elem(&1, 0))
    source = Enum.map_join(sorted, "\n", &elem(&1, 1))

    blanked =
      source
      |> Credo.Code.Charlists.replace_with_spaces(" ", "nofile")
      |> Credo.Code.Strings.replace_with_spaces(" ", " ", "nofile", "")
      |> String.split("\n")

    if length(blanked) == length(sorted),
      do: sorted |> Enum.map(&elem(&1, 0)) |> Enum.zip(blanked) |> Map.new(),
      else: Map.new(sorted)
  end

  @doc """
  True when the comment block directly above `line` holds
  `# credo:disable-for-next-line <check>` and at least one other comment line that
  states a reason (the exemption convention of `PhoenixGuardrails.Credo.CatchAllElse`).
  """
  def credo_disabled_with_reason?(lines, line, check) when is_integer(line) do
    block = for {_no, text} <- comment_block_above(lines, line, &raw_comment?/2), do: text
    disable = ~r/#\s*credo:disable-for-(next-line|this-file)\s+#{Regex.escape(check)}\b/

    Enum.any?(block, &Regex.match?(disable, &1)) and
      Enum.any?(block, fn text ->
        not Regex.match?(~r/credo:disable/, text) and Regex.match?(~r/#\s*\S.*\w{3}/, text)
      end)
  end

  def credo_disabled_with_reason?(_lines, _line, _check), do: false

  # The line itself, the line above (a marker may trail the previous code line,
  # unless `previous_line?` is false) and the comment block above.
  defp texts_at(lines, line, previous_line?, comment?) do
    nos = if previous_line?, do: [line - 1, line], else: [line]
    near = for {no, _} = entry <- lines, no in nos, do: entry
    near ++ comment_block_above(lines, line, comment?)
  end

  # The contiguous comment-only lines directly above `line` (nearest first), as `{no, text}`.
  defp comment_block_above(lines, line, comment?) do
    by_no = Map.new(lines)

    (line - 1)
    |> Stream.iterate(&(&1 - 1))
    |> Stream.map(&{&1, Map.get(by_no, &1)})
    |> Enum.take_while(fn {no, text} -> is_binary(text) and comment?.(no, text) end)
  end

  defp raw_comment?(_no, text), do: Regex.match?(~r/^\s*(#|<%!--)/, text)
  defp raw_heex_comment?(text), do: Regex.match?(~r/^\s*<%!--/, text)
  defp hash_comment?(text), do: is_binary(text) and Regex.match?(~r/^\s*#/, text)

  # A marker given as `"kind:category"` is the two-slot family (`# unsafe-ok: <category>:
  # <reason>`): the category must match (`"kind:*"`: any category) and a reason must follow it.
  defp marker_text?(text, marker, extra, prefix) do
    {kind, category} = split_marker(marker)
    # `unsafe` is always the two-slot family: `# unsafe-ok: sql:` with no reason after the
    # category must not pass as a one-slot marker whose reason is the category.
    category = if kind == "unsafe" and is_nil(category), do: "*", else: category

    Enum.any?([kind <> "-ok" | Map.get(@aliases, kind, [])] ++ extra_names(kind, extra), fn
      {name, reason} -> Regex.match?(alias_regex(name, reason, prefix), text)
      name -> Regex.match?(marker_regex(name, category, prefix), text)
    end)
  end

  # Legacy spellings from a check's `marker_aliases:` apply to a one-slot marker.
  defp extra_names(kind, extra), do: if(kind == "unsafe", do: [], else: extra)

  defp split_marker(marker) do
    case String.split(marker, ":", parts: 2) do
      [kind, category] -> {kind, category}
      [kind] -> {kind, nil}
    end
  end

  # An alias that restricts its reason to a pattern (`static-for:` takes a closed set).
  defp alias_regex(name, reason, prefix),
    do: Regex.compile!(prefix <> "[ \\t]*" <> Regex.escape(name) <> ":[ \\t]*" <> reason)

  defp marker_regex(name, nil, prefix),
    do: Regex.compile!(prefix <> "[ \\t]*" <> Regex.escape(name) <> ":[ \\t]*[^\\s-]")

  # `"kind:*"` accepts any category.
  defp marker_regex(name, category, prefix) do
    category = if category == "*", do: "[a-z][a-z-]*", else: Regex.escape(category)

    Regex.compile!(
      prefix <> "[ \\t]*" <> Regex.escape(name) <> ":[ \\t]*" <> category <> ":[ \\t]*[^\\s-]"
    )
  end

  @doc """
  The `slot` and `attr` declarations attached to each function of a source file, as a list
  of `%{line:, slots:, attrs:}` (one per function, at its first clause: the declarations
  written between the previous function and that clause belong to it, and its later
  clauses share them). `slots` is a `MapSet` of names, `attrs` a `MapSet` of
  `{name, type}`. Look one up with `declarations_at/2`.
  """
  def declared_slots(source_file) do
    {_, events} =
      source_file
      |> Credo.Code.ast()
      |> Macro.prewalk([], fn
        # a slot's own `do` block declares its entry attrs: not the function's
        {:slot, meta, [name | _]}, acc when is_atom(name) ->
          {nil, [{:slot, name, meta[:line] || 0} | acc]}

        {:attr, meta, [name, type | _]} = node, acc when is_atom(name) ->
          {node, [{:attr, {name, attr_type(type)}, meta[:line] || 0} | acc]}

        {kind, meta, [head | _]} = node, acc when kind in [:def, :defp] ->
          case fun_head(head) do
            nil -> {node, acc}
            key -> {node, [{:def, key, meta[:line] || 0} | acc]}
          end

        node, acc ->
          {node, acc}
      end)

    events
    |> Enum.reverse()
    |> Enum.reduce({[], %{}, %{slots: MapSet.new(), attrs: MapSet.new()}}, fn
      {:slot, name, _}, {out, seen, pending} ->
        {out, seen, %{pending | slots: MapSet.put(pending.slots, name)}}

      {:attr, decl, _}, {out, seen, pending} ->
        {out, seen, %{pending | attrs: MapSet.put(pending.attrs, decl)}}

      {:def, key, line}, {out, seen, pending} ->
        if Map.has_key?(seen, key) do
          {out, seen, pending}
        else
          entry = Map.put(pending, :line, line)
          {[entry | out], Map.put(seen, key, true), %{slots: MapSet.new(), attrs: MapSet.new()}}
        end
    end)
    |> elem(0)
    |> Enum.reverse()
  end

  defp attr_type(type) when is_atom(type), do: type
  defp attr_type(_), do: :other

  defp fun_head({:when, _, [head | _]}), do: fun_head(head)
  defp fun_head({name, _, args}) when is_atom(name) and is_list(args), do: {name, length(args)}
  defp fun_head({name, _, nil}) when is_atom(name), do: {name, 0}
  defp fun_head(_), do: nil

  @doc """
  The declarations (`%{slots:, attrs:}`) of the function holding `line`: the last entry of
  `declared_slots/1` that starts at or before it. Empty when no function precedes (a
  `.heex` file).
  """
  def declarations_at(entries, line) do
    Enum.reduce_while(entries, %{slots: MapSet.new(), attrs: MapSet.new()}, fn entry, acc ->
      if entry.line <= line, do: {:cont, entry}, else: {:halt, acc}
    end)
  end

  @doc """
  True for a comprehension expression with exactly one generator over `@name` where
  `slot :name` is declared (`entry <- @name`): slot entries are fixed by the caller's markup,
  not rows of data, so they need no `:key`.
  """
  def slot_source?(expr, %{slots: slots}), do: slot_source?(expr, slots)

  def slot_source?(expr, slots) do
    with 1 <- length(Regex.scan(~r/<-/, expr)),
         [_, name] <- Regex.run(~r/<-\s*@([a-z_][a-zA-Z0-9_]*)\s*$/, expr) do
      Enum.any?(slots, &(Atom.to_string(&1) == name))
    else
      _ -> false
    end
  end

  @doc """
  The alias table of a source file. The map `last segment => full segment list` is the
  file-wide union (a fallback for a lookup without a position); under the key `:__scopes__`
  every `defmodule` has its own scope (line range, full module name, aliases). A leading
  `__MODULE__` (`alias __MODULE__.State`, `alias __MODULE__.{A, B}`) is resolved to the
  enclosing `defmodule`'s full name (nested modules are tracked). `call_of/2` and
  `full_name/3` look a name up in the scopes holding its line: a module's aliases apply
  inside it and the modules nested in it, not in a sibling later in the file, and
  `__MODULE__` is the innermost module around the call; a nested `defmodule Repo` also
  aliases `Repo` to the module it creates (`Demo.Repo`). The key `:__MODULE__` holds the
  first module of the file, for a lookup without a position.
  """
  def aliases(ast) do
    root = %{from: 0, to: :infinity, module: nil, table: %{}}

    {_ast, {done, stack, first}} =
      Macro.traverse(ast, {[], [root], nil}, &alias_pre/2, &alias_post/2)

    scopes = Enum.reverse(done) ++ stack
    flat = scopes |> Enum.sort_by(& &1.from) |> Enum.reduce(%{}, &Map.merge(&2, &1.table))
    flat = if first, do: Map.put(flat, :__MODULE__, first), else: flat
    Map.put(flat, :__scopes__, scopes)
  end

  defp alias_pre({:defmodule, meta, [name | rest]} = node, {done, stack, first}) do
    full = module_name(name, current_module(stack))
    scope = %{from: meta[:line] || 0, to: module_end(meta, rest), module: full, table: %{}}
    stack = put_implicit_alias(stack, name)
    {node, {done, [scope | stack], first || full}}
  end

  defp alias_pre({:alias, _, [{:__aliases__, _, parts} | opts]} = node, {done, stack, first})
       when is_list(parts) do
    case resolve_parts(parts, current_module(stack)) do
      nil -> {node, {done, stack, first}}
      full -> {node, {done, put_alias(stack, alias_name(full, opts), full), first}}
    end
  end

  defp alias_pre({:alias, _, [{:__MODULE__, _, ctx}]} = node, {done, stack, first})
       when is_atom(ctx) do
    case current_module(stack) do
      nil -> {node, {done, stack, first}}
      full -> {node, {done, put_alias(stack, List.last(full), full), first}}
    end
  end

  defp alias_pre({:alias, _, [{{:., _, [base, :{}]}, _, children}]} = node, {done, stack, first}) do
    stack =
      case base_parts(base, current_module(stack)) do
        nil -> stack
        base -> Enum.reduce(children, stack, &put_child(&1, &2, base))
      end

    {node, {done, stack, first}}
  end

  defp alias_pre(node, state), do: {node, state}

  defp alias_post({:defmodule, _, _} = node, {done, [scope | stack], first}),
    do: {node, {[scope | done], stack, first}}

  defp alias_post(node, state), do: {node, state}

  # A `defmodule` nested in another module aliases the first segment of its name to the
  # module it creates under the enclosing one (`defmodule Repo` inside `Demo` makes `Repo`
  # mean `Demo.Repo`); a top-level `defmodule` and a `__MODULE__`-led name alias nothing.
  defp put_implicit_alias([%{module: parent} | _] = stack, {:__aliases__, _, [first | _] = parts})
       when is_list(parent) and is_atom(first) do
    if all_atoms?(parts), do: put_alias(stack, first, parent ++ [first]), else: stack
  end

  defp put_implicit_alias(stack, _name), do: stack

  defp put_alias([scope | rest], name, full),
    do: [%{scope | table: Map.put(scope.table, name, full)} | rest]

  defp put_child({:__aliases__, _, parts}, stack, base) when is_list(parts) do
    if Enum.all?(parts, &is_atom/1),
      do: put_alias(stack, List.last(parts), base ++ parts),
      else: stack
  end

  defp put_child(_child, stack, _base), do: stack

  defp base_parts({:__aliases__, _, parts}, module) when is_list(parts),
    do: resolve_parts(parts, module)

  defp base_parts({:__MODULE__, _, ctx}, module) when is_atom(ctx), do: module
  defp base_parts(_base, _module), do: nil

  defp current_module([%{module: module} | _]), do: module
  defp current_module([]), do: nil

  # The last line a `defmodule` covers (its `end`, else the last line of its body).
  defp module_end(meta, rest) do
    with kw when is_list(kw) <- meta[:end],
         l when is_integer(l) <- kw[:line] do
      l
    else
      _ -> max_line(rest, meta[:line])
    end
  end

  # The full name of the module a `defmodule` declares: relative to the module around it.
  defp module_name({:__aliases__, _, parts}, parent) when is_list(parts) do
    case parts do
      [{:__MODULE__, _, _} | _] -> resolve_parts(parts, parent)
      _ -> if all_atoms?(parts), do: (parent || []) ++ parts
    end
  end

  defp module_name(_name, _parent), do: nil

  # Replaces a leading `__MODULE__` by the enclosing module's parts; nil when that is
  # unknown or a part is not an atom.
  defp resolve_parts([{:__MODULE__, _, ctx} | tail], module) when is_atom(ctx) do
    if module && all_atoms?(tail), do: module ++ tail
  end

  defp resolve_parts(parts, _module), do: if(all_atoms?(parts), do: parts)

  defp all_atoms?(parts), do: parts != [] and Enum.all?(parts, &is_atom/1)

  defp alias_name(_parts, [[as: {:__aliases__, _, [as]}]]), do: as
  defp alias_name(parts, _opts), do: List.last(parts)

  # The `{module, table}` in force at `line`: the scopes holding it, outermost first, merged
  # (the innermost alias wins), and the innermost module. Without a line (or a scope list),
  # the file-wide fallback.
  defp scope_at(aliases, line) do
    case {Map.get(aliases, :__scopes__), line} do
      {scopes, line} when is_list(scopes) and is_integer(line) ->
        inside =
          scopes
          |> Enum.filter(&(&1.from <= line and (&1.to == :infinity or line <= &1.to)))
          |> Enum.sort_by(& &1.from)

        {inside |> List.last() |> Map.fetch!(:module),
         Enum.reduce(inside, %{}, &Map.merge(&2, &1.table))}

      _ ->
        {Map.get(aliases, :__MODULE__), aliases}
    end
  end

  @doc """
  Expands an alias segment list to its full dotted name (a string), or nil when a part
  is not an atom (and a leading `__MODULE__` has no enclosing module in `aliases`). `line`
  is where the name is written (default: the line of a leading `__MODULE__`), and selects
  the module scope the lookup runs in.
  """
  def full_name(parts, aliases, line \\ nil)

  def full_name([{:__MODULE__, meta, ctx} | tail], aliases, line) when is_atom(ctx) do
    case scope_at(aliases, line || meta[:line]) do
      {nil, _table} -> nil
      {module, _table} -> full_name(module ++ tail, %{}, nil)
    end
  end

  def full_name([head | tail] = parts, aliases, line) when is_atom(head) do
    if Enum.all?(tail, &is_atom/1) do
      {_module, table} = scope_at(aliases, line)

      case Map.fetch(table, head) do
        {:ok, full} -> Enum.join(full ++ tail, ".")
        :error -> Enum.join(parts, ".")
      end
    end
  end

  def full_name(_parts, _aliases, _line), do: nil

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
  list of a local function and returns true to not follow it; `skip_clause: fun`
  gets one clause of a followed function and returns true to not walk that clause.
  """
  def reached_calls(body, funs, aliases, depth \\ 4, opts \\ []) do
    prune = Keyword.get(opts, :prune, & &1)
    skip = Keyword.get(opts, :skip_function, fn _clauses -> false end)
    skip_clause = Keyword.get(opts, :skip_clause, fn _clause -> false end)
    walk_calls(body, funs, aliases, depth, MapSet.new(), nil, {prune, skip, skip_clause})
  end

  defp walk_calls(body, funs, aliases, depth, seen, origin, {prune, skip, skip_clause} = o) do
    {_ast, acc} =
      body
      |> unpipe()
      |> Macro.prewalk(prune)
      |> Macro.prewalk([], fn node, acc ->
        case call_of(node, aliases) do
          {:remote, mod, fun, arity, line} ->
            {node, [{:remote, mod, fun, arity, origin || line} | acc]}

          {:local, name, arity, line} ->
            key = {name, arity}

            if depth > 0 and Map.has_key?(funs, key) and not MapSet.member?(seen, key) and
                 not skip.(Map.fetch!(funs, key)) do
              seen = MapSet.put(seen, key)

              inner =
                funs
                |> Map.fetch!(key)
                |> Enum.reject(skip_clause)
                |> Enum.flat_map(fn c ->
                  walk_calls(c.body, funs, aliases, depth - 1, seen, origin || line, o)
                end)

              {node, [{:local, name, arity, origin || line} | inner] ++ acc}
            else
              {node, [{:local, name, arity, origin || line} | acc]}
            end

          nil ->
            {node, acc}
        end
      end)

    acc
  end

  @doc "Classifies one AST node as a remote call, a local call (or capture), or nil."
  def call_of({{:., _, [{:__aliases__, ameta, parts}, fun]}, meta, args}, aliases)
      when is_atom(fun) and is_list(args),
      do: {:remote, full_name(parts, aliases, ameta[:line]), fun, length(args), meta[:line]}

  def call_of({{:., _, [mod, fun]}, meta, args}, _aliases)
      when is_atom(mod) and is_atom(fun) and is_list(args),
      do: {:remote, inspect(mod), fun, length(args), meta[:line]}

  def call_of(
        {:&, meta, [{:/, _, [{{:., _, [{:__aliases__, ameta, parts}, fun]}, _, _}, arity]}]},
        aliases
      )
      when is_integer(arity),
      do: {:remote, full_name(parts, aliases, ameta[:line]), fun, arity, meta[:line]}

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

  @heex_call ~r/(?<![\w.@])([A-Z][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*)*)\.([a-z_][A-Za-z0-9_]*[!?]?)\(/
  @heex_events ~r/\b(Enum|Stream)\.\w+[!?]?\(\s*@(\w*events)\b/

  @doc """
  Work found in a render body: `[{trigger, line}]` for domain calls (outside `allow`),
  `forbidden` calls and (unless `events: false`) `Enum`/`Stream` over an `@...events`
  assign, in the Elixir code and inside `~H` expressions.
  """
  def render_work(body, aliases, opts) do
    {_ast, acc} =
      body
      |> unpipe()
      |> Macro.prewalk([], fn
        {:sigil_H, meta, [{:<<>>, _, parts}, _mods]} = node, acc ->
          {node, heex_work(parts, meta, aliases, opts) ++ acc}

        node, acc ->
          {node, elixir_work(node, aliases, opts) ++ acc}
      end)

    Enum.reverse(acc)
  end

  defp elixir_work(node, aliases, opts) do
    case call_of(node, aliases) do
      {:remote, mod, fun, _arity, line} when is_binary(mod) ->
        cond do
          Map.get(opts, :events, true) and mod in ["Enum", "Stream"] and events_arg?(node) ->
            [{"#{mod}.#{fun} over an event log", line}]

          domain_call?(mod, fun, opts) ->
            [{"#{mod}.#{fun}", line}]

          true ->
            []
        end

      _ ->
        []
    end
  end

  defp events_arg?({_call, _meta, [{:@, _, [{name, _, _}]} | _]}) when is_atom(name),
    do: name |> Atom.to_string() |> String.ends_with?("events")

  defp events_arg?(_), do: false

  defp domain_call?(mod, fun, opts) do
    call_matches?(mod, fun, Map.get(opts, :forbidden, [])) or
      (String.starts_with?(mod <> ".", Map.get(opts, :context_prefix, "MyApp.")) and
         not call_matches?(mod, fun, Map.get(opts, :allow, [])) and
         not name_matches?(fun, Map.get(opts, :pure_names, [])))
  end

  @doc """
  True when the function name matches one of `globs` (`*` matches any run of
  characters: `"*?"`, `"max_*"`, `"*_label"`).
  """
  def name_matches?(fun, globs) when is_atom(fun) do
    name = Atom.to_string(fun)

    Enum.any?(globs, fn glob ->
      regex = glob |> String.split("*") |> Enum.map_join(".*", &Regex.escape/1)
      Regex.match?(Regex.compile!("\\A" <> regex <> "\\z"), name)
    end)
  end

  def name_matches?(_fun, _globs), do: false

  defp heex_work(parts, meta, aliases, opts) do
    text = sigil_text(parts)
    first = first_line(meta)

    text
    |> String.split("\n")
    |> Enum.with_index(first)
    |> Enum.flat_map(fn {line_text, line} ->
      calls =
        for [_, mod_text, fun] <- Regex.scan(@heex_call, line_text),
            mod = heex_module(mod_text, aliases, line),
            domain_call?(mod, String.to_atom(fun), opts),
            do: {"#{mod}.#{fun}", line}

      events =
        if Map.get(opts, :events, true),
          do:
            for(
              [_, mod, _name] <- Regex.scan(@heex_events, line_text),
              do: {"#{mod} over an event log", line}
            ),
          else: []

      calls ++ events
    end)
  end

  defp heex_module(text, aliases, line) do
    parts = text |> String.split(".") |> Enum.map(&String.to_atom/1)
    full_name(parts, aliases, line)
  end

  @doc "Calls of `stream/3,4` in the AST: `[{name_atom, rows_ast, opts_ast, line}]` (pipes resolved)."
  def stream_calls(ast) do
    {_ast, acc} =
      ast
      |> unpipe()
      |> Macro.prewalk([], fn
        {:stream, meta, [_socket, name, rows | rest]} = node, acc when is_atom(name) ->
          {node, [{name, rows, List.first(rest), meta[:line]} | acc]}

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(acc)
  end

  @doc """
  Assign writes in the AST: `[{key_atom, value_ast, line}]` for `assign/3`,
  `assign/2` with a keyword list or map literal, and `assign_new/3` (value = its fn).
  """
  def assign_writes(ast) do
    {_ast, acc} =
      ast
      |> unpipe()
      |> Macro.prewalk([], fn node, acc -> {node, assign_write(node) ++ acc} end)

    Enum.reverse(acc)
  end

  defp assign_write({fun, meta, [_socket, key, value]})
       when fun in [:assign, :assign_new] and is_atom(key),
       do: [{key, value, meta[:line]}]

  defp assign_write({:assign, meta, [_socket, kw]}) when is_list(kw) do
    for {k, v} <- kw, is_atom(k), do: {k, v, meta[:line]}
  end

  defp assign_write({:assign, meta, [_socket, {:%{}, _, kv}]}) do
    for {k, v} <- kv, is_atom(k), do: {k, v, meta[:line]}
  end

  defp assign_write(_), do: []

  @doc "`\"Mod.fun\"` when `ast` is a domain write call (see `OneWritePerEvent`), else nil."
  def write_call(ast, ctx) do
    case call_of(ast, ctx.aliases) do
      {:remote, mod, fun, _arity, _line} ->
        if domain_write?(mod, fun, ctx), do: "#{mod}.#{fun}", else: nil

      _ ->
        nil
    end
  end

  @doc "True when `mod.fun` is in the domain layer (`ctx.prefix`) and named like a write (`ctx.writes`)."
  def domain_write?(mod, fun, ctx) when is_binary(mod) and is_atom(fun),
    do: String.starts_with?(mod <> ".", ctx.prefix) and write_name?(fun, ctx.writes)

  def domain_write?(_mod, _fun, _ctx), do: false

  defp write_name?(fun, prefixes) do
    name = Atom.to_string(fun)
    Enum.any?(prefixes, fn p -> name == p or String.starts_with?(name, p <> "_") end)
  end

  @doc """
  The largest number of domain writes on one execution path of `ast`:
  `{count, [names]}`. Branches count as their maximum; local functions are
  followed up to `depth` levels.
  """
  def max_writes(ast, ctx, depth, seen), do: ast |> unpipe() |> mw(ctx, depth, seen)

  defp mw({:case, _, [subject, [do: clauses]]}, c, d, s),
    do: add(mw(subject, c, d, s), branches(clauses, c, d, s))

  defp mw({kind, _, [condition, kw]}, c, d, s) when kind in [:if, :unless] and is_list(kw),
    do: add(mw(condition, c, d, s), best([mw(kw[:do], c, d, s), mw(kw[:else], c, d, s)]))

  defp mw({:cond, _, [[do: clauses]]}, c, d, s), do: branches(clauses, c, d, s)

  defp mw({:with, _, args}, c, d, s) when is_list(args) do
    {steps, opts} = Enum.split(args, -1)

    case opts do
      [kw] when is_list(kw) ->
        steps
        |> Enum.map(&mw(&1, c, d, s))
        |> Enum.reduce({0, []}, &add/2)
        |> add(best([mw(kw[:do], c, d, s), branches(Keyword.get(kw, :else, []), c, d, s)]))

      _ ->
        args |> Enum.map(&mw(&1, c, d, s)) |> Enum.reduce({0, []}, &add/2)
    end
  end

  defp mw({:fn, _, clauses}, c, d, s), do: branches(clauses, c, d, s)

  # A capture of a write is one write (where it is invoked), not two: do not descend
  # into its `Mod.fun` node, which would count again.
  defp mw({:&, _, _} = node, c, _d, _s) do
    case write_call(node, c) do
      name when is_binary(name) -> {1, [name]}
      nil -> {0, []}
    end
  end

  defp mw({:->, _, [_args, body]}, c, d, s), do: mw(body, c, d, s)

  defp mw({_, _, args} = node, c, d, s) when is_list(args) do
    inner = args |> Enum.map(&mw(&1, c, d, s)) |> Enum.reduce({0, []}, &add/2)

    case {write_call(node, c), call_of(node, c.aliases)} do
      {name, _} when is_binary(name) ->
        add({1, [name]}, inner)

      {nil, {:local, fname, arity, _}} ->
        key = {fname, arity}

        if d > 0 and Map.has_key?(c.funs, key) and not MapSet.member?(s, key) do
          s2 = MapSet.put(s, key)

          callee =
            c.funs |> Map.fetch!(key) |> Enum.map(&mw(unpipe(&1.body), c, d - 1, s2)) |> best()

          add(inner, callee)
        else
          inner
        end

      _ ->
        inner
    end
  end

  defp mw(list, c, d, s) when is_list(list),
    do: list |> Enum.map(&mw(&1, c, d, s)) |> Enum.reduce({0, []}, &add/2)

  defp mw({a, b}, c, d, s), do: add(mw(a, c, d, s), mw(b, c, d, s))
  defp mw(_other, _c, _d, _s), do: {0, []}

  defp branches(clauses, c, d, s) when is_list(clauses),
    do: clauses |> Enum.map(&mw(&1, c, d, s)) |> best()

  defp branches(_clauses, _c, _d, _s), do: {0, []}

  defp best([]), do: {0, []}
  defp best(results), do: Enum.max_by(results, &elem(&1, 0))

  defp add({a, an}, {b, bn}), do: {a + b, an ++ bn}

  @doc "The body of every `defmodule` in the AST (nested modules also appear in their parent's body)."
  def module_bodies(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {:defmodule, _, [_name, [do: body]]} = node, acc -> {node, [body | acc]}
        node, acc -> {node, acc}
      end)

    Enum.reverse(acc)
  end

  @doc """
  `{first_line, text}` per HEEx body of a source file: a whole `.heex` file, or each `~H`
  sigil of an `.ex` file. HEEx comments (`<%!-- … --%>`) are blanked out, byte offsets kept.
  """
  def heex_texts(%Credo.SourceFile{filename: filename} = source_file),
    do:
      heex_texts(
        filename,
        Credo.SourceFile.source(source_file),
        &Credo.SourceFile.ast/1,
        source_file
      )

  @doc false
  # `heex_texts/1` for a plain `filename` and `source` string (no Credo source file): the `.ex`
  # AST is parsed here, and a source that does not parse has no `~H` text.
  def heex_texts(filename, source) when is_binary(filename) and is_binary(source) do
    parse = fn _ ->
      case Code.string_to_quoted(source, columns: false) do
        {:ok, ast} -> ast
        _ -> nil
      end
    end

    heex_texts(filename, source, parse, nil)
  end

  defp heex_texts(filename, source, ast_fun, ast_arg) do
    texts =
      if String.ends_with?(filename, ".heex") do
        [{1, source}]
      else
        {_ast, acc} = ast_fun.(ast_arg) |> Macro.prewalk([], &collect_sigil/2)
        Enum.reverse(acc)
      end

    Enum.map(texts, fn {first, text} ->
      {first, text |> blank_heex_comments() |> blank_html_comments()}
    end)
  end

  @doc """
  `<%!-- … --%>` is not rendered: its text is blanked (byte offsets and newlines kept), so a
  tag or attribute written inside it is never scanned. Markers are read from the source lines,
  not from this text. For a check that reads a `~H` sigil itself instead of `heex_texts/1`.
  """
  def blank_heex_comments(text) do
    Regex.replace(~r/<%!--.*?--%>/s, text, fn comment ->
      for(<<byte <- comment>>, into: "", do: blank(byte))
    end)
  end

  @doc """
  `<!-- … -->` is sent to the browser but never acts: its text is blanked (byte offsets and
  newlines kept), so a commented-out tag is not scanned.
  """
  def blank_html_comments(text) do
    Regex.replace(~r/<!--.*?-->/s, text, fn comment ->
      for(<<byte <- comment>>, into: "", do: blank(byte))
    end)
  end

  defp collect_sigil({:sigil_H, meta, [{:<<>>, _, parts}, _]} = node, acc) do
    {node, [{first_line(meta), sigil_text(parts)} | acc]}
  end

  defp collect_sigil(node, acc), do: {node, acc}

  @doc false
  # The line a sigil's text starts on: a heredoc sigil (`"""` or `'''`) starts it on the line
  # below the sigil.
  def first_line(meta),
    do: (meta[:line] || 1) + if(meta[:delimiter] in [~s("""), "'''"], do: 1, else: 0)

  @doc false
  # The text of a sigil's parts. A part that is not a binary (an interpolation of a lowercase
  # sigil) is replaced by blanks of its printed code, newlines kept, so the lines after it
  # hold; the width is not reproduced (`Macro.to_string/1` is not the source text). `~H` has
  # no Elixir interpolation, so for HEEx every part is a binary and this is not reached.
  def sigil_text(parts), do: Enum.map_join(parts, "", &sigil_part/1)

  defp sigil_part(part) when is_binary(part), do: part

  defp sigil_part(part),
    do: for(<<byte <- Macro.to_string(part)>>, into: "", do: blank(byte))

  @doc """
  The attribute list of the tag whose name ends at byte offset `from` of a HEEx `text`, up
  to its closing `>`, with the content of quotes and braces blanked out (same byte offsets,
  newlines kept), so a scan for an attribute name does not match inside a value.
  """
  @spec heex_masked_attrs(String.t(), non_neg_integer()) :: String.t()
  def heex_masked_attrs(text, from) do
    rest = binary_part(text, from, byte_size(text) - from)
    mask_attrs(rest, nil, 0, [])
  end

  defp mask_attrs(<<>>, _quote, _depth, acc), do: join_masked(acc)
  defp mask_attrs(<<?>, _::binary>>, nil, 0, acc), do: join_masked(acc)

  defp mask_attrs(<<c, rest::binary>>, nil, 0, acc) when c in [?", ?'],
    do: mask_attrs(rest, c, 0, [<<c>> | acc])

  defp mask_attrs(<<c, rest::binary>>, q, depth, acc) when is_integer(q) and c == q,
    do: mask_attrs(rest, nil, depth, [<<c>> | acc])

  defp mask_attrs(<<?{, rest::binary>>, nil, depth, acc),
    do: mask_attrs(rest, nil, depth + 1, [" " | acc])

  defp mask_attrs(<<?}, rest::binary>>, nil, depth, acc) when depth > 0,
    do: mask_attrs(rest, nil, depth - 1, [" " | acc])

  defp mask_attrs(<<c, rest::binary>>, q, depth, acc) when q != nil or depth > 0,
    do: mask_attrs(rest, q, depth, [blank(c) | acc])

  defp mask_attrs(<<c, rest::binary>>, q, depth, acc),
    do: mask_attrs(rest, q, depth, [<<c>> | acc])

  defp join_masked(acc), do: acc |> Enum.reverse() |> IO.iodata_to_binary()

  defp blank(?\n), do: "\n"
  defp blank(_), do: " "

  @doc "Source line of byte offset `pos` in a HEEx `text` that starts at line `first`."
  def heex_line_at(first, text, pos),
    do: first + length(String.split(binary_part(text, 0, pos), "\n")) - 1
end

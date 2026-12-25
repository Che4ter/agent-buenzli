defmodule Buenzli.Credo.Common.UnsafeDetectors do
  @moduledoc false
  # The opt-in detectors of UnsafeApi (`detectors:`): unsafe-API shapes that a call table
  # cannot express, because the site depends on an argument (a non-literal URL, a weak
  # digest atom, a credential-named operand). Each reports in the UNSAFE-02 category of
  # its name; UnsafeApi reads the markers and applies the baseline.

  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex

  @categories %{
    redirect: %{name: "redirect", id: "UNSAFE-12"},
    ssrf: %{name: "ssrf", id: "UNSAFE-13"},
    timing: %{name: "timing", id: "UNSAFE-14"},
    path: %{name: "path", id: "UNSAFE-11"},
    html: %{name: "html", id: "UNSAFE-10"},
    weak_hash: %{name: "weak-hash", id: "UNSAFE-16"}
  }

  # The detectors that also read `~H` template expressions.
  @heex_detectors [:html, :redirect]

  @doc "The detector names `detectors:` accepts."
  def known, do: Map.keys(@categories)

  @doc """
  `{category, line, trigger}` per site of the `detectors` in quoted code (pipes already
  rewritten by `Calls.unpipe/1`) and in the `~H` templates of `source_file`; at most one
  site per category and line.
  """
  def hits(_source_file, _ast, [], _aliases), do: []

  def hits(source_file, ast, detectors, aliases) do
    ctx = %{attrs: atom_attributes(ast), fixed_vars: fixed_vars(ast)}

    heex =
      case Enum.filter(detectors, &(&1 in @heex_detectors)) do
        [] -> []
        heex_detectors -> heex_hits(source_file, heex_detectors, aliases)
      end

    path = if :path in detectors, do: path_hits(ast, aliases), else: []

    (walk(ast, List.delete(detectors, :path), aliases, ctx) ++ path ++ heex)
    |> reject_shadowed_raw(ast)
    |> Enum.uniq_by(fn {cat, line, _trigger} -> {cat.name, line} end)
    |> Enum.sort_by(fn {_cat, line, _trigger} -> line end)
  end

  # A `def`/`defp raw/1` of a module shadows `Phoenix.HTML.raw/1` in that module only: a bare
  # `raw(x)` hit is dropped when the innermost `defmodule` around it defines `raw/1` itself. A
  # file without a `defmodule` counts as one module.
  defp reject_shadowed_raw(hits, ast) do
    modules = module_spans(ast)

    Enum.reject(hits, fn {_cat, line, trigger} ->
      trigger == "raw/1" and shadowed_at?(modules, ast, line)
    end)
  end

  defp shadowed_at?(modules, ast, line) do
    case modules
         |> Enum.filter(fn {from, to, _} -> line >= from and line <= to end)
         |> Enum.max_by(&elem(&1, 0), fn -> nil end) do
      nil -> defines_raw?(top_statements(ast))
      {_from, _to, defines?} -> defines?
    end
  end

  defp module_spans(ast) do
    {_ast, spans} =
      Macro.prewalk(ast, [], fn
        {:defmodule, meta, [_name, [do: body]]} = n, acc ->
          {n, [{meta[:line], last_line(n), defines_raw?(top_statements(body))} | acc]}

        n, acc ->
          {n, acc}
      end)

    spans
  end

  defp last_line(ast) do
    {_ast, max} =
      Macro.prewalk(ast, 0, fn
        {_, meta, _} = n, acc when is_list(meta) -> {n, max(acc, meta[:line] || 0)}
        n, acc -> {n, acc}
      end)

    max
  end

  defp top_statements({:__block__, _, list}) when is_list(list), do: list
  defp top_statements(nil), do: []
  defp top_statements(node), do: [node]

  defp defines_raw?(statements) do
    Enum.any?(statements, fn
      {kind, _, [{:when, _, [{:raw, _, [_arg]} | _]} | _]} when kind in [:def, :defp] -> true
      {kind, _, [{:raw, _, [_arg]} | _]} when kind in [:def, :defp] -> true
      _other -> false
    end)
  end

  defp walk(ast, detectors, aliases, ctx) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn node, acc ->
        node = strip(node)

        hits =
          for detector <- detectors,
              {trigger, line} <- detect(detector, node, aliases, ctx),
              is_integer(line),
              do: {Map.fetch!(@categories, detector), line, trigger}

        {node, hits ++ acc}
      end)

    Enum.reverse(acc)
  end

  ## What is not a runtime site

  # Ecto query macros: a comparison inside them runs in the database, not here.
  @query_macros [
    :from,
    :where,
    :or_where,
    :having,
    :or_having,
    :join,
    :on,
    :dynamic,
    :select,
    :order_by,
    :group_by,
    :update,
    :fragment
  ]

  # A module attribute body runs at compile time (UNSAFE-06); a pattern (a function head,
  # the left side of `=`, `<-` or `->`) binds a value and calls nothing.
  defp strip({:@, _, [{name, _, [_value]}]}) when is_atom(name), do: :compile_time

  defp strip({kind, meta, [_head | rest]}) when kind in [:def, :defp, :defmacro, :defmacrop],
    do: {kind, meta, [nil | rest]}

  defp strip({op, meta, [_lhs, rhs]}) when op in [:=, :<-], do: {op, meta, [nil, rhs]}
  defp strip({:->, meta, [_lhs, rhs]}), do: {:->, meta, [[], rhs]}

  defp strip({name, meta, args} = node) when name in @query_macros and is_list(args),
    do: if(query_call?(name, args), do: {name, meta, []}, else: node)

  # `foo(safe: v)`: a keyword pair quotes like `{:safe, v}`, but it is no safe tuple.
  defp strip([_ | _] = list) do
    if keyword?(list),
      do: Enum.map(list, fn {key, value} -> {kw_key(key), value} end),
      else: list
  end

  defp strip(node), do: node

  defp kw_key(:safe), do: :safe_option
  defp kw_key(key), do: key

  # `from`, `fragment` and `dynamic` are Ecto-only; the other names (`update`, `select`,
  # `on`, `join`, ...) are also ordinary functions (`update(socket, ...)`), so they count
  # as a query only with a binding list (`[t]`, `[t, u]`) among the leading arguments.
  defp query_call?(name, _args) when name in [:from, :fragment, :dynamic], do: true
  defp query_call?(_name, args), do: args |> Enum.take(3) |> Enum.any?(&binding_list?/1)

  defp binding_list?([_ | _] = list), do: Enum.all?(list, &binding?/1)
  defp binding_list?(_list), do: false

  defp binding?({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: true
  defp binding?({:in, _, [{name, _, ctx}, _]}) when is_atom(name) and is_atom(ctx), do: true
  defp binding?({_pos, {name, _, ctx}}) when is_atom(name) and is_atom(ctx), do: true
  defp binding?(_node), do: false

  ## Detectors: `[{trigger, line}]` per node

  @redirects [:redirect, :push_navigate]
  @redirect_modules ["Phoenix.Controller", "Phoenix.LiveView"]

  defp detect(:redirect, node, aliases, ctx) do
    case Calls.call_of(node, aliases) do
      {:local, name, _arity, line} when name in @redirects ->
        external(node, line, "#{name}(external:)", ctx)

      {:remote, mod, fun, _arity, line} when mod in @redirect_modules and fun in @redirects ->
        external(node, line, "#{mod}.#{fun}(external:)", ctx)

      _ ->
        []
    end
  end

  defp detect(:ssrf, node, aliases, ctx) do
    case Calls.call_of(node, aliases) do
      {:remote, mod, fun, _arity, line} ->
        if Enum.any?(urls(mod, fun, args(node), aliases), &(not fixed_url?(&1, ctx))),
          do: [{"#{mod}.#{fun}", line}],
          else: []

      _ ->
        []
    end
  end

  defp detect(:timing, {op, meta, [left, right]}, _aliases, _attrs)
       when op in [:==, :!=, :===, :!==] do
    if not identifiers?(left, right) and not identifiers?(right, left) and
         ((secret?(left) and not const?(right)) or (secret?(right) and not const?(left))),
       do: [{"#{op} on a secret", meta[:line]}],
       else: []
  end

  defp detect(:timing, _node, _aliases, _attrs), do: []

  defp detect(:html, {:safe, payload}, _aliases, _attrs) do
    if const?(payload), do: [], else: [{"{:safe, _}", first_line(payload)}]
  end

  defp detect(:html, node, aliases, _attrs) do
    case Calls.call_of(node, aliases) do
      {:local, :raw, 1, line} -> raw(node, line, "raw/1")
      {:remote, "Phoenix.HTML", :raw, 1, line} -> raw(node, line, "Phoenix.HTML.raw/1")
      _ -> []
    end
  end

  defp detect(:weak_hash, node, aliases, ctx) do
    case Calls.call_of(node, aliases) do
      {:remote, ":crypto", fun, _arity, line} ->
        crypto(fun, args(node), line, ctx.attrs)

      {:remote, ":erlang", fun, _arity, line} when fun in [:md5, :md5_init] ->
        [{":erlang.#{fun}", line}]

      _ ->
        []
    end
  end

  # redirect: an `external:` option that is not a literal.
  defp external(node, line, trigger, ctx) do
    if node |> args() |> Enum.any?(&non_literal_external?(&1, ctx)),
      do: [{trigger, line}],
      else: []
  end

  defp non_literal_external?(opts, ctx) when is_list(opts) do
    Enum.any?(opts, fn
      {:external, value} -> not fixed_url?(value, ctx)
      _ -> false
    end)
  end

  defp non_literal_external?(_arg, _ctx), do: false

  # ssrf: the URL-carrying arguments of an outbound request.
  @req_funs ~w(get get! post post! put put! patch patch! delete delete! head head! request
               request! run run!)a

  defp urls("Req", fun, [first | rest], aliases) when fun in @req_funs do
    first_urls =
      cond do
        keyword?(first) -> url_opts(first)
        Calls.target(first, aliases) == {"Req", :new} -> Enum.flat_map(args(first), &url_opts/1)
        true -> [first]
      end

    first_urls ++ Enum.flat_map(rest, &url_opts/1)
  end

  defp urls(":httpc", :request, [method, request | _], _aliases) when is_atom(method),
    do: request |> tuple_first() |> List.wrap()

  defp urls(":httpc", :request, [url | _], _aliases), do: [url]
  defp urls("Finch", :build, [_method, url | _], _aliases), do: [url]
  defp urls(_mod, _fun, _args, _aliases), do: []

  defp url_opts(opts) do
    if keyword?(opts),
      do: for({key, value} <- opts, key in [:url, :base_url], do: value),
      else: []
  end

  defp tuple_first({url, _headers}), do: url
  defp tuple_first({:{}, _, [url | _]}), do: url
  defp tuple_first(_request), do: nil

  # timing: a variable, a field or a key named like a credential. The name is split at
  # `_`, so `api_token` and `token_hash` are credentials and `tokenizer` is not; a name that
  # ends in a word for something about the credential (`token_id`, `token_count`) is not.
  # `mac` alone is left out: it is mostly a network address (`mac_address`).
  @secret_words ~w(token tokens secret secrets signature signatures hmac)
  @about_words ~w(id ids count kind type)

  defp secret?({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: secret_name?(name)

  defp secret?({{:., _, [_receiver, field]}, _, []}) when is_atom(field),
    do: secret_name?(field)

  defp secret?({{:., _, [Access, :get]}, _, [_map, key]}) when is_atom(key) or is_binary(key),
    do: secret_name?(key)

  defp secret?(_node), do: false

  # An identifier compared with a value that is not secret-named (`token.slug == slug`):
  # no secret value is compared; `token == session_id` still is.
  @identifier_words ~w(name names slug slugs id ids)

  # One side names an identifier and the other names no secret.
  defp identifiers?(side, other), do: identifier?(side) and not secret?(other)

  defp identifier?({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: identifier_name?(name)

  defp identifier?({{:., _, [_receiver, field]}, _, []}) when is_atom(field),
    do: identifier_name?(field)

  defp identifier?({{:., _, [Access, :get]}, _, [_map, key]}) when is_atom(key) or is_binary(key),
    do: identifier_name?(key)

  defp identifier?(_node), do: false

  defp identifier_name?(name),
    do: name |> to_string() |> String.split("_") |> List.last() |> Kernel.in(@identifier_words)

  defp secret_name?(name) do
    words = name |> to_string() |> String.split("_")
    Enum.any?(words, &(&1 in @secret_words)) and List.last(words) not in @about_words
  end

  # path: the path arguments of a `File` call (two for a copy, a rename or a link).
  @two_path_funs [:rename, :rename!, :cp, :cp!, :cp_r, :cp_r!, :ln, :ln!, :ln_s, :ln_s!]

  defp path_args(fun, [a, b | _]) when fun in @two_path_funs, do: [a, b]
  defp path_args(_fun, [a | _]), do: [a]

  # path (UNSAFE-11): a `File` call is a site only when a path argument traces to outside
  # data within its function clause. Outside data: the params of a web handler
  # (`handle_event/3`, `handle_params/3`, `mount/3`, a controller action `(conn, params)`),
  # a variable named `params` or `*_params` (`params["x"]`, `Map.get(params, ...)`),
  # `conn.params`, `conn.path_params`, `conn.query_params`, `conn.body_params`, and a
  # variable bound (`=`, `<-`) from any of these. A path the server builds (a literal, a
  # module attribute, the priv or temp dir, a generated key) is no site, and neither is
  # the result of `Path.safe_relative/2`, or of `Path.safe_join/2` with a root that is
  # no outside data.
  defp path_hits(ast, aliases) do
    for {_key, clauses} <- Calls.functions(ast),
        clause <- clauses,
        tainted = tainted_vars(clause, aliases),
        {fun, line, path_args} <- file_calls(clause.body, aliases),
        Enum.any?(path_args, &tainted?(&1, {tainted, aliases})),
        is_integer(line),
        do: {Map.fetch!(@categories, :path), line, "File.#{fun}"}
  end

  defp file_calls(body, aliases) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, "File", fun, arity, line} when arity > 0 ->
            {node, [{fun, line, path_args(fun, args(node))} | acc]}

          _ ->
            {node, acc}
        end
      end)

    Enum.reverse(acc)
  end

  # The variables of the handler's data arguments, then every variable bound from a
  # tainted value, until nothing changes.
  defp tainted_vars(clause, aliases) do
    seed =
      clause
      |> data_args()
      |> pattern_vars()
      |> MapSet.new()

    bindings = bindings(clause.body)
    grow(seed, bindings, aliases)
  end

  defp grow(tainted, bindings, aliases) do
    next =
      Enum.reduce(bindings, tainted, fn {lhs, rhs}, acc ->
        if tainted?(rhs, {acc, aliases}),
          do: MapSet.union(acc, MapSet.new(pattern_vars(lhs))),
          else: acc
      end)

    if MapSet.equal?(next, tainted), do: tainted, else: grow(next, bindings, aliases)
  end

  defp data_args(%{name: :handle_event, args: [_event, params, _socket]}), do: [params]
  defp data_args(%{name: :handle_params, args: [params, uri, _socket]}), do: [params, uri]
  defp data_args(%{name: :mount, args: [params, _session, _socket]}), do: [params]

  defp data_args(%{args: [{conn, _, ctx}, params]}) when conn in [:conn, :_conn] and is_atom(ctx),
    do: [params]

  defp data_args(_clause), do: []

  defp bindings(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {op, _, [lhs, rhs]} = node, acc when op in [:=, :<-] -> {node, [{lhs, rhs} | acc]}
        node, acc -> {node, acc}
      end)

    acc
  end

  defp pattern_vars(pattern) do
    {_ast, acc} =
      Macro.prewalk(pattern, [], fn
        {:^, _, _}, acc ->
          {:pinned, acc}

        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) ->
          if String.starts_with?(Atom.to_string(name), "_"),
            do: {node, acc},
            else: {node, [name | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  @conn_data [:params, :path_params, :query_params, :body_params]

  defp tainted?({:@, _, _attr}, _ctx), do: false

  defp tainted?({{:., _, [{:conn, _, ctx}, field]}, _, []}, _ctx)
       when is_atom(ctx) and field in @conn_data,
       do: true

  defp tainted?({name, _, var_ctx}, {tainted, _aliases})
       when is_atom(name) and is_atom(var_ctx),
       do: MapSet.member?(tainted, name) or params_name?(name)

  defp tainted?({left, _meta, right} = node, {_, aliases} = ctx) do
    case Calls.target(node, aliases) do
      {"Path", fun} when fun in [:safe_relative, :safe_relative_to] -> false
      # `safe_join(root, path)` checks `path` only; the result still holds `root`.
      {"Path", :safe_join} -> node |> args() |> Enum.take(1) |> tainted?(ctx)
      _ -> tainted?(left, ctx) or tainted?(right, ctx)
    end
  end

  defp tainted?({left, right}, ctx), do: tainted?(left, ctx) or tainted?(right, ctx)
  defp tainted?(list, ctx) when is_list(list), do: Enum.any?(list, &tainted?(&1, ctx))
  defp tainted?(_leaf, _ctx), do: false

  defp params_name?(name) do
    name = Atom.to_string(name)
    name == "params" or String.ends_with?(name, "_params")
  end

  # html: `raw/1` of anything but a literal.
  defp raw(node, line, trigger),
    do: if(node |> args() |> List.first() |> const?(), do: [], else: [{trigger, line}])

  # weak-hash: MD5 or SHA-1 by digest atom; a module attribute is judged by its value, an
  # attribute of unknown value counts as weak.
  @weak [:md5, :sha]

  defp crypto(fun, [digest | _], line, attrs) when fun in [:hash, :hash_init],
    do: weak(digest, attrs, ":crypto.#{fun}", line)

  defp crypto(fun, [:hmac, digest | _], line, attrs) when fun in [:mac, :mac_init],
    do: weak(digest, attrs, ":crypto.#{fun}(:hmac)", line)

  defp crypto(_fun, _args, _line, _attrs), do: []

  defp weak(digest, _attrs, trigger, line) when digest in @weak,
    do: [{"#{trigger} #{inspect(digest)}", line}]

  defp weak({:@, _, [{name, _, ctx}]}, attrs, trigger, line) when is_atom(ctx) do
    case Map.fetch(attrs, name) do
      {:ok, digest} when digest not in @weak -> []
      _ -> [{"#{trigger} @#{name}", line}]
    end
  end

  defp weak(_digest, _attrs, _trigger, _line), do: []

  # `@name :atom` definitions of the module.
  defp atom_attributes(ast) do
    {_ast, attrs} =
      Macro.prewalk(ast, %{}, fn
        {:@, _, [{name, _, [value]}]} = node, acc when is_atom(name) and is_atom(value) ->
          {node, Map.put(acc, name, value)}

        node, acc ->
          {node, acc}
      end)

    attrs
  end

  ## Shared helpers

  defp args({_, _, args}) when is_list(args), do: args
  defp args(_node), do: []

  defp keyword?([_ | _] = list), do: Enum.all?(list, &match?({key, _} when is_atom(key), &1))
  defp keyword?(_node), do: false

  # A value fixed at compile time: a binary, number, atom, module attribute, alias, a
  # string or charlist without interpolation, a `<>` of those, or a list, tuple or map of
  # those.
  defp const?(value) when is_binary(value) or is_number(value) or is_atom(value), do: true
  defp const?(list) when is_list(list), do: Enum.all?(list, &const?/1)
  defp const?({left, right}), do: const?(left) and const?(right)
  defp const?({:{}, _, items}) when is_list(items), do: Enum.all?(items, &const?/1)
  defp const?({:%{}, _, pairs}) when is_list(pairs), do: Enum.all?(pairs, &const?/1)
  defp const?({:@, _, [{name, _, ctx}]}) when is_atom(name) and is_atom(ctx), do: true
  defp const?({:__aliases__, _, _parts}), do: true
  defp const?({:<>, _, [left, right]}), do: const?(left) and const?(right)
  defp const?({:<<>>, _, parts}) when is_list(parts), do: Enum.all?(parts, &is_binary/1)

  defp const?({sigil, _, [{:<<>>, _, parts}, _mods]})
       when sigil in [:sigil_s, :sigil_S, :sigil_c, :sigil_C],
       do: Enum.all?(parts, &is_binary/1)

  defp const?(_node), do: false

  # ssrf and redirect: a literal URL, or one whose scheme and host are literal (a leading
  # module attribute counts as a fixed base) and end in `/` before the first data part, or
  # a variable that its function clause binds only to such a URL.
  defp fixed_url?({name, meta, var_ctx}, ctx) when is_atom(name) and is_atom(var_ctx) do
    line = meta[:line]

    is_integer(line) and
      Enum.any?(ctx.fixed_vars, fn {from, to, var} -> var == name and line in from..to//1 end)
  end

  defp fixed_url?(value, _ctx), do: fixed_url?(value)

  defp fixed_url?(value), do: const?(value) or fixed_host?(url_parts(value))

  # `{from_line, to_line, var}` per function clause and variable that the clause binds only
  # by `var = <fixed URL>` (not an argument, not in another pattern).
  defp fixed_vars(ast) do
    for {_key, clauses} <- Calls.functions(ast),
        %{line: from, end_line: to} = clause <- clauses,
        is_integer(from) and is_integer(to),
        {name, rhss} <-
          clause.body |> simple_bindings() |> Enum.group_by(&elem(&1, 0), &elem(&1, 1)),
        Enum.all?(rhss, &fixed_url?/1),
        name not in pattern_vars(clause.args),
        name not in other_pattern_vars(clause.body),
        do: {from, to, name}
  end

  defp simple_bindings(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {:=, _, [{name, _, ctx}, rhs]} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node, [{name, rhs} | acc]}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  # Variables bound by a pattern other than a plain `var = ...`.
  defp other_pattern_vars(body) do
    {_ast, acc} =
      Macro.prewalk(body, [], fn
        {:=, _, [{name, _, ctx}, _rhs]} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node, acc}

        {op, _, [lhs, _rhs]} = node, acc when op in [:=, :<-] ->
          {node, pattern_vars(lhs) ++ acc}

        {:->, _, [lhs, _rhs]} = node, acc ->
          {node, pattern_vars(lhs) ++ acc}

        node, acc ->
          {node, acc}
      end)

    acc
  end

  defp url_parts({:<>, _, [left, right]}), do: url_parts(left) ++ url_parts(right)
  defp url_parts({:<<>>, _, parts}) when is_list(parts), do: Enum.map(parts, &url_part/1)

  defp url_parts({sigil, _, [{:<<>>, _, _} = string, _mods]}) when sigil in [:sigil_s, :sigil_S],
    do: url_parts(string)

  defp url_parts(node), do: [url_part(node)]

  defp url_part(text) when is_binary(text), do: text

  defp url_part({:"::", _, [{{:., _, [Kernel, :to_string]}, _, [expr]}, _type]}),
    do: url_part(expr)

  defp url_part({:@, _, [{name, _, ctx}]}) when is_atom(name) and is_atom(ctx), do: :attr
  defp url_part(_data), do: nil

  # A module attribute is a fixed value. At the start it counts as a full base only when the
  # value is the attribute alone or a literal path (`/...`) follows; elsewhere it stands for an
  # opaque host-like token (`"https://#{@host}/x"`), so it never supplies a `://` or a `/` itself.
  defp fixed_host?([:attr]), do: true
  defp fixed_host?([:attr, "/" <> _ | _]), do: true
  defp fixed_host?([:attr | _]), do: false

  defp fixed_host?(parts) do
    parts = Enum.map(parts, &if(&1 == :attr, do: "attr", else: &1))
    prefix = parts |> Enum.take_while(&is_binary/1) |> Enum.join()
    Regex.match?(~r{\A[a-z][a-z0-9+.-]*://[^/?#@]+/}i, prefix)
  end

  defp first_line(ast) do
    {_ast, line} =
      Macro.prewalk(ast, nil, fn
        {_, meta, _} = node, nil when is_list(meta) -> {node, meta[:line]}
        node, line -> {node, line}
      end)

    line
  end

  ## ~H templates

  # The expressions of each `~H` template, parsed and run through the same detectors. An
  # assign (`@body`) is data, not a module attribute: it is read as a variable here.
  defp heex_hits(source_file, detectors, aliases) do
    for {first, text} <- Heex.heex_texts(source_file),
        {offset, kind, code} <- Heex.heex_expressions(text),
        ast = parse(kind, code),
        ast != nil,
        base = Heex.heex_line_at(first, text, offset),
        {cat, line, trigger} <-
          walk(heex_ast(ast), detectors, aliases, %{attrs: %{}, fixed_vars: []}),
        do: {cat, base + line - 1, trigger}
  end

  defp heex_ast(ast) do
    ast
    |> Macro.prewalk(fn
      {:@, _, [{name, meta, ctx}]} when is_atom(name) and is_atom(ctx) -> {name, meta, nil}
      node -> node
    end)
    |> Calls.unpipe()
  end

  # An EEx tag that opens a block (`<%= if ok? do %>`) parses once closed.
  defp parse(kind, code) do
    case Code.string_to_quoted(code) do
      {:ok, ast} -> ast
      {:error, _} when kind == :eex -> parse_block(code)
      {:error, _} -> nil
    end
  end

  defp parse_block(code) do
    case Code.string_to_quoted(code <> "\nend") do
      {:ok, ast} -> ast
      {:error, _} -> nil
    end
  end
end

defmodule PhoenixGuardrails.Ratchets do
  @moduledoc """
  Source counts that may only fall (a drift guard across changes). The committed
  numbers live in a ratchet file (default `test/quality/ratchets.exs`); a project test
  calls `check/1` and fails when a count rises (new debt) and when it falls (lower the
  file: `mix guardrails.ratchets --write`).

  Counts, all over the web directory unless noted:

    * `raw_form_tags`: `<form` tags in HEEx (`~H` and `.heex`, not docstrings; use
      `<.form for={@form}>`), without a `raw-form-ok: <reason>` marker on the line or
      in the comment block above (a by-design single control: a search box, a picker,
      a modal confirmation)
    * `inline_to_form`: `<.form for={to_form(...)}>` and `for={%{...}}` (on any tag) in
      HEEx: a component that builds its own form, or a form over a string-keyed map with
      hand-named inputs, is template-side work and a renamed `<form>` (the owning
      LiveView assigns the form, a changeset form for a record, and passes it as
      `attr :form`); the same `raw-form-ok: <reason>` marker exempts a site
    * `for_without_key`: HEEx `:for` tags without `:key` over a list that can change:
      not over `@streams`, a `{dom_id, row}` stream tuple, a literal range or list
      (`1..5`, `[...]`), slot entries (`<:col :for=...>`), `<option>` tags or
      `upload_errors/1`, and without a `static-for:` comment above the attribute or
      the tag
    * `components_without_attrs`: function components that read assigns and declare no
      `attr`/`slot`, by the rule of `PhoenixGuardrails.Credo.ComponentWithoutAttrs`
      (a multi-clause component is declared once; a static fragment is exempt)
    * `blank_to_nil_defs`: files under the lib directory, other than the one shared
      home (`:blank_to_nil_home`), that define `blank_to_nil`

  Options (all functions that take `opts`), with defaults derived from the Mix
  project's `:app` (`my_app` below):

    * `:root` - the project directory, default `"."`
    * `:web` - the web directory, default `"lib/my_app_web"`
    * `:lib` - the lib directory, default `"lib"`
    * `:blank_to_nil_home` - default `"lib/my_app/ecto_helpers.ex"`
    * `:ratchet_file` - default `"test/quality/ratchets.exs"`

  Paths are relative to `:root`. The same options can be set once in the project's
  config: `config :phoenix_guardrails, :ratchets, web: "lib/shop_web"`.

  A context-alias count (web modules aliasing context sub-modules) is deliberately not
  here: a `boundary` `exports:` list enforces that rule at compile time.
  """

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex

  @counts [
    :blank_to_nil_defs,
    :components_without_attrs,
    :for_without_key,
    :inline_to_form,
    :raw_form_tags
  ]

  @doc "The names of the counts `measure/1` returns."
  @spec counts() :: [atom()]
  def counts, do: @counts

  @doc "The resolved options: `opts` over the application config over the defaults."
  @spec options(keyword()) :: keyword()
  def options(opts \\ []) do
    app = app_name(opts)

    [
      root: ".",
      web: "lib/#{app}_web",
      lib: "lib",
      blank_to_nil_home: "lib/#{app}/ecto_helpers.ex",
      ratchet_file: "test/quality/ratchets.exs"
    ]
    |> Keyword.merge(Application.get_env(:phoenix_guardrails, :ratchets, []))
    |> Keyword.merge(opts)
  end

  defp app_name(opts) do
    cond do
      opts[:app] ->
        opts[:app]

      Code.ensure_loaded?(Mix.Project) and Mix.Project.config()[:app] ->
        Mix.Project.config()[:app]

      true ->
        "my_app"
    end
  end

  @doc "The path of the ratchet file (under `:root`)."
  @spec ratchet_file(keyword()) :: Path.t()
  def ratchet_file(opts \\ []) do
    opts = options(opts)
    Path.join(opts[:root], opts[:ratchet_file])
  end

  @doc "All counts, measured from the sources."
  @spec measure(keyword()) :: %{atom() => non_neg_integer()}
  def measure(opts \\ []) do
    opts = options(opts)
    web = web_sources(opts)

    %{
      raw_form_tags: web |> Enum.map(&raw_form_tags(&1.file, &1.source)) |> Enum.sum(),
      inline_to_form: web |> Enum.map(&inline_to_form(&1.file, &1.source)) |> Enum.sum(),
      for_without_key: web |> Enum.map(&for_without_key(&1.source)) |> Enum.sum(),
      components_without_attrs:
        web
        |> Enum.filter(&String.ends_with?(&1.file, ".ex"))
        |> Enum.map(&components_without_attrs/1)
        |> Enum.sum(),
      blank_to_nil_defs: blank_to_nil_defs(opts)
    }
  end

  @doc "The committed counts (an empty map when the ratchet file does not exist)."
  @spec committed(keyword()) :: %{atom() => non_neg_integer()}
  def committed(opts \\ []) do
    file = ratchet_file(opts)
    if File.exists?(file), do: file |> Code.eval_file() |> elem(0), else: %{}
  end

  @doc """
  Compares the measured counts with the committed ones: `:ok`, or `{:error, messages}`
  with one line per count that rose (new debt), fell (lower the file) or is missing.
  A project test asserts on it:

      test "source ratchets" do
        assert PhoenixGuardrails.Ratchets.check() == :ok
      end
  """
  @spec check(keyword()) :: :ok | {:error, [String.t()]}
  def check(opts \\ []) do
    measured = measure(opts)
    committed = committed(opts)

    messages =
      for key <- Enum.sort(Enum.uniq(Map.keys(measured) ++ Map.keys(committed))),
          message = drift(key, Map.get(measured, key), Map.get(committed, key)),
          do: message

    if messages == [], do: :ok, else: {:error, messages}
  end

  defp drift(key, nil, _committed),
    do:
      "#{key}: in the ratchet file but no longer measured (run `mix guardrails.ratchets --write`)"

  defp drift(key, n, nil),
    do: "#{key}: #{n}, not in the ratchet file (run `mix guardrails.ratchets --write`)"

  defp drift(key, n, c) when n > c, do: "#{key}: #{c} -> #{n} (new debt: fix it)"

  defp drift(key, n, c) when n < c,
    do: "#{key}: #{c} -> #{n} (run `mix guardrails.ratchets --write`)"

  defp drift(_key, _n, _c), do: nil

  @doc "The ratchet file's content for `counts`."
  @spec render(map()) :: String.t()
  def render(counts) do
    body =
      counts
      |> Enum.sort()
      |> inspect(pretty: true, limit: :infinity)
      |> String.replace_prefix("[", "%{")
      |> String.replace_suffix("]", "}")
      |> Code.format_string!()
      |> IO.iodata_to_binary()

    """
    # Source ratchets (PhoenixGuardrails.Ratchets): counts may only fall.
    # Written by `mix guardrails.ratchets --write`; the ratchet test compares.
    #{body}
    """
  end

  defp web_sources(opts) do
    root = opts[:root]

    for file <- Path.wildcard(Path.join([root, opts[:web], "**/*.{ex,heex}"])) |> Enum.sort(),
        do: %{file: file, source: File.read!(file)}
  end

  @doc false
  def raw_form_tags(file, source) do
    lines = source |> String.split("\n") |> Enum.with_index(1)
    heex = heex_lines(file, source)

    Enum.count(lines, fn {_text, no} ->
      scanned = Map.get(heex, no, "")
      scanned =~ ~r/<form(\s|>|$)/ and not raw_form_marked?(lines, no)
    end)
  end

  @doc false
  def inline_to_form(file, source) do
    lines = source |> String.split("\n") |> Enum.with_index(1)
    heex = heex_lines(file, source)

    Enum.count(lines, fn {_text, no} ->
      scanned = Map.get(heex, no, "")

      scanned =~ ~r/(?<![:\w])for=\{((Phoenix\.Component\.)?to_form\(|%\{)/ and
        not raw_form_marked?(lines, form_tag_start(lines, no))
    end)
  end

  # The line a multi-line tag opens on: the marker sits above the tag, not
  # between its attributes.
  defp form_tag_start(lines, no) do
    by_no = Map.new(lines, fn {text, n} -> {n, text} end)

    Enum.find(no..1//-1, no, fn n -> Map.get(by_no, n, "") =~ ~r/<[.\w]/ end)
  end

  # The HEEx text of each line, as `line number => text`: every line of a `.heex` file and the
  # lines of each `~H` sigil (the shared `Common.heex_texts/2`: heredoc offset, HEEx and HTML
  # comments blanked), so a tag in a comment is never scanned.
  defp heex_lines(file, source) do
    for {first, text} <- Common.heex_texts(file, source),
        {line_text, no} <- text |> String.split("\n") |> Enum.with_index(first),
        into: %{},
        do: {no, line_text}
  end

  # The shared marker grammar: on the form line or in the comment block above it.
  defp raw_form_marked?(lines, no) do
    numbered = Enum.map(lines, fn {text, n} -> {n, text} end)
    Common.marked?(numbered, no, ["raw-form"], previous_line: false)
  end

  @doc false
  def for_without_key(source), do: source |> for_without_key_lines() |> length()

  @doc false
  def for_without_key_lines(source) do
    numbered =
      source |> String.split("\n") |> Enum.with_index(1) |> Enum.map(fn {t, n} -> {n, t} end)

    # HEEx comments are not rendered: scanned blank (offsets kept), markers read from `source`
    scanned = Heex.blank_heex_comments(source)

    ~r/:for=\{/
    |> Regex.scan(scanned, return: :index)
    |> Enum.flat_map(fn [{at, _len}] ->
      start = tag_start(scanned, at)
      tag = enclosing_tag(scanned, start)
      line_no = scanned |> binary_part(0, at) |> String.split("\n") |> length()
      tag_line = scanned |> binary_part(0, start) |> String.split("\n") |> length()

      # the shared grammar (`static-for:` is its closed-set alias of `for-key`)
      if not (tag =~ ~r/\s:key=/) and not static_list?(tag) and
           not Enum.any?(
             [line_no, tag_line],
             &Common.marked?(numbered, &1, ["for-key"], previous_line: false)
           ),
         do: [line_no],
         else: []
    end)
  end

  # The offset of the last `<` before `at`: the tag holding it (a marker may sit above it).
  defp tag_start(source, at) do
    case source |> binary_part(0, at) |> :binary.matches("<") do
      [] -> 0
      matches -> matches |> List.last() |> elem(0)
    end
  end

  # A list whose entries cannot change identity, so a key adds nothing.
  defp static_list?(tag) do
    tag =~ ~r/<-\s*@streams\./ or
      tag =~ ~r/:for=\{\s*\{\s*dom_id\s*,/ or
      tag =~ ~r/<-\s*(\d+\s*\.\.|\[)/ or
      tag =~ ~r/\A<:/ or
      tag =~ ~r/\A<option[\s>]/ or
      tag =~ ~r/<-\s*upload_errors\(/
  end

  # From the last `<` before `at` to the first `>` outside braces and quotes after it.
  defp enclosing_tag(source, start) do
    rest = binary_part(source, start, byte_size(source) - start)
    take_tag(rest, 0, nil, [])
  end

  defp take_tag(<<>>, _depth, _quote, acc), do: acc |> Enum.reverse() |> IO.iodata_to_binary()

  defp take_tag(<<">", _::binary>>, 0, nil, acc),
    do: [">" | acc] |> Enum.reverse() |> IO.iodata_to_binary()

  defp take_tag(<<"{", rest::binary>>, d, nil, acc), do: take_tag(rest, d + 1, nil, ["{" | acc])

  defp take_tag(<<"}", rest::binary>>, d, nil, acc),
    do: take_tag(rest, max(d - 1, 0), nil, ["}" | acc])

  defp take_tag(<<"\"", rest::binary>>, d, nil, acc), do: take_tag(rest, d, "\"", ["\"" | acc])
  defp take_tag(<<"\"", rest::binary>>, d, "\"", acc), do: take_tag(rest, d, nil, ["\"" | acc])

  defp take_tag(<<c::utf8, rest::binary>>, d, q, acc),
    do: take_tag(rest, d, q, [<<c::utf8>> | acc])

  defp take_tag(<<_::8, rest::binary>>, d, q, acc), do: take_tag(rest, d, q, acc)

  @doc false
  def components_without_attrs(%{source: source}) do
    case Code.string_to_quoted(source) do
      {:ok, ast} -> ast |> module_statements() |> Enum.map(&bare_components/1) |> Enum.sum()
      _ -> 0
    end
  end

  defp module_statements(ast) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {:defmodule, _, [_, [do: {:__block__, _, stmts}]]} = node, acc -> {node, [stmts | acc]}
        {:defmodule, _, [_, [do: stmt]]} = node, acc -> {node, [[stmt] | acc]}
        node, acc -> {node, acc}
      end)

    acc
  end

  # The rule of `PhoenixGuardrails.Credo.ComponentWithoutAttrs`, kept in step
  # with it: `attr`/`slot` declare the next function (all of its clauses, also when an
  # earlier guard clause sits between), a static fragment reads no assign.
  defp bare_components(stmts), do: scan(stmts, false, %{}, 0)

  defp scan([], _declared?, _seen, n), do: n

  defp scan([{call, _, _} | rest], _declared?, seen, n) when call in [:attr, :slot],
    do: scan(rest, true, seen, n)

  defp scan([{kind, _, [head | _]} = def_ast | rest], declared?, seen, n)
       when kind in [:def, :defp] do
    case component_name(head) do
      nil ->
        scan(rest, declared? and clause_of_component?(head, rest), seen, n)

      name ->
        bare? =
          reads_assigns?(def_ast) and name != :render and not declared? and
            not Map.has_key?(seen, name)

        scan(rest, false, Map.put(seen, name, true), if(bare?, do: n + 1, else: n))
    end
  end

  defp scan([_ | rest], declared?, seen, n), do: scan(rest, declared?, seen, n)

  defp clause_of_component?(head, rest) do
    name = head |> unwrap_when() |> elem(0)

    Enum.any?(rest, fn
      {kind, _, [next | _]} when kind in [:def, :defp] -> component_name(next) == name
      _ -> false
    end)
  end

  defp unwrap_when({:when, _, [head | _]}), do: head
  defp unwrap_when(head), do: head

  defp component_name({:when, _, [head | _]}), do: component_name(head)

  defp component_name({name, _, [{:assigns, _, ctx}]}) when is_atom(name) and is_atom(ctx),
    do: name

  defp component_name({name, _, [{:=, _, [_, {:assigns, _, _}]}]}) when is_atom(name), do: name
  defp component_name({name, _, [{:=, _, [{:assigns, _, _}, _]}]}) when is_atom(name), do: name
  defp component_name(_), do: nil

  defp reads_assigns?(ast) do
    {_, found} =
      Macro.prewalk(ast, false, fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          text = Heex.blank_heex_comments(text)
          {node, acc or Regex.match?(~r/@[a-z_]|\bassigns\b/, text)}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp blank_to_nil_defs(opts) do
    home = Path.join(opts[:root], opts[:blank_to_nil_home]) |> Path.expand()

    Path.join([opts[:root], opts[:lib], "**/*.ex"])
    |> Path.wildcard()
    |> Enum.reject(&(Path.expand(&1) == home))
    |> Enum.count(&(File.read!(&1) =~ ~r/\bdefp?\s+blank_to_nil\b/))
  end
end

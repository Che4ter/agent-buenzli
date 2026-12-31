defmodule Buenzli.Ratchets do
  @moduledoc """
  Source counts that may only fall (a drift guard across changes). The committed
  numbers live in a ratchet file (default `config/buenzli_ratchets.exs`); a project test
  calls `check/1` and fails when a count rises (new debt) and when it falls (lower the
  file: `mix buenzli.ratchets --write`). A count rises only through the flag
  (`--write --allow-rise`, or `allow_rise: true` of `write/1`), for a new or changed check,
  with the reason in the commit, never to get a change merged.

  A ratchet file that does not evaluate (merge conflict markers, for example) raises an
  `ArgumentError` that names it, and `write/1` leaves it. Resolve the file (either side will do,
  then write); or delete it for a first write, or write with the flag, both of which check no rise.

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
    * `for_without_key`: HEEx `:for` tags (`~H` and `.heex`, not comments or docstrings)
      without `:key` over a list that can change:
      not over `@streams`, a `{dom_id, row}` stream tuple, a literal range or list
      (`1..5`, `[...]`), slot entries (`<:col :for=...>`), `<option>` tags or
      `upload_errors/1`, and without a `static-for:` comment above the attribute or
      the tag
    * `components_without_attrs`: what `Buenzli.Credo.ComponentWithoutAttrs` reports, counted
      by the check's own function with its default `follow_plain_calls: true` (no baseline)
    * `blank_to_nil_defs`: files under the lib directory, other than the one shared
      home (`:blank_to_nil_home`), that define `blank_to_nil`
    * `order_by_without_unique_last` (ECTO-24), over the lib directory: paged queries
      (`offset`, or a pagination call of `:pagination_calls`) and "latest" queries (a
      descending key with a `limit`, or `last/2`) whose last order key is not `:id` or a
      `:unique_keys` field, and whose order does not hold every `group_by` key. An ascending
      list with a `limit` alone is not counted. A key it cannot read (`^sort`, `fragment`,
      `count/1`) is not counted, and neither is a query built in steps across bindings or
      functions: the order and the page or limit must be in one `from`, pipe or nested call.
      Marker: `order-ok: <reason>` on a line of the query or above it
    * `second_precision_timestamps` (ECTO-27), over the lib directory: `timestamps()` of a
      schema that resolves to `:naive_datetime` (Ecto's default) or `:utc_datetime`, read
      from the call, `@timestamps_opts` and the project's `use` wrappers; a schema that
      reaches `Ecto.Schema` only through a wrapper outside the lib directory is not counted.
      Marker: `timestamps-ok: <reason>` above the call or the `schema` line

  Options (all functions that take `opts`), with defaults derived from the Mix
  project's `:app` (`my_app` below):

    * `:root` - the project directory, default `"."`
    * `:web` - the web directory, default `"lib/my_app_web"`; `nil` for a project without one
      (the web counts are then 0)
    * `:lib` - the lib directory, default `"lib"`
    * `:blank_to_nil_home` - default `"lib/my_app/ecto_helpers.ex"`
    * `:ratchet_file` - default `"config/buenzli_ratchets.exs"`, or
      `"test/quality/ratchets.exs"` where that file exists (the default before 0.14.0)
    * `:unique_keys` - field names, besides `:id`, that are unique on their own (a primary
      key of another name, a field with a unique index), default `[]`
    * `:pagination_calls` - function names that page a query, default `[:paginate]`

  Paths are relative to `:root`. A `lib` or `web` that is no folder raises, since it would
  count nothing; an umbrella root has no `lib`, so count each app with options of its own
  ("Ratchets in an umbrella" in the package's `TEST_SUPPORT.md`).
  The same options can be set once in the project's
  config: `config :buenzli_elixir, :ratchets, web: "lib/shop_web"`.

  A context-alias count (web modules aliasing context sub-modules) is deliberately not
  here: a `boundary` `exports:` list enforces that rule at compile time.
  """

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Markers
  alias Buenzli.Credo.ComponentWithoutAttrs
  alias Buenzli.Files
  alias Buenzli.Ratchets.OrderBy
  alias Buenzli.Ratchets.Source
  alias Buenzli.Ratchets.Timestamps

  @counts [
    :blank_to_nil_defs,
    :components_without_attrs,
    :for_without_key,
    :inline_to_form,
    :order_by_without_unique_last,
    :raw_form_tags,
    :second_precision_timestamps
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
      unique_keys: [],
      pagination_calls: [:paginate]
    ]
    |> Keyword.merge(Application.get_env(:buenzli_elixir, :ratchets, []))
    |> Keyword.merge(opts)
    |> then(&Keyword.put_new_lazy(&1, :ratchet_file, fn -> default_file(&1[:root]) end))
  end

  # The default before 0.14.0. A new project does not get it: Mix (Elixir 1.19) warns about a file
  # below `test/` that is no test, which fails `mix test --warnings-as-errors`.
  @old_file "test/quality/ratchets.exs"

  defp default_file(root),
    do:
      if(File.exists?(Path.join(root, @old_file)),
        do: @old_file,
        else: "config/buenzli_ratchets.exs"
      )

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

  @doc "All counts, measured from the sources; raises when `lib` or `web` is no folder."
  @spec measure(keyword()) :: %{atom() => non_neg_integer()}
  def measure(opts \\ []) do
    opts = options(opts)
    require_folder!(opts, :lib)
    if opts[:web], do: require_folder!(opts, :web)
    web = if opts[:web], do: web_sources(opts), else: []
    lib = lib_sources(opts)

    %{
      raw_form_tags: web |> Enum.map(&raw_form_tags(&1.file, &1.source)) |> Enum.sum(),
      inline_to_form: web |> Enum.map(&inline_to_form(&1.file, &1.source)) |> Enum.sum(),
      for_without_key: web |> Enum.map(&for_without_key(&1.file, &1.source)) |> Enum.sum(),
      components_without_attrs:
        web
        |> Enum.filter(&String.ends_with?(&1.file, ".ex"))
        |> Enum.map(&components_without_attrs/1)
        |> Enum.sum(),
      blank_to_nil_defs: blank_to_nil_defs(lib, opts),
      order_by_without_unique_last: order_by_without_unique_last(lib, opts),
      second_precision_timestamps: length(Timestamps.sites(lib))
    }
  end

  @doc "The committed counts (an empty map when the ratchet file does not exist)."
  @spec committed(keyword()) :: %{atom() => non_neg_integer()}
  def committed(opts \\ []) do
    file = ratchet_file(opts)
    if File.exists?(file), do: Files.eval_counts!(file), else: %{}
  end

  @doc """
  Compares the measured counts with the committed ones: `:ok`, or `{:error, messages}`
  with one line per count that rose (new debt), fell (lower the file) or is missing.
  A project test asserts on it:

      test "source ratchets" do
        assert Buenzli.Ratchets.check() == :ok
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
    do: "#{key}: in the ratchet file but no longer measured (run `mix buenzli.ratchets --write`)"

  defp drift(key, n, nil),
    do: "#{key}: #{n}, not in the ratchet file (run `mix buenzli.ratchets --write`)"

  defp drift(key, n, c) when n > c, do: "#{key}: #{c} -> #{n} (new debt: fix it)"

  defp drift(key, n, c) when n < c,
    do: "#{key}: #{c} -> #{n} (run `mix buenzli.ratchets --write`)"

  defp drift(_key, _n, _c), do: nil

  @doc """
  Writes the measured counts to the ratchet file: `{:ok, counts}`. A count above the committed
  one is not written without `allow_rise: true`: `{:error, rises}`, one line each, and the file
  stays as it was. A count that the file does not hold yet is no rise.
  """
  @spec write(keyword()) :: {:ok, %{atom() => non_neg_integer()}} | {:error, [String.t()]}
  def write(opts \\ []) do
    counts = measure(opts)
    # With the flag the old file is not read, so one that does not evaluate is replaced too.
    rises = if opts[:allow_rise], do: [], else: rises(counts, committed(opts), opts)

    if rises == [] do
      file = ratchet_file(opts)
      File.mkdir_p!(Path.dirname(file))
      File.write!(file, render(counts))
      {:ok, counts}
    else
      {:error, rises}
    end
  end

  @doc "One line per count of `counts` that is above its count in `committed`."
  @spec rises(map(), map(), keyword()) :: [String.t()]
  def rises(counts, committed, opts \\ []) do
    file = options(opts)[:ratchet_file]

    for {key, now} <- Enum.sort(counts),
        {:ok, had} <- [Map.fetch(committed, key)],
        now > had,
        do: "#{key} #{file}: committed #{had}, now #{now}"
  end

  @doc "The ratchet file's content for `counts`. It checks no rise; `write/1` does."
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
    # Source ratchets (Buenzli.Ratchets): counts fall; a rise needs `--allow-rise`.
    # Written by `mix buenzli.ratchets --write`; the ratchet test compares.
    #{body}
    """
  end

  defp require_folder!(opts, key) do
    folder = opts[key] && Path.join(opts[:root], opts[key])

    unless folder && File.dir?(folder) do
      raise ArgumentError,
            "Buenzli.Ratchets: the `#{key}:` folder #{inspect(folder)} is no folder, so nothing " <>
              "would be counted; set `#{key}:` in `config :buenzli_elixir, :ratchets` " <>
              "(`web: nil` for a project without a web folder)."
    end
  end

  defp web_sources(opts) do
    root = opts[:root]

    for rel <- Files.list(root, Path.join(opts[:web], "**/*.{ex,heex}")),
        file = Path.join(root, rel),
        do: %{file: file, source: File.read!(file)}
  end

  # `{path, source}` of every `.ex` file of the lib directory.
  defp lib_sources(opts) do
    for rel <- Files.list(opts[:root], Path.join(opts[:lib], "**/*.ex")),
        file = Path.join(opts[:root], rel),
        do: {file, File.read!(file)}
  end

  defp order_by_without_unique_last(lib, opts) do
    lib
    |> Enum.map(fn {_file, source} ->
      length(OrderBy.sites(source, opts[:unique_keys], opts[:pagination_calls]))
    end)
    |> Enum.sum()
  end

  @doc false
  def raw_form_tags(file, source) do
    lines = marker_lines(file, source)
    heex = heex_lines(file, source)

    Enum.count(lines, fn {no, _text} ->
      scanned = Map.get(heex, no, "")
      scanned =~ ~r/<form(\s|>|$)/ and not raw_form_marked?(lines, no)
    end)
  end

  @doc false
  def inline_to_form(file, source) do
    lines = marker_lines(file, source)
    heex = heex_lines(file, source)

    Enum.count(lines, fn {no, _text} ->
      scanned = Map.get(heex, no, "")

      scanned =~ ~r/(?<![:\w])for\s*=\s*\{((Phoenix\.Component\.)?to_form\(|%\{)/ and
        not raw_form_marked?(lines, form_tag_start(lines, no))
    end)
  end

  # The line a multi-line tag opens on: the marker sits above the tag, not
  # between its attributes.
  defp form_tag_start(lines, no) do
    by_no = Map.new(lines)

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

  # The numbered lines of the file for `Common.marked?/4`, which has to be told of a template.
  defp marker_lines(file, source) do
    lines = Source.numbered(source)
    if String.ends_with?(file, ".heex"), do: Markers.template(lines)
    lines
  end

  # The shared marker grammar: on the form line or in the comment block above it.
  defp raw_form_marked?(lines, no),
    do: Common.marked?(lines, no, ["raw-form"], previous_line: false)

  @doc false
  def for_without_key(file, source) do
    numbered = marker_lines(file, source)

    file
    |> Common.heex_texts(source)
    |> Enum.map(fn {first, text} -> keyless_fors(first, text, numbered) end)
    |> Enum.sum()
  end

  defp keyless_fors(first, text, numbered) do
    ~r/:for\s*=\s*\{/
    |> Regex.scan(text, return: :index)
    |> Enum.count(fn [{at, _len}] ->
      start = tag_start(text, at)
      tag = enclosing_tag(text, start)
      lines = [Heex.heex_line_at(first, text, at), Heex.heex_line_at(first, text, start)]

      # the shared grammar (`static-for:` is its closed-set alias of `for-key`)
      not (tag =~ ~r/\s:key\s*=/) and not static_list?(tag) and
        not Enum.any?(lines, &Common.marked?(numbered, &1, ["for-key"], previous_line: false))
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
      tag =~ ~r/:for\s*=\s*\{\s*\{\s*dom_id\s*,/ or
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
    case Source.parse(source) do
      {:ok, ast, _lines} -> length(ComponentWithoutAttrs.undeclared(ast, true))
      :error -> 0
    end
  end

  defp blank_to_nil_defs(lib, opts) do
    home = Path.join(opts[:root], opts[:blank_to_nil_home]) |> Path.expand()

    Enum.count(lib, fn {file, source} ->
      Path.expand(file) != home and source =~ ~r/\bdefp?\s+blank_to_nil\b/
    end)
  end
end

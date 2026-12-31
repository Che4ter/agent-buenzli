defmodule Buenzli.RatchetsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.ComponentWithoutAttrs
  alias Buenzli.Ratchets
  alias Buenzli.Ratchets.OrderBy
  alias Buenzli.Ratchets.Timestamps

  @moduletag :tmp_dir

  defp write!(root, path, content) do
    file = Path.join(root, path)
    File.mkdir_p!(Path.dirname(file))
    File.write!(file, content)
  end

  # A bare template, read as a `.heex` file.
  defp for_without_key(source), do: Ratchets.for_without_key("lib/x.html.heex", source)

  defp fixture!(root) do
    write!(root, "lib/shop_web/page.ex", ~S'''
    defmodule ShopWeb.Page do
      def page(assigns) do
        ~H"""
        <form phx-submit="go"></form>
        <li :for={x <- @rows}>{x}</li>
        """
      end
    end
    ''')

    write!(
      root,
      "lib/shop/util.ex",
      "defmodule Shop.Util do\n  def blank_to_nil(x), do: x\nend\n"
    )

    write!(
      root,
      "lib/shop/ecto_helpers.ex",
      "defmodule Shop.EctoHelpers do\n  def blank_to_nil(x), do: x\nend\n"
    )

    [root: root, app: "shop"]
  end

  test "measure takes a root that looks like a glob as it is written", %{tmp_dir: dir} do
    root = Path.join(dir, "a[b]c {x,y}")
    opts = fixture!(root)

    assert Ratchets.measure(opts) == %{
             raw_form_tags: 1,
             inline_to_form: 0,
             for_without_key: 1,
             components_without_attrs: 1,
             blank_to_nil_defs: 1,
             order_by_without_unique_last: 0,
             second_precision_timestamps: 0
           }
  end

  test "measure reads the web and lib directories of the configured project", %{tmp_dir: dir} do
    opts = fixture!(dir)

    assert Ratchets.measure(opts) == %{
             raw_form_tags: 1,
             inline_to_form: 0,
             for_without_key: 1,
             components_without_attrs: 1,
             blank_to_nil_defs: 1,
             order_by_without_unique_last: 0,
             second_precision_timestamps: 0
           }

    assert Map.keys(Ratchets.measure(opts)) |> Enum.sort() == Ratchets.counts()
  end

  for {key, folder} <- [web: "lib/nowhere_web", lib: "nowhere"] do
    test "a missing #{key} folder raises and names the option", %{tmp_dir: dir} do
      opts = Keyword.put(fixture!(dir), unquote(key), unquote(folder))
      error = assert_raise ArgumentError, fn -> Ratchets.measure(opts) end
      assert error.message =~ "`#{unquote(key)}:`"
      assert error.message =~ Path.join(dir, unquote(folder))
    end
  end

  test "a web option that names a file raises", %{tmp_dir: dir} do
    opts = Keyword.put(fixture!(dir), :web, "lib/shop_web/page.ex")
    assert_raise ArgumentError, ~r/`web:`/, fn -> Ratchets.check(opts) end
  end

  test "lib: nil raises, a lib directory cannot be left out", %{tmp_dir: dir} do
    opts = Keyword.put(fixture!(dir), :lib, nil)
    assert_raise ArgumentError, ~r/`lib:`/, fn -> Ratchets.measure(opts) end
  end

  test "web: nil counts lib only", %{tmp_dir: dir} do
    assert Ratchets.measure(fixture!(dir) ++ [web: nil]) == %{
             raw_form_tags: 0,
             inline_to_form: 0,
             for_without_key: 0,
             components_without_attrs: 0,
             blank_to_nil_defs: 1,
             order_by_without_unique_last: 0,
             second_precision_timestamps: 0
           }
  end

  test "a ratchet file from before 0.14.0 stays where it is", %{tmp_dir: dir} do
    opts = fixture!(dir)
    assert Ratchets.ratchet_file(opts) == Path.join(dir, "config/buenzli_ratchets.exs")

    old = Path.join(dir, "test/quality/ratchets.exs")
    File.mkdir_p!(Path.dirname(old))
    File.write!(old, Ratchets.render(Ratchets.measure(opts)))

    assert Ratchets.ratchet_file(opts) == old
    assert Ratchets.check(opts) == :ok
    assert {:ok, _} = Ratchets.write(opts)
    refute File.exists?(Path.join(dir, "config/buenzli_ratchets.exs"))
  end

  test "write/1 refuses a rise with the options of the call, unless it is allowed",
       %{tmp_dir: dir} do
    opts = fixture!(dir)
    file = Ratchets.ratchet_file(opts)
    assert {:ok, counts} = Ratchets.write(opts)
    assert Ratchets.committed(opts) == counts

    write!(dir, "lib/shop_web/more.html.heex", "<form></form>\n")
    before = File.read!(file)

    assert Ratchets.write(opts) ==
             {:error, ["raw_form_tags config/buenzli_ratchets.exs: committed 1, now 2"]}

    assert File.read!(file) == before
    assert {:ok, %{raw_form_tags: 2}} = Ratchets.write(opts ++ [allow_rise: true])
    assert Ratchets.committed(opts).raw_form_tags == 2
  end

  test "check reports a rise, a fall and an unrecorded count", %{tmp_dir: dir} do
    opts = fixture!(dir)
    File.mkdir_p!(Path.dirname(Ratchets.ratchet_file(opts)))
    assert {:error, missing} = Ratchets.check(opts)
    assert length(missing) == 7

    File.write!(Ratchets.ratchet_file(opts), Ratchets.render(Ratchets.measure(opts)))
    assert Ratchets.check(opts) == :ok

    committed = %{Ratchets.measure(opts) | raw_form_tags: 0, for_without_key: 3}
    File.write!(Ratchets.ratchet_file(opts), Ratchets.render(committed))

    assert {:error, [for_without_key, raw_form_tags]} = Ratchets.check(opts)
    assert for_without_key =~ "3 -> 1 (run `mix buenzli.ratchets --write`)"
    assert raw_form_tags =~ "0 -> 1 (new debt"
  end

  # the measured count is 1: one committed below, equal and one above
  for {committed, message} <- [
        {0, "0 -> 1 (new debt"},
        {1, nil},
        {2, "2 -> 1 (run `mix buenzli.ratchets --write`)"}
      ] do
    test "check with a committed count of #{committed} against 1", %{tmp_dir: dir} do
      opts = fixture!(dir)
      File.mkdir_p!(Path.dirname(Ratchets.ratchet_file(opts)))
      counts = %{Ratchets.measure(opts) | raw_form_tags: unquote(committed)}
      File.write!(Ratchets.ratchet_file(opts), Ratchets.render(counts))

      case unquote(message) do
        nil ->
          assert Ratchets.check(opts) == :ok

        message ->
          assert {:error, [found]} = Ratchets.check(opts)
          assert found =~ message
      end
    end
  end

  test "the counters see the shapes they count" do
    assert for_without_key(~s(<li :for={x <- @rows}>{x}</li>)) == 1
    assert for_without_key(~s(<li :for={x <- @rows} :key={x.id}>{x}</li>)) == 0
    assert for_without_key(~s(<li :for={{id, x} <- @streams.rows} id={id}>{x}</li>)) == 0
    assert for_without_key(~s(<li :for={{dom_id, x} <- @rows} id={dom_id}>{x}</li>)) == 0
    assert for_without_key(~s(<li :for = {{dom_id, x} <- @rows} id={dom_id}>{x}</li>)) == 0

    assert for_without_key(~s(<%!-- static-for: declaration --%>\n<th :for={c <- @cols}>{c}</th>)) ==
             0

    assert for_without_key(
             ~s(<%!-- static-for: declaration --%>\n<th\n  :for={c <- @cols}\n>{c}</th>)
           ) == 0

    assert for_without_key(
             ~s(<%!-- static-for: replies of one thread --%>\n<th :for={c <- @cols}>{c}</th>)
           ) == 1

    assert for_without_key(
             ~s(<%!-- for-key-ok: replaced as a whole --%>\n<th :for={c <- @cols}>{c}</th>)
           ) == 0

    assert for_without_key(~s(<%!-- <li :for={x <- @rows}>{x}</li> --%>)) == 0
    assert for_without_key(~s(<th\n  :for={c <- @cols}\n>{c}</th>)) == 1

    assert for_without_key(~s|<li :for={x <- Enum.filter(@rows, &(&1 > 0))} class="a">{x}</li>|) ==
             1

    component = """
    defmodule C do
      attr :x, :any
      def good(assigns), do: ~H"{@x}"
      def bare(assigns), do: ~H"{@x}"
      def render(assigns), do: ~H"{@x}"
      def helper(x), do: x
    end
    """

    assert Ratchets.components_without_attrs(%{source: component}) == 1
  end

  test "a for-key marker trailing one :for line does not exempt the next line's :for" do
    source =
      "<li :for={a <- @rows}>{a}</li> <%!-- for-key-ok: replaced as a whole --%>\n<li :for={b <- @rows}>{b}</li>"

    assert for_without_key(source) == 1
  end

  test "components_without_attrs ignores an assign named only in a HEEx comment" do
    component = """
    defmodule C do
      def divider(assigns), do: ~H"<%!-- {@label} --%><hr />"
    end
    """

    # the check ("an assign named only inside a HEEx comment…") agrees: no component here
    assert Ratchets.components_without_attrs(%{source: component}) == 0
  end

  test "for_without_key leaves out lists whose entries cannot change identity (ranges, literal lists, slots, options, upload errors)" do
    assert for_without_key(~s(<label :for={v <- 1..5} class="flex-1">{v}</label>)) == 0
    assert for_without_key(~s(<span :for={v <- [:a, :b]}>{v}</span>)) == 0
    assert for_without_key(~s|<:meta :for={s <- @meta}>{render_slot(s)}</:meta>|) == 0

    assert for_without_key(~s(<option :for={name <- @categories} value={name}></option>)) ==
             0

    assert for_without_key(~s|<p :for={err <- upload_errors(@uploads.files)}>{err}</p>|) ==
             0

    assert for_without_key(~s(<li :for={row <- @batches} class="a">{row.id}</li>)) == 1
  end

  test "raw_form_tags counts HEEx only and honours raw-form-ok (a docstring, a search box)" do
    source = ~S'''
    defmodule Sample do
      @doc """
      Renders `<form phx-submit="x">` around the input.
      """
      def search(assigns) do
        ~H"""
        <%!-- raw-form-ok: a single search box, no record behind it --%>
        <form phx-change="search"><input name="q" /></form>
        """
      end

      def editor(assigns) do
        ~H"""
        <form phx-submit="save"><input name="title" /></form>
        <form phx-submit="bare">
        <form
          id="multi-line"
        >
        """
      end
    end
    '''

    assert Ratchets.raw_form_tags("lib/sample.ex", source) == 3

    assert Ratchets.raw_form_tags(
             "lib/sample.html.heex",
             "<form>\n<%!-- raw-form-ok: --%>\n<form>"
           ) == 2

    # On the page a `#` is text, so it marks nothing.
    assert Ratchets.raw_form_tags("lib/x.html.heex", "# raw-form-ok: text\n<form>") == 1

    assert Ratchets.inline_to_form("lib/x.html.heex", "# raw-form-ok: text\n<.form for={%{}}>") ==
             1

    assert for_without_key("# for-key-ok: text\n<p :for={x <- @xs}>{x}</p>") == 1
  end

  test "inline_to_form counts `<.form for={to_form(...)}>` in HEEx and honours raw-form-ok (a renamed <form>)" do
    source = ~S'''
    defmodule Sample do
      def a(assigns) do
        ~H"""
        <.form for={to_form(%{})} id="a" phx-submit="x"></.form>
        <.form for={@form} id="b"></.form>
        <.form
          for={to_form(%{"q" => ""})}
          id="c"
        >
        </.form>
        <%!-- raw-form-ok: a one-off --%>
        <.form for={to_form(%{})} id="d"></.form>
        """
      end

      def b(assigns), do: assign(assigns, form: to_form(%{}))
    end
    '''

    assert Ratchets.inline_to_form("lib/sample.ex", source) == 2
  end

  test "inline_to_form reads blanks around = after for" do
    source = ~S|<.form for = {to_form(%{})} id="a"></.form>|
    assert Ratchets.inline_to_form("lib/x.html.heex", source) == 1
  end

  test "inline_to_form counts `for={%{...}}` forms (also on a multi-line tag) and honours raw-form-ok above the tag" do
    source = ~S'''
    defmodule Sample do
      def a(assigns) do
        ~H"""
        <.inline_editor id="a" for={%{}} submit="x"></.inline_editor>
        <.form
          id="b"
          for={%{"q" => ""}}
        >
        </.form>
        <%!-- raw-form-ok: a plain POST with one hidden field --%>
        <.form
          :for={k <- @keys}
          for={%{}}
          action="/x"
        >
        </.form>
        <.form for={@form} id="d"></.form>
        """
      end
    end
    '''

    assert Ratchets.inline_to_form("lib/sample.ex", source) == 2
  end

  test "components_without_attrs follows the Credo rule (a fallback clause, static fragments)" do
    component = """
    defmodule C do
      attr :x, :any
      def card(%{x: nil} = assigns), do: ~H"<p>none</p>"
      def card(assigns), do: ~H"{@x}"

      def static_help(assigns), do: ~H"<p>plain text</p>"
      def bare(assigns), do: ~H"{@y}"
    end
    """

    assert Ratchets.components_without_attrs(%{source: component}) == 1
  end

  test "components_without_attrs counts what Buenzli.Credo.ComponentWithoutAttrs reports" do
    component = ~S'''
    defmodule C do
      attr :x, :any
      def page(assigns), do: ~H"<p>{@x}</p>{row(assigns)}"

      defp row(assigns), do: ~H"<li>{@x}</li>"

      def own(assigns) do
        assigns = assign(assigns, :id, "a")
        ~H"<p id={@id}></p>"
      end

      def mail(assigns), do: ~H"<p>a@example.org</p>"

      def bare(assigns), do: ~H"{@y}"

      defmodule Inner do
        def inner(assigns), do: ~H"{@z}"
      end
    end
    '''

    {:ok, _} = Application.ensure_all_started(:credo)
    source_file = Credo.SourceFile.parse(component, "lib/c.ex")

    assert [_, _] = issues = ComponentWithoutAttrs.run(source_file, [])
    assert Ratchets.components_without_attrs(%{source: component}) == length(issues)
  end

  test "a .ex file that is not UTF-8 counts nothing and does not crash the ratchets" do
    source = "# " <> <<0xE9, ?\n>>
    assert Ratchets.components_without_attrs(%{source: source}) == 0
    assert Ratchets.raw_form_tags("lib/x.ex", source) == 0
  end

  describe "HEEx lines" do
    test "a ~H heredoc with single quotes starts below the opener, not on it" do
      source = ~S"""
      defmodule Sample do
        def a(assigns), do: {"<form>", ~H'''
        <p>x</p>
        <form phx-submit="go"></form>
        '''}
      end
      """

      assert Ratchets.raw_form_tags("lib/sample.ex", source) == 1
    end

    test "a form inside an HTML comment is not counted" do
      source = ~S'''
      defmodule Sample do
        def a(assigns) do
          ~H"""
          <!-- <form phx-submit="go"> -->
          <form phx-submit="real"></form>
          """
        end
      end
      '''

      assert Ratchets.raw_form_tags("lib/sample.ex", source) == 1
    end
  end

  test "for_without_key reads the HEEx that renders: ~H and .heex, no comment, no docstring" do
    source = ~S'''
    defmodule Sample do
      @moduledoc """
      <li :for={x <- @rows}>{x}</li>
      """
      # <li :for={x <- @rows}>{x}</li>
      # for-key-ok: replaced as a whole
      def a(assigns), do: ~H"<li :for={x <- @rows}>{x}</li>"

      def b(assigns) do
        ~H"""
        <!-- <li :for={x <- @rows}>{x}</li> -->
        <li :for = {x <- @rows}>{x}</li>
        """
      end
    end
    '''

    assert Ratchets.for_without_key("lib/sample.ex", source) == 1
    assert for_without_key("<!-- <li :for={x <- @rows}>{x}</li> -->") == 0
    assert for_without_key(~s|<li :for={x <- @rows} :key = {x.id}>{x}</li>|) == 0
  end

  # One query per case, in a module of the lib directory.
  defp unordered(body, opts \\ []) do
    OrderBy.sites(
      "defmodule Shop.Orders do\n  def list(q) do\n#{body}\n  end\nend\n",
      Keyword.get(opts, :unique_keys, []),
      Keyword.get(opts, :pagination_calls, [:paginate])
    )
  end

  describe "order_by_without_unique_last" do
    test "counts a page or a latest row that ends in a key that is not unique" do
      for body <- [
            "from(o in Order, order_by: [desc: o.inserted_at], limit: 10)",
            "from o in Order, order_by: [desc_nulls_last: o.inserted_at], limit: ^n",
            "from(o in Order, order_by: [desc: :id, desc: :inserted_at], limit: 1)",
            "from(o in Order, order_by: [desc: o.id], order_by: o.name, limit: 1)",
            "from(o in Order, order_by: o.name, limit: 10, offset: ^skip)",
            "from(o in Order, order_by: o.name, offset: ^skip)",
            "Order |> order_by([o], asc: o.name) |> limit(10) |> offset(20) |> Repo.all()",
            "Order |> order_by(:name) |> Repo.paginate(page: 1)",
            "Order |> order_by([:id, :name]) |> Shop.paginate()",
            "limit(order_by(Order, [o], desc: o.inserted_at), 1)",
            "Order |> order_by([o], [{:desc, o.inserted_at}]) |> Ecto.Query.limit(1)",
            "Order |> order_by([o], desc: field(o, :inserted_at)) |> limit(1)",
            "Order |> order_by([order: o], desc: as(:order).inserted_at) |> limit(1)",
            "Order |> order_by([o], desc: fragment(\"lower(?)\", o.name), asc: o.name) |> limit(1)",
            "from(o in Order, order_by: [desc: o.name]) |> limit(5)",
            "from(o in Order |> order_by(desc: :name) |> limit(5), select: o.id)",
            "Order |> order_by(desc: :id) |> order_by(:name) |> limit(1)",
            "Order |> order_by(desc: :name) |> prepend_order_by(:id) |> limit(1)",
            "Order |> last(:inserted_at) |> Repo.one()",
            "Order |> first(desc: :inserted_at) |> Repo.one()",
            "Ecto.Query.last(Order, :inserted_at)",
            "from(o in Order, group_by: [o.day, o.name], order_by: [desc: o.day], limit: 5)",
            "from(o in subquery(from(i in Item, order_by: [desc: i.name], limit: 3)), order_by: o.id)",
            "from(o in Order, order_by: [asc_nulls_first: o.name], offset: 1)",
            "from(o in Order, order_by: [asc_nulls_last: o.name], offset: 1)",
            "from(o in Order, order_by: [desc_nulls_first: o.name], limit: 1)",
            "{from(o in Order, order_by: o.name, offset: 1), 1}",
            "repo_for(from(o in Order, order_by: o.name, offset: 1)).all(Order)",
            "Order |> order_by(desc: :name) |> limit(1) |> Repo.all() |> List.first(:id)"
          ] do
        assert unordered(body) == [3], body
      end
    end

    test "does not count a unique last key, a list neither paged nor latest, or an unread key" do
      for body <- [
            "from(o in Order, order_by: [desc: o.inserted_at, desc: o.id], limit: 10)",
            "Order |> order_by(desc: :inserted_at, desc: :id) |> limit(1)",
            "from(o in Order, order_by: [desc: o.name])",
            "Order |> order_by(desc: :name) |> Repo.all()",
            "from(o in Order, limit: 10, offset: 10)",
            "from(o in Order, order_by: o.expires_at, limit: ^batch)",
            "Order |> order_by(:name) |> limit(10)",
            "Order |> first(:inserted_at) |> Repo.one()",
            "Order |> order_by(^sort) |> limit(10) |> offset(10)",
            "Order |> order_by(fragment(\"random()\")) |> limit(1) |> offset(1)",
            "Order |> order_by([o], desc: count(o.id)) |> limit(1)",
            "Order |> order_by(desc: :name) |> order_by(:id) |> limit(1)",
            "Order |> prepend_order_by(:name) |> order_by(desc: :id) |> limit(1)",
            "Order |> last() |> Repo.one()",
            "List.last(list, nil)",
            "List.last(list, :none) |> limit(1)",
            "last(value, true)",
            "last(value, false)",
            "first(value, true) |> offset(1)",
            "from(o in Order, group_by: o.day, order_by: [desc: count(o.id), asc: o.day], limit: 5)",
            "from(o in Order, group_by: o.day, order_by: [desc: o.day], limit: 5)",
            "from(o in Order, group_by: fragment(\"date(?)\", o.at), order_by: [desc: o.day], limit: 5)",
            "from(o in subquery(from(i in Item, order_by: [desc: i.name])), limit: 3)",
            "order_by(q, desc: :name)\n    limit(q, 1)"
          ] do
        assert unordered(body) == [], body
      end
    end

    test "reads a from around a source query, a prepended order and a piped group" do
      for body <- [
            "from(o in order_by(Order, desc: :name), limit: 5)",
            "Order |> order_by(:name) |> prepend_order_by(desc: :day) |> limit(1)"
          ] do
        assert unordered(body) == [3], body
      end

      assert unordered("Order |> group_by([o], o.day) |> order_by(desc: :day) |> limit(5)") == []
      assert unordered("Order\n    |> prepend_order_by(desc: :name)\n    |> limit(1)") == [4]

      # the line is that of the last order applied, also with a `from` without one around it
      assert unordered("from(o in Order\n    |> order_by(desc: :name),\n    limit: 5)") == [4]

      assert unordered(
               "Order\n    |> prepend_order_by(:day)\n    |> order_by(desc: :name)\n    |> limit(1)"
             ) == [5]

      assert unordered(
               "Order\n    |> order_by(:day)\n    |> order_by(desc: :name)\n    |> limit(1)"
             ) ==
               [5]
    end

    test "a pipe into what takes no argument does not stop the count" do
      body = "flag = q |> !flag\n    Order |> order_by(desc: :name) |> limit(1)"
      assert unordered(body) == [4]
    end

    test "a unique index and a pagination call the project names" do
      body = "Order |> order_by(desc: :number) |> limit(1)"
      assert unordered(body) == [3]
      assert unordered(body, unique_keys: [:number]) == []

      body = "Order |> order_by(:name) |> Pager.page(1)"
      assert unordered(body) == []
      assert unordered(body, pagination_calls: [:page]) == [3]
    end

    test "honours order-ok on a line of the query or above it" do
      for body <- [
            "# order-ok: one row per name\n    from(o in Order, order_by: [desc: o.name], limit: 1)",
            "from(o in Order,\n      # order-ok: one row per name\n      order_by: [desc: o.name],\n      limit: 1\n    )",
            "from(o in Order, order_by: [desc: o.name], limit: 1\n      # order-ok: one row per name\n    )",
            "Order\n    |> order_by(desc: :name)\n    # order-ok: one row per name\n    |> limit(1)"
          ] do
        assert unordered(body) == [], body
      end

      assert unordered(
               "from(o in Order, order_by: [desc: o.name], limit: 1) # order-ok: names\n    from(o in Order, order_by: [desc: o.name], limit: 1)"
             ) == [4]
    end

    test "honours order-ok above the head of a pipe, whose stages say nothing yet" do
      body =
        "# order-ok: names\n    Order\n    |> where(active: true)\n    |> order_by(desc: :name)\n    |> limit(1)\n    |> Repo.one()"

      assert unordered(body) == []
    end

    test "a marker exempts its own query, not the block, case or pipe around another" do
      query = "from(o in Order, order_by: [desc: o.name], limit: 1)"
      marker = "# order-ok: names"

      for {body, lines} <- [
            # first statement of the body
            {"#{query}\n    #{marker}\n    #{query}", [3]},
            # the scrutinee of a `case` whose branch holds a marked query
            {"case Order |> order_by(desc: :name) |> limit(1) |> Repo.one() do\n      nil ->\n        #{marker}\n        #{query}\n    end",
             [3]},
            # the piped input of a `fn` that holds a marked query
            {"Repo.all(#{query})\n    |> Enum.map(fn _ ->\n      #{marker}\n      #{query}\n    end)",
             [3]}
          ] do
        assert unordered(body) == lines, body
      end
    end

    test "a file that does not parse counts nothing" do
      assert OrderBy.sites("defmodule (", [], [:paginate]) == []
      assert OrderBy.sites("# " <> <<0xE9, ?\n>>, [], [:paginate]) == []
    end
  end

  defp seconds(sources) do
    sources
    |> Enum.with_index(fn source, i -> {"lib/s#{i}.ex", source} end)
    |> Timestamps.sites()
  end

  defp schema(head, stamps \\ "timestamps()") do
    "defmodule Shop.Order do\n  #{head}\n  schema \"orders\" do\n    #{stamps}\n  end\nend\n"
  end

  @wrapper """
  defmodule Shop.Schema do
    defmacro __using__(_) do
      quote do
        use Ecto.Schema
        @timestamps_opts [type: :utc_datetime_usec]
      end
    end
  end
  """

  describe "second_precision_timestamps" do
    test "counts a schema that resolves to second precision" do
      for source <- [
            schema("use Ecto.Schema"),
            schema("use Ecto.Schema", "timestamps(type: :utc_datetime)"),
            schema("use Ecto.Schema", "timestamps type: :naive_datetime"),
            schema("use Ecto.Schema\n  @timestamps_opts [type: :utc_datetime]"),
            schema(
              "use Ecto.Schema\n  @timestamps_opts [type: :utc_datetime_usec]",
              "timestamps(type: :utc_datetime)"
            ),
            "defmodule Shop.Order do\n  use Ecto.Schema\n\n  embedded_schema do\n    timestamps()\n  end\nend\n"
          ] do
        assert [{"lib/s0.ex", _}] = seconds([source]), source
      end
    end

    test "does not count microseconds, another type or what is no schema" do
      for source <- [
            schema("use Ecto.Schema", "timestamps(type: :utc_datetime_usec)"),
            schema("use Ecto.Schema", "timestamps(type: :naive_datetime_usec)"),
            schema("use Ecto.Schema", "timestamps(type: Shop.Stamp)"),
            schema("use Ecto.Schema", "timestamps(@stamps)"),
            schema("use Ecto.Schema\n  @timestamps_opts Shop.stamps()"),
            schema("use Ecto.Schema\n  @timestamps_opts [type: :utc_datetime_usec]"),
            "defmodule Shop.Repo.Migrations.Add do\n  use Ecto.Migration\n\n  def change do\n    create table(:orders) do\n      timestamps()\n    end\n  end\nend\n"
          ] do
        assert seconds([source]) == [], source
      end
    end

    test "reads the options a project's use wrapper sets" do
      assert seconds([@wrapper, schema("use Shop.Schema")]) == []
      assert seconds([@wrapper, schema("alias Shop.Schema\n  use Schema")]) == []
      aliased = String.replace(@wrapper, "_usec", "")
      assert [_] = seconds([aliased, schema("alias Shop.Schema\n  use Schema")])

      plain = String.replace(@wrapper, "_usec", "")
      assert [{"lib/s1.ex", 4}] = seconds([plain, schema("use Shop.Schema")])

      # the module's own attribute wins over the wrapper's
      own = schema("use Shop.Schema\n  @timestamps_opts [type: :utc_datetime]")
      assert [{"lib/s1.ex", _}] = seconds([@wrapper, own])

      # a wrapper of a wrapper
      outer = """
      defmodule Shop.Record do
        defmacro __using__(_) do
          quote do
            use Shop.Schema
          end
        end
      end
      """

      assert seconds([@wrapper, outer, schema("use Shop.Record")]) == []
      assert [{"lib/s2.ex", _}] = seconds([plain, outer, schema("use Shop.Record")])
    end

    test "keeps the options through other uses, the later one winning" do
      stamps = """
      defmodule Shop.Stamps do
        defmacro __using__(opts) when is_list(opts) do
          quote do
            @timestamps_opts [type: :utc_datetime_usec]
          end
        end
      end
      """

      seconds_stamps =
        stamps |> String.replace("Stamps", "Seconds") |> String.replace("_usec", "")

      assert seconds([stamps, schema("use Shop.Stamps\n  use Ecto.Schema")]) == []
      assert seconds([stamps, schema("use Ecto.Schema\n  use Shop.Stamps")]) == []

      assert [_] =
               seconds([
                 stamps,
                 seconds_stamps,
                 schema("use Ecto.Schema\n  use Shop.Stamps\n  use Shop.Seconds")
               ])

      # a wrapper's own attribute wins over the wrapper it uses
      over = """
      defmodule Shop.Legacy do
        defmacro __using__(_) do
          quote do
            use Shop.Schema
            @timestamps_opts [type: :utc_datetime]
          end
        end
      end
      """

      assert [_] = seconds([@wrapper, over, schema("use Shop.Legacy")])
    end

    test "a write of @timestamps_opts replaces the whole attribute" do
      own = schema("use Shop.Schema\n  @timestamps_opts [updated_at: false]")
      assert [{"lib/s1.ex", _}] = seconds([@wrapper, own])

      twice =
        schema(
          "use Ecto.Schema\n  @timestamps_opts [type: :utc_datetime_usec]\n  @timestamps_opts []"
        )

      assert [_] = seconds([twice])

      known =
        schema(
          "use Ecto.Schema\n  @timestamps_opts Shop.stamps()\n  @timestamps_opts [type: :utc_datetime]"
        )

      assert [_] = seconds([known])

      # a wrapper used after the attribute replaces it
      before = schema("@timestamps_opts [type: :utc_datetime]\n  use Shop.Schema")
      assert seconds([@wrapper, before]) == []

      # a write below the call does not reach it
      late =
        schema("use Ecto.Schema", "timestamps()\n    @timestamps_opts [type: :utc_datetime_usec]")

      assert [_] = seconds([late])
    end

    test "keeps what a function quotes in a second block" do
      wrapper = """
      defmodule Shop.Base do
        defmacro __using__(_) do
          first =
            quote do
              use Ecto.Schema
            end

          second =
            quote do
              import Shop.Helpers
            end

          [first, second]
        end
      end
      """

      assert [_] = seconds([wrapper, schema("use Shop.Base")])
    end

    test "reads the first clause of a wrapper that quotes" do
      wrapper = """
      defmodule Shop.Base do
        defmacro __using__(false), do: :ok

        defmacro __using__(:second) do
          quote do
            use Ecto.Schema
            @timestamps_opts [type: :utc_datetime]
          end
        end

        defmacro __using__(_) do
          quote do
            use Ecto.Schema
            @timestamps_opts [type: :utc_datetime_usec]
          end
        end
      end
      """

      assert [_] = seconds([wrapper, schema("use Shop.Base, :second")])
    end

    test "counts a call of the module itself, not one of a function or a nested module" do
      nested =
        schema("use Ecto.Schema") <>
          "defmodule Shop.Outer do\n  use Ecto.Schema\n\n  defmodule Inner do\n    use Ecto.Schema\n\n    embedded_schema do\n      timestamps()\n    end\n  end\nend\n"

      assert [_, _] = seconds([nested])

      for other <- [
            "defp stamp, do: timestamps()",
            "def stamp, do: timestamps()",
            "@stamps quote(do: timestamps())"
          ] do
        assert seconds([schema("use Ecto.Schema\n  " <> other, "field :a, :string")]) == [], other
      end
    end

    test "a use of no module name does not stop the count" do
      assert [_] = seconds([schema("use Ecto.Schema\n  use :gen_helper")])
    end

    test "reads the `use Web, :schema` form" do
      web = """
      defmodule ShopWeb do
        def schema do
          quote do
            use Ecto.Schema
            @timestamps_opts [type: :utc_datetime_usec]
          end
        end

        defmacro __using__(which), do: apply(__MODULE__, which, [])
      end
      """

      assert seconds([web, schema("use ShopWeb, :schema")]) == []
      plain = String.replace(web, "_usec", "")
      assert [_] = seconds([plain, schema("use ShopWeb, :schema")])
    end

    test "a function of a project that is only named quote does not stop the count" do
      helper = "defmodule Shop.Sql do\n  def wrap(x) do\n    quote(x)\n  end\nend\n"
      assert [_] = seconds([helper, schema("use Ecto.Schema")])
    end

    test "a wrapper it cannot resolve is not counted, unless the schema uses Ecto itself" do
      assert seconds([schema("use Vendor.Schema")]) == []
      assert [_] = seconds([schema("use Ecto.Schema\n  use Vendor.Helpers")])

      loop =
        "defmodule Shop.Loop do\n  defmacro __using__(_) do\n    quote do\n      use Shop.Loop\n    end\n  end\nend\n"

      assert seconds([loop, schema("use Shop.Loop")]) == []
    end

    test "honours timestamps-ok above the call or the schema" do
      assert seconds([
               schema("use Ecto.Schema", "# timestamps-ok: an imported table\n    timestamps()")
             ]) ==
               []

      assert seconds([
               schema("use Ecto.Schema\n  # timestamps-ok: an imported table", "timestamps()")
             ]) == []

      embedded =
        "defmodule Shop.Order do\n  use Ecto.Schema\n\n  # timestamps-ok: imported\n  embedded_schema do\n    field :a, :string\n\n    timestamps()\n  end\nend\n"

      assert seconds([embedded]) == []

      two = "timestamps() # timestamps-ok: imported\n    timestamps()"
      assert [{_, 5}] = seconds([schema("use Ecto.Schema", two)])
    end

    test "a file that does not parse counts nothing" do
      assert seconds(["defmodule (", "# " <> <<0xE9, ?\n>>]) == []
    end
  end

  test "paginate is a pagination call by default", %{tmp_dir: dir} do
    opts = fixture!(dir)

    write!(dir, "lib/shop/orders.ex", """
    defmodule Shop.Orders do
      def page, do: Shop.Order |> order_by(:name) |> Repo.paginate()
    end
    """)

    assert Ratchets.measure(opts).order_by_without_unique_last == 1
  end

  test "measure counts both over the lib directory and a rise fails the check", %{tmp_dir: dir} do
    opts = fixture!(dir)
    File.mkdir_p!(Path.dirname(Ratchets.ratchet_file(opts)))

    # a file written before the two counts existed
    old =
      Map.drop(Ratchets.measure(opts), [
        :order_by_without_unique_last,
        :second_precision_timestamps
      ])

    File.write!(Ratchets.ratchet_file(opts), Ratchets.render(old))

    assert Ratchets.check(opts) ==
             {:error,
              [
                "order_by_without_unique_last: 0, not in the ratchet file (run `mix buenzli.ratchets --write`)",
                "second_precision_timestamps: 0, not in the ratchet file (run `mix buenzli.ratchets --write`)"
              ]}

    File.write!(Ratchets.ratchet_file(opts), Ratchets.render(Ratchets.measure(opts)))
    write!(dir, "lib/shop/order.ex", schema("use Ecto.Schema"))

    write!(dir, "lib/shop/orders.ex", """
    defmodule Shop.Orders do
      def latest, do: Shop.Order |> order_by(desc: :number) |> limit(1)
      def page(n), do: Shop.Order |> order_by(:name) |> Pager.page(n)
    end
    """)

    assert {:error, [order, stamps]} = Ratchets.check(opts)
    assert order =~ "order_by_without_unique_last: 0 -> 1 (new debt"
    assert stamps =~ "second_precision_timestamps: 0 -> 1 (new debt"

    assert Ratchets.measure(opts ++ [unique_keys: [:number]]).order_by_without_unique_last == 0

    assert Ratchets.measure(opts ++ [pagination_calls: [:page]]).order_by_without_unique_last == 2
  end
end

defmodule PhoenixGuardrails.RatchetsTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.Ratchets

  @moduletag :tmp_dir

  defp write!(root, path, content) do
    file = Path.join(root, path)
    File.mkdir_p!(Path.dirname(file))
    File.write!(file, content)
  end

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

  test "measure reads the web and lib directories of the configured project", %{tmp_dir: dir} do
    opts = fixture!(dir)

    assert Ratchets.measure(opts) == %{
             raw_form_tags: 1,
             inline_to_form: 0,
             for_without_key: 1,
             components_without_attrs: 1,
             blank_to_nil_defs: 1
           }

    assert Map.keys(Ratchets.measure(opts)) |> Enum.sort() == Ratchets.counts()
  end

  test "check reports a rise, a fall and an unrecorded count", %{tmp_dir: dir} do
    opts = fixture!(dir)
    File.mkdir_p!(Path.dirname(Ratchets.ratchet_file(opts)))
    assert {:error, missing} = Ratchets.check(opts)
    assert length(missing) == 5

    File.write!(Ratchets.ratchet_file(opts), Ratchets.render(Ratchets.measure(opts)))
    assert Ratchets.check(opts) == :ok

    committed = %{Ratchets.measure(opts) | raw_form_tags: 0, for_without_key: 3}
    File.write!(Ratchets.ratchet_file(opts), Ratchets.render(committed))

    assert {:error, [for_without_key, raw_form_tags]} = Ratchets.check(opts)
    assert for_without_key =~ "3 -> 1 (run `mix guardrails.ratchets --write`)"
    assert raw_form_tags =~ "0 -> 1 (new debt"
  end

  test "the counters see the shapes they count" do
    assert Ratchets.for_without_key(~s(<li :for={x <- @rows}>{x}</li>)) == 1
    assert Ratchets.for_without_key(~s(<li :for={x <- @rows} :key={x.id}>{x}</li>)) == 0
    assert Ratchets.for_without_key(~s(<li :for={{id, x} <- @streams.rows} id={id}>{x}</li>)) == 0
    assert Ratchets.for_without_key(~s(<li :for={{dom_id, x} <- @rows} id={dom_id}>{x}</li>)) == 0

    assert Ratchets.for_without_key(
             ~s(<%!-- static-for: declaration --%>\n<th :for={c <- @cols}>{c}</th>)
           ) == 0

    assert Ratchets.for_without_key(
             ~s(<%!-- static-for: declaration --%>\n<th\n  :for={c <- @cols}\n>{c}</th>)
           ) == 0

    assert Ratchets.for_without_key(
             ~s(<%!-- static-for: replies of one thread --%>\n<th :for={c <- @cols}>{c}</th>)
           ) == 1

    assert Ratchets.for_without_key(
             ~s(<%!-- for-key-ok: replaced as a whole --%>\n<th :for={c <- @cols}>{c}</th>)
           ) == 0

    assert Ratchets.for_without_key(~s(<%!-- <li :for={x <- @rows}>{x}</li> --%>)) == 0
    assert Ratchets.for_without_key(~s(<th\n  :for={c <- @cols}\n>{c}</th>)) == 1

    assert Ratchets.for_without_key(
             ~s|<li :for={x <- Enum.filter(@rows, &(&1 > 0))} class="a">{x}</li>|
           ) == 1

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

    assert Ratchets.for_without_key(source) == 1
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
    assert Ratchets.for_without_key(~s(<label :for={v <- 1..5} class="flex-1">{v}</label>)) == 0
    assert Ratchets.for_without_key(~s(<span :for={v <- [:a, :b]}>{v}</span>)) == 0
    assert Ratchets.for_without_key(~s|<:meta :for={s <- @meta}>{render_slot(s)}</:meta>|) == 0

    assert Ratchets.for_without_key(~s(<option :for={name <- @categories} value={name}></option>)) ==
             0

    assert Ratchets.for_without_key(~s|<p :for={err <- upload_errors(@uploads.files)}>{err}</p>|) ==
             0

    assert Ratchets.for_without_key(~s(<li :for={row <- @batches} class="a">{row.id}</li>)) == 1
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
end

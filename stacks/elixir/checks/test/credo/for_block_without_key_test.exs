defmodule Buenzli.Credo.ForBlockWithoutKeyTest do
  use Credo.Test.Case

  alias Buenzli.Credo.ForBlockWithoutKey

  defp check(code, filename \\ "sample.ex") do
    # Credo parses every file as Elixir; a .heex file is not valid Elixir, so build the
    # struct directly (status :invalid, source and lines intact).
    source_file =
      if String.ends_with?(filename, ".heex"),
        do: Credo.SourceFile.parse(code, filename),
        else: to_source_file(code, filename)

    run_check(source_file, ForBlockWithoutKey)
  end

  test "<%= for x <- @xs do %> in ~H is flagged" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component

      def list(assigns) do
        ~H"""
        <ul>
          <%= for x <- @xs do %>
            <li>{x}</li>
          <% end %>
        </ul>
        """
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "<% for ... do %> in a .heex file is flagged" do
    """
    <ul>
      <% for x <- @xs do %>
        <li>{x}</li>
      <% end %>
    </ul>
    """
    |> check("lib/my_app_web/sample.html.heex")
    |> assert_issue(fn issue -> assert issue.line_no == 2 end)
  end

  test "a block for split from its <%= across lines is flagged on the <%= line" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component

      def list(assigns) do
        ~H"""
        <ul>
          <%=
            for x <- @xs do %>
            <li>{x}</li>
          <% end %>
        </ul>
        """
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "a for in plain Elixir code and the :for attribute are not flagged" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component

      def rows(xs), do: for(x <- xs, do: x)

      def list(assigns) do
        ~H"""
        <li :for={x <- @xs} :key={x.id}>{x}</li>
        """
      end
    end
    '''
    |> check()
    |> refute_issues()
  end

  test "for-ok with a reason exempts, a bare for-ok does not" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component

      def list(assigns) do
        ~H"""
        <%!-- for-ok: fixed three-item list built at compile time --%>
        <%= for x <- @xs do %>
          {x}
        <% end %>
        <%!-- for-ok: --%>
        <%= for y <- @ys do %>
          {y}
        <% end %>
        """
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 11 end)
  end

  describe "a block for over a declared slot" do
    defp table(slot_decl, loop) do
      """
      defmodule Sample do
        use Phoenix.Component

        attr :rows, :list, default: []
        #{slot_decl}

        def grid(assigns) do
          ~H\"\"\"
          <td>
            #{loop}
              {render_slot(a, 1)}
            <% end %>
          </td>
          \"\"\"
        end
      end
      """
    end

    test "the phx.new table shape passes" do
      assert [] == check(table("slot :action", "<%= for a <- @action do %>"))
    end

    test "a slot that is not declared, or a data assign, is flagged" do
      assert [_] = check(table("slot :other", "<%= for a <- @action do %>"))
      assert [_] = check(table("slot :action", "<%= for a <- @rows do %>"))
    end

    test "a second generator over data is flagged even when the last one is a slot" do
      assert [_] = check(table("slot :action", "<%= for r <- @rows, a <- @action do %>"))
    end
  end

  test "a slot declared on another component does not exempt this block for" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component

      slot :action
      def one(assigns), do: ~H"<p>{render_slot(@action)}</p>"

      attr :action, :list
      def two(assigns) do
        ~H"""
        <%= for a <- @action do %>
          <p>{a}</p>
        <% end %>
        """
      end
    end
    '''
    |> check()
    |> assert_issue()
  end

  test "the message asks for a unique row id and converts only a one-root block" do
    """
    <ul>
      <% for x <- @xs do %>
        <li>{x}</li>
      <% end %>
    </ul>
    """
    |> check("sample.html.heex")
    |> assert_issue(fn issue ->
      assert issue.message =~ "a unique row id, never a label or content"
      assert issue.message =~ "a duplicate raises at render"
      assert issue.message =~ "only when the block renders one root element"
      assert issue.message =~ "<%!-- for-ok: <reason> --%>"
    end)
  end

  describe "a template only a controller renders is never diffed" do
    @controller """
    defmodule MyAppWeb.PageController do
      use Phoenix.Controller, formats: [:html]
      alias MyAppWeb.PageHTML

      def show(conn, _), do: conn |> put_view(PageHTML) |> render(:show)
    end
    """

    @html """
    defmodule MyAppWeb.PageHTML do
      use MyAppWeb, :html

      embed_templates "page_html/*"

      def rows(assigns) do
        ~H\"\"\"
        <%= for x <- @xs do %>
          {x}
        <% end %>
        \"\"\"
      end
    end
    """

    @template """
    <% for x <- @xs do %>
      {x}
    <% end %>
    """

    @dir "lib/my_app_web/controllers/"

    defp run_app(files) do
      files
      |> Enum.map(fn
        {name, code} ->
          if String.ends_with?(name, ".heex"),
            do: Credo.SourceFile.parse(code, @dir <> name),
            else: to_source_file(code, @dir <> name)
      end)
      |> run_check(ForBlockWithoutKey)
    end

    defp app(extra \\ []) do
      [
        {"page_controller.ex", @controller},
        {"page_html.ex", @html},
        {"page_html/show.html.heex", @template}
      ] ++ extra
    end

    test "the embedded templates and the ~H of the HTML module are accepted" do
      assert [] == run_app(app())
    end

    test "a live view or a layout that renders the module too keeps both hits" do
      for caller <- [
            ~s|defmodule MyAppWeb.PageLive do\n  def render(a), do: MyAppWeb.PageHTML.rows(a)\nend\n|,
            ~s|defmodule MyAppWeb.Layouts do\n  import MyAppWeb.PageHTML\nend\n|,
            ~s|defmodule MyAppWeb.Layouts do\n  alias MyAppWeb.{PageHTML}\nend\n|
          ] do
        assert [_, _] = run_app(app([{"caller.ex", caller}])), caller
      end
    end

    test "another controller may render it" do
      other = """
      defmodule MyAppWeb.OtherController do
        def show(conn, _), do: put_view(conn, MyAppWeb.PageHTML)
      end
      """

      assert [] == run_app(app([{"other_controller.ex", other}]))
    end

    test "without its controller in the run the module is not known to be controller-only" do
      assert [_, _] = run_app(tl(app()))
    end

    test "a module that is not *HTML, or embeds nothing, is no controller view" do
      for html <- [
            String.replace(@html, "PageHTML", "Layouts"),
            String.replace(@html, ~s|embed_templates "page_html/*"|, "")
          ] do
        files = [
          {"page_controller.ex", String.replace(@controller, "PageHTML", "Layouts")},
          {"page_html.ex", html}
        ]

        assert [_] = run_app(files), html
      end
    end

    test "a template outside the embedded pattern stays a hit" do
      assert [_] = run_app(app([{"other_html/show.html.heex", @template}]))
      assert [_] = run_app(app([{"page_html/sub/show.html.heex", @template}]))
    end

    test "root: moves the pattern, a root that is no literal exempts no template" do
      moved = String.replace(@html, ~s|"page_html/*"|, ~s|"*", root: "page_html"|)
      dynamic = String.replace(@html, ~s|"page_html/*"|, ~s|"*", root: @root|)

      files = fn html ->
        [
          {"page_controller.ex", @controller},
          {"page_html.ex", html},
          {"page_html/show.html.heex", @template}
        ]
      end

      assert [] == run_app(files.(moved))
      assert [_] = run_app(files.(dynamic))
    end

    test "a pattern that is no literal embeds nothing the check knows" do
      html = String.replace(@html, ~s|"page_html/*"|, "@pattern")

      files = [
        {"page_controller.ex", @controller},
        {"page_html.ex", html},
        {"page_html/show.html.heex", @template}
      ]

      assert [_, _] = run_app(files)
    end

    test "the pattern is the whole path" do
      nested = "vendor" <> Path.expand(@dir) <> "/page_html/show.html.heex"
      below = "page_html/old.heex/show.html.heex"

      for name <- [below, "../../../" <> nested] do
        assert [_] = run_app(app([{name, @template}])), name
      end
    end

    test "the module may name itself" do
      html = String.replace(@html, "def rows", "def other, do: MyAppWeb.PageHTML\n\n  def rows")
      assert [] == run_app([{"page_controller.ex", @controller}, {"page_html.ex", html}])
    end

    test "a name after a nested controller module counts for the module around it" do
      caller = """
      defmodule MyAppWeb.Layouts do
        defmodule DemoController do
        end

        def nav(a), do: MyAppWeb.PageHTML.rows(a)
      end
      """

      assert [_, _] = run_app(app([{"layouts.ex", caller}]))
    end

    test "a file that also holds another module keeps its ~H hits" do
      extra = @html <> "\ndefmodule MyAppWeb.Other do\nend\n"
      files = [{"page_controller.ex", @controller}, {"page_html.ex", extra}]
      assert [_] = run_app(files)
    end
  end
end

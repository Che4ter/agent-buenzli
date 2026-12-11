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
end

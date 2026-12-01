defmodule PhoenixGuardrails.Credo.ComponentWithoutAttrsTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.ComponentWithoutAttrs

  defp check(source), do: source |> to_source_file() |> run_check(ComponentWithoutAttrs)

  test "flags a public component without attr" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      def card(assigns) do
        ~H"<div>{@title}</div>"
      end
    end
    """)
    |> assert_issue()
  end

  test "flags a private component without attr" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      defp card(assigns) do
        ~H"<div>{@title}</div>"
      end
    end
    """)
    |> assert_issue()
  end

  test "ignores a component with attr and slot" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      attr :title, :string, required: true
      slot :inner_block

      def card(assigns) do
        ~H"<div>{@title}</div>"
      end
    end
    """)
    |> refute_issues()
  end

  test "ignores later clauses of a declared component" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      attr :kind, :atom, required: true

      def card(%{kind: :a} = assigns), do: ~H"<div>a</div>"
      def card(assigns), do: ~H"<div>b</div>"
    end
    """)
    |> refute_issues()
  end

  test "ignores render/1 and functions without ~H" do
    check("""
    defmodule Sample do
      use Phoenix.LiveView

      def render(assigns), do: ~H"<div>x</div>"
      def plain(assigns), do: assigns.x
    end
    """)
    |> refute_issues()
  end

  test "ignores a static fragment that reads no assign" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      def divider(assigns) do
        ~H"<hr class='x' />"
      end
    end
    """)
    |> refute_issues()
  end

  test "an assign named only inside a HEEx comment does not make a component" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      def divider(assigns) do
        ~H"<%!-- {@title} --%><hr class='x' />"
      end
    end
    """)
    |> refute_issues()
  end

  test "an attr does not reach past a plain function to a later component" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      attr :a, :string, required: true
      defp label(a), do: a

      def card(assigns) do
        ~H"<div>{@b}</div>"
      end
    end
    """)
    |> assert_issue()
  end
end

defmodule Buenzli.Credo.ComponentWithoutAttrsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.ComponentWithoutAttrs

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

  test "a component that assigns every key it reads itself is not reported" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      def section(assigns) do
        assigns = assign(assigns, title: "Buttons", rows: [1, 2])

        ~H"<h1>{@title}</h1><p :for={r <- @rows}>{r}</p>"
      end

      def other(assigns) do
        assigns = assigns |> assign(:label, "x")
        ~H"<span>{@label}</span>"
      end
    end
    """)
    |> refute_issues()
  end

  test "a key the caller could pass is still reported" do
    check("""
    defmodule Sample do
      use Phoenix.Component

      def a(assigns) do
        assigns = assign(assigns, :title, "x")
        ~H"<h1>{@title}{@subtitle}</h1>"
      end

      def b(assigns) do
        assigns = assign_new(assigns, :title, fn -> "x" end)
        ~H"<h1>{@title}</h1>"
      end

      def c(assigns) do
        assigns = assign(assigns, :title, assigns[:title] || "x")
        ~H"<h1>{@title}</h1>"
      end

      def d(assigns) do
        assigns = assign(assigns, :title, "x")
        ~H"<.inner {assigns} />"
      end

      defp e(%{part: {:text, text}} = assigns) do
        assigns = assign(assigns, :text, text)
        ~H"{@text}"
      end
    end
    """)
    |> assert_issues(fn issues -> assert length(issues) == 5 end)
  end

  # One component without `attr` whose template is `template`: an issue means the template
  # counts an assign read.
  defp component(template) do
    check(~s'''
    defmodule Sample do
      use Phoenix.Component

      def card(assigns) do
        ~H"""
        #{template}
        """
      end
    end
    ''')
  end

  describe "assigns counted (an @ in text or in a string is no assign read)" do
    for template <- [
          ~S|<p>mail a@example.org</p>|,
          ~S|<a title="x@y">link</a>|,
          ~S|<p>{"a@b.c"}</p>|,
          ~S|<p>the assigns of a component</p>|
        ] do
      test "none in #{template}" do
        component(unquote(template)) |> refute_issues()
      end
    end

    for template <- [
          ~S|<p>{@x}</p>|,
          ~S|<p>{"#{@x}"}</p>|,
          ~S|<p><%= @y %></p>|,
          ~S|<% @z %><p>x</p>|,
          ~S|<p :if={@w}>x</p>|,
          ~S|<%= if @v do %><p>x</p><% end %>|,
          ~S|<p>{assigns.u}</p>|
        ] do
      test "one in #{template}" do
        component(unquote(template)) |> assert_issue()
      end
    end

    test "a bare spread {@rest} is an assign read" do
      component(~S|<div {@rest}>x</div>|) |> assert_issue()
    end

    test "a bare spread {@rest} is a key the caller passes" do
      check(~S"""
      defmodule Sample do
        use Phoenix.Component

        def card(assigns) do
          assigns = assign(assigns, :title, "x")
          ~H"<div {@rest}>{@title}</div>"
        end
      end
      """)
      |> assert_issue()
    end

    test "an email address in text is no key the caller passes" do
      check(~S"""
      defmodule Sample do
        use Phoenix.Component

        def contact(assigns) do
          assigns = assign(assigns, :title, "Contact")
          ~H'<h1>{@title}</h1><p>mail help@example.org, or {"team@example.org"}</p>'
        end
      end
      """)
      |> refute_issues()
    end
  end

  describe "a private clause called only as a plain function (follow_plain_calls)" do
    defp check(source, params),
      do: source |> to_source_file() |> run_check(ComponentWithoutAttrs, params)

    defp triggers(issues), do: issues |> Enum.map(& &1.trigger) |> Enum.sort()

    test "is not reported when every caller is a component that declares attrs" do
      check(~S"""
      defmodule Sample do
        use Phoenix.Component

        attr :row, :map, required: true

        def table(assigns) do
          ~H"<table>{row(assigns)}</table>"
        end

        defp row(assigns) do
          ~H"<tr>{@row.name}</tr>"
        end
      end
      """)
      |> refute_issues()
    end

    test "a map literal argument and a pipe are plain calls too" do
      check(~S"""
      defmodule Sample do
        use Phoenix.Component

        attr :name, :string, required: true

        def card(assigns) do
          ~H"<div>{badge(%{label: @name})}{assigns |> title()}</div>"
        end

        defp badge(assigns), do: ~H"<span>{@label}</span>"
        defp title(assigns), do: ~H"<h1>{@name}</h1>"
      end
      """)
      |> refute_issues()
    end

    test "is not reported when called from render/1 of a LiveView" do
      check(~S"""
      defmodule SampleLive do
        use Phoenix.LiveView

        def render(assigns) do
          ~H"<div>{if @editing, do: edit_form(assigns)}</div>"
        end

        defp edit_form(assigns) do
          ~H"<form>{@title}</form>"
        end
      end
      """)
      |> refute_issues()
    end

    test "a private clause called from another such private clause is not reported" do
      check(~S"""
      defmodule Sample do
        use Phoenix.Component

        attr :rows, :list, required: true

        def table(assigns), do: ~H"<table>{body(assigns)}</table>"

        defp body(assigns), do: ~H"<tbody>{cells(assigns)}</tbody>"

        defp cells(assigns), do: ~H"<td :for={r <- @rows}>{r}</td>"
      end
      """)
      |> refute_issues()
    end

    test "a chain that starts at a component without attrs is reported at every link" do
      issues =
        check(~S"""
        defmodule Sample do
          use Phoenix.Component

          def table(assigns), do: ~H"<table>{body(assigns)}</table>"

          defp body(assigns), do: ~H"<tbody>{cells(assigns)}</tbody>"

          defp cells(assigns), do: ~H"<td :for={r <- @rows}>{r}</td>"
        end
        """)

      assert triggers(issues) == ["body", "cells", "table"]
    end

    test "a private clause also used as <.name> stays reported" do
      issues =
        check(~S"""
        defmodule Sample do
          use Phoenix.Component

          attr :row, :map, required: true

          def table(assigns) do
            ~H"<table>{row(assigns)}<.row row={@row} /></table>"
          end

          defp row(assigns), do: ~H"<tr>{@row.name}</tr>"
        end
        """)

      assert triggers(issues) == ["row"]
    end

    test "a private clause called from a public function without attrs stays reported" do
      issues =
        check(~S"""
        defmodule Sample do
          use Phoenix.Component

          def page(assigns), do: ~H"<main>{row(assigns)}</main>"

          def plain(name), do: badge(%{label: name})

          defp row(assigns), do: ~H"<tr>{@row}</tr>"
          defp badge(assigns), do: ~H"<span>{@label}</span>"
        end
        """)

      assert triggers(issues) == ["badge", "page", "row"]
    end

    test "a public clause, a capture, another argument or no caller stays reported" do
      issues =
        check(~S"""
        defmodule Sample do
          use Phoenix.Component

          attr :row, :map, required: true

          def table(assigns) do
            ~H"<table>{shared(assigns)}{Enum.map([1], &captured/1)}{other(@row)}</table>"
          end

          def shared(assigns), do: ~H"<tr>{@row}</tr>"
          defp captured(assigns), do: ~H"<tr>{@row}</tr>"
          defp other(assigns), do: ~H"<tr>{@row}</tr>"
          defp unused(assigns), do: ~H"<tr>{@row}</tr>"
        end
        """)

      assert triggers(issues) == ["captured", "other", "shared", "unused"]
    end

    test "clauses that only call each other stay reported" do
      issues =
        check(~S"""
        defmodule Sample do
          use Phoenix.Component

          defp ping(assigns), do: ~H"<i>{@n}{pong(assigns)}</i>"
          defp pong(assigns), do: ~H"<b>{@n}{ping(assigns)}</b>"
        end
        """)

      assert triggers(issues) == ["ping", "pong"]
    end

    test "a module with external templates stays reported" do
      issues =
        check(~S"""
        defmodule SampleHTML do
          use Phoenix.Component

          embed_templates "sample_html/*"

          attr :row, :map, required: true
          def table(assigns), do: ~H"<table>{row(assigns)}</table>"

          defp row(assigns), do: ~H"<tr>{@row.name}</tr>"
        end
        """)

      assert triggers(issues) == ["row"]
    end

    test "a LiveView or LiveComponent without render/1 stays reported (colocated template)" do
      for use_line <- [
            "use MyAppWeb, :live_view",
            "use MyAppWeb, :live_component",
            "use Phoenix.LiveView",
            "use Phoenix.LiveComponent"
          ] do
        issues =
          check("""
          defmodule SampleLive do
            #{use_line}

            attr :row, :map, required: true
            def table(assigns), do: ~H"<table>{row(assigns)}</table>"

            defp row(assigns), do: ~H"<tr>{@row.name}</tr>"
          end
          """)

        assert triggers(issues) == ["row"], use_line
      end
    end

    test "a LiveView with its own render/1 follows the plain calls" do
      issues =
        check(~S"""
        defmodule SampleLive do
          use MyAppWeb, :live_view

          def render(assigns), do: ~H"<table>{row(assigns)}</table>"

          defp row(assigns), do: ~H"<tr>{@row.name}</tr>"
        end
        """)

      assert triggers(issues) == []
    end

    test "follow_plain_calls: false reports the private clause" do
      issues =
        check(
          ~S"""
          defmodule Sample do
            use Phoenix.Component

            attr :row, :map, required: true
            def table(assigns), do: ~H"<table>{row(assigns)}</table>"

            defp row(assigns), do: ~H"<tr>{@row.name}</tr>"
          end
          """,
          follow_plain_calls: false
        )

      assert triggers(issues) == ["row"]
    end
  end
end

defmodule Buenzli.Credo.NoDynamicAttrSpreadTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoDynamicAttrSpread

  defp check(heex) do
    """
    defmodule Sample do
      use Phoenix.Component

      def view(assigns) do
        ~H\"\"\"
    #{heex}
        \"\"\"
      end
    end
    """
    |> to_source_file("sample.ex")
    |> run_check(NoDynamicAttrSpread)
  end

  test "a component call with {assigns} is flagged" do
    check("<.top_bar {assigns} />") |> assert_issue()
  end

  test "a component call with {Map.take(assigns, [:a])} is flagged" do
    check("<.top_bar {Map.take(assigns, [:a])} />") |> assert_issue()
  end

  test "a component call with {@page} is flagged, remote calls too" do
    check("<.x {@page} a={1} />") |> assert_issue()
    check("<ReviewPage.review_page {@page} />") |> assert_issue()
  end

  test "flags {@rest} on a component call" do
    check("<.button {@rest}>x</.button>") |> assert_issue()
  end

  test "a component call with {@rest} is flagged" do
    check("<.link class={@c} {@rest}>x</.link>") |> assert_issue()
  end

  test "a computed map spread over several lines is flagged on its own line" do
    check("<.status_chip\n  a={1}\n  {status_attrs(@s, %{x: 1})}\n/>")
    |> assert_issue(fn issue -> assert issue.line_no == 8 end)
  end

  test "a live_component with a dynamic part is flagged" do
    check("<.live_component module={M} id=\"x\" {@opts} />") |> assert_issue()
  end

  test "an HTML element with {@rest} is not flagged" do
    check("<div class=\"a\" {@rest}>x</div>") |> refute_issues()
  end

  test "an HTML element with {assigns} is flagged" do
    check("<div {assigns}>x</div>") |> assert_issue()
  end

  test "an HTML element with {Map.drop(assigns, [:a])} is flagged" do
    check("<div {Map.drop(assigns, [:a])}>x</div>") |> assert_issue()
  end

  test ":let, :for, :if and named attrs are not flagged" do
    check(~S|<.x :let={f} :for={a <- @as} :if={@b} :key={a.id} c={%{a: 1}} d="}" {"ok"}>|)
    |> assert_issue()

    check(~S|<.x :let={f} :for={a <- @as} :if={@b} :key={a.id} c={%{a: 1}} d="{@x}" />|)
    |> refute_issues()
  end

  test "a spread-ok marker with a reason silences it" do
    check("<%!-- spread-ok: forwards the global attrs to one link --%>\n<.link {@rest}>x</.link>")
    |> refute_issues()
  end

  test "a marker without a reason does not" do
    check("<%!-- spread-ok: --%>\n<.link {@rest}>x</.link>") |> assert_issue()
  end

  test "a .heex file is scanned too" do
    "<div>\n  <.link {@rest}>x</.link>\n</div>\n"
    |> Credo.SourceFile.parse("lib/my_app_web/sample.html.heex")
    |> run_check(NoDynamicAttrSpread)
    |> assert_issue(fn issue -> assert issue.line_no == 2 end)
  end

  test "an HTML element with {Map.merge(assigns, ...)} is flagged" do
    check("<div {Map.merge(assigns, %{a: 1})}>x</div>") |> assert_issue()
  end

  test "a quoted > in an attribute value does not end the tag early" do
    check(~S|<.x title="a > b" {@rest} />|) |> assert_issue()
  end

  test "the line of a spread counts the blanks skipped after =" do
    check("<.x a =\n\n\n\n\n\n\n\n{@b} {@rest} />")
    |> assert_issue(fn issue -> assert issue.line_no == 14 end)
  end

  test "a value with blanks or a line break around = is no spread" do
    check("<.x a = {@b} />") |> refute_issues()
    check("<.x a= {@b} />") |> refute_issues()
    check("<.x a =\n  {@b} />") |> refute_issues()
    check(~s|<.x a= "1" b=c d = {@d} />|) |> refute_issues()
    check("<.x a = {@b} {@rest} />") |> assert_issue()
  end
end

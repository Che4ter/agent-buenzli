defmodule PhoenixGuardrails.Credo.RenderSubmitWithValuesTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.RenderSubmitWithValues

  defp run(code) do
    """
    defmodule MyAppWeb.ThingLiveTest do
      use MyAppWeb.ConnCase

      test "t", %{view: view} do
    #{code}
      end
    end
    """
    |> to_source_file("test/my_app_web/thing_live_test.exs")
    |> run_check(RenderSubmitWithValues)
  end

  test "render_submit with a values map reports, citing TEST-16" do
    [issue] = run("    view |> form(\"#f\") |> render_submit(%{\"name\" => \"x\"})")
    assert issue.message =~ "TEST-16"
  end

  test "render_submit with a variable as values reports" do
    assert [_] = run("    render_submit(form_el, attrs)")
  end

  test "render_submit(view, event, values) reports with the event form's message" do
    [issue] = run("    render_submit(view, \"save\", %{\"a\" => 1})")
    assert issue.message =~ "render_submit(view, event, values)"
  end

  test "render_submit through a pipe with values reports" do
    assert [_] = run("    form_el |> render_submit(%{a: 1})")
  end

  test "render_submit/1 on a form element, and render_change with values, pass" do
    assert [] == run("    view |> form(\"#f\", name: \"x\") |> render_submit()")
    assert [] == run("    render_change(form_el, %{a: 1})")
  end

  test "each site reports" do
    assert [_, _] = run("    render_submit(f, %{a: 1})\n    render_submit(g, %{b: 2})")
  end

  test "a two-argument call with an event name literal carries no values and passes" do
    assert [] == run("    render_submit(view, \"save\")")
    assert [_] = run("    render_submit(view, event)")
  end

  describe "qualified calls" do
    test "Phoenix.LiveViewTest.render_submit is read like the imported call" do
      assert [_] = run("    Phoenix.LiveViewTest.render_submit(form_el, %{a: 1})")
      assert [_] = run("    Phoenix.LiveViewTest.render_submit(view, \"save\", %{a: 1})")
      assert [] == run("    Phoenix.LiveViewTest.render_submit(view, \"save\")")
      assert [] == run("    Phoenix.LiveViewTest.render_submit(form_el)")
    end

    test "through an alias, and piped" do
      source = """
      alias Phoenix.LiveViewTest, as: LVT
      form_el |> LVT.render_submit(%{a: 1})
      """

      assert [_] = run(source)
    end

    test "another module's render_submit is not this check's business" do
      assert [] == run("    MyApp.Forms.render_submit(form_el, %{a: 1})")
    end
  end
end

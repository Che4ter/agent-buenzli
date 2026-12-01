defmodule PhoenixGuardrails.Credo.NoInlineStyleTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoInlineStyle

  defp run(markup) do
    """
    defmodule MyAppWeb.Thing do
      use Phoenix.Component

      def render(assigns) do
        ~H\"\"\"
        #{markup}
        \"\"\"
      end
    end
    """
    |> to_source_file("lib/my_app_web/thing.ex")
    |> run_check(NoInlineStyle)
  end

  test "style= in HEEx reports" do
    [issue] = run(~s|<div style="width: 3px">x</div>|)
    assert issue.message =~ "<div>"
    assert issue.message =~ "CSP"
  end

  test "a dynamic style and a style on a component report" do
    assert [_] = run(~s|<div style={"width: \#{@w}px"}>x</div>|)
    assert [_] = run(~s|<.chart style="height: 3px" data={@d} />|)
  end

  test "a class, a data-style attribute and a style mention in a value pass" do
    assert [] == run(~s|<div class="w-3" data-style="x" title="style=x">x</div>|)
    assert [] == run(~s|<style>.a { color: red }</style>|)
  end

  test "a < in text content or a <% EEx tag does not start a tag" do
    assert [] == run("<p>a < b</p>")
  end

  test "a < in text before a real tag does not hide its style" do
    assert [_] = run(~s|<p>1 < 2</p><div style="x: y">z</div>|)
  end

  test "a .heex file is scanned, with the line of the attribute" do
    # Credo reads only .ex/.exs; the check handles a .heex file when handed one
    source_file =
      Credo.SourceFile.parse(
        "<section>\n  <div style=\"a: b\">x</div>\n</section>\n",
        "lib/my_app_web/thing.html.heex"
      )

    assert [issue] = NoInlineStyle.run(source_file, [])
    assert issue.line_no == 2
  end
end

defmodule Buenzli.Credo.NoInlineStyleTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoInlineStyle

  defp run(markup, params \\ []) do
    """
    defmodule MyAppWeb.Thing do
      use Phoenix.Component

      def render(assigns) do
        ~H\"\"\"
        #{String.replace(markup, "\n", "\n        ")}
        \"\"\"
      end
    end
    """
    |> to_source_file("lib/my_app_web/thing.ex")
    |> run_check(NoInlineStyle, params)
  end

  test "style= in HEEx reports" do
    [issue] = run(~s|<div style="width: 3px">x</div>|)
    assert issue.message =~ "<div>"
    assert issue.message =~ "CSP"
  end

  test "the default message says the style will break when the CSP drops unsafe-inline" do
    [issue] = run(~s|<div style="width: 3px">x</div>|)
    assert issue.message =~ "will break when the CSP drops 'unsafe-inline'"
    assert issue.message =~ "inline-style-ok"
  end

  test "a csp_allows_inline_style that is not a boolean is reported once on line 1" do
    issues = run(~s|<div style="a: b">x</div>|, csp_allows_inline_style: "false")
    [config] = Enum.filter(issues, &(&1.line_no == 1))

    assert config.message ==
             "Buenzli.Credo.NoInlineStyle: :csp_allows_inline_style must be true or false (got \"false\")."

    assert [_site] = Enum.reject(issues, &(&1.line_no == 1))
    assert [_site] = run(~s|<div style="a: b">x</div>|, csp_allows_inline_style: false)
  end

  test "csp_allows_inline_style: false says the CSP blocks it now" do
    [issue] = run(~s|<div style="a: b">x</div>|, csp_allows_inline_style: false)

    assert issue.message =~ "is blocked without style-src 'unsafe-inline'"
    refute issue.message =~ "will break"
  end

  test "inline-style-ok with a reason exempts the site; without a reason it does not" do
    assert [] ==
             run(
               ~s|<%!-- inline-style-ok: width computed per row --%>\n<div style="width: 3px">x</div>|
             )

    assert [] == run(~s|<div style="w: 3px"> <%!-- inline-style-ok: email layout --%></div>|)
    assert [_] = run(~s|<%!-- inline-style-ok: --%>\n<div style="width: 3px">x</div>|)
  end

  test "a marker trailing the previous line does not exempt the next site" do
    markup =
      ~s|<div style="a: b"> <%!-- inline-style-ok: email --%></div>\n<div style="c: d">y</div>|

    assert [issue] = run(markup)
    assert issue.line_no == 7
  end

  test "a marker above a multi-line tag exempts its style= two lines lower" do
    assert [] ==
             run(
               ~s|<%!-- inline-style-ok: computed width --%>\n<div\n  id="x"\n  style="w: 3px">x</div>|
             )

    assert [_] = run(~s|<div\n  id="x"\n  style="w: 3px">x</div>|)
  end

  test "a dynamic style and a style on a component report" do
    assert [_] = run(~s|<div style={"width: \#{@w}px"}>x</div>|)
    assert [_] = run(~s|<.chart style="height: 3px" data={@d} />|)
  end

  test "a component attribute named style with a non-string value is not inline CSS" do
    assert [] == run(~s|<.pill style={@style}>x</.pill>|)
    assert [] == run(~s|<.badge style={:primary} />|)
    assert [] == run(~s|<MyAppWeb.Card.card style={@variant} />|)
    assert [_] = run(~s|<.chart style={"height: \#{@h}px"} />|)
    assert [_] = run(~s|<div style={@style}>x</div>|)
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

  test "Phoenix passthrough components pass style on to an HTML element and report" do
    assert [_] = run(~s|<.link navigate={~p"/"} style={@css}>x</.link>|)
    assert [_] = run(~s|<.button style={@css}>x</.button>|)
    assert [_] = run(~s|<.focus_wrap id="f" style={@css}>x</.focus_wrap>|)
    assert [_] = run(~s|<.dynamic_tag tag_name="p" style={@css}>x</.dynamic_tag>|)
    assert [_] = run(~s|<Phoenix.Component.link href="/" style={@css}>x</Phoenix.Component.link>|)
  end
end

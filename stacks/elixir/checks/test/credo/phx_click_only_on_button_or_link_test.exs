defmodule PhoenixGuardrails.Credo.PhxClickOnlyOnButtonOrLinkTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.PhxClickOnlyOnButtonOrLink

  defp run(tag, params \\ []) do
    """
    defmodule MyAppWeb.Thing do
      use Phoenix.Component

      def render(assigns) do
        ~H\"\"\"
        #{tag}
        \"\"\"
      end
    end
    """
    |> to_source_file("lib/my_app_web/thing.ex")
    |> run_check(PhxClickOnlyOnButtonOrLink, params)
  end

  test "phx-click on a div reports, citing A11Y-03" do
    [issue] = run(~s|<div phx-click="go">x</div>|)
    assert issue.message =~ "A11Y-03"
    assert issue.message =~ "<div>"
  end

  test "phx-click on a span and a tr reports, also with a JS command" do
    assert [_] = run(~s|<span phx-click="go">x</span>|)
    assert [_] = run(~s|<tr phx-click={JS.push("go")}><td>x</td></tr>|)
  end

  test "phx-click on a native control passes" do
    for tag <- ~w(button a input select textarea summary) do
      assert [] == run(~s|<#{tag} phx-click="go">x</#{tag}>|), tag
    end
  end

  test "allowed_tags is a param" do
    assert [] == run(~s|<li phx-click="go">x</li>|, allowed_tags: ["li"])
    assert [_] = run(~s|<button phx-click="go">x</button>|, allowed_tags: ["li"])
  end

  test "a component call, phx-click-away and a quoted or braced mention pass" do
    assert [] == run(~s|<.link phx-click="go">x</.link>|)
    assert [] == run(~s|<div phx-click-away="close">x</div>|)
    assert [] == run(~s|<div title="phx-click=go" class={"phx-click=x"}>x</div>|)
  end

  test "a `>` inside an attribute expression does not cut the tag off" do
    assert [_] = run(~s|<div class={if a > b, do: "x"} phx-click="go">x</div>|)
  end

  test "a .heex file is scanned, with the line of the attribute" do
    # Credo reads only .ex/.exs; the check handles a .heex file when handed one
    source_file =
      Credo.SourceFile.parse(
        "<section>\n  <div phx-click=\"go\">x</div>\n</section>\n",
        "lib/my_app_web/thing.html.heex"
      )

    assert [issue] = PhxClickOnlyOnButtonOrLink.run(source_file, [])
    assert issue.line_no == 2
  end

  describe "operable without a native control (role, key binding, focus)" do
    test "role=button, tabindex and phx-keydown or phx-keyup pass" do
      assert [] ==
               run(~s|<div role="button" tabindex="0" phx-keydown="go" phx-click="go">x</div>|)

      assert [] == run(~s|<div phx-click="go" phx-keyup="go" tabindex={0} role='button'>x</div>|)
      assert [] == run(~s|<div role="button" tabindex="2" phx-keyup="go" phx-click="go">x</div>|)
    end

    test "role={\"button\"} as a literal expression is read like the string form" do
      assert [] ==
               run(~s|<div role={"button"} tabindex="0" phx-keydown="go" phx-click="go">x</div>|)
    end

    test "a window binding makes tabindex unnecessary" do
      assert [] == run(~s|<div role="button" phx-window-keydown="go" phx-click="go">x</div>|)
      assert [] == run(~s|<div role="button" phx-window-keyup="go" phx-click="go">x</div>|)
    end

    test "phx-key alone is only a filter and does not count" do
      assert [_] = run(~s|<div role="button" tabindex="0" phx-key="Enter" phx-click="go">x</div>|)
      assert [_] = run(~s|<div phx-click="go" phx-key="Enter">x</div>|)
    end

    test "a key binding without a tabindex reports" do
      assert [_] = run(~s|<div role="button" phx-keydown="go" phx-click="go">x</div>|)
    end

    test "tabindex=-1 or a tabindex the check cannot read reports" do
      assert [_] =
               run(~s|<div role="button" tabindex="-1" phx-keydown="go" phx-click="go">x</div>|)

      assert [_] =
               run(~s|<div role="button" tabindex={@t} phx-keydown="go" phx-click="go">x</div>|)
    end

    test "role=button plus tabindex without any key binding reports" do
      assert [_] = run(~s|<div role="button" tabindex="0" phx-click="go">x</div>|)
    end

    test "a key binding and tabindex without role=button, or another role, reports" do
      assert [_] = run(~s|<div tabindex="0" phx-keydown="go" phx-click="go">x</div>|)
      assert [_] = run(~s|<div role="link" tabindex="0" phx-keydown="go" phx-click="go">x</div>|)
    end

    test "a key binding on another tag does not cover the clickable one" do
      assert [_] =
               run(
                 ~s|<div role="button" phx-window-keydown="go"><div phx-click="go">x</div></div>|
               )
    end

    test "a role mentioned only inside another value does not count" do
      assert [_] =
               run(
                 ~s|<div title="role='button'" tabindex="0" phx-keydown="go" phx-click="go">x</div>|
               )
    end
  end

  describe "HEEx comments" do
    test "markup inside <%!-- --%> is not scanned, the markup after it is" do
      source = """
      <%!-- <div phx-click="old">gone</div> --%>
      <div phx-click="go">x</div>
      """

      assert [issue] = run(source)
      assert issue.line_no == 7
    end

    test "a multi-line comment keeps the line numbers" do
      source = """
      <%!--
        <span phx-click="a">x</span>
      --%>
      <span phx-click="b">y</span>
      """

      assert [issue] = run(source)
      assert issue.line_no == 9
    end
  end
end

defmodule Buenzli.Credo.PhxClickOnlyOnButtonOrLinkTest do
  use Credo.Test.Case

  alias Buenzli.Credo.PhxClickOnlyOnButtonOrLink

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

  describe "a wrapper of a native control the keyboard reaches" do
    test "a label around its radio or checkbox passes" do
      for type <- ~w(radio checkbox) do
        assert [] ==
                 run(~s|<label phx-click="go"><input type="#{type}" class="sr-only" />x</label>|),
               type
      end
    end

    test "a label around a text input, no input, or a control the keyboard skips reports" do
      for inner <- [
            ~s|<input type="text" />|,
            ~s|<input />|,
            ~s|<input type={@type} />|,
            ~s|x|,
            ~s|<input type="radio" class="peer hidden" />|,
            ~s|<input type="radio" hidden />|,
            ~s|<input type="radio" disabled />|,
            ~s|<input type="radio" tabindex="-1" />|,
            ~s|<input type="radio" tabindex={-1} />|,
            ~s|<input type="radio" :if={@x} />|,
            ~s|<input type="radio" :for={x <- @xs} />|,
            ~s|<input type="radio" phx-click="other" />|
          ] do
        assert [_] = run(~s|<label phx-click="go">#{inner}</label>|), inner
      end
    end

    test "a radio passes under a label only" do
      assert [_] = run(~s|<div phx-click="go"><input type="radio" /></div>|)
    end

    test "an element around a button without its own phx-click passes" do
      assert [] == run(~s|<span phx-click="go"><button><.icon name="x" /></button></span>|)
      assert [] == run(~s|<div phx-click="go"><div><div /><button>x</button></div></div>|)
    end

    test "a button with its own action, or none the wrapper gets, reports" do
      for inner <- [
            ~s|<button phx-click="delete">x</button>|,
            ~s|<button type="submit">x</button>|,
            ~s|<button type="reset">x</button>|,
            ~s|<button :if={@x}>x</button>|,
            ~s|<div phx-click="other"><button>x</button></div>|,
            ~s|<.button>x</.button>|
          ] do
        assert Enum.any?(
                 run(~s|<span phx-click="go">#{inner}</span>|),
                 &(&1.message =~ "<span>")
               ),
               inner
      end
    end

    test "the body ends at the wrapper's own closing tag" do
      assert [] == run(~s|<div phx-click="go"><div>x</div><button>y</button></div>|)
      assert [] == run(~s|<s phx-click="go"><span>x</span><button>y</button></s>|)
      assert [_] = run(~s|<div><div phx-click="go" /><button>y</button></div>|)
      assert [_] = run(~s|<div phx-click="go"><button-group>y</button-group></div>|)
    end

    test "a button after the closing tag is not wrapped" do
      assert [_] = run(~s|<div phx-click="go"><div>x</div></div><button>y</button>|)
      assert [_] = run(~s|<div phx-click="go" /><button>y</button>|)
    end
  end

  describe "what lies between the wrapper and its control" do
    test "an element that hides or drops the control reports" do
      for {open, close} <- [
            {~s|<div class="hidden">|, "</div>"},
            {~s|<div class="p-1 hidden">|, "</div>"},
            {~s|<div hidden>|, "</div>"},
            {~s|<div :if={@x}>|, "</div>"},
            {~s|<div :for={x <- @xs}>|, "</div>"},
            {~s|<fieldset disabled>|, "</fieldset>"},
            {~s|<template>|, "</template>"},
            {~s|<%= if @x do %>|, "<% end %>"},
            {~s|<%= unless @x do %>|, "<% end %>"},
            {~s|<%= for x <- @xs do %>|, "<% end %>"},
            {~s|<%= case @x do %><% _ -> %>|, "<% end %>"},
            {~s|<%= cond do %><% true -> %>|, "<% end %>"},
            {~s|<%= with {:ok, x} <- @x do %>|, "<% end %>"},
            {~s|<%= if @x do %>a<% else %>|, "<% end %>"},
            {~s|<%= if @x do %><%= f(fn -> %>a<% end) %>|, "<% end %>"},
            {~s|<%= if @x do %><%= f do %>a<% end %>|, "<% end %>"}
          ] do
        assert [_] = run(~s|<div phx-click="go">#{open}<button>x</button>#{close}</div>|), open
      end

      assert [_] =
               run(
                 ~s|<label phx-click="go"><span class="hidden"><input type="radio" /></span></label>|
               )
    end

    test "a control beside or after such an element or block passes" do
      for before <- [
            ~s|<div class="overflow-hidden">|,
            ~s|<div hidden-label="x" data-hidden aria-hidden="false">|,
            ~s|<div tabindex="-1">|
          ] do
        assert [] == run(~s|<div phx-click="go">#{before}<button>x</button></div></div>|), before
      end

      for before <- [
            ~s|<div :if={@x}>a</div>|,
            ~s|<%= if @x do %>a<% end %>|,
            ~s|<%= form_for @f, "#", fn f -> %><% end %>|,
            ~s|<% end %>|
          ] do
        assert [] == run(~s|<div phx-click="go">#{before}<button>x</button></div>|), before
      end

      assert [] == run(~s|<div phx-click="go">a<button>x</button><% end %></div>|)

      assert [] ==
               run(
                 ~s|<div phx-click="go"><%= form_for @f, "#", fn f -> %><button>x</button><% end %></div>|
               )
    end

    test "a button with a class or attribute that only contains hidden or disabled passes" do
      for attr <- [
            ~s|class="overflow-hidden"|,
            ~s|aria-hidden="false"|,
            "aria-disabled",
            ~s|hidden-label="x"|
          ] do
        assert [] == run(~s|<div phx-click="go"><button #{attr}>x</button></div>|), attr
      end
    end

    test "an unclosed wrapper is no wrapper" do
      assert [_] = run(~s|<div phx-click="go"><button>x</button>|)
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

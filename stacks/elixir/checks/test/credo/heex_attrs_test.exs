defmodule Buenzli.Credo.HeexAttrsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common.Heex

  test "blanks quoted and braced values up to the closing >, keeping offsets and newlines" do
    text = ~s|<div class="a b" title={"x" <> y}\n style="z">rest|
    from = String.length("<div")
    masked = Heex.heex_masked_attrs(text, from)

    assert masked =~ ~s|class="   "|
    assert masked =~ "\n"
    refute masked =~ ~s|title={"x"|
    assert masked =~ ~s|style=" "|
    refute masked =~ "rest"
    assert byte_size(masked) == String.length(~s| class="a b" title={"x" <> y}\n style="z"|)
  end

  test "a > inside a value does not end the tag" do
    masked = Heex.heex_masked_attrs(~s|<a title="x > y" phx-click="go">t|, 2)
    assert masked =~ "phx-click"
  end

  test "a brace in a string of an expression does not end the expression" do
    masked = Heex.heex_masked_attrs(~s|<a title={"}"} phx-click="go">t|, 2)
    assert masked =~ "phx-click"
    refute masked =~ "t|"
  end

  test "a backslash at the end of a quoted value is text" do
    text = ~S|<a title="C:\" phx-click="go">t|
    assert Heex.heex_masked_attrs(text, 2) =~ "phx-click"
    assert Heex.tag_end(text, 0) == byte_size(text) - 2
  end

  test "tag_end/2 gives the closing `>`, or the end of an unclosed tag" do
    assert Heex.tag_end(~s|x<a b="1>2" c={3 > 4}>|, 1) == 21
    assert Heex.tag_end(~s|<a b="1>2" /> y|, 0) == 12
    assert Heex.tag_end("<a b", 0) == 4
  end
end

defmodule PhoenixGuardrails.Credo.HeexAttrsTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.Credo.Common.Heex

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
end

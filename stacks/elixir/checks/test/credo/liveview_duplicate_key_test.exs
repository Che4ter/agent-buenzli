defmodule Buenzli.Credo.LiveviewDuplicateKeyTest do
  # Pins the fact behind LV-18 and the ForWithoutKey / ForBlockWithoutKey messages: a
  # duplicate `:key` in a comprehension raises at render (phoenix_live_view >= 1.1.0), so a
  # key must be a unique row id, never a label or content. If this test fails after a
  # phoenix_live_view upgrade, reword LV-18 and both messages to match the new behaviour.
  use ExUnit.Case, async: true

  import Phoenix.LiveViewTest, only: [render_component: 2]

  defmodule Items do
    use Phoenix.Component

    attr(:items, :list, required: true)

    def keyed(assigns) do
      ~H"""
      <ul><li :for={x <- @items} :key={x}>{x}</li></ul>
      """
    end

    attr(:items, :list, required: true)

    def unkeyed(assigns) do
      ~H"""
      <ul><li :for={x <- @items}>{x}</li></ul>
      """
    end
  end

  test "a duplicate :key raises at render" do
    assert_raise RuntimeError, ~r/duplicate key/, fn ->
      render_component(&Items.keyed/1, items: ["a", "a"])
    end
  end

  test "the same list without :key renders both items" do
    html = render_component(&Items.unkeyed/1, items: ["a", "a"])

    assert length(Regex.scan(~r/<li[^>]*>\s*a\s*<\/li>/, html)) == 2
  end
end

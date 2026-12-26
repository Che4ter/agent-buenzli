defmodule Buenzli.Credo.AsyncResultWithoutFailedTest do
  use Credo.Test.Case

  alias Buenzli.Credo.AsyncResultWithoutFailed

  defp lines(heex) do
    heex
    |> Credo.SourceFile.parse("lib/my_app_web/item_live.html.heex")
    |> run_check(AsyncResultWithoutFailed)
    |> Enum.map(& &1.line_no)
  end

  test "no :failed slot reports, citing LV-04" do
    [issue] =
      """
      <.async_result :let={items} assign={@items}>
        <:loading>…</:loading>
        {items}
      </.async_result>
      """
      |> Credo.SourceFile.parse("lib/my_app_web/item_live.html.heex")
      |> run_check(AsyncResultWithoutFailed)

    assert issue.line_no == 1
    assert issue.message =~ "LV-04"
    assert issue.message =~ "<:failed"
  end

  test "a :failed slot in any form is enough" do
    for slot <- [
          "<:failed :let={_reason}>x</:failed>",
          "<:failed>x</:failed>",
          "<:failed\n:let={r}>{r}</:failed>",
          "<:failed />"
        ] do
      assert lines("<.async_result assign={@a}>\n#{slot}\n</.async_result>") == [], slot
    end
  end

  test "the slot of a nested one, a comment or a longer name does not count" do
    assert lines("""
           <.async_result assign={@a}>
             <.async_result assign={@b}>
               <:failed>x</:failed>
             </.async_result>
           </.async_result>
           """) == [1]

    assert lines("""
           <.async_result assign={@a}>
             <:failed>x</:failed>
             <.async_result assign={@b}>
               y
             </.async_result>
           </.async_result>
           """) == [3]

    assert lines("<.async_result assign={@a}><%!-- <:failed> --%></.async_result>") == [1]
    assert lines("<.async_result assign={@a}><:failed_row>x</:failed_row></.async_result>") == [1]
  end

  test "a tag without a body, and the slot of another component inside, report" do
    assert lines("<p>\n<.async_result assign={@a} />\n</p>") == [2]
    assert lines("<.async_result assign={@a}/>") == [1]

    for name <- ["Foo.bar", ".bar"] do
      nested = "<#{name}><:failed>x</:failed></#{name}>"
      assert lines("<.async_result assign={@a}>#{nested}</.async_result>") == [1], name
      both = "<#{name}>y</#{name}><:failed>x</:failed>"
      assert lines("<.async_result assign={@a}>#{both}</.async_result>") == [], name
    end
  end

  test "both spellings, in a ~H too, and no other component" do
    assert lines("<Phoenix.Component.async_result assign={@a}>x</Phoenix.Component.async_result>") ==
             [1]

    assert lines("<.async_results assign={@a}>x</.async_results>") == []
    assert lines("<My.async_result assign={@a}>x</My.async_result>") == []

    source = """
    defmodule MyAppWeb.ItemLive do
      def render(assigns) do
        ~H\"\"\"
        <.async_result assign={@a}>x</.async_result>
        \"\"\"
      end
    end
    """

    assert [%{line_no: 4}] = source |> to_source_file() |> run_check(AsyncResultWithoutFailed)
  end

  test "the marker" do
    marker = "<%!-- async-failed-ok: the reason stands in the flash --%>"
    assert lines("#{marker}\n<.async_result assign={@a}>x</.async_result>") == []

    assert lines("<%!-- async-failed-ok: --%>\n<.async_result assign={@a}>x</.async_result>") ==
             [2]
  end
end

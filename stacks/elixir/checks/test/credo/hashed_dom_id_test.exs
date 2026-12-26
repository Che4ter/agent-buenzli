defmodule Buenzli.Credo.HashedDomIdTest do
  use Credo.Test.Case

  alias Buenzli.Credo.HashedDomId

  defp lines(heex) do
    """
    defmodule MyAppWeb.RowLive do
      def render(assigns) do
        ~H\"\"\"
    #{heex}
        \"\"\"
      end
    end
    """
    |> to_source_file()
    |> run_check(HashedDomId)
    |> Enum.map(& &1.line_no)
  end

  test "an id built from a hash reports, citing LV-40" do
    [issue] =
      ~S'''
      defmodule MyAppWeb.RowLive do
        def render(assigns), do: ~H"<li id={\"row-#{:erlang.phash2(@row)}\"}></li>"
      end
      '''
      |> to_source_file()
      |> run_check(HashedDomId)

    assert issue.line_no == 2
    assert issue.message =~ "LV-40"
    assert issue.message =~ "entry.id"
  end

  test "every hash, on tags and components" do
    for value <- [
          ":erlang.phash2(@row)",
          ~S|"row-#{:erlang.phash2(@row, 100)}"|,
          "Base.encode16(:crypto.hash(:sha256, @row.text))",
          "@row.text |> :erlang.md5() |> Base.encode16()"
        ],
        tag <- ["<li id={#{value}}></li>", "<.row id = {#{value}} />", "<A.row id={#{value}} />"] do
      assert lines(tag) == [4], tag
    end
  end

  test "other ids and other attributes do not report" do
    for heex <- [
          ~S|<li id={"row-#{@row.id}"}></li>|,
          ~S|<li id="phash2"></li>|,
          "<li id={dom_id(@row)}></li>",
          "<li data-id={:erlang.phash2(@row)}></li>",
          "<li phx-value-id={:erlang.phash2(@row)}></li>",
          "<li class={:erlang.phash2(@row)}></li>",
          "<%!-- <li id={:erlang.phash2(@row)}></li> --%>",
          "<li>id={:erlang.phash2(@row)}</li>",
          "<li id={x(</li>"
        ] do
      assert lines(heex) == [], heex
    end
  end

  test "the marker, above the tag when the attribute has its own line" do
    marker = "<%!-- dom-id-ok: the hash of a unique path --%>"
    assert lines("#{marker}\n<li id={:erlang.phash2(@row)}></li>") == []
    assert lines("#{marker}\n<li\n  class=\"a\"\n  id={:erlang.phash2(@row)}\n></li>") == []
    assert lines("<%!-- dom-id-ok: --%>\n<li id={:erlang.phash2(@row)}></li>") == [5]
  end

  test "a .heex file" do
    assert [%{line_no: 2}] =
             "<p></p>\n<li id={:erlang.phash2(@row)}></li>\n"
             |> Credo.SourceFile.parse("lib/my_app_web/row_live.html.heex")
             |> run_check(HashedDomId)
  end
end

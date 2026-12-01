defmodule PhoenixGuardrails.Credo.CommonMarkerTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.Credo.Common

  defp lines(text),
    do: text |> String.split("\n") |> Enum.with_index(1) |> Enum.map(fn {t, n} -> {n, t} end)

  describe "one-slot markers" do
    test "a reason is required" do
      assert Common.marked?(lines("# demo-ok: because\ncall()"), 2, ["demo"])
      refute Common.marked?(lines("# demo-ok:\ncall()"), 2, ["demo"])
    end
  end

  describe "two-slot markers (kind:category)" do
    @text "# unsafe-ok: sql: raw statement, no query API\ncall()"

    test "the category must match" do
      assert Common.marked?(lines(@text), 2, ["unsafe:sql"])
      refute Common.marked?(lines(@text), 2, ["unsafe:atom"])
    end

    test "kind:* accepts any category but still needs the reason" do
      assert Common.marked?(lines(@text), 2, ["unsafe:*"])

      assert Common.marked?(lines("# unsafe-ok: weak-hash: legacy digest\ncall()"), 2, [
               "unsafe:*"
             ])

      refute Common.marked?(lines("# unsafe-ok: sql:\ncall()"), 2, ["unsafe:*"])
    end

    test "the plain kind unsafe requires the category slot too" do
      assert Common.marked?(lines(@text), 2, ["unsafe"])
      refute Common.marked?(lines("# unsafe-ok: sql:\ncall()"), 2, ["unsafe"])
      refute Common.marked?(lines("# unsafe-ok: sql\ncall()"), 2, ["unsafe"])
    end

    test "a one-slot kind is unaffected" do
      assert Common.marked?(lines("# other-ok: sql\ncall()"), 2, ["other"])
    end
  end

  describe "a marker counts only in a real comment" do
    test "text inside a string on the flagged line does not exempt" do
      refute Common.marked?(lines(~S|x = "# demo-ok: because"|), 1, ["demo"])
      refute Common.marked?(lines(~S|call("# unsafe-ok: sql: because")|), 1, ["unsafe:sql"])
      assert Common.marked?(lines(~S|call("a") # demo-ok: because|), 1, ["demo"])
    end

    test "a heredoc line that starts with # is not a comment" do
      text = ~S'''
      x = """
      # demo-ok: because
      flagged
      """
      '''

      refute Common.marked?(lines(text), 3, ["demo"])
      refute Common.marked?(lines(text), 3, ["demo"], previous_line: false)
    end

    test "a real comment block above still exempts, and HEEx markers inside ~H do too" do
      assert Common.marked?(lines("# demo-ok: because\n# more\ncall()"), 3, ["demo"])

      heex = ~S'''
      ~H"""
      <%!-- demo-ok: because --%>
      <div phx-click="x"></div>
      """
      '''

      assert Common.marked?(lines(heex), 3, ["demo"])
    end

    test "marked_between? ignores a marker in a string too" do
      refute Common.marked_between?(lines(~S|x = "# demo-ok: because"\ncall()|), 1, 2, ["demo"])
      assert Common.marked_between?(lines("call() # demo-ok: because\nmore()"), 1, 2, ["demo"])
    end
  end

  describe "text that only looks like a marker" do
    test "a charlist holding the marker does not exempt" do
      refute Common.marked?(lines(~S|x = '# clock-ok: why'; DateTime.utc_now()|), 1, ["clock"])
    end

    test "a real comment after a charlist still exempts" do
      assert Common.marked?(lines(~S|x = 'a'; DateTime.utc_now() # clock-ok: why|), 1, ["clock"])
    end

    test "a HEEx marker inside an Elixir string does not exempt" do
      refute Common.marked?(
               lines(~S|x = "<%!-- clock-ok: why --%>"; DateTime.utc_now()|),
               1,
               ["clock"]
             )
    end

    test "a HEEx marker in a .heex text with an apostrophe above still exempts" do
      src = "<p>don't</p>\n<%!-- demo-ok: why --%>\n<p>x</p>\n<p>it's</p>"
      assert Common.marked?(lines(src), 3, ["demo"])
    end

    test "a HEEx marker in a ~H sigil above exempts" do
      src = ~S'''
      def r(assigns) do
        ~H"""
        <%!-- clock-ok: why --%>
        <p>{DateTime.utc_now()}</p>
        """
      end
      '''

      assert Common.marked?(lines(src), 4, ["clock"])
    end
  end
end

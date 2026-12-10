defmodule Buenzli.Credo.CommonMarkerTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common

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

  # `mix format` moves a comment inside a multi-line element (a keyword value, a binary
  # operator chain, the right side of `=`) above that element, so the marker of a hit
  # inside it can only sit there.
  describe "markers the formatter moved above the enclosing element" do
    @query """
    def q(id) do
      from(e in E,
        # demo-ok: constant fragment, bound values
        where:
          e.id == ^id and
            fragment("?->>'mode'", e.payload) == "off",
        order_by: e.id
      )
    end
    """

    test "a hit inside a multi-line keyword value takes the marker above its key" do
      assert Common.marked?(lines(@query), 6, ["demo"])
    end

    test "the marker above one keyword pair does not cover the next pair" do
      refute Common.marked?(lines(@query), 7, ["demo"])
    end

    test "a hit inside a binary operator chain takes the marker above the chain" do
      src = """
      def f(a) do
        # demo-ok: why
        a.x == 1 and
          call(a) == 2
      end
      """

      assert Common.marked?(lines(src), 4, ["demo"])
    end

    test "a call argument keeps its own comment: a marker above the call does not cover it" do
      src = """
      def f(a) do
        # demo-ok: why
        g(
          a,
          call(a)
        )
      end
      """

      refute Common.marked?(lines(src), 5, ["demo"])
    end

    test "a marker above a function does not reach into its body or its template" do
      src = """
      # demo-ok: why
      def f(assigns) do
        x = call()
        ~H\"\"\"
        <p>{call()}</p>
        \"\"\"
      end
      """

      refute Common.marked?(lines(src), 3, ["demo"])
      refute Common.marked?(lines(src), 5, ["demo"])
    end

    test "a keyword value that opens with a bracket on the next line takes the marker above its key" do
      src = """
      def q(ids) do
        from(s in S,
          where: s.id in ^ids,
          # demo-ok: constant fragment, bound values
          select:
            {s.id, fragment("?->>'name'", s.data)}
        )
      end
      """

      assert Common.marked?(lines(src), 6, ["demo"])
    end

    test "a keyword-form else: whose value starts on the next line takes the marker above the key" do
      src = """
      def f(c, a) do
        rows =
          if c,
            do: [],
            # demo-ok: why
            else:
              call(
                a
              )

        rows
      end
      """

      assert Common.marked?(lines(src), 7, ["demo"])
      refute Common.marked?(lines(src), 4, ["demo"])
    end

    test "a trailing marker on the line before an anchor does not cover the anchored hit" do
      src = """
      def q(id) do
        from(e in E,
          where: e.a == 1, # demo-ok: why
          order_by:
            fragment("?->>'mode'", e.payload)
        )
      end
      """

      refute Common.marked?(lines(src), 5, ["demo"])
      assert Common.marked?(lines(src), 3, ["demo"])
    end

    test "a do-block else keeps its own comments: a marker above `else` does not cover its body" do
      src = """
      def f(c, a) do
        if c do
          []
        # demo-ok: why
        else
          call(a)
        end
      end
      """

      refute Common.marked?(lines(src), 6, ["demo"])
    end

    test "a marker above one clause, stage or item covers no other one" do
      for {src, line} <- [
            {"def f(k) do\n  case k do\n    # demo-ok: why\n    :a -> call()\n    :b -> call()\n  end\nend",
             5},
            {"def f(k) do\n  case k do\n    # demo-ok: why\n    \"a\" -> call()\n    \"b\" -> call()\n  end\nend",
             5},
            {"def f(x) do\n  # demo-ok: why\n  x\n  |> g(call())\n  |> h(call())\nend", 5},
            {"def f(x) do\n  # demo-ok: why\n  with {:ok, a} <- call(x),\n       {:ok, b} <- call(a) do\n    b\n  end\nend",
             4},
            {"def f(x) do\n  # demo-ok: why\n  [\n    {:a, call(x)},\n    {:b, call(x)}\n  ]\nend",
             5},
            {"def f(x) do\n  # demo-ok: why\n  %{\n    \"a\" => call(x),\n    \"b\" => call(x)\n  }\nend",
             5},
            {"def f(x) do\n  # demo-ok: why\n  g(\n    x,\n    \"pre\" <> call(x)\n  )\nend", 5},
            {"def f(x) do\n  cond do\n    # demo-ok: why\n    x -> call()\n    true -> call()\n  end\nend",
             5}
          ] do
        refute Common.marked?(lines(src), line, ["demo"]), src
      end
    end

    test "source that does not parse anchors nothing" do
      refute Common.marked?(lines("# demo-ok: why\nf(a and\n  b"), 3, ["demo"])
    end
  end
end

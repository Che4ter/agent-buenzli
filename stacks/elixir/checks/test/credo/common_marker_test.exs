defmodule Buenzli.Credo.CommonMarkerTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Markers
  alias Buenzli.Credo.NoSystemClock

  defp lines(text),
    do: text |> String.split("\n") |> Enum.with_index(1) |> Enum.map(fn {t, n} -> {n, t} end)

  # The lines of a `.heex` file, as the readers of templates hand them over.
  defp heex_lines(text) do
    lines = lines(text)
    :ok = Markers.template(lines)
    lines
  end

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

  describe "a HEEx comment over several lines" do
    # The same template as a `.heex` file and inside a `~H` sigil (three lines lower).
    defp exempt?(template, line, opts \\ []) do
      sigil = "def r(assigns) do\n  # it's a note\n  ~H\"\"\"\n#{template}\n  \"\"\"\nend"
      heex = Common.marked?(lines(template), line, ["demo"], opts)
      assert Common.marked?(lines(sigil), line + 3, ["demo"], opts) == heex, template
      heex
    end

    test "is one comment: the marker counts on its first and on a later line" do
      for {template, line} <- [
            {"<%!-- demo-ok: the list is\n  replaced as a whole --%>\n<p>x</p>", 3},
            {"<%!-- the rows are static.\n  demo-ok: why --%>\n<p>x</p>", 3},
            {"<%!--\n  demo-ok: why\n--%>\n<p>x</p>", 4},
            {"<%!-- demo-ok: why\n  more\n\n  don't --%>\n<p>x</p>", 5},
            {"<%!-- demo-ok:\n  why --%>\n<p>x</p>", 3},
            {"<%!-- demo-ok:\n\n  why --%>\n<p>x</p>", 4},
            {"<%!-- demo-ok: why\n  more --%>\n<%!-- another --%>\n<p>x</p>", 4},
            {"<%!-- a\n b --%> <%!-- demo-ok: why\n c --%>\n<p>x</p>", 4},
            {"<%!-- demo-ok: why\n  more --%> <p>x</p>", 2},
            {"<p>x</p> <%!-- demo-ok: why\n  more --%>", 1}
          ] do
        assert exempt?(template, line, previous_line: false), template
        assert exempt?(template, line), template
      end
    end

    test "that ends above code does not reach over it" do
      for {template, line} <- [
            {"<%!-- demo-ok: why\n  more --%>\n<p>x</p>\n<p>y</p>", 4},
            {"<%!-- demo-ok: why\n  more --%> <p>x</p>\n<p>y</p>", 3},
            {"<%!-- demo-ok: why\n  a --%> <p>x</p> <%!-- b --%>\n<p>y</p>", 3},
            {"<%!-- demo-ok: why\n  # a --%> <p>x</p>\n<p>y</p>", 3},
            {"<%!-- demo-ok: why\n  more --%>\n\n<p>y</p>", 4}
          ] do
        refute exempt?(template, line, previous_line: false), template
        refute exempt?(template, line), template
      end
    end

    test "that trails code belongs to that code" do
      template = "<p>x</p> <%!-- note\n  demo-ok: why --%>\n<p>y</p>"
      refute exempt?(template, 3, previous_line: false)
    end

    test "a one-line comment before code on the same line is no comment block" do
      template = "<%!-- demo-ok: why --%> <p>x</p>\n<p>y</p>"
      assert exempt?(template, 1, previous_line: false)
      refute exempt?(template, 2, previous_line: false)
      assert exempt?(template, 2)
    end

    test "a marker without a reason does not exempt" do
      refute exempt?("<%!-- demo-ok:\n--%>\n<p>x</p>", 3)
      refute exempt?("<%!-- demo-ok:\n  other-ok: why --%>\n<p>x</p>", 3)
    end

    test "two markers in one comment both count" do
      src = lines("<%!-- demo-ok: why\n  unsafe-ok: html:\n  escaped --%>\n<p>x</p>")
      assert Common.marked?(src, 4, ["demo"])
      assert Common.marked?(src, 4, ["unsafe:html"])
      refute Common.marked?(src, 4, ["unsafe:sql"])
    end

    test "marked_between? reads it above the first line" do
      src = lines("<%!-- demo-ok: why\n  more --%>\n<p\n  id=\"x\">")
      assert Common.marked_between?(src, 3, 4, ["demo"])
    end

    test "in a string, or opened in a # comment, is none" do
      for {src, line} <- [
            {~s|x = "<%!-- a\n demo-ok: why --%>"\ncall()|, 3},
            {~s|x = """\n<%!-- a\n demo-ok: why --%>\n\#{call()}\n"""|, 4},
            {~s|# write <%!-- first\nx = """\ndemo-ok: why --%>\n\#{call()}\n"""|, 4},
            {~s|y = "<%!-- first"\nx = """\ndemo-ok: why --%>\n\#{call()}\n"""|, 4}
          ] do
        # Source that does not parse is read as a `.heex` file, which has no strings.
        assert {:ok, _ast} = Code.string_to_quoted(src), src
        refute Common.marked?(lines(src), line, ["demo"]), src
      end
    end
  end

  describe "a .heex file" do
    test "with an apostrophe above a block of one-line comments keeps the block" do
      src = "<p>it's</p>\n<%!-- demo-ok: why --%>\n<%!-- b --%>\n<p>x</p>"
      assert Common.marked?(lines(src), 4, ["demo"], previous_line: false)
    end
  end

  describe "a # in a .heex file" do
    # Outside an EEx tag it is text on the page, not a comment.
    test "is no marker as text, on the line, above it or in an attribute" do
      for {template, line} <- [
            {"<p>it</p>\n# demo-ok: why\n<b>{f(@x)}</b>", 3},
            {"<b>{f(@x)}</b> # demo-ok: why", 1},
            {~s|<a href="# demo-ok: why">{f(@x)}</a>|, 1},
            {"<% a %>\n# demo-ok: why\n<%= f(@x) %>", 3}
          ] do
        refute Common.marked?(heex_lines(template), line, ["demo"]), template
      end
    end

    test "is one inside an EEx tag" do
      for {template, line} <- [
            {"<p>it</p>\n<% # demo-ok: why %>\n<b>{f(@x)}</b>", 3},
            {"<p>it's</p>\n<%=\n  # demo-ok: why\n  f(@x)\n%>", 4},
            {"<p>it</p>\n<%# demo-ok: why %>\n<b>{f(@x)}</b>", 3},
            {"<p>it</p>\n<%# demo-ok: why %>\n<%!-- more --%>\n<b>{f(@x)}</b>", 4}
          ] do
        assert Common.marked?(heex_lines(template), line, ["demo"]), template

        assert Common.marked?(heex_lines(template), line, ["demo"], previous_line: false),
               template
      end
    end

    test "in a tag that shares its line with the page belongs to that line" do
      for tag <- ["<%# demo-ok: why %> <b>{f(@x)}</b>", "<b>{f(@x)}</b> <% # demo-ok: why %>"] do
        template = "<p>it</p>\n#{tag}\n<b>{f(@y)}</b>"
        assert Common.marked?(heex_lines(template), 2, ["demo"], previous_line: false), template
        refute Common.marked?(heex_lines(template), 3, ["demo"], previous_line: false), template
      end
    end
  end

  describe "a # in text that is no Elixir and that nobody calls a template" do
    # A snippet of a project's own check, or a file that does not parse at the moment.
    test "is a comment" do
      for {text, line} <- [
            {"# demo-ok: a full reload resets it\n<a href={~p\"/\"}>", 2},
            {"def f(x) do\n  # demo-ok: why\n  g(x)", 3},
            {"<%!-- note --%>\n# demo-ok: why\n<p>{f(@x)}</p>", 3}
          ] do
        assert Common.marked?(lines(text), line, ["demo"]), text
      end
    end

    test "is none in a string" do
      refute Common.marked?(lines(~s|def f do\n  x = "# demo-ok: why"\n  g(x)|), 3, ["demo"])
    end
  end

  test "reading a marker repeats no parser warning" do
    src = ~s|# demo-ok:\nx = ["a": 1]|
    assert {_result, [_ | _]} = Code.with_diagnostics(fn -> Code.string_to_quoted(src) end)

    assert {false, []} =
             Code.with_diagnostics(fn -> Common.marked?(lines(src), 2, ["demo"]) end)
  end

  describe "one preparation per file" do
    # The calls that read a whole file: blanking, parsing, the scan for HEEx comments and the
    # line map.
    @whole_file [
      {Credo.Code.Charlists, :replace_with_spaces, 3},
      {Code, :string_to_quoted, 2},
      {Regex, :split, 3},
      {Map, :new, 1}
    ]

    # `{result, how often fun called each function of mfas}`, run in a process of its own.
    defp count_calls(mfas, fun) do
      session = :trace.session_create(:whole_file_calls, self(), [])

      for {module, _name, _arity} = mfa <- mfas do
        Code.ensure_loaded!(module)
        assert :trace.function(session, mfa, true, [:local]) == 1
      end

      task =
        Task.async(fn ->
          receive do: (:go -> fun.())
        end)

      pid = task.pid
      :trace.process(session, pid, true, [:call])
      send(pid, :go)
      result = Task.await(task, :infinity)
      delivered = :trace.delivered(session, pid)
      # It always comes, but on a busy machine later than assert_receive waits.
      receive do: ({:trace_delivered, ^pid, ^delivered} -> :ok)
      :trace.session_destroy(session)
      {result, Enum.frequencies(received_calls(pid))}
    end

    defp received_calls(pid) do
      receive do
        {:trace, ^pid, :call, {module, name, args}} ->
          [{module, name, length(args)} | received_calls(pid)]
      after
        0 -> []
      end
    end

    test "a file with 200 marked sites is blanked once in a check run" do
      sites =
        for n <- 1..200,
            do: "  # clock-ok: site #{n}\n  def f#{n}, do: DateTime.utc_now()\n"

      source_file =
        Credo.SourceFile.parse("defmodule Sample do\n#{sites}end\n", "lib/sample_200.ex")

      blank = {Credo.Code.Charlists, :replace_with_spaces, 3}

      assert count_calls([blank], fn -> NoSystemClock.run(source_file, []) end) ==
               {[], %{blank => 1}}
    end

    test "200 sites that are not exempt read the whole file as often as one" do
      # The marker has no reason and stands above the element that holds the site, so each
      # question goes through the raw text, the prepared text and the anchors.
      sites =
        for n <- 1..200,
            do: "  def f#{n}(a) do\n    # demo-ok:\n    a == 1 and\n      call(a)\n  end\n"

      lines = lines("defmodule Sample do\n#{sites}end")
      site_lines = for n <- 1..200, do: 5 * n
      ask = fn asked -> fn -> Enum.any?(asked, &Common.marked?(lines, &1, ["demo"])) end end

      assert {false, once} = count_calls(@whole_file, ask.([hd(site_lines)]))
      assert once |> Map.keys() |> Enum.sort() == Enum.sort(@whole_file)
      assert count_calls(@whole_file, ask.(site_lines)) == {false, once}
    end

    test "two files read in turn in one process do not mix" do
      marked = lines("# demo-ok: why\ncall()")
      bare = lines("# demo-ok: \ncall()")

      for _ <- 1..2 do
        assert Common.marked?(marked, 2, ["demo"])
        refute Common.marked?(bare, 2, ["demo"])
      end
    end
  end
end

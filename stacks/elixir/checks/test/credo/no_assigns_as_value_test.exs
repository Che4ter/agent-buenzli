defmodule Buenzli.Credo.NoAssignsAsValueTest do
  use Credo.Test.Case

  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.NoAssignsAsValue

  defp check(heex, outside \\ "") do
    """
    defmodule Sample do
      use Phoenix.Component

      def view(assigns) do
    #{outside}
        ~H\"\"\"
    #{heex}
        \"\"\"
      end
    end
    """
    |> to_source_file("sample.ex")
    |> run_check(NoAssignsAsValue)
  end

  # A `.heex` file: the template is the whole file, so it may hold a `"""` heredoc.
  defp check_heex(heex),
    do: heex |> Credo.SourceFile.parse("sample.html.heex") |> run_check(NoAssignsAsValue)

  test "foo={assigns} is flagged" do
    check("<.x foo={assigns} />") |> assert_issue()
  end

  test "foo={Map.take(assigns, [:a])} is flagged" do
    check("<.x foo={Map.take(assigns, [:a])} />") |> assert_issue()
  end

  test "foo={Map.merge(assigns, %{a: 1})} is flagged" do
    check("<div foo={Map.merge(assigns, %{a: 1})}>x</div>") |> assert_issue()
  end

  test "Map.put and Map.new of assigns are flagged" do
    check("<.x foo={Map.put(assigns, :a, 1)} />") |> assert_issue()
    check("<.x foo={Map.new(assigns)} />") |> assert_issue()
  end

  test "a multi-line value is flagged" do
    check("<.x\n  foo={Map.take(\n    assigns,\n    [:a]\n  )}\n/>") |> assert_issue()
  end

  test "a string with a brace inside the value does not cut the scan short" do
    check(~S[<.x foo={Map.put(assigns, :a, "}")} />]) |> assert_issue()
  end

  test "foo={@bar} is not flagged" do
    check("<.x foo={@bar} baz={Map.take(@m, [:a])} />") |> refute_issues()
  end

  test "a helper call due_at(assigns) in Elixir code outside ~H is not flagged" do
    check("<p>x</p>", "    _ = due_at(assigns)") |> refute_issues()
  end

  test "a local template call that passes the whole assigns is flagged" do
    check("<div>{panel(assigns)}</div>") |> assert_issue()
    check("{panel(\n  assigns\n)}") |> assert_issue()
  end

  test "an explicit component input or a template call with a derived value is allowed" do
    check("<.panel status={@status} />{format(@status)}") |> refute_issues()
  end

  test "a direct template call can be marked with a reason" do
    check("<%!-- assigns-value-ok: legacy adapter contract --%>\n{panel(assigns)}")
    |> refute_issues()
  end

  test "a component call comp(assigns) in a function body is not flagged" do
    check("<p>x</p>", "    comp(assigns)") |> refute_issues()
  end

  test "a marker with a reason silences it" do
    check(
      "<%!-- assigns-value-ok: the inner component reads every assign --%>\n<.x foo={assigns} />"
    )
    |> refute_issues()
  end

  test "a marker above a multi-line tag covers its attribute lines" do
    check("""
    <%!-- assigns-value-ok: the predicate reads several assigns and returns a boolean --%>
    <.panel
      id="p"
      :if={open?(assigns)}
    />
    """)
    |> refute_issues()
  end

  test "a marker above a tag covers neither its body nor the next tag" do
    check("""
    <%!-- assigns-value-ok: the predicate reads several assigns and returns a boolean --%>
    <div
      :if={open?(assigns)}
    >
      {panel(assigns)}
    </div>
    <.x
      foo={panel(assigns)}
    />
    """)
    |> assert_issues(fn issues ->
      assert Enum.map(issues, & &1.line_no) |> Enum.sort() == [11, 14]
    end)
  end

  test "a slot tag is a tag of its own: the parent's marker does not cover its attributes" do
    issues =
      check_heex("""
      <%!-- assigns-value-ok: the table reads several assigns --%>
      <.table
        rows={table_rows(assigns)}
      >
        <:col
          :let={row}
          label={label(assigns)}
        >
          {row.name}
        </:col>
      </.table>
      """)

    assert Enum.map(issues, & &1.line_no) == [7]
  end

  test "a marker without a reason does not" do
    check("<%!-- assigns-value-ok: --%>\n<.x foo={assigns} />") |> assert_issue()
  end

  test "an EEx tag, a remote call and a pipe that pass the whole assigns are flagged" do
    check("<div><%= panel(assigns) %></div>") |> assert_issue()
    check("<div>{Mod.panel(assigns)}</div>") |> assert_issue()
    check("<div>{panel(assigns) |> f()}</div>") |> assert_issue()
    check("<div>{assigns |> panel()}</div>") |> assert_issue()
    check("<div>{f(panel(assigns))}</div>") |> assert_issue()
  end

  test "an EEx block that opens on a call with the whole assigns is flagged" do
    check("<%= if show?(assigns) do %>x<% end %>") |> assert_issue()
  end

  test "an attribute value that calls a function with the whole assigns is flagged" do
    check("<.x foo={panel(assigns)} />") |> assert_issue()
  end

  test "the issue names the line of the expression" do
    [issue] = check("<p>x</p>\n<p>{panel(assigns)}</p>")
    assert issue.line_no == 8
  end

  test "comments, quoted static attribute values and script bodies are not code" do
    check("<%!-- {panel(assigns)} --%><p>x</p>") |> refute_issues()
    check("<!-- {panel(assigns)} --><p>x</p>") |> refute_issues()
    check(~S[<div title="{panel(assigns)}">x</div>]) |> refute_issues()
    check(~S[<div title='{panel(assigns)}'>x</div>]) |> refute_issues()
    check("<script>const x = {panel(assigns)};</script>") |> refute_issues()
    check("<%# panel(assigns) %><p>x</p>") |> refute_issues()
  end

  test "one-key reads of assigns are not flagged" do
    check("<p>{assigns.name}</p>") |> refute_issues()
    check("<p>{assigns[:name]}</p>") |> refute_issues()
    check("<p>{Map.get(assigns, :name)}</p><.x a={Map.get(assigns, :b, 1)} />") |> refute_issues()
  end

  test "a string with a brace inside a body expression does not cut the scan short" do
    check(~S[<p>{format("}", @x)}</p><p>{panel(assigns)}</p>]) |> assert_issue()
  end

  test "a slot tag's quoted value is static text" do
    check(~S[<:col :let={row} label="{panel(assigns)}">{row.name}</:col>]) |> refute_issues()
  end

  test "an EEx tag can be marked with a reason" do
    check("<%!-- assigns-value-ok: legacy adapter contract --%>\n<%= panel(assigns) %>")
    |> refute_issues()
  end

  test "a call on a non-atom alias or a dynamic receiver is flagged and never crashes" do
    check("<p>{__MODULE__.Panel.render(assigns)}</p>") |> assert_issue()
    check("<p>{@mod.render(assigns)}</p>") |> assert_issue()
    check("<p>{mod.render(assigns)}</p>") |> assert_issue()
    check("<p>{render.(assigns)}</p>") |> assert_issue()
    check("<p>{__MODULE__.Panel.get(@x)}</p>") |> refute_issues()
  end

  test "char literals, charlists and sigils do not end an expression early" do
    for expr <- [
          "{?{}",
          "{?}}",
          "{?\\\\}",
          "{'}'}",
          "{~s(})}",
          "{~s[}]}",
          "{~s{a}}",
          "{~s<}>}",
          "{~s|}|}",
          "{~s/}/}",
          ~S|{~s"}"}|,
          "{~s'}'}",
          "{~S\"\"\"\n}\n\"\"\"}",
          "{~HTML\"}\"}"
        ] do
      check_heex("<p>#{expr}</p><p>{panel(assigns)}</p>") |> assert_issue()
    end
  end

  test "a %> inside a string does not end an EEx tag" do
    check(~S|<%= "%>" <> panel(assigns) %>|) |> assert_issue()
  end

  test "spaces around = in an attribute are allowed" do
    check("<.x a = {assigns} />") |> assert_issue()
    check("<.x a =\n  {panel(assigns)} />") |> assert_issue()
  end

  test "phx-no-curly-interpolation turns body braces into text, not EEx tags" do
    check("<pre phx-no-curly-interpolation>{panel(assigns)}</pre>") |> refute_issues()
    check("<pre phx-no-curly-interpolation><%= panel(assigns) %></pre>") |> assert_issue()
    check("<pre phx-no-curly-interpolation>x</pre><p>{panel(assigns)}</p>") |> assert_issue()
    check("<br phx-no-curly-interpolation /><p>{panel(assigns)}</p>") |> assert_issue()
  end

  test "an EEx tag inside a script body is code" do
    check("<script>let a = {b: 1}; <%= panel(assigns) %></script>") |> assert_issue()
  end

  test "odd templates never crash the check" do
    odd = [
      "{",
      "}",
      "<",
      "<%",
      "%>",
      "<.",
      "<:",
      "<a",
      "<a b=",
      "<a b={",
      "<a b=\"",
      "<a {",
      "<a />",
      "{?",
      "{~",
      "{~s",
      "{~s(",
      "{\"",
      "{'",
      "{\"\"\"",
      "<%= \"",
      "<%= if x do %>",
      "<% end %>",
      "<script>",
      "<pre phx-no-curly-interpolation>",
      "{__MODULE__.X.f(assigns)}",
      "{@mod.f(assigns)}",
      "{unquote(x).f(assigns)}",
      "{%{assigns | a: 1}}",
      "{fn -> assigns end}",
      "{&f/1}",
      "{assigns.a.b.c(1)}",
      "{x[assigns]}",
      "{Elixir.Map.get(assigns, :a)}",
      "{:erlang.f(assigns)}",
      "{f(a: assigns)}",
      "{@x |> f(assigns)}",
      "{case assigns do _ -> 1 end}",
      "{for x <- assigns, do: x}",
      "<.x :for={x <- @y} :key={x} a={f(x)} />",
      "<%!-- {f(assigns)} --%>"
    ]

    for text <- odd do
      check(text)
      check_heex(text)
      Heex.heex_expressions(text)
    end

    # Random templates over the characters the scanner treats specially.
    :rand.seed(:exsss, {1, 2, 3})
    alphabet = String.graphemes(~S|<>%={}"'?~\/ ax:.-sH()[]|) ++ ["assigns", "f(", "\n"]

    for _ <- 1..400 do
      text = Enum.map_join(1..Enum.random(1..30), fn _ -> Enum.random(alphabet) end)
      assert is_list(Heex.heex_expressions(text))
      check_heex(text)
    end
  end

  describe "text that is not code opens no literal" do
    test "an apostrophe in an EEx comment" do
      text = String.duplicate("<%# don't %>{panel(assigns)}", 3) <> "<p>it's</p>{panel(assigns)}"
      assert length(Heex.heex_expressions(text)) == 4
      check("<%# don't do this %>\n{panel(assigns)}") |> assert_issue()
    end

    test "an apostrophe in an Elixir comment inside an expression" do
      issues = check("{\n  # it's here\n  panel(assigns)\n}\n{other(assigns)}")
      assert length(issues) == 2
      check("<%= panel(assigns) # it's %>{other(@x)}") |> assert_issue()
      check("<%= f(@x) # it's %>{panel(assigns)}") |> assert_issue()
    end

    test "a # that is no comment" do
      check(~S|<p>{f("# it's", assigns)}</p>|) |> assert_issue()
      check("<p>{f(?#, assigns)}</p>") |> assert_issue()
      check(~S|<p>{f("#{@x}'", assigns)}</p>|) |> assert_issue()
    end

    test "comments and plain text" do
      check("<%!-- it's --%>{panel(assigns)}") |> assert_issue()
      check("<!-- it's -->{panel(assigns)}") |> assert_issue()
      check("<p>it's</p>") |> refute_issues()
      check("<p>it's</p>{panel(assigns)}<p>don't</p>{other(assigns)}") |> assert_issues()
    end

    test "attribute values without braces" do
      check(~S|<p title=it's>x</p>{panel(assigns)}|) |> assert_issue()
      check(~S|<p title="it's">x</p>{panel(assigns)}|) |> assert_issue()
      check(~S|<p title='a "b"'>x</p>{panel(assigns)}|) |> assert_issue()
      check(~S|<p data-x it's>x</p>{panel(assigns)}|) |> assert_issue()
    end

    test "the raw scanner skips comments itself" do
      assert Heex.heex_expressions("<!-- {a} it's -->{b}") == [{17, :body, "b"}]
      assert Heex.heex_expressions("<%!-- {a} it's --%>{b}") == [{19, :body, "b"}]
    end
  end
end

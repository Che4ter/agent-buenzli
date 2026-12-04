defmodule PhoenixGuardrails.Credo.NoAssignsAsValueTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoAssignsAsValue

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

  test "a marker without a reason does not" do
    check("<%!-- assigns-value-ok: --%>\n<.x foo={assigns} />") |> assert_issue()
  end
end

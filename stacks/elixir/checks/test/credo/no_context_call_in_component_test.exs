defmodule PhoenixGuardrails.Credo.NoContextCallInComponentTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoContextCallInComponent

  defp check(code, params \\ []),
    do:
      code
      |> to_source_file()
      |> run_check(NoContextCallInComponent, [placeholders: :allow] ++ params)

  test "flags a context call in any function of a components module" do
    """
    defmodule SampleComponents do
      alias MyApp.Notes
      defp rows(session), do: Notes.list_entries(session)
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts web modules and allow-listed formatters" do
    """
    defmodule SampleComponents do
      alias MyApp.Projects.PlannedTime
      defp label(x), do: PlannedTime.clock(x) <> MyAppWeb.Initials.of(x)
    end
    """
    |> check(allow: ["MyApp.Projects.PlannedTime.*"])
    |> refute_issues()
  end

  test "does not count Enum over @events here (that is NoWorkInRender's)" do
    """
    defmodule SampleComponents do
      def count(assigns), do: Enum.count(assigns.events)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a function component is NoWorkInRender's, so a site is reported once" do
    code = """
    defmodule SampleComponents do
      alias MyApp.Core.Live.Reference

      def feed(assigns) do
        assigns = assign(assigns, :rows, Reference.feed(assigns.content))
        ~H"<p :for={r <- @rows}>{r}</p>"
      end

      defp rows(content), do: Reference.answers(content)
    end
    """

    code
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 9 end)

    code
    |> to_source_file()
    |> run_check(PhoenixGuardrails.Credo.NoWorkInRender, placeholders: :allow)
    |> assert_issue(fn issue -> assert issue.line_no == 5 end)
  end

  test "formatter and constant names are pure" do
    """
    defmodule SampleComponents do
      alias MyApp.Core.Live.SummaryDeck
      alias MyApp.Notes.Invites
      defp param(step), do: SummaryDeck.step_param(step)
      defp hours, do: Invites.max_age_hours()
      defp cards(content), do: SummaryDeck.cards(content)
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 6 end)
  end
end

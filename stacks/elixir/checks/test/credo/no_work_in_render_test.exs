defmodule PhoenixGuardrails.Credo.NoWorkInRenderTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoWorkInRender

  defp check(code),
    do: code |> to_source_file() |> run_check(NoWorkInRender, placeholders: :allow)

  test "flags a context call in render/1 and inside ~H of a function component" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component
      alias MyApp.Notes

      def render(assigns) do
        assigns = assign(assigns, :people, Notes.note_members(assigns.note))
        ~H"<p>{length(@people)}</p>"
      end

      def card(assigns) do
        ~H"""
        <div>
          {Notes.entry_count(@note)}
        </div>
        """
      end
    end
    '''
    |> check()
    |> assert_issues(fn issues -> assert Enum.map(issues, & &1.line_no) == [6, 13] end)
  end

  test "flags Enum over an @events assign and TimeSource.utc_now" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component
      alias MyApp.TimeSource

      def render(assigns) do
        ~H"""
        <p>{Enum.count(@events)}</p>
        <p>{TimeSource.utc_now()}</p>
        """
      end
    end
    '''
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts web helpers, allowed formatters and markers; ignores non-render functions" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component
      alias MyApp.Notes
      alias MyApp.Projects.Project

      def render(assigns) do
        ~H"""
        <p>{MyAppWeb.Initials.of(@name)}</p>
        <p>{Project.role_label(@project, @role)}</p>
        <%!-- render-ok: one cheap lookup per page --%>
        <p>{Notes.entry_count(@note)}</p>
        """
      end

      def mount(_params, _session, socket), do: {:ok, Notes.load(socket)}
    end
    '''
    |> to_source_file()
    |> run_check(NoWorkInRender, placeholders: :allow, allow: ["MyApp.Accounts.User.role_label"])
    |> refute_issues()
  end

  test "formatters and constants by name are fine; a fold still fires" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component
      alias MyApp.Core.Live.Overview
      alias MyApp.Projects.{Answers, Progress, Project}

      def card(assigns) do
        ~H"""
        <input max={Answers.max_delay()} />
        <option :for={o <- Project.audience_options()}>{o}</option>
        <span class={Progress.status_variant(@status)}>{Project.role_label(@s, @r)}</span>
        <p :for={s <- Overview.slides(@content)}>{s}</p>
        """
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 11 end)
  end
end

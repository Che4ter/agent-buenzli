defmodule Buenzli.Credo.NoWorkInRenderTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoWorkInRender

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

  test "a call inside a HEEx comment is not rendered" do
    ~S'''
    defmodule Sample do
      use Phoenix.Component
      alias MyApp.Notes

      def card(assigns) do
        ~H"""
        <%!-- {Notes.entry_count(@note)} --%>
        <p>ok</p>
        """
      end
    end
    '''
    |> check()
    |> refute_issues()
  end

  describe "asks what the callee does, over the files of the run" do
    @notes """
    defmodule MyApp.Notes do
      @max 30
      def limit, do: @max
      def closed?(note), do: not is_nil(note.closed_at)
      def entry_count(note), do: note.id |> entries() |> length()
      def age(note, now \\\\ DateTime.utc_now()), do: DateTime.diff(now, note.inserted_at)
      def run(note), do: note.mod.run(note)
      defp entries(id), do: MyApp.Repo.all(id)
    end
    """
    @repo "defmodule MyApp.Repo do\n  use Ecto.Repo, otp_app: :my_app\nend"

    # The lines reported in `page`, run together with the domain's files.
    defp lines_with_domain(page) do
      [
        to_source_file(page, "lib/my_app_web/page.ex"),
        to_source_file(@notes, "lib/my_app/notes.ex"),
        to_source_file(@repo, "lib/my_app/repo.ex")
      ]
      |> run_check(NoWorkInRender, placeholders: :allow)
      |> Enum.map(& &1.line_no)
    end

    test "a constant and a predicate pass; a repo read two calls deep, a default clock read and a dynamic call do not" do
      page = ~S'''
      defmodule MyAppWeb.Page do
        use Phoenix.Component
        alias MyApp.Notes

        def card(assigns) do
          ~H"""
          <p :if={Notes.closed?(@note)}>{Notes.limit()}</p>
          <p>{Notes.entry_count(@note)}</p>
          <p>{Notes.age(@note)}</p>
          <p>{Notes.run(@note)}</p>
          <%!-- render-ok: one note per page --%>
          <p>{Notes.entry_count(@note)}</p>
          """
        end
      end
      '''

      assert lines_with_domain(page) == [8, 9, 10]
    end

    test "in Elixir code the arity decides, for a capture too" do
      page = ~S'''
      defmodule MyAppWeb.Page do
        use Phoenix.Component
        alias MyApp.Notes

        def card(assigns) do
          assigns = assign(assigns, :closed, Enum.filter(assigns.notes, &Notes.closed?/1))
          assigns = assign(assigns, :age, Notes.age(assigns.note, assigns.now))
          assigns = assign(assigns, :old, Notes.age(assigns.note))
          assigns = assign(assigns, :counts, Enum.map(assigns.notes, &Notes.entry_count/1))
          ~H"<p>{@age}</p>"
        end
      end
      '''

      assert lines_with_domain(page) == [8, 9]
    end

    test "a forbidden: call is reported whatever it does" do
      page = ~S'''
      defmodule MyAppWeb.Page do
        def render(assigns), do: ~H"<p>{MyApp.Notes.limit()}</p>"
      end
      '''

      files = [to_source_file(page, "lib/page.ex"), to_source_file(@notes, "lib/notes.ex")]
      params = [placeholders: :allow, forbidden: ["MyApp.Notes.limit"]]
      files |> run_check(NoWorkInRender, params) |> assert_issue()
    end

    test "a run without the callee's file reports as before (the hook's one-file run)" do
      ~S'''
      defmodule MyAppWeb.Page do
        def render(assigns), do: ~H"<p>{MyApp.Notes.limit()}</p>"
      end
      '''
      |> check()
      |> assert_issue()
    end
  end
end

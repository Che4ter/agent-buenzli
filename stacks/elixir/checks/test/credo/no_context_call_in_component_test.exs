defmodule Buenzli.Credo.NoContextCallInComponentTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoContextCallInComponent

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
    |> run_check(Buenzli.Credo.NoWorkInRender, placeholders: :allow)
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

  test "asks what the callee does: a constant and a predicate pass, a read two calls deep does not" do
    components = """
    defmodule MyAppWeb.Components do
      alias MyApp.Notes
      defp limit, do: Notes.limit()
      defp closed(notes), do: Enum.filter(notes, &Notes.closed?/1)
      defp count(note), do: Notes.entry_count(note)
      # render-ok: one note per page
      defp marked(note), do: Notes.entry_count(note)
    end
    """

    notes = """
    defmodule MyApp.Notes do
      def limit, do: 30
      def closed?(note), do: not is_nil(note.closed_at)
      def entry_count(note), do: note.id |> entries() |> length()
      defp entries(id), do: MyApp.Repo.all(id)
    end
    """

    repo = "defmodule MyApp.Repo do\n  use Ecto.Repo, otp_app: :my_app\nend"

    issues =
      [
        to_source_file(components, "lib/my_app_web/components.ex"),
        to_source_file(notes, "lib/my_app/notes.ex"),
        to_source_file(repo, "lib/my_app/repo.ex")
      ]
      |> run_check(NoContextCallInComponent, placeholders: :allow)

    assert for(i <- issues, i.filename == "lib/my_app_web/components.ex", do: i.line_no) == [5]
  end

  test "two domain calls on the socket are both reported" do
    """
    defmodule SampleComponents do
      alias MyApp.Notes
      defp rows(socket), do: socket |> Notes.scope() |> Notes.list()
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert issues |> Enum.map(& &1.trigger) |> Enum.sort() ==
               ["MyApp.Notes.list", "MyApp.Notes.scope"]
    end)
  end

  test "a LiveView function that takes the socket and gives something else is no way back" do
    for fun <-
          ~w(consume_uploaded_entries consume_uploaded_entry get_connect_info get_connect_params
             transport_pid uploaded_entries),
        call <- [fun, "Phoenix.LiveView.#{fun}"] do
      """
      defmodule SampleComponents do
        defp rows(socket), do: #{call}(socket, MyApp.Notes.get(1))
      end
      """
      |> check()
      |> assert_issue()
    end
  end

  describe "a helper that takes the socket and gives it back is no render path" do
    for {what, code} <- [
          {"the socket itself", "def close(socket, id) do\n Notes.close(id)\n socket\n end"},
          {"a call on the socket",
           "def close(socket, id), do: assign(socket, :n, Notes.get(id))"},
          {"a pipe on the socket",
           "def close(socket, id), do: socket |> assign(:n, Notes.get(id)) |> push()"},
          {"a pair", "def update(a, socket), do: {:ok, assign(socket, :n, Notes.get(a.id))}"},
          {"a triple", "def on(_e, _p, socket), do: {:reply, Notes.list(), socket}"},
          {"a bound pattern",
           "def on(%{assigns: a} = socket), do: assign(socket, a: Notes.get(a))"},
          {"a pattern bound on the right",
           "def on(socket = %{assigns: a}), do: assign(socket, a: Notes.get(a))"},
          {"an unless",
           "def on(socket), do: unless(Notes.open?(), do: raise(\"x\"), else: socket)"},
          {"a cond",
           "def on(socket) do\n cond do\n Notes.open?() -> socket\n true -> :error\n end\n end"},
          {"a pipe into a case",
           "def on(socket) do\n Notes.get(1)\n |> case do\n nil -> socket\n n -> assign(socket, :n, n)\n end\n end"},
          {"an if", "def on(socket), do: if(Notes.open?(), do: socket, else: raise(\"x\"))"},
          {"a case",
           "def on(socket) do\n case Notes.get(1) do\n nil -> :error\n n -> {:ok, assign(socket, :n, n)}\n end\n end"},
          {"a with",
           "def on(socket) do\n with {:ok, n} <- Notes.get(1) do\n assign(socket, :n, n)\n end\n end"},
          {"a call of a web module on the socket",
           "def on(socket), do: MyAppWeb.Hooks.put(socket, Notes.get(1))"},
          {"a call of the framework on the socket",
           "def on(socket), do: Phoenix.Component.assign(socket, :n, Notes.get(1))"},
          {"a socket bound last",
           "def on(socket), do: socket = assign(socket, :n, Notes.get(1))"},
          {"a changed socket", "def on(socket), do: %{socket | private: Notes.get(1)}"},
          {"tap/2", "def on(socket), do: tap(socket, fn _ -> Notes.close(1) end)"},
          {"put_in/3", "def on(socket), do: put_in(socket, [:private, :n], Notes.get(1))"},
          {"update_in/3",
           "def on(socket), do: update_in(socket, [:private], fn _ -> Notes.get(1) end)"},
          {"then/2 with a capture",
           "def on(socket), do: socket |> assign(:n, Notes.get(1)) |> then(&{:noreply, &1})"},
          {"then/2 with a function",
           "def on(socket), do: then(socket, fn socket -> assign(socket, :n, Notes.get(1)) end)"},
          {"a function of the module that gives it back",
           "def on(socket), do: put(socket, Notes.get(1))\n defp put(s, n), do: s |> then(&{:ok, &1})\n defp put(socket, _), do: socket"},
          {"an imported function named like one of Kernel with another arity",
           "def on(socket), do: send(socket, :rows, Notes.get(1))"},
          {"a recursion that gives it back",
           "def on(socket, [h | t]), do: socket |> assign(:n, Notes.get(h)) |> on(t)\n def on(socket, []), do: socket"}
        ] do
      test what do
        "defmodule SampleComponents do\n  alias MyApp.Notes\n  #{unquote(code)}\nend"
        |> check()
        |> refute_issues()
      end
    end

    for {what, code} <- [
          {"rows of the socket's assigns",
           "defp rows(socket), do: Notes.list(socket.assigns.note)"},
          {"a call that takes the socket second", "defp rows(socket), do: Notes.list(1, socket)"},
          {"a case whose branches give no socket",
           "defp rows(socket) do\n case Notes.list(1) do\n [] -> nil\n r -> {r, socket.id}\n end\n end"},
          {"a domain call on the socket", "defp rows(socket), do: Notes.list(socket)"},
          {"a domain call behind a predicate",
           "defp rows(socket), do: connected?(socket) && Notes.list(1)"},
          {"an operator on the socket", "defp same(socket), do: socket == Notes.get(1)"},
          {"a predicate on the socket", "defp open(socket), do: open?(socket, Notes.get(1))"},
          {"a predicate of a web module",
           "defp open(socket), do: MyAppWeb.Hooks.open?(socket, Notes.get(1))"},
          {"a Kernel function on the socket",
           "defp pick(socket), do: get_in(socket, [Notes.get(1)])"},
          {"a standard library call on the socket",
           "defp pick(socket), do: Map.get(socket, Notes.get(1))"},
          {"a value of the socket bound last",
           "defp rows(socket), do: rows = Notes.list(socket)"},
          {"a read put into a variable called socket",
           "defp rows(socket), do: socket = Notes.list(1)"},
          {"then/2 that gives rows",
           "defp rows(socket), do: then(socket, &Notes.list(&1.assigns.id))"},
          {"then/2 on rows", "defp rows(socket), do: then(Notes.list(socket), &{:ok, &1})"},
          {"a function of the module that gives rows",
           "defp rows(socket), do: format(socket, Notes.list(1))\n defp format(_s, rows), do: rows"},
          {"a recursion that gives no socket",
           "defp rows(socket, id), do: rows(socket, Notes.next(id))"},
          {"a changed map of its own",
           "defp rows(socket), do: %{socket.assigns.page | rows: Notes.list(1)}"},
          {"then/2 with a function that gives rows",
           "defp rows(socket), do: then(socket, fn socket -> Notes.list(socket) end)"},
          {"then/2 that gives a captured function",
           "defp loader(socket), do: then(socket, &{&1.id, &Notes.get/1})"},
          {"then/2 with a function held in a value",
           "defp rows(socket), do: then(socket, Notes.loader())"},
          {"two functions that call each other and give no socket",
           "defp rows(socket, id), do: more(socket, Notes.next(id))\n defp more(s, id), do: rows(s, id)"},
          {"a call of the domain's root module", "defp rows(socket), do: MyApp.list(socket)"},
          {"an imported call that takes a value of the socket first",
           "defp rows(socket), do: format(socket.assigns.rows, Notes.list(1))"},
          {"a function without a socket argument",
           "defp rows(id), do: assign(id, Notes.get(id))"},
          {"a socket that is no argument",
           "defp rows(id) do\n socket = Notes.get(id)\n socket\n end"},
          {"a generated body", "def rows(socket), unquote(Notes.get(socket))"}
        ] do
      test "but #{what} is" do
        "defmodule SampleComponents do\n  alias MyApp.Notes\n  #{unquote(code)}\nend"
        |> check()
        |> assert_issue()
      end
    end
  end
end

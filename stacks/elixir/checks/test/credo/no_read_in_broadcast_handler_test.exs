defmodule PhoenixGuardrails.Credo.NoReadInBroadcastHandlerTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoReadInBroadcastHandler

  # A project's vocabulary: the reads and the page modules it names.
  @params [
    forbidden: [
      "MyApp.Repo.*",
      "Ecto.Query.*",
      "MyApp.Notes.get_note*",
      "MyApp.Notes.fetch_note*",
      "MyApp.Notes.note_members",
      "MyApp.Notes.Snapshot.content",
      "MyApp.Notes.Reports.fetch_*",
      "MyApp.Surveys.note_summary",
      "MyApp.Surveys.form_state",
      "MyApp.Notes.list_entries"
    ],
    messages: [:entry_events, :clock_tick, :user_seen],
    page_behaviours: ["MyAppWeb.NoteLive.PageEvents"],
    derive_modules: ["MyAppWeb.NoteLive.ReferenceDerived"]
  ]

  defp check(code),
    do:
      code
      |> to_source_file()
      |> run_check(NoReadInBroadcastHandler, [placeholders: :allow] ++ @params)

  test "an empty messages list is reported on line 1, whatever placeholders says" do
    source =
      to_source_file("defmodule Sample do\n  def handle_info(:x, s), do: {:noreply, s}\nend\n")

    for params <- [[], [placeholders: :allow]] do
      assert [issue] = run_check(source, NoReadInBroadcastHandler, params)
      assert issue.line_no == 1
      assert issue.message =~ ":messages"
    end

    assert [] ==
             run_check(source, NoReadInBroadcastHandler,
               placeholders: :allow,
               messages: [:entry_events]
             )
  end

  test "the default forbidden list covers the repo and context getters" do
    """
    defmodule Sample do
      alias MyApp.Notes

      def handle_info({:entry_events, _}, socket),
        do: {:noreply, assign(socket, b: Notes.get_note!(1), l: Notes.list_rows(2))}
    end
    """
    |> to_source_file()
    |> run_check(NoReadInBroadcastHandler, placeholders: :allow, messages: [:entry_events])
    |> assert_issue(fn issue ->
      assert issue.message =~ "MyApp.Notes.get_note!, MyApp.Notes.list_rows"
    end)
  end

  test "flags a entry_events handler that reaches a read through local helpers, once per call site" do
    """
    defmodule Sample do
      alias MyApp.Notes
      alias MyApp.Notes.Snapshot

      def handle_info({:entry_events, _events}, socket), do: {:noreply, refresh(socket)}

      defp refresh(socket), do: socket |> read() |> assign_all(socket)
      defp read(socket), do: Snapshot.content(Notes.get_note_by_share_code(socket.code))
      defp assign_all(content, socket), do: Map.put(socket, :content, content)
    end
    """
    |> check()
    |> assert_issue(fn issue ->
      assert issue.line_no == 5
      assert issue.message =~ "Snapshot.content"
      assert issue.message =~ "get_note_by_share_code"
    end)
  end

  test "ignores handlers of other messages and handlers that derive from the event" do
    """
    defmodule Sample do
      alias MyApp.Repo

      def handle_info(:note_status_changed, socket), do: {:noreply, Repo.reload(socket)}
      def handle_info({:entry_events, events}, socket), do: {:noreply, apply_events(socket, events)}
      defp apply_events(socket, events), do: Map.update(socket, :count, 0, &(&1 + length(events)))
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a broadcast-read-ok marker on the handler exempts it; recursion terminates" do
    """
    defmodule Sample do
      alias MyApp.Repo

      # broadcast-read-ok: status change, once per note
      def handle_info({:clock_tick, _}, socket), do: {:noreply, Repo.reload(socket)}

      def handle_info({:user_seen, _}, socket), do: {:noreply, loop(socket)}
      defp loop(socket), do: loop(socket)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "recovery paths are not followed; the per-event path is" do
    """
    defmodule SampleLive do
      alias MyApp.Notes

      def handle_info({:entry_events, events}, socket) do
        if relevant?(events), do: {:noreply, read_state(socket)}, else: {:noreply, socket}
      end

      defp read_state(%{assigns: %{content: nil}} = socket), do: load_content(socket)

      defp read_state(socket) do
        case get_state(socket) do
          %{} = state -> assign(socket, state: state)
          {:error, :not_found} -> closed(socket)
          :not_found -> closed(socket)
        end
      end

      defp load_content(socket), do: assign(socket, s: Notes.fetch_note_by_share_code("x"))
      defp closed(socket), do: assign(socket, s: Notes.get_note_by_share_code("x"))

      def handle_info({:entry_events, _events}, %{assigns: %{open: true}} = socket),
        do: {:noreply, assign(socket, people: Notes.note_members(socket.assigns.note))}
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 22 end)
  end

  test "a bare clause after a presence-only clause is the absent-key recovery" do
    """
    defmodule SampleLive do
      alias MyApp.Notes

      def handle_info({:entry_events, _events}, socket), do: {:noreply, refresh(socket)}

      def refresh(%{assigns: %{content: _}} = socket), do: assign(socket, x: 1)
      def refresh(socket), do: assign(socket, s: Notes.fetch_note_by_share_code("x"))

      def handle_info({:clock_tick, _}, socket), do: {:noreply, other(socket)}

      defp other(%{assigns: %{content: content}} = socket), do: assign(socket, c: content)
      defp other(socket), do: assign(socket, s: Notes.fetch_note_by_share_code("y"))
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 9 end)
  end

  describe "page callbacks" do
    test "derive/1 of a page that reads the database is flagged" do
      """
      defmodule MyAppWeb.NoteLive.Sample do
        @behaviour MyAppWeb.NoteLive.PageEvents

        alias MyApp.Notes.Reports

        def derive(socket), do: Map.put(socket, :facts, Reports.fetch_facts(socket.note, :x))
      end
      """
      |> check()
      |> assert_issue(fn issue ->
        assert issue.line_no == 6
        assert issue.message =~ "derive"
        assert issue.message =~ "Reports.fetch_facts"
      end)
    end

    test "derive/1 of a page calling Surveys.note_summary is flagged" do
      """
      defmodule MyAppWeb.NoteLive.Sample do
        @behaviour MyAppWeb.NoteLive.PageEvents

        alias MyApp.Surveys

        def derive(socket), do: helper(socket)
        defp helper(socket), do: Map.put(socket, :s, Surveys.note_summary(socket.note))
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.message =~ "Surveys.note_summary" end)
    end

    test "derive/1 of a page declaring the behaviour through an alias is flagged" do
      """
      defmodule MyAppWeb.NoteLive.Sample do
        alias MyAppWeb.NoteLive.PageEvents
        alias MyApp.Notes.Reports

        @behaviour PageEvents

        def derive(socket), do: Map.put(socket, :facts, Reports.fetch_facts(socket.note, :x))
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.message =~ "Reports.fetch_facts" end)
    end

    test "derive/1 in a module without the behaviour is not flagged" do
      """
      defmodule Sample do
        alias MyApp.Surveys

        def derive(socket), do: Map.put(socket, :s, Surveys.note_summary(socket.note))
        def tick(socket), do: Map.put(socket, :s, Surveys.form_state(socket.note))
      end
      """
      |> check()
      |> refute_issues()
    end

    test "a read in a recovery clause of tick/1 is not flagged" do
      """
      defmodule MyAppWeb.NoteLive.Sample do
        @behaviour MyAppWeb.NoteLive.PageEvents

        alias MyApp.Notes

        def tick(%{assigns: %{content: nil}} = socket), do: Map.put(socket, :s, Notes.get_note!(1))
        def tick(socket), do: socket
      end
      """
      |> check()
      |> refute_issues()
    end

    test "a tick/1 read is flagged and a broadcast-read-ok marker exempts it" do
      """
      defmodule MyAppWeb.NoteLive.Sample do
        @behaviour MyAppWeb.NoteLive.PageEvents

        alias MyApp.Notes

        def tick(socket), do: Map.put(socket, :s, Notes.get_note_by_id(1))
        # broadcast-read-ok: once per tick on a closed note, documented
        def derive(socket), do: Map.put(socket, :s, Notes.get_note_by_id(2))
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 6 end)
    end

    test "derive/2 of a module in derive_modules that calls Notes.list_entries is flagged" do
      """
      defmodule MyAppWeb.NoteLive.ReferenceDerived do
        alias MyApp.Notes

        def derive(socket, _mode), do: Map.put(socket, :events, Notes.list_entries(socket.note))
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.message =~ "Notes.list_entries" end)
    end

    test "a pure core call in derive/1 is not flagged" do
      """
      defmodule MyAppWeb.NoteLive.Sample do
        @behaviour MyAppWeb.NoteLive.PageEvents

        alias MyApp.Core.Live.Feed

        def derive(socket), do: Map.put(socket, :t, Feed.fold(socket.events))
      end
      """
      |> check()
      |> refute_issues()
    end
  end
end

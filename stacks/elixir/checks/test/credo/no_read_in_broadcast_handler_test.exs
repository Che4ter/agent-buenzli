defmodule Buenzli.Credo.NoReadInBroadcastHandlerTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoReadInBroadcastHandler
  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues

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

  # The contexts of the samples; each function asks the database.
  @contexts """
  defmodule MyApp.Notes do
    alias MyApp.Repo
    def get_note!(id), do: Repo.get!(Note, id)
    def get_note_by_id(id), do: Repo.get(Note, id)
    def get_note_by_share_code(code), do: Repo.get_by(Note, code: code)
    def fetch_note_by_share_code(code), do: {:ok, get_note_by_share_code(code)}
    def note_members(note), do: Repo.all(note)
    def list_entries(note), do: Repo.all(note)
    def list_rows(id), do: Repo.all(id)
  end

  defmodule MyApp.Notes.Snapshot do
    def content(note), do: MyApp.Repo.preload(note, :content)
  end

  defmodule MyApp.Notes.Reports do
    def fetch_facts(note, _kind), do: MyApp.Repo.all(note)
  end

  defmodule MyApp.Surveys do
    def note_summary(note), do: MyApp.Repo.one(note)
    def form_state(note), do: MyApp.Repo.one(note)
  end

  defmodule MyApp.Sessions do
    def get_state(id), do: MyApp.Repo.get(Session, id)
  end
  """

  defp in_app(code), do: to_source_files([code, @contexts])

  defp check(code),
    do: code |> in_app() |> run_check(NoReadInBroadcastHandler, [placeholders: :allow] ++ @params)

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
    |> in_app()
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

  describe "across modules" do
    @fixture_dir Path.join(__DIR__, "../fixtures/no_read_in_broadcast_handler")

    defp fixture_files do
      @fixture_dir
      |> File.ls!()
      |> Enum.sort()
      |> Enum.map(fn name ->
        text = File.read!(Path.join(@fixture_dir, name))
        to_source_file(text, "lib/" <> String.replace_suffix(name, ".txt", ""))
      end)
    end

    defp live_file, do: Enum.find(fixture_files(), &(&1.filename == "lib/live.ex"))

    defp run_fixtures(opts),
      do:
        run_check(
          fixture_files(),
          NoReadInBroadcastHandler,
          @params ++ [placeholders: :allow] ++ opts
        )

    defp reported_lines(issues) do
      assert Enum.all?(issues, &(&1.filename == "lib/live.ex"))
      issues |> Enum.map(& &1.line_no) |> Enum.sort()
    end

    defp expected_lines(kind, opts \\ []) do
      max_hop = Keyword.get(opts, :max_hop, 99)
      expect = "# expect: " <> Atom.to_string(kind)

      File.read!(Path.join(@fixture_dir, "live.ex.txt"))
      |> String.split("\n")
      |> Enum.with_index(1)
      |> Enum.filter(fn {line, _no} ->
        String.contains?(line, expect) and hop(line) <= max_hop
      end)
      |> Enum.map(&elem(&1, 1))
    end

    defp hop(line) do
      case Regex.run(~r/# hop: (\d+)/, line) do
        [_, n] -> String.to_integer(n)
        nil -> 0
      end
    end

    test "precision fixtures: exactly the expect: hit handlers are reported (remote_depth 3)" do
      assert reported_lines(run_fixtures(remote_depth: 3)) == expected_lines(:hit)
    end

    test "precision fixtures with remote_depth 0: only the hop-0 hits (today's behaviour)" do
      lines = reported_lines(run_fixtures(remote_depth: 0))
      assert lines == expected_lines(:hit, max_hop: 0)
      assert length(lines) == 3
    end

    test "the default remote_depth is 0: the precision fixtures report only the hop-0 hits" do
      assert reported_lines(run_fixtures([])) == expected_lines(:hit, max_hop: 0)
    end

    for bad <- [nil, "3", :three] do
      test "a non-integer remote_depth (#{inspect(bad)}) behaves as 0 and does not crash" do
        assert reported_lines(run_fixtures(remote_depth: unquote(bad))) ==
                 expected_lines(:hit, max_hop: 0)
      end
    end

    test "a forbidden remote call names one read and is not walked into" do
      [issue] =
        run_fixtures(remote_depth: 3)
        |> Enum.filter(&(&1.message =~ "get_note"))

      assert issue.message =~ "reaches MyApp.Notes.get_note,"
      refute issue.message =~ "Repo"
    end

    test "the index covers files outside source_files (the check's files: scope)" do
      live = live_file()
      helpers = Enum.find(fixture_files(), &(&1.filename == "lib/helpers.ex"))
      exec = Execution.build() |> Execution.put_source_files([live, helpers])
      params = @params ++ [placeholders: :allow, remote_depth: 3]

      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [live], params)

      lines = exec |> ExecutionIssues.get(live) |> Enum.map(& &1.line_no)
      helper_line = fixture_line(":helper}")
      assert helper_line in lines
      refute fixture_line(":two}") in lines
    end

    defp fixture_line(needle) do
      @fixture_dir
      |> Path.join("live.ex.txt")
      |> File.read!()
      |> String.split("\n")
      |> Enum.find_index(&String.contains?(&1, needle))
      |> Kernel.+(1)
    end

    # The two handlers of the live file that call the repo in the file itself.
    defp own_reads, do: [fixture_line(":direct}"), fixture_line(":local}")]

    test "a run over the handler file alone follows nothing outside it" do
      live = live_file()
      exec = Execution.build() |> Execution.put_source_files([live])
      params = @params ++ [placeholders: :allow, remote_depth: 3]

      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [live], params)

      lines =
        exec |> ExecutionIssues.get(live) |> Enum.map(& &1.line_no) |> Enum.sort()

      assert lines == own_reads()
    end

    test "run/2 on a single source file without an index still works" do
      issues = NoReadInBroadcastHandler.run(live_file(), @params ++ [placeholders: :allow])
      assert reported_lines(issues) == own_reads()
    end
  end

  describe "an empty messages list" do
    test "reports once per run, not once per file, and names the switch-off" do
      files =
        for n <- 1..3,
            do:
              to_source_file(
                "defmodule Sample#{n} do\n  def handle_info(:x, s), do: {:noreply, s}\nend\n",
                "lib/sample#{n}.ex"
              )

      exec = Execution.build() |> Execution.put_source_files(files)

      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, files, [])

      issues = Enum.flat_map(files, &ExecutionIssues.get(exec, &1))
      assert [issue] = issues
      assert issue.line_no == 1
      assert issue.message =~ "{Buenzli.Credo.NoReadInBroadcastHandler, false}"
      assert issue.message =~ "PING-01"
    end

    test "skips a first file that disables Credo for the whole file" do
      disabled =
        to_source_file(
          "# credo:disable-for-this-file\ndefmodule Sample0 do\nend\n",
          "lib/sample0.ex"
        )

      other = to_source_file("defmodule Sample1 do\nend\n", "lib/sample1.ex")
      exec = Execution.build() |> Execution.put_source_files([disabled, other])

      assert :ok =
               NoReadInBroadcastHandler.run_on_all_source_files(exec, [disabled, other], [])

      assert ExecutionIssues.get(exec, disabled) == []
      assert [%{line_no: 1}] = ExecutionIssues.get(exec, other)
    end

    # Credo reads every comment, trailing ones too, and a directive that names checks
    # disables only those (`Credo.Check.ConfigComment`); the notice follows the same reading.
    for {name, first_line} <- [
          {"a trailing directive", "x = 1 # credo:disable-for-this-file"},
          {"a directive naming this check",
           "# credo:disable-for-this-file Buenzli.Credo.NoReadInBroadcastHandler"},
          {"a directive with a regex matching this check",
           "# credo:disable-for-this-file /NoReadInBroadcast/"}
        ] do
      test "skips a first file with #{name}" do
        disabled =
          to_source_file(
            unquote(first_line) <> "\ndefmodule Sample0 do\nend\n",
            "lib/sample0.ex"
          )

        other = to_source_file("defmodule Sample1 do\nend\n", "lib/sample1.ex")
        exec = Execution.build() |> Execution.put_source_files([disabled, other])

        assert :ok =
                 NoReadInBroadcastHandler.run_on_all_source_files(exec, [disabled, other], [])

        assert ExecutionIssues.get(exec, disabled) == []
        assert [%{line_no: 1}] = ExecutionIssues.get(exec, other)
      end
    end

    test "a first file disabled only for another check keeps the notice" do
      limited =
        to_source_file(
          "# credo:disable-for-this-file Credo.Check.Readability.ModuleDoc\n" <>
            "defmodule Sample0 do\nend\n",
          "lib/sample0.ex"
        )

      other = to_source_file("defmodule Sample1 do\nend\n", "lib/sample1.ex")
      exec = Execution.build() |> Execution.put_source_files([limited, other])

      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [limited, other], [])

      assert [%{line_no: 1}] = ExecutionIssues.get(exec, limited)
      assert ExecutionIssues.get(exec, other) == []
    end

    test "a directive line inside a heredoc does not disable the file" do
      heredoc =
        to_source_file(
          ~s(defmodule Sample0 do\n  @moduledoc """\n# credo:disable-for-this-file\n"""\nend\n),
          "lib/sample0.ex"
        )

      other = to_source_file("defmodule Sample1 do\nend\n", "lib/sample1.ex")
      exec = Execution.build() |> Execution.put_source_files([heredoc, other])

      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [heredoc, other], [])

      assert [%{line_no: 1}] = ExecutionIssues.get(exec, heredoc)
      assert ExecutionIssues.get(exec, other) == []
    end

    test "the directive text inside a string literal does not disable the file" do
      quoted =
        to_source_file(
          "defmodule Sample0 do\n  @doc \"credo:disable-for-this-file\"\n  def a, do: 1\nend\n",
          "lib/sample0.ex"
        )

      other = to_source_file("defmodule Sample1 do\nend\n", "lib/sample1.ex")
      exec = Execution.build() |> Execution.put_source_files([quoted, other])

      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [quoted, other], [])

      assert [%{line_no: 1}] = ExecutionIssues.get(exec, quoted)
      assert ExecutionIssues.get(exec, other) == []
    end

    test "no source file, no issue" do
      exec = Execution.build()
      assert :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [], [])
    end

    test "the explain text says what to list" do
      assert NoReadInBroadcastHandler.explanations()[:check] =~
               "list only messages that carry data; never list `{event, ids}` pings"
    end

    test "explanation describes the config comments as Credo reads them" do
      text = NoReadInBroadcastHandler.explanations()[:check]
      assert text =~ "naming this check"
      refute text =~ "without a `credo:disable-for-this-file` comment"
    end
  end

  describe "allow: and the configured-call message" do
    # The case's own `forbidden:`/`allow:` come first, so they win over `@params`
    # (`Params.get` takes the first value of a key).
    defp check(code, extra),
      do:
        code
        |> in_app()
        |> run_check(NoReadInBroadcastHandler, extra ++ [placeholders: :allow] ++ @params)

    @sessions_handler """
    defmodule SampleLive do
      def handle_info({:entry_events, id}, socket),
        do: {:noreply, assign(socket, state: MyApp.Sessions.get_state(id))}
    end
    """

    test "a call a forbidden: pattern matches is reported as configured, not as a database read" do
      @sessions_handler
      |> check(forbidden: ["MyApp.*.get_*"])
      |> assert_issue(fn issue ->
        assert issue.message =~ "reaches MyApp.Sessions.get_state"
        assert issue.message =~ "configured as forbidden (`forbidden:`)"
        assert issue.message =~ "goes into `allow:`"
        refute issue.message =~ "must not read the database"
      end)
    end

    test "a call allow: names is not reported" do
      @sessions_handler
      |> check(forbidden: ["MyApp.*.get_*"], allow: ["MyApp.Sessions.get_state"])
      |> refute_issues()
    end

    test "a prefix in allow: exempts its calls; another forbidden call is still reported" do
      """
      defmodule SampleLive do
        def handle_info({:entry_events, id}, socket) do
          state = MyApp.Sessions.get_state(id)
          rows = MyApp.Repo.all(id)
          {:noreply, assign(socket, state: state, rows: rows)}
        end
      end
      """
      |> check(forbidden: ["MyApp.*.get_*", "MyApp.Repo.*"], allow: ["MyApp.Sessions.get_*"])
      |> assert_issue(fn issue ->
        assert issue.line_no == 4
        assert issue.message =~ "reaches MyApp.Repo.all,"
        refute issue.message =~ "get_state"
      end)
    end

    test "without allow:, a broadcast-read-ok marker on the call line exempts the call" do
      """
      defmodule SampleLive do
        def handle_info({:entry_events, id}, socket),
          do: {:noreply, assign(socket, state: MyApp.Sessions.get_state(id))} # broadcast-read-ok: cached state
      end
      """
      |> check(forbidden: ["MyApp.*.get_*"])
      |> refute_issues()
    end

    test "with remote_depth:, an allowed call is followed like any other call" do
      live =
        to_source_file(
          """
          defmodule SampleLive do
            def handle_info({:entry_events, id}, socket),
              do: {:noreply, assign(socket, state: MyApp.Sessions.get_state(id))}
          end
          """,
          "lib/sample_live.ex"
        )

      sessions =
        to_source_file(
          """
          defmodule MyApp.Sessions do
            def get_state(id), do: MyApp.Repo.all(id)
          end
          """,
          "lib/sessions.ex"
        )

      [live, sessions]
      |> run_check(
        NoReadInBroadcastHandler,
        [
          forbidden: ["MyApp.*.get_*", "MyApp.Repo.*"],
          allow: ["MyApp.Sessions.get_state"],
          remote_depth: 1,
          placeholders: :allow
        ] ++ @params
      )
      |> assert_issue(fn issue ->
        assert issue.filename == "lib/sample_live.ex"
        assert issue.message =~ "MyApp.Repo.all"
      end)
    end

    test "allow: has a params explanation" do
      text = NoReadInBroadcastHandler.explanations()[:params][:allow]
      assert text =~ "forbidden:"
      assert text =~ "read no database"
    end
  end

  describe "a call a forbidden: pattern names is followed to the database" do
    @desk_live """
    defmodule MyAppWeb.DeskLive do
      alias MyApp.Desks

      def handle_info({:entry_events, id}, socket),
        do: {:noreply, assign(socket, desk: Desks.get_desk(id))}
    end
    """

    # The issues of `MyAppWeb.DeskLive` with `MyApp.Desks` holding `desks`, over the whole run.
    defp desk_issues(desks, extra \\ [], live \\ @desk_live) do
      live = to_source_file(live, "lib/my_app_web/desk_live.ex")
      desks = to_source_file("defmodule MyApp.Desks do\n#{desks}\nend\n", "lib/desks.ex")

      store =
        to_source_file(
          """
          defmodule MyApp.Desks.Store do
            alias MyApp.Repo
            def row(id), do: one(id)
            defp one(id), do: Repo.one(id)
          end
          """,
          "lib/store.ex"
        )

      # the context lies outside the check's `files:`
      exec = Execution.build() |> Execution.put_source_files([live, desks, store])

      params =
        extra ++
          [
            forbidden: ["MyApp.Repo.*", "MyApp.*.get_*"],
            messages: [:entry_events],
            placeholders: :allow
          ]

      :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [live], params)
      ExecutionIssues.get(exec, live)
    end

    test "a getter that reaches the repo stays a hit, also through another module" do
      for desks <- [
            "  def get_desk(id), do: MyApp.Repo.get(Desk, id)",
            "  def get_desk(id), do: MyApp.Desks.Store.row(id)",
            "  defdelegate get_desk(id), to: MyApp.Desks.Store, as: :row",
            "  def get_desk(id), do: if(cached?(id), do: id, else: MyApp.Desks.Store.row(id))",
            "  import MyApp.Desks.Store\n  def get_desk(id), do: row(id)",
            "  import MyApp.Desks.Store, only: [row: 1]\n  def get_desk(id), do: row(id)"
          ] do
        assert [issue] = desk_issues(desks), desks
        assert issue.line_no == 5
        assert issue.message =~ "reaches MyApp.Desks.get_desk,"
      end
    end

    test "a getter of process, cache, storage or struct state is no hit" do
      for desks <- [
            "  def get_desk(id), do: GenServer.call(MyApp.DeskServer, {:get, id})",
            "  def get_desk(id), do: :ets.lookup(:desks, id)",
            "  def get_desk(id), do: File.read!(id)",
            "  def get_desk(id), do: Application.get_env(:my_app, id)",
            "  def get_desk(desk), do: Map.fetch!(desk, :drawer)"
          ],
          depth <- [0, 3] do
        assert desk_issues(desks, remote_depth: depth) == [], desks
      end
    end

    test "a getter the check cannot read through is no hit" do
      assert desk_issues("  def get_desk(id), do: adapter().get_desk(id)") == []
      assert desk_issues("  use MyApp.Lookups") == []
    end

    test "a hit names only the calls that reach the database" do
      live = """
      defmodule MyAppWeb.DeskLive do
        alias MyApp.Desks
        def handle_info({:entry_events, id}, socket), do: {:noreply, load(socket, id)}
        defp load(socket, id), do: assign(socket, a: Desks.get_desk(id), b: Desks.get_lamp(id))
      end
      """

      desks = """
        def get_desk(id), do: MyApp.Repo.get(Desk, id)
        def get_lamp(id), do: Agent.get(MyApp.Lamps, & &1[id])
      """

      assert [issue] = desk_issues(desks, [], live)
      assert issue.message =~ "reaches MyApp.Desks.get_desk,"
      refute issue.message =~ "get_lamp"
    end

    test "a repo of the project is known by its name, however it is built" do
      live = String.replace(@desk_live, "Desks.get_desk(id)", "MyApp.Repo.get(Desk, id)")

      for repo <- [
            "use Fly.Repo, local_repo: MyApp.Repo.Local",
            "use MyApp.RepoBase",
            "use Ecto.Repo, otp_app: :my_app\n def get(q, id), do: super(q, id)",
            "def get(q, id), do: replica().get(q, id)"
          ] do
        desks =
          "  def get_desk(id), do: MyApp.Repo.get(Desk, id)\nend\ndefmodule MyApp.Repo do\n #{repo}"

        assert [_] = desk_issues(desks), repo
        assert [_] = desk_issues(desks, [], live), repo
      end
    end

    test "an own function of a repo is followed, and what a repo answers itself is no read" do
      for {fun, hits} <- [{"tenant", 0}, {"newest", 1}, {"in_transaction?", 0}] do
        desks = """
          def get_desk(id), do: MyApp.Repo.#{fun}(id)
        end
        defmodule MyApp.Repo do
          use Ecto.Repo, otp_app: :my_app
          def tenant(id), do: {:tenant, id}
          def newest(id), do: one(id)
        """

        assert length(desk_issues(desks)) == hits, fun
      end
    end

    test "a module that only ends in Repo is followed like any other" do
      desks = """
        def get_desk(id), do: MyApp.GitRepo.get(id)
      end
      defmodule MyApp.GitRepo do
        def get(id), do: File.read!(id)
      """

      assert desk_issues(desks) == []
    end

    test "outside the run only a repo is known, by its name" do
      elsewhere = String.replace(@desk_live, "Desks", "Elsewhere")
      assert desk_issues("", [], elsewhere) == []

      repo =
        String.replace(@desk_live, "Desks.get_desk", "Repo.get")
        |> String.replace("Desks", "Repo")

      assert [issue] = desk_issues("", [], repo)
      assert issue.message =~ "reaches MyApp.Repo.get,"
    end

    test "a protocol of the project, whose implementations are not followed, is no hit" do
      desks = """
        defprotocol Drawer do
          def get_drawer(desk)
        end

        def get_desk(desk), do: MyApp.Desks.Drawer.get_drawer(desk)
      """

      assert desk_issues(desks, remote_depth: 3) == []
    end

    test "the marker and allow: still exempt a call that reaches the database" do
      desks = "  def get_desk(id), do: MyApp.Repo.get(Desk, id)"
      assert desk_issues(desks, allow: ["MyApp.Desks.get_desk"]) == []

      marked = String.replace(@desk_live, "(id))}", "(id))} # broadcast-read-ok: once a day")
      assert desk_issues(desks, [], marked) == []
    end
  end

  describe "a derive module is matched by its full name" do
    defp derive_source(name) do
      """
      defmodule MyAppWeb.NoteLive do
        defmodule #{name} do
          def derive(socket), do: Map.put(socket, :e, MyApp.Notes.list_entries(socket.note))
        end
      end
      """
    end

    test "nested, with a plain and a `__MODULE__`-led name" do
      for name <- ["ReferenceDerived", "__MODULE__.ReferenceDerived"],
          do: name |> derive_source() |> check() |> assert_issue()
    end

    test "a name that cannot be known matches nothing" do
      "unquote(name)" |> derive_source() |> check() |> refute_issues()
    end
  end

  describe "a message the module sends to itself is no broadcast" do
    defp handlers(body, publisher \\ "") do
      module =
        "defmodule Sample do\n  alias MyApp.Notes\n" <>
          body <>
          "\n  def handle_info({:entry_events, id}, s), do: {:noreply, assign(s, n: Notes.get_note!(id))}\nend\n"

      [module, publisher, @contexts]
      |> Enum.reject(&(&1 == ""))
      |> to_source_files()
      |> run_check(NoReadInBroadcastHandler, [placeholders: :allow] ++ @params)
      |> length()
    end

    for send <- [
          "send(self(), {:entry_events, id})",
          "Kernel.send(self(), {:entry_events, id})",
          "self() |> send({:entry_events, id})",
          "Process.send(self(), {:entry_events, id}, [])",
          "Process.send_after(self(), {:entry_events, id}, 100)",
          "Process.send_after(self(), {:entry_events, id, :x}, 100, abs: true)"
        ] do
      test "exempts #{send}" do
        assert handlers("  def later(id), do: #{unquote(send)}") == 0
      end
    end

    test "a send to another process, or of another tag, exempts nothing" do
      assert handlers("  def later(pid, id), do: send(pid, {:entry_events, id})") == 1

      assert handlers("  def later(p, id), do: Process.send_after(p, {:entry_events, id}, 1)") ==
               1

      assert handlers("  def later(id), do: register(self(), {:entry_events, id})") == 1
      assert handlers("  def later(id), do: send(self(), {:clock_tick, id})") == 1
      assert handlers("  def later(msg), do: send(self(), msg)") == 1
    end

    test "a send inside a ~H template counts" do
      body = ~S'''
        def render(assigns) do
          ~H"""
          <.form on_save={fn id -> send(self(), {:entry_events, id}) end} />
          """
        end
      '''

      assert handlers(body) == 0
    end

    test "a tag that is also broadcast, here or in another file of the run, stays a hit" do
      self_send = "  def later(id), do: send(self(), {:entry_events, id})"

      for call <- [
            "Phoenix.PubSub.broadcast(P, \"t\", {:entry_events, id})",
            "{:entry_events, id} |> broadcast()",
            "broadcast_from!(self(), \"t\", {:entry_events, id})"
          ] do
        assert handlers(self_send <> "\n  def publish(id), do: #{call}") == 1
      end

      publisher =
        "defmodule Publisher do\n  def publish(id), do: PubSub.broadcast(P, \"t\", {:entry_events, id})\nend\n"

      assert handlers(self_send, publisher) == 1
    end

    test "a publisher outside the check's files: still counts" do
      live =
        to_source_file("""
        defmodule Sample do
          def later(id), do: send(self(), {:entry_events, id})
          def handle_info({:entry_events, id}, s), do: {:noreply, MyApp.Repo.get!(Note, id)}
        end
        """)

      publisher =
        to_source_file("""
        defmodule Publisher do
          def publish(id), do: PubSub.broadcast(P, "t", {:entry_events, id})
        end
        """)

      exec = Execution.build() |> Execution.put_source_files([live, publisher])
      params = [placeholders: :allow] ++ @params
      :ok = NoReadInBroadcastHandler.run_on_all_source_files(exec, [live], params)

      assert [_] = ExecutionIssues.get(exec, live)
    end

    test "a one-file run/2 (the hook) sees the file's own broadcast" do
      file =
        to_source_file("""
        defmodule Sample do
          def later(id), do: send(self(), {:entry_events, id})
          def publish(id), do: PubSub.broadcast(P, "t", {:entry_events, id})
          def handle_info({:entry_events, id}, s), do: {:noreply, MyApp.Repo.get!(Note, id)}
        end
        """)

      assert [_] = NoReadInBroadcastHandler.run(file, [placeholders: :allow] ++ @params)
    end

    test "honours broadcast-read-ok on a tag that stays a hit" do
      """
      defmodule Sample do
        def later, do: send(self(), :clock_tick)
        # broadcast-read-ok: the tick is shared
        def handle_info({:entry_events, id}, s), do: {:noreply, MyApp.Notes.get_note!(id)}
      end
      """
      |> check()
      |> refute_issues()
    end
  end
end

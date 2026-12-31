Code.require_file("../fixtures/zurich_only.ex.txt", __DIR__)

defmodule Mix.Tasks.Buenzli.GenTest do
  @moduledoc """
  The generators and the guardrail checks must agree: generated code passes every
  guardrail check in scope (`config.credo.exs.example`) with zero issues.
  """
  use Credo.Test.Case, async: false

  alias Mix.Tasks.Buenzli.Gen.ContextWrite
  alias Mix.Tasks.Buenzli.Gen.Form
  alias Mix.Tasks.Buenzli.Gen.LiveList
  alias Mix.Tasks.Buenzli.Gen.LocalTime

  alias Buenzli.CredoConfig
  alias Phoenix.HTML.Safe

  # The guardrail checks with the example scopes and params, and the advisory checks the
  # generators also promise to pass.
  @web %{included: ["lib/my_app_web/"]}
  @checks CredoConfig.checks("config.credo.exs.example") ++
            [
              {Buenzli.Credo.SwallowedChangesetError, [context_prefix: "MyApp.", files: @web]},
              {Buenzli.Credo.NoReadInBroadcastHandler,
               [messages: [:entry_events, :clock_tick, :user_seen], files: @web]}
            ]

  setup do
    dir = Path.join(System.tmp_dir!(), "buenzli_gen_#{System.unique_integer([:positive])}")
    on_exit(fn -> File.rm_rf!(dir) end)
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    %{dir: dir}
  end

  defp assert_clean(dir, written \\ 2) do
    files = Path.wildcard(Path.join(dir, "**/*.{ex,exs}"))
    assert length(files) == written
    assert length(@checks) >= 20

    for file <- files,
        {check, params} <- @checks,
        CredoConfig.in_scope?(Path.relative_to(file, dir), params[:files]) do
      source = File.read!(file)
      assert {:ok, _} = Code.string_to_quoted(source), "#{file} does not parse"

      source
      |> to_source_file(file)
      # the example config's `MyApp` values are the generators' own names here
      |> run_check(check, params |> Keyword.delete(:files) |> Keyword.put(:placeholders, :allow))
      |> refute_issues()
    end
  end

  test "buenzli.gen.live_list output passes the guardrail checks", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))

    assert File.read!(Path.join(dir, "lib/my_app_web/live/note_live/index.ex")) =~
             "stream(:notes, rows, reset: true)"

    assert_clean(dir)
  end

  test "buenzli.gen.live_list --edit output passes the guardrail checks", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --edit /notes --path #{dir}))
    assert File.exists?(Path.join(dir, "lib/my_app_web/live/note_live/index/editor.ex"))
    assert_clean(dir, 3)
  end

  test "buenzli.gen.live_list calls the shared helper and writes no private copy", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))
    source = File.read!(Path.join(dir, "lib/my_app_web/live/note_live/index.ex"))

    assert source =~
             "def handle_info(message, socket), do: MyApp.Messages.ignore(message, socket)"

    refute source =~ "defp ignore"
    refute source =~ "Logger"
  end

  test "buenzli.gen.live_list prints the shared helper, and it passes the checks", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))
    assert_received {:mix_shell, :info, ["\nThe catch-all" <> _ = text]}
    [_, helper] = String.split(text, "with --helper:\n")
    File.write!(Path.join(dir, "lib/helper.ex"), Code.format_string!(helper))

    assert_clean(dir, 3)
    assert helper =~ "defmodule MyApp.Messages do"
    assert helper =~ "def ignore(message, socket)"
  end

  # Credo's own checks that a new project runs too (its default config); a finding in generated
  # code would be in no baseline.
  test "the output passes Credo's own checks, whatever the names sort like", %{dir: dir} do
    for {app, n} <- Enum.with_index(["Acme", "Zoo"]), root = Path.join(dir, "#{n}") do
      LiveList.run(~w(#{app}Web.NoteLive.Index #{app}.Notes notes --edit /notes --path #{root}))
      Form.run(~w(#{app}Web.NoteLive.Edit #{app}.Notes note --path #{root}))
      ContextWrite.run(~w(#{app}.Notes.Archive archive_note --path #{root}))
      LocalTime.run(~w(#{app}.LocalTime --path #{root}))
    end

    {%{configs: [config]}, _} = Code.eval_file("deps/credo/.credo.exs")
    checks = for {check, params} <- config.checks.enabled, is_list(params), do: {check, params}
    assert length(checks) > 50

    for file <- Path.wildcard(Path.join(dir, "**/*.{ex,exs}")), {check, params} <- checks do
      file |> File.read!() |> to_source_file(file) |> run_check(check, params) |> refute_issues()
    end
  end

  test "buenzli.gen.live_list --helper names the shared helper", %{dir: dir} do
    LiveList.run(
      ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir} --helper MyApp.Strays.drop)
    )

    source = File.read!(Path.join(dir, "lib/my_app_web/live/note_live/index.ex"))
    assert source =~ "do: MyApp.Strays.drop(message, socket)"

    check = Buenzli.Credo.HandleInfoCatchAllViaHelper
    assert [_] = source |> to_source_file() |> run_check(check, placeholders: :allow)

    source
    |> to_source_file()
    |> run_check(check, helper: {MyApp.Strays, :drop}, placeholders: :allow)
    |> refute_issues()
  end

  test "buenzli.gen.form output passes the guardrail checks", %{dir: dir} do
    Form.run(~w(MyAppWeb.NoteLive.Edit MyApp.Notes note --path #{dir}))

    assert File.read!(Path.join(dir, "lib/my_app_web/live/note_live/edit.ex")) =~
             "{:error, %Changeset{} = changeset}"

    assert_clean(dir)
  end

  test "buenzli.gen.context_write output passes the guardrail checks", %{dir: dir} do
    ContextWrite.run(~w(MyApp.Notes.Archive archive_note --path #{dir}))
    assert File.read!(Path.join(dir, "lib/my_app/notes/archive.ex")) =~ "Repo.transact(fn ->"
    assert_clean(dir)
  end

  test "buenzli.gen.local_time output passes the guardrail checks", %{dir: dir} do
    LocalTime.run(~w(MyApp.LocalTime --path #{dir}))
    assert_clean(dir)
  end

  describe "local time" do
    @zone "Europe/Zurich"
    @range {~U[2025-12-31 23:00:00Z], ~U[2026-12-31 23:00:00Z]}

    setup do
      before = Calendar.get_time_zone_database()
      Calendar.put_time_zone_database(Buenzli.Test.ZurichOnly)
      on_exit(fn -> Calendar.put_time_zone_database(before) end)
    end

    defp local_time(dir, args \\ []) do
      LocalTime.run(~w(GenApp.LocalTime --path #{dir}) ++ args)
      [file] = Path.wildcard(Path.join(dir, "lib/**/*.ex"))
      [{module, _}] = Code.compile_file(file)
      on_exit(fn -> for f <- [:purge, :delete, :purge], do: apply(:code, f, [module]) end)
      module
    end

    test "reads a typed time in the zone and writes it back", %{dir: dir} do
      time = local_time(dir)

      for {text, utc} <- [
            {"28.12.2026 21:01", ~U[2026-12-28 20:01:00Z]},
            {" 1.7.2026  9:05 ", ~U[2026-07-01 07:05:00Z]},
            # 02:30 comes twice on this day: the first one
            {"25.10.2026 02:30", ~U[2026-10-25 00:30:00Z]}
          ] do
        assert {text, time.parse(text, @zone, @range)} == {text, {:ok, utc}}
        assert {:ok, ^utc} = utc |> time.format(@zone) |> time.parse(@zone, @range)
      end

      assert time.format(~U[2026-07-01 07:05:00Z], @zone) == "01.07.2026 09:05"
    end

    test "says why a text is refused, and what it read", %{dir: dir} do
      time = local_time(dir)

      for {text, reason} <- [
            {"", :unreadable},
            {"28.12.2026", :unreadable},
            {"31.02.2026 10:00", :unreadable},
            {"28.12.2026 24:00", :unreadable},
            {"28.12.26 10:00", :unreadable},
            {"28.12.2026 10:00 x", :unreadable},
            {"28.12.2026 10:00\n", nil},
            {"29.03.2026 02:30", :skipped},
            {"28.12.0206 21:01", {:out_of_range, ~D[0206-12-28]}},
            {"01.01.2027 00:00", {:out_of_range, ~D[2027-01-01]}}
          ] do
        result = time.parse(text, @zone, @range)

        if reason,
          do: assert({text, result} == {text, {:error, reason}}),
          else: assert({:ok, _} = result)
      end

      # the last minute before the end is in, the first instant is in
      assert {:ok, _} = time.parse("31.12.2026 23:59", @zone, @range)
      assert {:ok, _} = time.parse("01.01.2026 00:00", @zone, @range)
    end

    test "the other order of the date, chosen once for the app", %{dir: dir} do
      time = local_time(dir, ~w(--order ymd))
      assert time.format(~U[2026-07-01 07:05:00Z], @zone) == "2026-07-01 09:05"
      assert {:ok, ~U[2026-07-01 07:05:00Z]} = time.parse("2026-07-01 09:05", @zone, @range)
      # what a browser sends for <input type="datetime-local">
      assert {:ok, ~U[2026-07-01 07:05:00Z]} = time.parse("2026-07-01T09:05", @zone, @range)
      assert {:error, :unreadable} = time.parse("01.07.2026 09:05", @zone, @range)
    end

    test "a zone nobody knows is a fault of the settings", %{dir: dir} do
      time = local_time(dir)

      assert_raise ArgumentError, ~r|"Europe/Zurihc"|, fn ->
        time.parse("28.12.2026 10:00", "Europe/Zurihc", @range)
      end
    end

    test "a day is the day of the zone, also when the clock changes", %{dir: dir} do
      time = local_time(dir)
      # 00:30 in Zurich, still the day before in UTC
      assert time.day(~U[2026-06-30 22:30:00Z], @zone) == ~D[2026-07-01]

      assert time.day_bounds(~D[2026-07-01], @zone) ==
               {~U[2026-06-30 22:00:00Z], ~U[2026-07-01 22:00:00Z]}

      for {day, hours} <- [{~D[2026-03-29], 23}, {~D[2026-10-25], 25}, {~D[2026-12-28], 24}] do
        {from, to} = time.day_bounds(day, @zone)
        assert {day, DateTime.diff(to, from, :hour)} == {day, hours}
      end
    end
  end

  describe "scope" do
    @app_fixture Path.expand("../fixtures/scoped_app.ex.txt", __DIR__)

    # Every generator, with arguments that fit the fixture app.
    @runs [
      {ContextWrite, ~w(GenApp.Notes.Archive archive_note)},
      {Form, ~w(GenAppWeb.NoteLive.Edit GenApp.Notes note)},
      {LiveList, ~w(GenAppWeb.NoteLive.Index GenApp.Notes notes)},
      {LiveList, ~w(GenAppWeb.NoteLive.Rows GenApp.Notes notes --edit /notes)},
      {LocalTime, ~w(GenApp.LocalTime)}
    ]

    defp generate_all(dir) do
      for {mod, args} <- @runs, do: mod.run(args ++ ["--path", dir])
      Path.wildcard(Path.join(dir, "{lib,test}/**/*.{ex,exs}"))
    end

    # Compiles the fixture app and the generated files together (so the compiler checks the
    # calls between them) and unloads the modules after the test.
    defp compile_with_app!(files, dir) do
      ebin = Path.join(dir, "ebin")
      File.mkdir_p!(ebin)
      Code.prepend_path(ebin)

      {:ok, modules, warnings} =
        Kernel.ParallelCompiler.compile_to_path([@app_fixture | files], ebin,
          return_diagnostics: true
        )

      on_exit(fn ->
        Code.delete_path(ebin)
        for mod <- modules, do: {:code.purge(mod), :code.delete(mod), :code.purge(mod)}
      end)

      warnings.compile_warnings ++ warnings.runtime_warnings
    end

    # The modules below exist only after compile_with_app!/2, so their names are built here:
    # the compiler of this file does not know them.
    defp scope, do: Module.concat(GenApp, AccountsFixtures).user_scope_fixture()

    defp socket do
      %Phoenix.LiveView.Socket{
        assigns: %{__changed__: %{}, flash: %{}, current_scope: scope()},
        transport_pid: self(),
        private: %{live_temp: %{}, lifecycle: %Phoenix.LiveView.Lifecycle{}}
      }
    end

    test "every generator is in the runs below" do
      tasks =
        for path <- Path.wildcard("lib/mix/tasks/buenzli.gen.*.ex"),
            name = path |> Path.basename(".ex") |> String.replace_prefix("buenzli.gen.", ""),
            name != "common",
            do: Module.concat(Mix.Tasks.Buenzli.Gen, Macro.camelize(name))

      assert Enum.sort(tasks) == @runs |> Enum.map(&elem(&1, 0)) |> Enum.uniq() |> Enum.sort()
    end

    test "the output compiles without a warning in an app with phx.gen.live's context",
         %{dir: dir} do
      files = generate_all(dir)
      assert length(files) == 11
      assert compile_with_app!(files, dir) == []
    end

    test "the context write hands the scope and each result to the next step", %{dir: dir} do
      ContextWrite.run(~w(GenApp.Notes.Archive archive_note --path #{dir}))
      [file] = Path.wildcard(Path.join(dir, "lib/**/*.ex"))

      # A first step that changes its input: only then do `attrs` and `first` differ.
      stub = "defp step_one(%Scope{} = _scope, attrs), do: {:ok, attrs}"
      source = File.read!(file)
      assert source =~ stub
      changed = String.replace(stub, "{:ok, attrs}", ~s|{:ok, Map.put(attrs, "step", 1)}|)
      File.write!(file, String.replace(source, stub, changed))
      assert compile_with_app!([file], dir) == []

      attrs = %{"title" => "a"}
      first = %{"title" => "a", "step" => 1}

      assert Module.concat(GenApp, Notes.Archive).archive_note(scope(), attrs) ==
               {:ok, %{first: first, second: first}}
    end

    test "the form validates and saves the record with the params", %{dir: dir} do
      Form.run(~w(GenAppWeb.NoteLive.Edit GenApp.Notes note --path #{dir}))
      assert compile_with_app!(Path.wildcard(Path.join(dir, "lib/**/*.ex")), dir) == []
      live = Module.concat(GenAppWeb, NoteLive.Edit)

      {:ok, socket} = live.mount(%{"id" => 7}, %{}, socket())
      note = socket.assigns.note
      assert %{id: 7, title: nil, user_id: 1} = note
      assert %{data: ^note, params: params, action: nil} = socket.assigns.form
      assert params == %{}

      typed = %{"title" => "typed"}
      {:noreply, validated} = live.handle_event("validate", %{"note" => typed}, socket)
      assert validated.assigns.note == note
      assert %{data: ^note, params: ^typed, action: :validate} = validated.assigns.form

      {:noreply, saved} = live.handle_event("save", %{"note" => typed}, validated)
      saved_note = %{note | title: "typed", lock_version: 4}
      assert saved.assigns.note == saved_note
      assert %{data: ^saved_note, action: nil} = saved.assigns.form
      assert saved.assigns.flash == %{"info" => "Saved."}

      empty = %{"title" => ""}
      {:noreply, refused} = live.handle_event("save", %{"note" => empty}, socket)
      assert refused.assigns.note == note
      assert %{params: ^empty, action: :validate, errors: [title: _]} = refused.assigns.form
      assert refused.assigns.flash == %{}
    end

    # LV-22: after a reconnect the view holds the newest row, and the browser sends the text and the
    # version it drew before. The version of the form decides, so nobody's change is overwritten.
    test "a form drawn before another user's change is refused and keeps its text", %{dir: dir} do
      Form.run(~w(GenAppWeb.NoteLive.Edit GenApp.Notes note --path #{dir}))
      assert compile_with_app!(Path.wildcard(Path.join(dir, "lib/**/*.ex")), dir) == []
      live = Module.concat(GenAppWeb, NoteLive.Edit)
      {:ok, socket} = live.mount(%{"id" => 7}, %{}, socket())
      html = &(&1.assigns |> live.render() |> Safe.to_iodata() |> to_string())

      assert html.(socket) =~ ~s|<input type="hidden" name="note[lock_version]" value="3">|
      refute html.(socket) =~ "note-stale"

      typed = %{"title" => "typed", "lock_version" => "2"}
      {:noreply, recovered} = live.handle_event("validate", %{"note" => typed}, socket)
      assert html.(recovered) =~ ~s|<input type="hidden" name="note[lock_version]" value="2">|

      {:noreply, refused} = live.handle_event("save", %{"note" => typed}, recovered)
      assert refused.assigns.note.title == nil
      assert refused.assigns.form.params == typed
      assert html.(refused) =~ ~s|id="note-stale"|
      assert html.(refused) =~ ~s|<input type="hidden" name="note[lock_version]" value="2">|

      # the message stays while the user types on, until the row is loaded again
      {:noreply, typed_on} = live.handle_event("validate", %{"note" => typed}, refused)
      assert html.(typed_on) =~ ~s|id="note-stale"|

      {:noreply, reloaded} = live.handle_event("reload", %{}, typed_on)
      assert reloaded.assigns.form.params == %{}
      assert html.(reloaded) =~ ~s|<input type="hidden" name="note[lock_version]" value="3">|
      refute html.(reloaded) =~ "note-stale"
    end

    test "every generated context call, context function and step takes the scope first", %{
      dir: dir
    } do
      calls =
        for file <- generate_all(dir),
            {name, first} <- file |> File.read!() |> Code.string_to_quoted!() |> context_calls(),
            do: {name, Macro.to_string(first)}

      assert calls |> Enum.map(&elem(&1, 0)) |> Enum.uniq() |> Enum.sort() ==
               ~w(archive_note change_note get_note! list_notes step_one step_two
                  subscribe_notes update_note)a

      scopes = [
        "socket.assigns.current_scope",
        "user_scope_fixture()",
        "%Scope{} = scope",
        # the calls and the heads of the steps
        "scope",
        "%Scope{} = _scope"
      ]

      assert Enum.reject(calls, fn {_name, first} -> first in scopes end) == []
    end

    # The first argument of each call on the context (`Notes.f(...)`, `Archive.f(...)`) and of
    # the head of the context function `gen.context_write` writes, and of each call and head of
    # its steps.
    defp context_calls(ast) do
      {_, calls} =
        Macro.prewalk(ast, [], fn
          {{:., _, [{:__aliases__, _, [mod]}, fun]}, _, args} = node, acc
          when mod in [:Notes, :Archive] ->
            {node, [{fun, List.first(args)} | acc]}

          {:def, _, [{:when, _, [{:archive_note, _, args} | _]} | _]} = node, acc ->
            {node, [{:archive_note, hd(args)} | acc]}

          {step, _, [first | _]} = node, acc when step in [:step_one, :step_two] ->
            {node, [{step, first} | acc]}

          node, acc ->
            {node, acc}
        end)

      calls
    end

    test "the list subscribes with the scope and applies phx.gen.live's messages",
         %{dir: dir} do
      LiveList.run(~w(GenAppWeb.NoteLive.Index GenApp.Notes notes --path #{dir}))
      assert compile_with_app!(Path.wildcard(Path.join(dir, "lib/**/*.ex")), dir) == []
      live = Module.concat(GenAppWeb, NoteLive.Index)
      count = fn socket -> socket.assigns.note_count end

      {:ok, socket} = live.mount(%{}, %{}, socket())
      assert_received {:subscribed, 1}
      {:noreply, socket} = live.handle_params(%{}, "/notes", socket)
      assert count.(socket) == 1

      # {message, count, rows inserted, dom ids deleted}; a row the list already holds
      # (created between subscribe and read) counts once
      for {message, want, inserts, deletes} <- [
            {{:created, %{id: 1}}, 1, [%{id: 1}], []},
            {{:created, %{id: 2}}, 2, [%{id: 2}], []},
            {{:updated, %{id: 1}}, 1, [%{id: 1}], []},
            {{:deleted, %{id: 1}}, 0, [], ["notes-1"]},
            {{:deleted, %{id: 9}}, 1, [], ["notes-9"]},
            {:stray, 1, [], []}
          ] do
        {:noreply, after_message} = live.handle_info(message, socket)

        assert {message, count.(after_message), stream_ops(socket, after_message)} ==
                 {message, want, {inserts, deletes}}
      end

      # the message the generated test sends is one the view handles as a new row
      {:noreply, after_message} = live.handle_info(sent_message(dir), socket)
      assert stream_ops(socket, after_message) == {[%{id: 1}], []}
    end

    defp editable_list(dir) do
      LiveList.run(~w(GenAppWeb.NoteLive.Index GenApp.Notes notes --edit /notes --path #{dir}))
      assert compile_with_app!(Path.wildcard(Path.join(dir, "lib/**/*.ex")), dir) == []
      live = Module.concat(GenAppWeb, NoteLive.Index)
      {live, Module.concat(live, Editor)}
    end

    defp editor_socket, do: update_in(socket().assigns, &Map.put(&1, :myself, nil))

    defp opened(live, ids) do
      {:ok, socket} = live.mount(%{}, %{}, socket())
      {:noreply, socket} = live.handle_params(%{"edit" => ids}, "/notes", socket)
      socket
    end

    defp patched_to(socket) do
      {:live, :patch, %{to: to}} = socket.redirected
      URI.decode(to)
    end

    test "the open rows stand in the URL, and only rows of the list open", %{dir: dir} do
      {live, _editor} = editable_list(dir)

      assert opened(live, ["1"]).assigns.open == MapSet.new([1])

      for junk <- [["9"], ["x", %{"a" => "1"}], %{"0" => "1"}, "", nil] do
        assert {junk, opened(live, junk).assigns.open} == {junk, MapSet.new()}
      end

      {:noreply, asked} = live.handle_event("edit", %{"id" => 1}, opened(live, []))
      assert patched_to(asked) == "/notes?edit[]=1"
      # "Back" leaves the page: opening a row is no step of its own
      assert {:live, :patch, %{kind: :replace}} = asked.redirected
    end

    test "opening a row keeps the other params of the URL", %{dir: dir} do
      {live, editor} = editable_list(dir)
      {:ok, socket} = live.mount(%{}, %{}, socket())
      params = %{"q" => "some", "edit" => ["9"]}
      {:noreply, socket} = live.handle_params(params, "/notes", socket)

      {:noreply, asked} = live.handle_event("edit", %{"id" => 1}, socket)
      assert patched_to(asked) == "/notes?edit[]=1&q=some"
      {:noreply, closed} = live.handle_info({editor, :closed, %{id: 1}, false}, socket)
      assert patched_to(closed) == "/notes?q=some"
    end

    test "an open row that is gone after a reconnect is told", %{dir: dir} do
      {live, _editor} = editable_list(dir)

      for {ids, told?} <- [{["1"], false}, {[], false}, {["9"], true}, {["1", "9"], true}] do
        assert {ids, opened(live, ids).assigns.flash != %{}} == {ids, told?}
      end
    end

    test "a row deleted while it is open stays until its editor is closed", %{dir: dir} do
      {live, editor} = editable_list(dir)
      socket = opened(live, ["1"])
      row = %{id: 1}

      {:noreply, later} = live.handle_info({:deleted, row}, socket)
      assert stream_ops(socket, later) == {[], []}
      assert later.assigns.note_count == 0
      assert_received {:phoenix, :send_update, {{^editor, "note-editor-1"}, %{gone: true}}}

      {:noreply, closed} = live.handle_info({editor, :closed, row, true}, later)
      assert stream_ops(socket, closed) == {[], ["notes-1"]}
      assert patched_to(closed) == "/notes"

      # a row that is not open goes at once
      closed_list = opened(live, [])
      {:noreply, later} = live.handle_info({:deleted, row}, closed_list)
      assert stream_ops(closed_list, later) == {[], ["notes-1"]}
    end

    # The faults this shape ends: another user's change never redraws the open form, is told at once, and is
    # not overwritten by the first save nor by the second.
    test "the editor keeps the text and its version when the row changes", %{dir: dir} do
      {_live, editor} = editable_list(dir)
      note = struct(Module.concat(GenApp, Notes.Note), id: 1, user_id: 1)
      assigns = %{id: "note-editor-1", row: note, current_scope: scope()}
      html = &(&1.assigns |> editor.render() |> Safe.to_iodata() |> to_string())
      version = &~s|<input type="hidden" name="note[lock_version]" value="#{&1}">|

      {:ok, socket} = editor.update(assigns, editor_socket())
      assert html.(socket) =~ version.(3)
      assert html.(socket) =~ ~s|id="note-editor-1_title"|
      refute html.(socket) =~ "note-editor-1-stale"

      # untouched, only focused: the browser may still show the old text, so the version stays the old one
      {:ok, changed} = editor.update(%{assigns | row: %{note | lock_version: 4}}, socket)
      assert html.(changed) =~ version.(3)
      assert html.(changed) =~ ~s|id="note-editor-1-stale"|

      typed = %{"title" => "typed", "lock_version" => "3"}
      {:noreply, typed_on} = editor.handle_event("validate", %{"note" => typed}, changed)
      {:noreply, refused} = editor.handle_event("save", %{"note" => typed}, typed_on)
      {:noreply, again} = editor.handle_event("save", %{"note" => typed}, refused)

      for later <- [typed_on, refused, again] do
        assert html.(later) =~ version.(3)
        assert html.(later) =~ ~s|id="note-editor-1-stale"|
        assert html.(later) =~ ~s|id="note-editor-1_title"|
        assert later.assigns.form.params == typed
      end

      refute_received {^editor, :closed, _, _}

      {:noreply, reloaded} = editor.handle_event("reload", %{}, again)
      assert reloaded.assigns.form.params == %{}
      refute html.(reloaded) =~ "note-editor-1-stale"
    end

    test "the editor closes after its save, and says when the row is gone", %{dir: dir} do
      {_live, editor} = editable_list(dir)
      note = struct(Module.concat(GenApp, Notes.Note), id: 1, user_id: 1)
      assigns = %{id: "note-editor-1", row: note, current_scope: scope()}
      html = &(&1.assigns |> editor.render() |> Safe.to_iodata() |> to_string())
      {:ok, socket} = editor.update(assigns, editor_socket())

      typed = %{"title" => "typed", "lock_version" => "3"}
      {:noreply, saved} = editor.handle_event("save", %{"note" => typed}, socket)
      assert_received {^editor, :closed, %{title: "typed", lock_version: 4}, false}
      # the view's own message about this save comes before the editor is closed
      {:ok, echoed} = editor.update(%{assigns | row: saved.assigns.row}, saved)
      refute html.(echoed) =~ "note-editor-1-stale"

      {:ok, gone} = editor.update(%{gone: true}, socket)
      assert html.(gone) =~ ~s|id="note-editor-1-gone"|
      refute html.(gone) =~ "note-editor-1-save"

      # Enter still sends the form
      assert {:noreply, ^gone} = editor.handle_event("save", %{"note" => typed}, gone)
      refute_received {^editor, :closed, _, _}
      {:noreply, _} = editor.handle_event("cancel", %{}, gone)
      assert_received {^editor, :closed, %{id: 1}, true}
    end

    test "a reload of a row that nobody said is gone", %{dir: dir} do
      {live, editor} = editable_list(dir)
      # the fixture's context finds no row with this id
      row = struct(Module.concat(GenApp, Notes.Note), id: 404, user_id: 1)
      assigns = %{id: "note-editor-404", row: row, current_scope: scope()}
      {:ok, socket} = editor.update(assigns, editor_socket())
      assert {:noreply, %{assigns: %{gone: true}}} = editor.handle_event("reload", %{}, socket)

      # nor was it counted out of the list
      {:noreply, closed} =
        live.handle_info({editor, :closed, %{id: 1}, true}, opened(live, ["1"]))

      assert closed.assigns.note_count == 0
    end

    test "cancel forgets the text before it closes", %{dir: dir} do
      {_live, editor} = editable_list(dir)
      note = struct(Module.concat(GenApp, Notes.Note), id: 1, user_id: 1)
      assigns = %{id: "note-editor-1", row: note, current_scope: scope()}
      {:ok, socket} = editor.update(assigns, editor_socket())
      {:noreply, typed} = editor.handle_event("validate", %{"note" => %{"title" => "x"}}, socket)
      {:noreply, cancelled} = editor.handle_event("cancel", %{}, typed)
      assert cancelled.assigns.form.params == %{}
    end

    # The rows inserted and the dom ids deleted between two sockets.
    defp stream_ops(before, later) do
      {old, new} = {before.assigns.streams.notes, later.assigns.streams.notes}
      {for({_, _, row, _, _} <- new.inserts -- old.inserts, do: row), new.deletes -- old.deletes}
    end

    # The message in `send(view.pid, message)` of the generated list test, for the row %{id: 1}.
    defp sent_message(dir) do
      ast =
        Path.join(dir, "test/gen_app_web/live/note_live/index_test.exs")
        |> File.read!()
        |> Code.string_to_quoted!()

      [message] = for {:send, _, [_pid, message]} <- Macro.prewalker(ast), do: message
      {message, _} = Code.eval_quoted(message, row: %{id: 1})
      message
    end
  end

  describe "singular name" do
    for {args, want} <- [
          {~w(notes), "note"},
          {~w(access), "acces"},
          {~w(access --singular access), "access"},
          {~w(entries --singular entry), "entry"}
        ] do
      test "#{Enum.join(args, " ")} gives #{want}", %{dir: dir} do
        LiveList.run(~w(MyAppWeb.ItemLive.Index MyApp.Items) ++ unquote(args) ++ ["--path", dir])

        source = File.read!(Path.join(dir, "lib/my_app_web/live/item_live/index.ex"))
        assert source =~ "{@#{unquote(want)}_count}"
        assert_clean(dir)
      end
    end
  end

  test "the output is formatted, whatever the length of the names", %{dir: dir} do
    for name <- ~w(notes blog_posts very_long_configuration_entries) do
      LiveList.run(
        ~w(MyAppWeb.PostLive.Index MyApp.Content #{name} --edit /x --path #{dir}/#{name})
      )

      Form.run(~w(MyAppWeb.PostLive.Edit MyApp.Content #{name} --path #{dir}/#{name}))
    end

    files = Path.wildcard(Path.join(dir, "**/*.{ex,exs}"))
    assert length(files) == 15

    for file <- files do
      source = File.read!(file)
      assert IO.iodata_to_binary([Code.format_string!(source), "\n"]) == source, file
    end
  end

  test "a list and its row with the same name share no DOM id", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.StaffLive.Index MyApp.People staff --edit /staff --path #{dir}))
    source = File.read!(Path.join(dir, "lib/my_app_web/live/staff_live/index.ex"))
    # the stream's own ids are "staff-<id>"
    assert source =~ ~S|id={"staff-editor-#{row.id}"}|
    refute source =~ ~S|"staff-#{|
  end

  test "a route with a parameter is refused with the reason", %{dir: dir} do
    args = ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --edit /orgs/:id/notes --path #{dir})
    error = assert_raise Mix.Error, fn -> LiveList.run(args) end
    assert error.message =~ "without parameters"
  end

  test "views and their tests go below live/, a namespace included", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))
    Form.run(~w(MyAppWeb.Admin.NoteLive.Edit MyApp.Notes note --path #{dir}))

    files = for f <- Path.wildcard(Path.join(dir, "**/*.{ex,exs}")), do: Path.relative_to(f, dir)

    assert Enum.sort(files) == [
             "lib/my_app_web/live/admin/note_live/edit.ex",
             "lib/my_app_web/live/note_live/index.ex",
             "test/my_app_web/live/admin/note_live/edit_test.exs",
             "test/my_app_web/live/note_live/index_test.exs"
           ]
  end

  describe "arguments" do
    @bad_runs [
      {LiveList, []},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes extra)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --bogus 1)},
      {Form, ~w(MyAppWeb.NoteLive.Edit MyApp.Notes)},
      {ContextWrite, ~w(MyApp.Notes.Archive)},
      {LocalTime, ~w(my_app)},
      {LocalTime, ~w(MyApp.LocalTime --order mdy)},
      {ContextWrite, ~w(../Evil archive_note)},
      {ContextWrite, ~w(myapp.Notes archive_note)},
      {ContextWrite, ~w(MyApp..Notes archive_note)},
      {ContextWrite, ~w(MyApp.Notes.Archive Archive_Note)},
      {Form, ~w(MyAppWeb.NoteLive.Edit MyApp.Notes ../x)},
      {Form, ~w(MyAppWeb.NoteLive.Edit My/App note)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --helper not-a-module)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --singular ../x)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --edit notes)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --edit /n"o)},
      {LiveList, ~w(MyAppWeb MyApp.Notes notes)},
      {Form, ~w(MyAppWeb MyApp.Notes note)}
    ]

    for {{mod, args}, n} <- Enum.with_index(@bad_runs) do
      test "bad arguments #{n} print usage, exit 2 and write nothing", %{dir: dir} do
        error =
          assert_raise Mix.Error, fn -> unquote(mod).run(unquote(args) ++ ["--path", dir]) end

        assert error.mix == 2
        assert error.message =~ "usage: mix buenzli.gen."
        refute File.exists?(dir)
      end
    end

    test "the prefix comes from the module arguments", %{dir: dir} do
      ContextWrite.run(~w(Acme.Notes.Archive archive_note --path #{dir}))
      Form.run(~w(AcmeWeb.NoteLive.Edit Acme.Notes note --path #{dir}))
      LiveList.run(~w(AcmeWeb.NoteLive.Index Acme.Notes notes --path #{dir}))

      sources =
        for file <- Path.wildcard(Path.join(dir, "**/*.ex*")), do: {file, File.read!(file)}

      assert length(sources) == 6
      for {file, source} <- sources, do: refute(source =~ "MyApp", "#{file} keeps MyApp")

      all = Enum.map_join(sources, "\n", &elem(&1, 1))
      assert all =~ "alias Acme.Repo"
      assert all =~ "use Acme.DataCase"
      assert all =~ "use AcmeWeb, :live_view"
      assert all =~ "use AcmeWeb.ConnCase"
      assert all =~ "alias Buenzli.LiveAssert"
      assert all =~ "do: Acme.Messages.ignore(message, socket)"
    end
  end
end

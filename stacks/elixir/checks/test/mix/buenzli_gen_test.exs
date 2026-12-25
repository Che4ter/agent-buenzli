defmodule Mix.Tasks.Buenzli.GenTest do
  @moduledoc """
  The generators and the guardrail checks must agree: generated code passes every
  guardrail check in scope (`config.credo.exs.example`) with zero issues.
  """
  use Credo.Test.Case, async: false

  alias Mix.Tasks.Buenzli.Gen.ContextWrite
  alias Mix.Tasks.Buenzli.Gen.Form
  alias Mix.Tasks.Buenzli.Gen.LiveList

  alias Buenzli.CredoConfig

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

  defp assert_clean(dir) do
    files = Path.wildcard(Path.join(dir, "**/*.{ex,exs}"))
    assert length(files) == 2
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

  test "buenzli.gen.live_list calls the shared helper and writes no private copy", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))
    source = File.read!(Path.join(dir, "lib/my_app_web/live/note_live/index.ex"))

    assert source =~
             "def handle_info(message, socket), do: MyApp.Messages.ignore(message, socket)"

    refute source =~ "defp ignore"
    refute source =~ "Logger"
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

  describe "scope" do
    @app_fixture Path.expand("../fixtures/scoped_app.ex.txt", __DIR__)

    # Every generator, with arguments that fit the fixture app.
    @runs [
      {ContextWrite, ~w(GenApp.Notes.Archive archive_note)},
      {Form, ~w(GenAppWeb.NoteLive.Edit GenApp.Notes note)},
      {LiveList, ~w(GenAppWeb.NoteLive.Index GenApp.Notes notes)}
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

      assert Enum.sort(tasks) == @runs |> Enum.map(&elem(&1, 0)) |> Enum.sort()
    end

    test "the output compiles without a warning in an app with phx.gen.live's context",
         %{dir: dir} do
      files = generate_all(dir)
      assert length(files) == 6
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
      saved_note = %{note | title: "typed"}
      assert saved.assigns.note == saved_note
      assert %{data: ^saved_note, action: nil} = saved.assigns.form
      assert saved.assigns.flash == %{"info" => "Saved."}

      empty = %{"title" => ""}
      {:noreply, refused} = live.handle_event("save", %{"note" => empty}, socket)
      assert refused.assigns.note == note
      assert %{params: ^empty, action: :validate, errors: [title: _]} = refused.assigns.form
      assert refused.assigns.flash == %{}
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
      {ContextWrite, ~w(../Evil archive_note)},
      {ContextWrite, ~w(myapp.Notes archive_note)},
      {ContextWrite, ~w(MyApp..Notes archive_note)},
      {ContextWrite, ~w(MyApp.Notes.Archive Archive_Note)},
      {Form, ~w(MyAppWeb.NoteLive.Edit MyApp.Notes ../x)},
      {Form, ~w(MyAppWeb.NoteLive.Edit My/App note)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --helper not-a-module)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --singular ../x)},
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
      assert all =~ "alias AcmeWeb.LiveAssert"
      assert all =~ "do: Acme.Messages.ignore(message, socket)"
    end
  end
end

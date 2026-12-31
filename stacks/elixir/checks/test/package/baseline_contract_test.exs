defmodule Buenzli.Package.BaselineContractTest do
  # The baseline contract: every guardrail check honours the per-file baseline
  # (`config/buenzli_baseline.exs`), because the README tells a consumer to hold
  # the sites that existed when a check was added there. A check that returns its
  # issues without `Common.finish/4` (or `Baseline.apply/4`) silently ignores it.
  #
  # Behavioural: each fixture makes its check report at least one issue, and a baseline
  # allowance of exactly that count silences it. The fixtures were taken from the checks'
  # own hit cases. Every check module of the package must have one (or a named exemption).
  #
  # Writes the baseline cache in :persistent_term (global), so not async.
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.Baseline
  alias Credo.CLI.Output.Shell

  # {check, file, source, params}
  @fixtures [
    {Buenzli.Credo.BangInEvent, "lib/sample.ex",
     ~S'''
     defmodule Helper.Crud do
       alias MyApp.Projects

       def delete_attachment(socket, attachment) do
         {:ok, _} = Projects.delete_attachment(attachment)
         socket
       end
     end
     ''', [placeholders: :allow, helper_modules: ["Helper.Crud"]]},
    {Buenzli.Credo.CatchAllElse, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(x) do
         with {:ok, y} <- x do
           y
         else
           _ -> :error
         end
       end
     end
     ''', [scope: :any]},
    {Buenzli.Credo.CatchAllRescue, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(x) do
         x.()
       rescue
         e -> e
       end
     end
     ''', []},
    {Buenzli.Credo.ComponentWithoutAttrs, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use Phoenix.Component

       def card(assigns) do
         ~H"<div>{@title}</div>"
       end
     end
     ''', []},
    {Buenzli.Credo.ControllerParamGuards, "lib/sample.ex",
     ~S'''
     defmodule SampleController do
       def show(conn, %{"id" => id}), do: render(conn, :show, id: id)
     end
     ''', []},
    {Buenzli.Credo.ExitCatchAll, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use GenServer

       def status(pid), do: GenServer.call(pid, :status)

       defp call(code, msg) do
         GenServer.call(via(code), msg, 5000)
       catch
         :exit, {:noproc, _} -> {:error, :not_running}
         :exit, {:timeout, _} -> {:error, :timeout}
       end
     end
     ''', []},
    {Buenzli.Credo.ForBlockWithoutKey, "lib/my_app_web/sample.html.heex",
     ~S'''
     <ul>
       <% for x <- @xs do %>
         <li>{x}</li>
       <% end %>
     </ul>
     ''', []},
    {Buenzli.Credo.ForWithoutKey, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use Phoenix.Component

       def list(assigns) do
         ~H"""
     <li :for={item <- @items}>{item.name}</li>
         """
       end
     end
     ''', []},
    {Buenzli.Credo.ForbiddenCall, "lib/x.ex",
     ~S'''
     defmodule A do
       def f(x), do: x.kind
     end
     ''', [rules: [%{id: "R-5", fields: [:kind], paths: ["lib/"]}]]},
    {Buenzli.Credo.ForbiddenLocalHelper, "lib/sample.ex",
     ~S'''
     defmodule MyAppWeb.SomeLive do
       defp blank_to_nil(""), do: nil
       defp blank_to_nil(value), do: value
       defp time_text(t), do: Calendar.strftime(t, "%H:%M")
     end
     ''', []},
    {Buenzli.Credo.GenServerCallInOwner, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def ask(pid), do: GenServer.call(pid, :ask)
     end
     ''', []},
    {Buenzli.Credo.HandleAsyncWithoutExit, "lib/sample.ex",
     ~S'''
     defmodule SampleLive do
       use SampleWeb, :live_view

       def handle_async(:load, {:ok, x}, socket), do: {:noreply, assign(socket, x: x)}
     end
     ''', []},
    {Buenzli.Credo.HandleInfoCatchAllViaHelper, "lib/sample.ex",
     ~S'''
     defmodule MyAppWeb.Hooks do
       defp handle_info(_msg, socket), do: {:cont, socket}
     end
     ''', [exempt_on_mount: false, placeholders: :allow]},
    {Buenzli.Credo.HelperWriteRecheck, "lib/sample.ex",
     ~S'''
     defmodule SampleDelegateLive do
       alias MyApp.Notes

       def handle_event("reply", %{"text" => text}, socket) do
         Notes.save_note(socket.assigns.note_id, text)
         {:noreply, socket}
       end
     end
     ''', [placeholders: :allow]},
    {Buenzli.Credo.InfinityNeedsReason, "lib/sample.ex",
     ~S'''
     defmodule MyApp.Client do
       def a(t), do: MyApp.Wait.until(t, timeout: :infinity)
     end
     ''', [calls: ["MyApp.Wait.until"]]},
    {Buenzli.Credo.LowTrustEventGate, "lib/sample.ex",
     ~S'''
     defmodule SampleAuth do
       def on_mount(:mount_current_guest, _params, session, socket) do
         {:cont, mount_current_guest(socket, session)}
       end

       def on_mount(:require_guest, _params, session, socket) do
         {:cont, assign(socket, :p, session["p"])}
       end
     end
     ''', []},
    {Buenzli.Credo.NoApplicationPutEnvInTests, "test/my_app/thing_test.exs",
     ~S'''
     defmodule MyApp.ThingTest do
       use ExUnit.Case
       test "t", do: Application.put_env(:my_app, :key, 1)
     end
     ''', []},
    {Buenzli.Credo.NoAssignsAsValue, "sample.ex",
     ~S'''
     defmodule Sample do
       use Phoenix.Component

       def view(assigns) do

         ~H"""
     <.x foo={assigns} />
         """
       end
     end
     ''', []},
    {Buenzli.Credo.NoBareGetStateSyncInTests, "test/my_app_web/thing_live_test.exs",
     ~S'''
     defmodule MyAppWeb.ThingLiveTest do
       use MyAppWeb.ConnCase

       test "t", %{view: view} do
         _ = :sys.get_state(view.pid)
       end
     end
     ''', [barrier: "MyApp.Sync.wait/1"]},
    {Buenzli.Credo.NoCatchAllWithElse, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def persistent?(dir) do
         with {:ok, stat} <- File.stat(dir) do
           stat
         else
           :none -> false
           # credo:disable-for-next-line Buenzli.Credo.CatchAllElse
           _ -> false
         end
       end
     end
     ''', []},
    {Buenzli.Credo.NoContextCallInComponent, "lib/sample.ex",
     ~S'''
     defmodule SampleComponents do
       alias MyApp.Notes
       defp rows(session), do: Notes.list_entries(session)
     end
     ''', [placeholders: :allow]},
    {Buenzli.Credo.NoContextReadInUpdate, "lib/sample.ex",
     ~S'''
     defmodule SampleSection do
       use MyAppWeb, :live_component
       alias MyApp.Catalog

       def update(assigns, socket) do
         {:ok, socket |> assign(assigns) |> assign(:settings, Catalog.settings())}
       end
     end
     ''', [placeholders: :allow]},
    {Buenzli.Credo.NoDynamicAttrSpread, "lib/my_app_web/sample.html.heex",
     ~S'''
     <div>
       <.link {@rest}>x</.link>
     </div>
     ''', []},
    {Buenzli.Credo.NoFunctionInAssigns, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(socket), do: assign(socket, :on_refresh, fn s -> s end)
       def b(socket), do: socket |> assign(on_tick: &tick/1, count: 1)
       def c(socket), do: assign(socket, %{role_label: &label/2})
     end
     ''', []},
    {Buenzli.Credo.NoInlineStyle, "lib/my_app_web/thing.html.heex",
     ~S'''
     <section>
       <div style="a: b">x</div>
     </section>
     ''', []},
    {Buenzli.Credo.NoIoInInit, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use GenServer
       alias MyApp.Notes

       def init(code), do: {:ok, load(code)}
       defp load(code), do: Notes.get_note_by_share_code(code)
     end
     ''', [placeholders: :allow, forbidden: ["MyApp.Repo.*", "File.*", "MyApp.Notes.*"]]},
    {Buenzli.Credo.NoPollingTick, "lib/sample.ex",
     ~S'''
     defmodule Sample.Live do
       def mount(_p, _s, socket) do
         :timer.send_interval(1000, :tick)
         {:ok, socket}
       end
     end
     ''', []},
    {Buenzli.Credo.NoPrivateWaitHelper, "lib/sample.ex",
     ~S'''
     defmodule SampleTest do
       defp eventually(fun, n \\ 50), do: fun.() || eventually(fun, n - 1)
       defp wait_for_state(pid), do: pid
     end
     ''', []},
    {Buenzli.Credo.NoAliveAssert, "test/sample_test.exs",
     ~S'''
     defmodule SampleTest do
       test "x", %{pid: pid} do
         assert Process.alive?(pid)
       end
     end
     ''', []},
    {Buenzli.Credo.GenericLogRefuteInAsync, "test/sample_test.exs",
     ~S'''
     defmodule SampleTest do
       use ExUnit.Case, async: true

       test "x" do
         refute capture_log(fn -> :ok end) =~ "error"
       end
     end
     ''', []},
    {Buenzli.Credo.NoProcessSleep, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a, do: Process.sleep(10)
     end
     ''', []},
    {Buenzli.Credo.NoRawErrorInLogger, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       require Logger
       def run(e), do: Logger.error("failed", detail: Exception.message(e))
     end
     ''', []},
    {Buenzli.Credo.NoRawErrorInFlash, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def run(socket, e), do: put_flash(socket, :error, inspect(e))
     end
     ''', []},
    {Buenzli.Credo.NoRawErrorNearLogger, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       require Logger

       def run do
         work()
       rescue
         err -> Logger.warning("failed: #{inspect(err)}")
       end
     end
     ''', []},
    {Buenzli.Credo.NoReadInBroadcastHandler, "lib/sample.ex",
     ~S'''
     defmodule MyAppWeb.NoteLive.ReferenceDerived do
       alias MyApp.Repo

       def derive(socket, _mode), do: Map.put(socket, :events, Repo.all(socket.note))
     end
     ''',
     [
       placeholders: :allow,
       messages: [:entry_events],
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
       page_behaviours: ["MyAppWeb.NoteLive.PageEvents"],
       derive_modules: ["MyAppWeb.NoteLive.ReferenceDerived"]
     ]},
    {Buenzli.Credo.NoStatePeek, "lib/sample.ex",
     ~S'''
     defmodule SampleTest do
       test "x", %{pid: pid} do
         state = :sys.get_state(pid)
         assert %Sample.State{} = state
       end
     end
     ''', []},
    {Buenzli.Credo.NoSystemClock, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a, do: DateTime.utc_now()
       def b, do: DateTime.utc_now()
     end
     ''', []},
    {Buenzli.Credo.NoTokenInLog, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       require Logger
       def a(state), do: Logger.error("NoteServer #{state.note.share_code}: boot failed")
       def b(share_code), do: Logger.warning("resume #{share_code}", share_code: share_code)
     end
     ''', [patterns: ["token", "^share_code$"]]},
    {Buenzli.Credo.NoWorkInRender, "lib/sample.ex",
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
     ''', [placeholders: :allow]},
    {Buenzli.Credo.OneWritePerEvent, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       alias MyApp.Notes

       def handle_event("go", params, socket) do
         Notes.register_helper(params)
         Notes.deliver_message(params)
         {:noreply, socket}
       end
     end
     ''', [placeholders: :allow]},
    {Buenzli.Credo.PhxClickOnlyOnButtonOrLink, "lib/my_app_web/thing.html.heex",
     ~S'''
     <section>
       <div phx-click="go">x</div>
     </section>
     ''', []},
    {Buenzli.Credo.RenderSubmitWithValues, "test/my_app_web/thing_live_test.exs",
     ~S'''
     defmodule MyAppWeb.ThingLiveTest do
       use MyAppWeb.ConnCase

       test "t", %{view: view} do
         render_submit(view, event)
       end
     end
     ''', []},
    {Buenzli.Credo.StreamResetPlacement, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def handle_info({:entry_events, _}, socket), do: {:noreply, stream(socket, :items, rows(), reset: true)}

       def handle_event("toggle", _, socket) do
         socket |> stream(:items, rows(), reset: true) |> then(&{:noreply, &1})
       end
     end
     ''', []},
    {Buenzli.Credo.StreamRowsInAssigns, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def load(socket, rows) do
         socket
         |> stream(:messages, rows, reset: true)
         |> assign(last_rows: rows)
       end
     end
     ''', []},
    {Buenzli.Credo.SwallowedChangesetError, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       alias MyApp.Projects
       def form(cs), do: to_form(cs)

       def handle_event("save", params, socket) do
         with {:ok, s} <- Projects.create_project(params) do
           {:ok, s}
         else
           {:error, reason} -> {:error, reason}
         end
       end
     end
     ''', [placeholders: :allow]},
    {Buenzli.Credo.ObanDiscardReturn, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use Oban.Worker
       def perform(%{args: nil}), do: :discard
       def perform(_job), do: {:discard, :gone}
     end
     ''', []},
    {Buenzli.Credo.UploadWithoutLimits, "lib/sample.ex",
     ~S'''
     defmodule Sample.Live do
       def a(s), do: allow_upload(s, :photo, accept: ~w(.png))
       def b(s), do: allow_upload(s, :file, accept: :any, max_entries: 1, max_file_size: 1)
     end
     ''', []},
    {Buenzli.Credo.IndexFromParams, "lib/sample.ex",
     ~S'''
     defmodule Sample.Live do
       def handle_event("a", %{"i" => i}, s), do: {:noreply, Enum.at(s, i)}
       def handle_event("b", %{"i" => i}, s), do: {:noreply, List.delete_at(s, i)}
     end
     ''', []},
    {Buenzli.Credo.EditedRowOnlyInSocket, "lib/sample.ex",
     ~S'''
     defmodule Sample.Live do
       def handle_event("edit", %{"id" => id}, socket), do: {:noreply, assign(socket, row: get(id))}
       def handle_event("a", %{"note" => p}, socket), do: Rows.update_row(socket.assigns.row, p)
       def handle_event("b", %{"note" => p}, socket), do: Rows.rename_row(socket.assigns.row, p)
     end
     ''', []},
    {Buenzli.Credo.HashedDomId, "lib/my_app_web/thing.html.heex",
     ~S'''
     <ul>
       <li id={:erlang.phash2(@a)}>a</li>
       <li id={"b-#{:erlang.phash2(@b)}"}>b</li>
     </ul>
     ''', []},
    {Buenzli.Credo.AsyncResultWithoutFailed, "lib/my_app_web/thing.html.heex",
     ~S'''
     <.async_result assign={@a}>a</.async_result>
     <.async_result assign={@b}>b</.async_result>
     ''', []},
    {Buenzli.Credo.UnboundedIdParse, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(%{"id" => id}), do: Integer.parse(id)
       def b(id), do: id |> String.to_integer()
     end
     ''', []},
    {Buenzli.Credo.UnmarkedSelfTimer, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a, do: :timer.send_interval(1000, :poll)
       def b, do: self() |> Process.send_after(:poll, 10)
     end
     ''', []},
    {Buenzli.Credo.UnsafeApi, "lib/x.ex",
     ~S'''
     defmodule A do
       @sobelow_skip ["SQL.Query"]
       def f(q), do: q
     end
     ''',
     [
       placeholders: :allow,
       categories: [
         %{
           id: "UNSAFE-03",
           name: "sql",
           calls: [{"MyApp.Db.raw*", 0}, {"MyApp.Adapter.exec*", 1}],
           hard_when: :interpolated,
           hard_except: ["lib/maintenance.ex"],
           receivers: ["conn"],
           receiver_calls: ["raw", "raw!"]
         },
         %{id: "UNSAFE-04", name: "sql", locals: ["frag"]},
         %{id: "UNSAFE-04", name: "sql", locals: ["ident"], inside: ["frag"]},
         %{
           id: "UNSAFE-03",
           name: "sql",
           locals: ["run_sql"],
           except: ["priv/changes/"],
           uses: "MyApp.Schema.Change"
         },
         %{id: "UNSAFE-06", name: "atom", calls: ["Module.concat", "String.to_atom"]},
         %{id: "UNSAFE-15", name: "regex", calls: ["Regex.compile"], non_literal_arg: 0}
       ],
       sobelow: %{"SQL" => "sql", "Traversal" => "path"}
     ]},
    {Buenzli.Credo.SizeGuard, "lib/sample.ex",
     """
     defmodule Sample do
       def big do
         a = 1
         b = 2
         a + b
       end
     end
     """, [placeholders: :allow, allowlist: [], max_function: 2]}
  ]

  # Checks that export run/2 but have no baselinable issue, with the reason. The test "one check
  # is exempt" names them again, so another exemption is an edit of that line too.
  @exempt %{
    Buenzli.Credo.UnreadSourceFile =>
      "reports on the run, not on code; a baseline entry would hide unread files"
  }

  setup do
    key = {Baseline, File.cwd!(), Baseline.path()}
    previous = :persistent_term.get(key, nil)

    on_exit(fn ->
      if previous, do: :persistent_term.put(key, previous), else: :persistent_term.erase(key)
    end)

    %{key: key}
  end

  defp source_file(code, file) do
    # Credo parses every file as Elixir; a .heex file is not valid Elixir, so build the
    # struct directly (status :invalid, source and lines intact).
    if String.ends_with?(file, ".heex"),
      do: Credo.SourceFile.parse(code, file),
      else: to_source_file(code, file)
  end

  for {check, file, code, params} <- @fixtures do
    test "#{inspect(check)} honours the per-file baseline", %{key: key} do
      check = unquote(check)
      file = unquote(file)
      code = unquote(code)
      params = unquote(Macro.escape(params))
      name = Baseline.short_name(check)

      :persistent_term.put(key, {Baseline.stamp(), %{}})
      count = code |> source_file(file) |> run_check(check, params) |> length()
      assert count > 0, "the fixture of #{name} produces no issue"

      :persistent_term.put(key, {Baseline.stamp(), %{name => %{file => count}}})
      code |> source_file(file) |> run_check(check, params) |> refute_issues()
    end
  end

  defp check_modules do
    {:ok, modules} = :application.get_key(:buenzli_elixir, :modules)

    for mod <- modules,
        match?(["Buenzli", "Credo", _], Module.split(mod)),
        Code.ensure_loaded?(mod) and function_exported?(mod, :run, 2),
        do: mod
  end

  test "every check module has a behavioural baseline case or a named exemption" do
    covered = for {check, _file, _code, _params} <- @fixtures, do: check
    uncovered = check_modules() -- (covered ++ Map.keys(@exempt))

    assert uncovered == [],
           "add a fixture to @fixtures (a hit the baseline can hold) or a reasoned @exempt entry: " <>
             Enum.map_join(uncovered, ", ", &inspect/1)

    assert Enum.all?(Map.values(@exempt), &(is_binary(&1) and &1 != ""))
    assert Map.keys(@exempt) -- check_modules() == [], "an exemption names no check"
    assert Enum.filter(covered, &(&1 in Map.keys(@exempt))) == []
  end

  test "one check is exempt" do
    assert Map.keys(@exempt) == [Buenzli.Credo.UnreadSourceFile]
  end

  @tag :tmp_dir
  test "a baseline entry for UnreadSourceFile silences nothing", %{key: key, tmp_dir: dir} do
    file = Path.join(dir, "broken.ex")
    File.write!(file, "defmodule Broken do\n")
    config = Path.join(dir, "credo_config.exs")

    File.write!(config, """
    %{configs: [%{
      name: "default",
      files: %{included: [#{inspect(file)}], excluded: []},
      checks: %{enabled: [{Buenzli.Credo.UnreadSourceFile, []}]}
    }]}
    """)

    entry = %{"UnreadSourceFile" => %{Baseline.relative(file) => 1}}
    :persistent_term.put(key, {Baseline.stamp(), entry})
    assert Baseline.allowed(Buenzli.Credo.UnreadSourceFile, file) == 1

    # Credo prints through its own Shell server, which only suppress_output/1 silences.
    Shell.suppress_output(fn ->
      send(self(), {:exec, Credo.run(["--strict", "--config-file", config])})
    end)

    assert_received {:exec, exec}
    assert [%{check: Buenzli.Credo.UnreadSourceFile}] = Credo.Execution.get_issues(exec)
  end

  test "every check source calls Common.finish/4 or Baseline.apply/4 (an AST call, not a comment)" do
    missing =
      for mod <- check_modules() -- Map.keys(@exempt),
          {:ok, ast} =
            mod.module_info(:compile)[:source]
            |> to_string()
            |> File.read!()
            |> Code.string_to_quoted(),
          not reaches_baseline?(ast),
          do: inspect(mod)

    assert missing == [], "route these through Common.finish/4: " <> Enum.join(missing, ", ")
  end

  defp reaches_baseline?(ast) do
    {_, found?} =
      Macro.prewalk(ast, false, fn
        {{:., _, [{:__aliases__, _, [:Common]}, :finish]}, _, _} = node, _ -> {node, true}
        {{:., _, [{:__aliases__, _, [:Baseline]}, :apply]}, _, _} = node, _ -> {node, true}
        node, acc -> {node, acc}
      end)

    found?
  end
end

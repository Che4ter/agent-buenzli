defmodule PhoenixGuardrails.Package.BaselineContractTest do
  # The baseline contract: every guardrail check honours the per-file baseline
  # (`config/guardrails_baseline.exs`), because the README tells a consumer to hold
  # the sites that existed when a check was added there. A check that returns its
  # issues without `Common.finish/4` (or `Baseline.apply/4`) silently ignores it.
  #
  # Behavioural: each fixture makes its check report at least one issue, and a baseline
  # allowance of exactly that count silences it. The fixtures were taken from the checks'
  # own hit cases. Every check module of the package must have one (or a named exemption).
  #
  # Writes the baseline cache in :persistent_term (global), so not async.
  use Credo.Test.Case, async: false

  alias PhoenixGuardrails.Credo.Baseline

  # {check, file, source, params}
  @fixtures [
    {PhoenixGuardrails.Credo.BangInEvent, "lib/sample.ex",
     ~S'''
     defmodule Helper.Crud do
       alias MyApp.Projects

       def delete_attachment(socket, attachment) do
         {:ok, _} = Projects.delete_attachment(attachment)
         socket
       end
     end
     ''', [placeholders: :allow, helper_modules: ["Helper.Crud"]]},
    {PhoenixGuardrails.Credo.CatchAllElse, "lib/sample.ex",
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
     ''', []},
    {PhoenixGuardrails.Credo.CatchAllRescue, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(x) do
         x.()
       rescue
         e -> e
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.ComponentWithoutAttrs, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use Phoenix.Component

       def card(assigns) do
         ~H"<div>{@title}</div>"
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.ControllerParamGuards, "lib/sample.ex",
     ~S'''
     defmodule SampleController do
       def show(conn, %{"id" => id}), do: render(conn, :show, id: id)
     end
     ''', []},
    {PhoenixGuardrails.Credo.ExitCatchAll, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.ForBlockWithoutKey, "lib/my_app_web/sample.html.heex",
     ~S'''
     <ul>
       <% for x <- @xs do %>
         <li>{x}</li>
       <% end %>
     </ul>
     ''', []},
    {PhoenixGuardrails.Credo.ForWithoutKey, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.ForbiddenCall, "lib/x.ex",
     ~S'''
     defmodule A do
       def f(x), do: x.kind
     end
     ''', [rules: [%{id: "R-5", fields: [:kind], paths: ["lib/"]}]]},
    {PhoenixGuardrails.Credo.ForbiddenLocalHelper, "lib/sample.ex",
     ~S'''
     defmodule MyAppWeb.SomeLive do
       defp blank_to_nil(""), do: nil
       defp blank_to_nil(value), do: value
       defp time_text(t), do: Calendar.strftime(t, "%H:%M")
     end
     ''', []},
    {PhoenixGuardrails.Credo.GenServerCallInOwner, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def ask(pid), do: GenServer.call(pid, :ask)
     end
     ''', []},
    {PhoenixGuardrails.Credo.HandleInfoCatchAllViaHelper, "lib/sample.ex",
     ~S'''
     defmodule MyAppWeb.Hooks do
       defp handle_info(_msg, socket), do: {:cont, socket}
     end
     ''', [exempt_on_mount: false]},
    {PhoenixGuardrails.Credo.HelperWriteRecheck, "lib/sample.ex",
     ~S'''
     defmodule SampleDelegateLive do
       alias MyApp.Notes

       def handle_event("reply", %{"text" => text}, socket) do
         Notes.save_note(socket.assigns.note_id, text)
         {:noreply, socket}
       end
     end
     ''', [placeholders: :allow]},
    {PhoenixGuardrails.Credo.InfinityNeedsReason, "lib/sample.ex",
     ~S'''
     defmodule MyApp.Client do
       def a(t), do: MyApp.Wait.until(t, timeout: :infinity)
     end
     ''', [calls: ["MyApp.Wait.until"]]},
    {PhoenixGuardrails.Credo.LowTrustEventGate, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.NoApplicationPutEnvInTests, "test/my_app/thing_test.exs",
     ~S'''
     defmodule MyApp.ThingTest do
       use ExUnit.Case
       test "t", do: Application.put_env(:my_app, :key, 1)
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoAssignsAsValue, "sample.ex",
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
    {PhoenixGuardrails.Credo.NoBareGetStateSyncInTests, "test/my_app_web/thing_live_test.exs",
     ~S'''
     defmodule MyAppWeb.ThingLiveTest do
       use MyAppWeb.ConnCase

       test "t", %{view: view} do
         _ = :sys.get_state(view.pid)
       end
     end
     ''', [barrier: "MyApp.Sync.wait/1"]},
    {PhoenixGuardrails.Credo.NoCatchAllWithElse, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def persistent?(dir) do
         with {:ok, stat} <- File.stat(dir) do
           stat
         else
           :none -> false
           # credo:disable-for-next-line PhoenixGuardrails.Credo.CatchAllElse
           _ -> false
         end
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoContextCallInComponent, "lib/sample.ex",
     ~S'''
     defmodule SampleComponents do
       alias MyApp.Notes
       defp rows(session), do: Notes.list_entries(session)
     end
     ''', [placeholders: :allow]},
    {PhoenixGuardrails.Credo.NoContextReadInUpdate, "lib/sample.ex",
     ~S'''
     defmodule SampleSection do
       use MyAppWeb, :live_component
       alias MyApp.Catalog

       def update(assigns, socket) do
         {:ok, socket |> assign(assigns) |> assign(:settings, Catalog.settings())}
       end
     end
     ''', [placeholders: :allow]},
    {PhoenixGuardrails.Credo.NoDynamicAttrSpread, "lib/my_app_web/sample.html.heex",
     ~S'''
     <div>
       <.link {@rest}>x</.link>
     </div>
     ''', []},
    {PhoenixGuardrails.Credo.NoFunctionInAssigns, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(socket), do: assign(socket, :on_refresh, fn s -> s end)
       def b(socket), do: socket |> assign(on_tick: &tick/1, count: 1)
       def c(socket), do: assign(socket, %{role_label: &label/2})
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoInlineStyle, "lib/my_app_web/thing.html.heex",
     ~S'''
     <section>
       <div style="a: b">x</div>
     </section>
     ''', []},
    {PhoenixGuardrails.Credo.NoIoInInit, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       use GenServer
       alias MyApp.Notes

       def init(code), do: {:ok, load(code)}
       defp load(code), do: Notes.get_note_by_share_code(code)
     end
     ''', [placeholders: :allow, forbidden: ["MyApp.Repo.*", "File.*", "MyApp.Notes.*"]]},
    {PhoenixGuardrails.Credo.NoPollingTick, "lib/sample.ex",
     ~S'''
     defmodule Sample.Live do
       def mount(_p, _s, socket) do
         :timer.send_interval(1000, :tick)
         {:ok, socket}
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoPrivateWaitHelper, "lib/sample.ex",
     ~S'''
     defmodule SampleTest do
       defp eventually(fun, n \\ 50), do: fun.() || eventually(fun, n - 1)
       defp wait_for_state(pid), do: pid
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoProcessSleep, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a, do: Process.sleep(10)
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoRawErrorInLogger, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       require Logger
       def run(e), do: Logger.error("failed", detail: inspect(e))
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoRawErrorNearLogger, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.NoReadInBroadcastHandler, "lib/sample.ex",
     ~S'''
     defmodule MyAppWeb.NoteLive.ReferenceDerived do
       alias MyApp.Notes

       def derive(socket, _mode), do: Map.put(socket, :events, Notes.list_entries(socket.note))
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
    {PhoenixGuardrails.Credo.NoStatePeek, "lib/sample.ex",
     ~S'''
     defmodule SampleTest do
       test "x", %{pid: pid} do
         state = :sys.get_state(pid)
         assert %Sample.State{} = state
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoSystemClock, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a, do: DateTime.utc_now()
       def b, do: DateTime.utc_now()
     end
     ''', []},
    {PhoenixGuardrails.Credo.NoTokenInLog, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       require Logger
       def a(state), do: Logger.error("NoteServer #{state.note.share_code}: boot failed")
       def b(share_code), do: Logger.warning("resume #{share_code}", share_code: share_code)
     end
     ''', [patterns: ["token", "^share_code$"]]},
    {PhoenixGuardrails.Credo.NoWorkInRender, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.OneWritePerEvent, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.PhxClickOnlyOnButtonOrLink, "lib/my_app_web/thing.html.heex",
     ~S'''
     <section>
       <div phx-click="go">x</div>
     </section>
     ''', []},
    {PhoenixGuardrails.Credo.RenderSubmitWithValues, "test/my_app_web/thing_live_test.exs",
     ~S'''
     defmodule MyAppWeb.ThingLiveTest do
       use MyAppWeb.ConnCase

       test "t", %{view: view} do
         render_submit(view, event)
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.StreamResetPlacement, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def handle_info({:entry_events, _}, socket), do: {:noreply, stream(socket, :items, rows(), reset: true)}

       def handle_event("toggle", _, socket) do
         socket |> stream(:items, rows(), reset: true) |> then(&{:noreply, &1})
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.StreamRowsInAssigns, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def load(socket, rows) do
         socket
         |> stream(:messages, rows, reset: true)
         |> assign(last_rows: rows)
       end
     end
     ''', []},
    {PhoenixGuardrails.Credo.SwallowedChangesetError, "lib/sample.ex",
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
    {PhoenixGuardrails.Credo.UnboundedIdParse, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a(%{"id" => id}), do: Integer.parse(id)
       def b(id), do: id |> String.to_integer()
     end
     ''', []},
    {PhoenixGuardrails.Credo.UnmarkedSelfTimer, "lib/sample.ex",
     ~S'''
     defmodule Sample do
       def a, do: :timer.send_interval(1000, :poll)
       def b, do: self() |> Process.send_after(:poll, 10)
     end
     ''', []},
    {PhoenixGuardrails.Credo.UnsafeApi, "lib/x.ex",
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
    {PhoenixGuardrails.Credo.SizeGuard, "lib/sample.ex",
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

  # Checks that export run/2 but have no baselinable issue, with the reason.
  @exempt %{}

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
    {:ok, modules} = :application.get_key(:phoenix_guardrails, :modules)

    for mod <- modules,
        match?(["PhoenixGuardrails", "Credo", _], Module.split(mod)),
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

  test "every check source calls Common.finish/4 or Baseline.apply/4 (an AST call, not a comment)" do
    missing =
      for mod <- check_modules(),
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

defmodule Buenzli.Credo.ModuleMatchTest do
  # A check that names a module reads it through the alias table: a renamed alias is the
  # module it names (`:hit`), an alias that shadows the name is another module (`:none`).
  use Credo.Test.Case

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @web "lib/my_app_web/sample.ex"
  @test "test/sample_test.exs"

  defp found(check, code, file, params) do
    "defmodule Sample do\n#{code}\nend\n"
    |> to_source_file(file)
    |> run_check(check, Keyword.put_new(params, :placeholders, :allow))
    |> length()
  end

  cases = [
    {"server call", GenServerCallInOwner, "alias GenServer, as: GS\ndef a(p), do: GS.call(p, :x)",
     1},
    {"server call", GenServerCallInOwner,
     "alias MyApp.GenServer\ndef a(p), do: GenServer.call(p, :x)", 0},
    {"server use", GenServerCallInOwner,
     "alias GenServer, as: GS\nuse GS\ndef a(p), do: GenServer.call(p, :x)", 0},
    {"exit", ExitCatchAll, "alias GenServer, as: GS\nuse GS\ndef a(p), do: GS.call(p, :x)", 1},
    {"exit behaviour", ExitCatchAll,
     "alias GenServer, as: GS\n@behaviour GS\ndef a(p), do: GS.call(p, :x)", 1},
    {"exit shadow", ExitCatchAll,
     "use GenServer\nalias MyApp.GenServer\ndef a(p), do: GenServer.call(p, :x)", 0},
    {"exit shadowed use", ExitCatchAll,
     "alias GenServer, as: Real\nalias MyApp.GenServer\nuse GenServer\ndef a(p), do: Real.call(p, :x)",
     0},
    {"sleep", NoProcessSleep, "alias Process, as: P\ndef a, do: P.sleep(1)", 1},
    {"erlang sleep", NoProcessSleep, "alias :timer, as: T\ndef a, do: T.sleep(1)", 1},
    {"sleep shadow", NoProcessSleep, "alias MyApp.Process\ndef a, do: Process.sleep(1)", 0},
    {"parked", NoProcessSleep, "alias Process, as: P\ndef a, do: :infinity |> P.sleep()", 0},
    {"parked call", NoProcessSleep, "alias Process, as: P\ndef a, do: P.sleep(:infinity)", 0},
    {"token", NoTokenInLog, "require Logger, as: L\ndef a(token), do: L.info(token)", 1},
    {"token shadow", NoTokenInLog, "alias MyApp.Logger\ndef a(token), do: Logger.info(token)", 0},
    {"interval", NoPollingTick, "alias :timer, as: T\ndef a, do: T.send_interval(1, :tick)", 1},
    {"resend", NoPollingTick,
     "alias Process, as: P\ndef handle_info(:tick, s), do: P.send_after(self(), :tick, 1)", 1},
    {"resend shadow", NoPollingTick,
     "alias MyApp.Process\ndef handle_info(:tick, s), do: Process.send_after(self(), :tick, 1)",
     0},
    {"logger error", NoRawErrorInLogger,
     "alias Logger, as: L\nalias Exception, as: Ex\ndef a(e), do: L.error(Ex.message(e))", 1},
    {"logger shadow", NoRawErrorInLogger,
     "alias MyApp.Logger\ndef a(e), do: Logger.error(Exception.message(e))", 0},
    {"exception shadow", NoRawErrorInLogger,
     "alias MyApp.Exception\ndef a(e), do: Logger.error(Exception.message(e))", 0},
    {"near", NoRawErrorNearLogger,
     "alias Exception, as: Ex\nalias Logger, as: L\ndef a(e) do\nx = Ex.message(e)\nL.error(x)\nend",
     1},
    {"near rescued", NoRawErrorNearLogger,
     "alias Logger, as: L\ndef a do\nb()\nrescue\ne -> L.error(inspect(e))\nend", 1},
    {"near logger shadow", NoRawErrorNearLogger,
     "alias MyApp.Logger\ndef a(e) do\nx = Exception.message(e)\nLogger.error(x)\nend", 0},
    {"near message shadow", NoRawErrorNearLogger,
     "alias MyApp.Exception\ndef a(e) do\nx = Exception.message(e)\nLogger.error(x)\nend", 0},
    {"flash message", NoRawErrorInFlash,
     "alias Exception, as: Ex\ndef a(s, e), do: put_flash(s, :error, Ex.message(e))", 1},
    {"flash module", NoRawErrorInFlash,
     "alias Phoenix.LiveView, as: LV\ndef a(s, e), do: LV.put_flash(s, :error, inspect(e))", 1},
    {"flash gettext", NoRawErrorInFlash,
     "alias MyAppWeb.Gettext, as: G\ndef a(e), do: G.gettext(\"%{a}\", a: inspect(e))", 1},
    {"flash module shadow", NoRawErrorInFlash,
     "alias MyApp.Audit, as: LiveView\ndef a(s, e), do: LiveView.put_flash(s, :error, inspect(e))",
     0},
    {"flash message shadow", NoRawErrorInFlash,
     "alias MyApp.Exception\ndef a(s, e), do: put_flash(s, :error, Exception.message(e))", 0},
    {"self timer", UnmarkedSelfTimer,
     "alias Process, as: P\ndef a, do: P.send_after(self(), :x, 1)", 1},
    {"self update", UnmarkedSelfTimer,
     "alias Phoenix.LiveView\ndef a(x), do: LiveView.send_update_after(x, [], 1)", 1},
    {"erlang timer", UnmarkedSelfTimer, "alias :timer, as: T\ndef a, do: T.send_after(1, :x)", 1},
    {"timer shadow", UnmarkedSelfTimer,
     "alias MyApp.Process\ndef a, do: Process.send_after(self(), :x, 1)", 0},
    # what a renamed module must not widen: other functions, levels and receivers
    {"server of another behaviour", GenServerCallInOwner,
     "@behaviour Access\ndef a(p), do: GenServer.call(p, :x)", 1},
    {"other call in a server", ExitCatchAll, "use GenServer\ndef a(m), do: Map.get(m, :x)", 0},
    {"use of another module", ExitCatchAll, "use Agent\ndef a(p), do: GenServer.call(p, :x)", 0},
    {"other behaviour", ExitCatchAll, "@behaviour Access\ndef a(p), do: GenServer.call(p, :x)",
     0},
    {"piped into a fun", NoProcessSleep,
     "def a, do: :infinity |> (fn _ -> Process.sleep(1) end).()", 1},
    {"no log level", NoTokenInLog, "def a(token), do: Logger.configure(token: token)", 0},
    {"no log level", NoRawErrorInLogger, "def a(e), do: Logger.configure(Exception.message(e))",
     0},
    {"unknowable backend", NoRawErrorInFlash,
     "def a(e), do: unquote(web).Gettext.gettext(\"%{a}\", a: inspect(e))", 1},
    {"timer to another process", UnmarkedSelfTimer,
     "def a(pid), do: Process.send_after(pid, :x, 1)", 0},
    {"other timer function", UnmarkedSelfTimer, "def a, do: :timer.sleep(1)", 0}
  ]

  for {{name, check, code, expected}, i} <- Enum.with_index(cases) do
    test "#{i} #{name}: #{expected}" do
      check = Module.concat(Buenzli.Credo, unquote(check))
      assert found(check, unquote(code), @web, []) == unquote(expected)
    end
  end

  test "target/2 names a remote call, not a capture's `&`" do
    aliases = Aliases.aliases(Code.string_to_quoted!("alias Process, as: P"))
    target = &Calls.target(Code.string_to_quoted!(&1), aliases)

    assert target.("P.sleep(1)") == {"Process", :sleep}
    assert target.("&P.sleep/1") == nil
  end

  test "app env: a renamed Application or :application is a write, a shadowing alias is none" do
    check = Buenzli.Credo.NoApplicationPutEnvInTests
    code = &"alias #{&1}\ntest \"t\" do\n#{&2}\nend"

    assert found(check, code.("Application, as: App", "App.put_env(:a, :b, 1)"), @test, []) == 1
    assert found(check, code.(":application, as: A", "A.set_env(:a, :b, 1)"), @test, []) == 1

    assert found(check, code.("MyApp.Application", "Application.put_env(:a, :b, 1)"), @test, []) ==
             0
  end

  test "app env: an undo matches its put under the module's full name" do
    check = Buenzli.Credo.NoApplicationPutEnvInTests

    code = """
    alias Application, as: App
    alias MyApp.Mailer
    test "t" do
      App.put_env(:a, MyApp.Mailer, 1)
      on_exit(fn -> App.delete_env(:a, Mailer) end)
    end
    test "u" do
      old = App.get_env(:a, Mailer)
      on_exit(fn -> App.put_env(:a, MyApp.Mailer, old) end)
    end
    """

    assert found(check, code, @test, []) == 1

    other_key = """
    test "t" do
      Application.put_env(:a, MyApp.Mailer, 1)
      on_exit(fn -> Application.delete_env(:a, MyApp.Repo) end)
    end
    """

    assert found(check, other_key, @test, []) == 2
  end

  test "local helper shapes: renamed and shadowing String, Map and Integer" do
    check = Buenzli.Credo.ForbiddenLocalHelper
    blank = [shapes: [:blank_to_nil], names: []]
    trim = [shapes: [:trim_params], names: []]
    event = &"alias #{&1}\ndef handle_event(\"s\", params, socket), do: #{&2}"

    for {code, params, expected} <- [
          {"alias String, as: S\ndef f(v), do: if(S.trim(v) == \"\", do: nil, else: v)", blank,
           1},
          {"alias String, as: S\ndef f(v), do: if((v |> S.trim()) == \"\", do: nil, else: v)",
           blank, 1},
          {"alias String, as: S\ndefp f(\"\"), do: nil\ndefp f(v), do: S.trim(v)", blank, 1},
          {"alias String, as: S\ndefp f(\"\"), do: nil\ndefp f(v), do: v |> S.trim()", blank, 1},
          {"alias MyApp.String\ndef f(v), do: if(String.trim(v) == \"\", do: nil, else: v)",
           blank, 0},
          {event.("String, as: S", "save(S.trim(params[\"x\"]))"), trim, 1},
          {event.("String, as: S", "save(params |> S.trim())"), trim, 1},
          {event.("Map, as: M", "save(String.trim(M.get(params, \"x\")))"), trim, 1},
          {event.("MyApp.Map", "save(String.trim(Map.get(params, \"x\")))"), trim, 0},
          {event.("Integer, as: I", "I.parse(String.trim(params[\"n\"]))"), trim, 0},
          {event.("MyApp.Integer", "Integer.parse(String.trim(params[\"n\"]))"), trim, 1}
        ] do
      # the shapes are read only in a module with a write path
      module = code <> "\ndef persist(a), do: MyApp.Accounts.update_user(a)"
      assert {code, found(check, module, @web, params)} == {code, expected}
    end
  end

  test "state peek and one-hop sync: renamed :sys and Map" do
    peek = Buenzli.Credo.NoStatePeek
    sys = "alias :sys, as: S\n"

    for {code, expected} <- [
          {sys <> "def a(p), do: S.get_state(p).x", 1},
          {sys <> "def a(p), do: %{x: 1} = S.get_state(p)", 1},
          {sys <> "def a(p), do: get_in(S.get_state(p), [:x])", 1},
          {"alias Map, as: M\ndef a(p), do: M.get(:sys.get_state(p), :x)", 1},
          {"def a(p) do\nstate = :sys.get_state(p)\nalias Map, as: M\nM.get(state, :x)\nend", 1},
          {"alias MyApp.Map\ndef a(p), do: Map.get(:sys.get_state(p), :x)", 0},
          {"def a(p), do: Agent.get_state(p).x", 0},
          {sys <> "defp st(p), do: S.get_state(p)\ndef a(p), do: st(p).x", 1}
        ] do
      assert {code, found(peek, code, @test, follow_helpers: true)} == {code, expected}
    end

    other = "test \"t\" do\n_ = Agent.get_state(view.pid)\n:ok\nend"
    assert found(Buenzli.Credo.NoBareGetStateSyncInTests, other, @test, []) == 0

    sync = "alias :sys, as: S\ntest \"t\" do\n_ = S.get_state(view.pid)\n:ok\nend"
    assert found(Buenzli.Credo.NoBareGetStateSyncInTests, sync, @test, []) == 1
  end

  test "stream checks: renamed and shadowing Enum and Map" do
    reset = fn alias_line, rows ->
      "alias #{alias_line}\ndef add(socket, item),\n" <>
        "  do: stream(socket, :rows, #{rows}, reset: true)"
    end

    check = Buenzli.Credo.StreamResetPlacement
    append = "[item | socket.assigns.rows]"

    assert found(check, reset.("Enum, as: E", "E.take(#{append}, 5)"), @web, []) == 1
    assert found(check, reset.("MyApp.Enum", "Enum.take(#{append}, 5)"), @web, []) == 0
    assert found(check, reset.("Map, as: M", "[item | M.get(socket.assigns, :x)]"), @web, []) == 1

    assert found(check, reset.("MyApp.Map", "[item | Map.get(socket.assigns, :x)]"), @web, []) ==
             0

    keep = fn alias_line ->
      "alias #{alias_line}\ndef a(socket, page) do\n" <>
        "socket |> stream(:rows, M.get(page, :entries)) |> assign(:last, page.entries)\nend"
    end

    rows = Buenzli.Credo.StreamRowsInAssigns
    assert found(rows, keep.("Map, as: M"), @web, track_sources: true) == 1
    assert found(rows, keep.("MyApp.Map, as: M"), @web, track_sources: true) == 0
  end

  test "size guard: a renamed Phoenix.LiveView is a screen, a shadowing one is none" do
    screen = &"alias #{&1}\nuse #{&2}\ndef a, do: 1\ndef b, do: 2"
    params = [max_live_view: 3, max_file: false, allowlist: []]
    check = Buenzli.Credo.SizeGuard

    assert found(check, screen.("Phoenix.LiveView, as: LV", "LV"), @web, params) == 1
    assert found(check, screen.("MyApp.Phoenix", "Phoenix.LiveView"), @web, params) == 0
  end

  test "external templates: renamed and shadowing Phoenix modules" do
    external? = fn code ->
      ast = Code.string_to_quoted!("defmodule Sample do\n#{code}\nend")
      Common.external_templates?(ast, Aliases.aliases(ast))
    end

    assert external?.("alias Phoenix.View, as: PV\nuse PV")
    assert external?.("alias Phoenix.LiveView, as: LV\nuse LV")
    assert external?.("alias Phoenix.LiveComponent\nuse LiveComponent")
    refute external?.("alias MyApp.Phoenix\nuse Phoenix.View")
    refute external?.("alias MyApp.Phoenix\nuse Phoenix.LiveView")
  end

  test "unsafe detectors: renamed and shadowing Req and Path" do
    check = Buenzli.Credo.UnsafeApi
    ssrf = [detectors: [:ssrf], categories: []]
    path = [detectors: [:path], categories: []]
    get = &~s|alias #{&1}\ndef a, do: Req.get(R.new(url: "https://example.com/a"))|

    read = &~s|alias #{&1}\ndef handle_event("s", params, s), do: File.read(#{&2}(params["p"]))|

    assert found(check, get.("Req, as: R"), @web, ssrf) == 0
    assert found(check, get.("MyApp.Req, as: R"), @web, ssrf) == 1
    assert found(check, read.("Path, as: P", "P.safe_relative"), @web, path) == 0
    assert found(check, read.("MyApp.Path", "Path.safe_relative"), @web, path) == 1
  end

  test "changeset clause: renamed Ecto.Changeset counts, a shadowing name does not" do
    code = fn alias_line, pattern ->
      """
      alias MyApp.Projects
      alias #{alias_line}
      def form(cs), do: to_form(cs)
      def handle_event("save", params, socket) do
        case Projects.update_project(socket.assigns.project, params) do
          {:ok, _} -> {:noreply, socket}
          #{pattern} -> {:noreply, socket}
          {:error, _reason} -> {:noreply, socket}
        end
      end
      """
    end

    check = Buenzli.Credo.SwallowedChangesetError
    renamed = "Ecto.Changeset, as: CS"
    shadow = "MyApp.Audit, as: Changeset"

    assert found(check, code.(renamed, "{:error, %CS{}}"), @web, []) == 0
    assert found(check, code.(renamed, "{:error, cs} when is_struct(cs, CS)"), @web, []) == 0
    assert found(check, code.(shadow, "{:error, %Changeset{}}"), @web, []) == 1

    assert found(check, code.(shadow, "{:error, cs} when is_struct(cs, Changeset)"), @web, []) ==
             1
  end

  test "init IO: a capture stored through a renamed Keyword is not invoked" do
    code = fn alias_line ->
      """
      use GenServer
      alias #{alias_line}
      def init(opts), do: {:ok, K.get(opts, :sweep, &sweep/1)}
      def sweep(x), do: MyApp.Repo.all(x)
      """
    end

    check = Buenzli.Credo.NoIoInInit
    params = [forbidden: ["MyApp.Repo.*"]]

    assert found(check, code.("Keyword, as: K"), @web, params) == 0
    assert found(check, code.("MyApp.Keyword, as: K"), @web, params) == 1
  end

  test "blank_to_nil shape: a sibling that calls something else than String.trim is none" do
    check = Buenzli.Credo.ForbiddenLocalHelper
    params = [shapes: [:blank_to_nil], names: []]

    for body <- ["String.upcase(v)", "v |> String.upcase()"] do
      code = "defp f(\"\"), do: nil\ndefp f(v), do: #{body}"
      assert {code, found(check, code, @web, params)} == {code, 0}
    end
  end

  test "external templates in the checks: renamed and shadowing Phoenix.LiveView" do
    for_code =
      &"""
      alias #{&1}
      use #{&2}
      slot :col
      def table(assigns), do: ~H"<.header col={@col} />"
      attr :col, :list
      defp header(assigns), do: ~H"<th :for={c <- @col}>x</th>"
      """

    component_code =
      &"""
      alias #{&1}
      use #{&2}
      attr :x, :string
      def title(assigns), do: row(assigns)
      defp row(assigns), do: ~H"<p>{@x}</p>"
      """

    for {check, code} <- [
          {Buenzli.Credo.ForWithoutKey, for_code},
          {Buenzli.Credo.ComponentWithoutAttrs, component_code}
        ] do
      renamed = code.("Phoenix.LiveView, as: LV", "LV")
      shadow = code.("MyApp.Phoenix", "Phoenix.LiveView")

      assert {check, found(check, renamed, @web, [])} == {check, 1}
      assert {check, found(check, shadow, @web, [])} == {check, 0}
    end
  end

  test "a module's other functions are not the ones a check reads" do
    for {check, code, file, params} <- [
          {Buenzli.Credo.NoStatePeek, "def a(p), do: Map.put(:sys.get_state(p), :x, 1)", @test,
           []},
          {Buenzli.Credo.ForbiddenLocalHelper,
           "def handle_event(\"s\", params, socket), do: save(String.trim(Map.delete(params, \"x\")))",
           @web, [shapes: [:trim_params], names: []]},
          {Buenzli.Credo.StreamRowsInAssigns,
           "def a(socket, page) do\n" <>
             "socket |> stream(:rows, Map.delete(page, :entries)) |> assign(:last, page.entries)\nend",
           @web, [track_sources: true]},
          {Buenzli.Credo.NoRawErrorNearLogger,
           "def a(e) do\nx = Exception.message(e)\nLogger.configure(x)\nend", @web, []}
        ] do
      assert {check, found(check, code, file, params)} == {check, 0}
    end
  end

  test "assigns as value: a one-key read through a renamed Map, not a shadowing one" do
    template = &"alias #{&1}\ndef r(assigns), do: ~H\"<p>{#{&2}.get(assigns, :x)}</p>\""
    check = Buenzli.Credo.NoAssignsAsValue

    assert found(check, template.("Map, as: M", "M"), @web, []) == 0
    assert found(check, template.("MyApp.Map", "Map"), @web, []) == 1
  end
end

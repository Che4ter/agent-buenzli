defmodule Buenzli.Credo.CommonCallsTest do
  # Which function of the file a call reaches, once for `Calls` and once for every check that
  # follows calls: a check that looks a call up by itself fails its row here.
  use Credo.Test.Case, async: true

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  defp ast(code), do: Code.string_to_quoted!(code, columns: true, token_metadata: true)

  defp funs(code), do: code |> ast() |> Calls.functions()

  test "imports/2 names the module in full and what an `only:` list takes from it" do
    ast =
      Code.string_to_quoted!("""
      defmodule MyAppWeb.Page do
        alias MyApp.Rows
        import Rows, only: [int: 1, text: 2]
        import MyApp.Text
        import Ecto.Query, except: [update: 2]
        import Kernel, only: :macros
        import unquote(mod)
      end
      """)

    assert Calls.imports(ast, Aliases.aliases(ast)) == [
             {"MyApp.Rows", [int: 1, text: 2]},
             {"MyApp.Text", :all},
             {"Ecto.Query", []},
             {"Kernel", []}
           ]
  end

  describe "reachable/3" do
    test "the arity as written, or a definition whose defaults the call leaves out" do
      funs =
        funs("""
        defmodule Sample do
          def load(a, b \\\\ 1, c \\\\ 2), do: {a, b, c}
          def save(a, b), do: {a, b}
        end
        """)

      for arity <- 1..3, do: assert(Calls.reachable(funs, :load, arity) == [{:load, 3}])
      for arity <- [0, 4], do: assert(Calls.reachable(funs, :load, arity) == [])
      assert Calls.reachable(funs, :save, 2) == [{:save, 2}]
      assert Calls.reachable(funs, :save, 1) == []
      assert Calls.reachable(funs, :other, 1) == []
    end

    test "defaults declared in a head without a body count for the clauses below it" do
      funs =
        funs("""
        defmodule Sample do
          def load(a, b \\\\ nil)
          def load(a, nil), do: a
          def load(a, b), do: {a, b}
        end
        """)

      assert Calls.reachable(funs, :load, 1) == [{:load, 2}]
      assert [%{defaults: 1}, %{defaults: 1}] = funs[{:load, 2}]
    end

    test "defaults of either build branch count, whichever comes first" do
      plain = "def load(a, b), do: {a, b}"
      default = "def load(a, b \\\\ nil), do: {a, b}"

      for {first, second} <- [{plain, default}, {default, plain}] do
        funs =
          funs("""
          defmodule Sample do
            if Mix.env() == :test do
              #{first}
            else
              #{second}
            end
          end
          """)

        assert [%{default_values: [nil]}, %{default_values: [nil]}] = funs[{:load, 2}]
        assert Calls.reachable(funs, :load, 1) == [{:load, 2}]
      end
    end
  end

  describe "call_of/2 and named_call/2" do
    @module "defmodule MyApp.Page do\n  alias MyApp.{Other, Page}\n  def run(s), do: CALL\nend\n"

    # The outermost node of the body, read by both functions.
    defp read(call) do
      tree = @module |> String.replace("CALL", call) |> ast()
      aliases = Aliases.aliases(tree)
      [%{body: [do: node]}] = Calls.functions(tree)[{:run, 1}]
      {Calls.call_of(node, aliases), Calls.named_call(node, aliases)}
    end

    test "a call of the own module by its name is a local call with a full name" do
      for call <-
            ~w[__MODULE__.load(s) MyApp.Page.load(s) Page.load(s) &__MODULE__.load/1 &Page.load/1] do
        assert {{:local, :load, 1, 3}, {:remote, "MyApp.Page", :load, 1, 3}} = read(call)
      end
    end

    test "a function of the same name in another module is not the own one" do
      for call <- ~w[Other.load(s) &Other.load/1 MyApp.Page.Other.load(s)] do
        assert {{:remote, mod, :load, 1, 3} = call, call} = read(call)
        assert mod in ["MyApp.Other", "MyApp.Page.Other"]
      end
    end

    test "a bare call has no full name; a capture with a body is no call" do
      assert {{:local, :load, 1, 3}, nil} = read("load(s)")
      assert {{:local, :load, 1, 3}, nil} = read("&load/1")
      assert {nil, nil} = read("&Other.load(&1)")
      assert {nil, nil} = read("&(Other.load(&1) / 2)")
    end

    test "in a nested module the outer one is another module" do
      tree =
        ast("""
        defmodule Outer do
          defmodule Inner do
            def run(s), do: Outer.load(s)
            def own(s), do: Outer.Inner.load(s)
          end
        end
        """)

      aliases = Aliases.aliases(tree)
      funs = Calls.functions(tree)
      [%{body: [do: outer]}] = funs[{:run, 1}]
      [%{body: [do: own]}] = funs[{:own, 1}]

      assert {:remote, "Outer", :load, 1, 3} = Calls.call_of(outer, aliases)
      assert {:local, :load, 1, 4} = Calls.call_of(own, aliases)
    end
  end

  describe "reached_calls/5" do
    defp reached(code, opts \\ []) do
      tree = ast(code)
      funs = Calls.functions(tree)
      [clause] = funs[{:run, 1}]
      Calls.reached_calls(clause.body, funs, Aliases.aliases(tree), 4, opts)
    end

    test "a recursion through a default argument ends" do
      calls =
        reached("""
        defmodule Sample do
          def run(s), do: load(s)
          def load(s, n \\\\ 0), do: __MODULE__.load(Repo.all(s))
        end
        """)

      assert [_] = for({:remote, "Repo", :all, 1, _} = call <- calls, do: call)
    end

    test "a capture is one call, of the arity it names" do
      calls =
        reached("""
        defmodule Sample do
          def run(s), do: Enum.each(s, &__MODULE__.load/1)
          def load(s), do: Repo.all(s)
          def load, do: Repo.one()
        end
        """)

      assert Enum.sort(for {:remote, mod, fun, arity, _} <- calls, do: {mod, fun, arity}) ==
               [{"Enum", :each, 2}, {"Repo", :all, 1}, {"Sample", :load, 1}]
    end

    test "an own-name call below a followed helper has the line of the call in the body" do
      calls =
        reached("""
        defmodule Sample do
          def run(s), do: first(s)
          def first(s), do: second(s)
          def second(s), do: __MODULE__.third(s)
        end
        """)

      assert {:remote, "Sample", :third, 1, 2} in calls
      assert {:local, :third, 1, 2} in calls
    end

    test "a capture on an Erlang module is one call, read at its inner node" do
      assert {nil, nil} = read("&:erlang.abs/1")

      assert [{:remote, ":erlang", :abs, _arity, 2}] =
               reached("defmodule Sample do\n  def run(_s), do: &:erlang.abs/1\nend\n")
    end
  end

  # Every way to write a call of `helper(s, _opts \\ [])`; `S` is the argument.
  @spellings [
    "helper(S)",
    "helper(S, [])",
    "S |> helper()",
    "__MODULE__.helper(S)",
    "MyAppWeb.Page.helper(S)",
    "then(S, &helper/1)",
    "then(S, &__MODULE__.helper/1)",
    "then(S, &MyAppWeb.Page.helper(&1))"
  ]

  # `{check, params, head of the module, caller, helper that hits, helper that does not}`:
  # `CALL` is one spelling, `S` in it the third element of the caller row.
  @placeholders [placeholders: :allow]
  @checks [
    {Buenzli.Credo.NoReadInBroadcastHandler, [messages: [:changed]] ++ @placeholders, "",
     {"def handle_info({:changed, _}, s), do: {:noreply, CALL}", "s"}, "MyApp.Repo.all(s)", "s"},
    {Buenzli.Credo.NoIoInInit, [forbidden: ["File.*"]] ++ @placeholders, "use GenServer",
     {"def init(s), do: {:ok, CALL}", "s"}, "File.read(s)", "s"},
    {Buenzli.Credo.NoContextReadInUpdate, @placeholders, "use MyAppWeb, :live_component",
     {"def update(assigns, s), do: {:ok, CALL}", "s"}, "assign(s, :n, MyApp.Notes.list())", "s"},
    {Buenzli.Credo.OneWritePerEvent, @placeholders, "",
     {"def handle_event(\"save\", _p, s), do: {MyApp.Notes.update_a(s), CALL}", "s"},
     "MyApp.Notes.update_b(s)", "s"},
    {Buenzli.Credo.BangInEvent, @placeholders, "",
     {"def handle_event(\"save\", _p, s), do: {:noreply, CALL}", "s"}, "MyApp.Notes.get_note!(s)",
     "s"},
    {Buenzli.Credo.HelperWriteRecheck, @placeholders, "",
     {"def handle_event(\"save\", _p, s), do: {:noreply, CALL}", "s"},
     "MyApp.Notes.update_note(s)", "s"},
    {Buenzli.Credo.CatchAllElse, [scope: :writing] ++ @placeholders, "",
     {"def run(s) do\n    with :ok <- CALL do\n      :ok\n    else\n      _ -> :error\n    end\n  end",
      "s"}, "MyApp.Notes.update_note(s)", "s"},
    {Buenzli.Credo.SwallowedChangesetError, @placeholders,
     "def render(assigns), do: ~H\"<form phx-submit='save'></form>\"",
     {"def handle_event(\"save\", _p, s), do: CALL", "s"},
     "case MyApp.Notes.update_note(s) do\n      {:ok, _} -> s\n      {:error, _} -> s\n    end",
     "s"},
    {Buenzli.Credo.StreamResetPlacement, [], "",
     {"def handle_info(:changed, s), do: {:noreply, CALL}", "s"},
     "stream(s, :items, rows(), reset: true)", "stream(s, :items, rows())"},
    {Buenzli.Credo.LowTrustEventGate, [], "",
     {"def on_mount(:guest, _p, _session, s), do: CALL", "s"}, "{:cont, s}", "{:halt, s}"},
    {Buenzli.Credo.HandleInfoCatchAllViaHelper, @placeholders, "",
     {"def handle_info(message, s), do: CALL", "message"}, "{:noreply, s}",
     "MyApp.Messages.ignore(s, s)"},
    {Buenzli.Credo.NoPollingTick, [], "",
     {"def handle_info(:tick, s), do: {:noreply, CALL}", "s"},
     "Process.send_after(self(), :tick, 1_000)", "s"},
    {Buenzli.Credo.NoStatePeek, [], "", {"def run(s), do: (CALL).count", "s"},
     ":sys.get_state(s)", "s"}
  ]

  # A capture is a value for these: the state or the return comes from the call, not from it.
  @no_captures [
    Buenzli.Credo.HandleInfoCatchAllViaHelper,
    Buenzli.Credo.LowTrustEventGate,
    Buenzli.Credo.NoStatePeek
  ]

  for {check, params, head, {caller, arg}, hit, no_hit} <- @checks,
      spelling <- @spellings,
      check not in @no_captures or not String.contains?(spelling, "&") do
    @check check
    @params params
    @call String.replace(spelling, "S", arg)

    @code """
    defmodule MyAppWeb.Page do
      #{head}
      #{String.replace(caller, "CALL", @call)}
      def helper(s, _opts \\\\ []) do
        BODY
      end
    end
    """

    @hit String.replace(@code, "BODY", hit)
    @no_hit String.replace(@code, "BODY", no_hit)

    test "#{inspect(check)} follows `#{@call}`" do
      assert @hit |> to_source_file("lib/page.ex") |> run_check(@check, @params) != []
      assert @no_hit |> to_source_file("lib/page.ex") |> run_check(@check, @params) == []
    end
  end

  # `{check, params, body of Acme.Clock, lines reported when M is the own module, and when it is
  # another one}`: `M` is the module of the call the check has to match by name. A check that
  # exempts a call by its name reports the other module only.
  describe "checks that match names against patterns" do
    @event ~S|def handle_event("save", %{"id" => id}, s) do|
    @own [
      {Buenzli.Credo.ForbiddenCall, [rules: [%{id: "R-1", calls: ["Acme.Clock.now"]}]],
       "def run, do: M.now()", [2], []},
      {Buenzli.Credo.ForbiddenCall,
       [rules: [%{id: "R-1", calls: ["Repo.run"], skip_pipe_from: ["Acme.Clock"]}]],
       "def run, do: M.new() |> Repo.run()", [], [2]},
      {Buenzli.Credo.UnsafeApi,
       [detectors: [], categories: [%{name: "sql", id: "UNSAFE-03", calls: ["Acme.Clock.now"]}]],
       "def run, do: M.now()", [2], []},
      {Buenzli.Credo.NoSystemClock, [calls: ["Acme.Clock.now"]], "def run, do: M.now()", [2], []},
      {Buenzli.Credo.InfinityNeedsReason, [calls: ["Acme.Clock.wait"]],
       "def run(x), do: M.wait(x, :infinity)", [2], []},
      {Buenzli.Credo.NoWorkInRender, [context_prefix: "Acme."],
       "def render(assigns), do: M.load(assigns)", [2], []},
      {Buenzli.Credo.NoContextCallInComponent, [context_prefix: "Acme."],
       "def rows(x), do: M.load(x)", [2], []},
      {Buenzli.Credo.NoRawErrorInLogger, [error_reasons: true, safe_reason_calls: ["Acme.Clock"]],
       "def run(x) do\n    case M.read(x) do\n      {:error, reason} -> Logger.error(inspect(reason))\n    end\n  end",
       [], [4]},
      {Buenzli.Credo.OneWritePerEvent, [context_prefix: "Acme."],
       @event <> "\n    {M.update_a(id), M.update_b(s)}\n  end", [2], []},
      {Buenzli.Credo.BangInEvent, [context_prefix: "Acme."],
       @event <> "\n    {:noreply, M.get_note!(id, s)}\n  end", [3], []},
      {Buenzli.Credo.BangInEvent, [context_prefix: "Acme."],
       @event <> "\n    {:ok, _} = M.update_note(id)\n    {:noreply, s}\n  end", [3], []},
      {Buenzli.Credo.HelperWriteRecheck, [context_prefix: "Acme."],
       @event <> "\n    {:noreply, M.update_note(id, s)}\n  end", [2], []},
      {Buenzli.Credo.CatchAllElse, [context_prefix: "Acme.", scope: :writing],
       "def run(s) do\n    with :ok <- M.update_note(s) do\n      :ok\n    else\n      _ -> :error\n    end\n  end",
       [6], []},
      {Buenzli.Credo.NoReadInBroadcastHandler,
       [forbidden: ["Acme.Clock.list_*"], messages: [:changed]],
       "def handle_info({:changed, _}, s), do: {:noreply, M.list_notes(s)}\n  " <>
         "def list_notes(s), do: Acme.Repo.all(s)", [2], []},
      {Buenzli.Credo.NoIoInInit, [forbidden: ["Acme.Clock.read"]],
       "use GenServer\n  def init(s), do: {:ok, M.read(s)}", [3], []},
      {Buenzli.Credo.NoContextReadInUpdate, [context_prefix: "Acme."],
       "use MyAppWeb, :live_component\n  def update(_a, s), do: {:ok, assign(s, :n, M.list_notes())}",
       [3], []},
      {Buenzli.Credo.NoRawErrorInFlash, [safe_reason_calls: ["Acme.Clock"]],
       "def run(x, s) do\n    case M.read(x) do\n      {:error, reason} -> put_flash(s, :error, inspect(reason))\n    end\n  end",
       [], [4]},
      {Buenzli.Credo.ForbiddenLocalHelper,
       [names: [time_text: {nil, "the shared one", body: ["Acme.Clock.format"]}]],
       "def time_text(x), do: M.format(x)", [2], []},
      {Buenzli.Credo.HandleInfoCatchAllViaHelper, [helper: {Acme.Clock, :ignore}],
       "def handle_info(_m, s), do: M.ignore(s)", [], [2]},
      {Buenzli.Credo.NoPrivateWaitHelper, [helper: "Acme.Clock.until/2"],
       "def wait_until(x), do: M.until(x, 1) || wait_until(x)", [], [2]},
      {Buenzli.Credo.SwallowedChangesetError, [context_prefix: "Acme.", trust_specs: false],
       "@spec update_note(map()) :: :ok | {:error, :gone}\n  def form(cs), do: to_form(cs)\n  " <>
         @event <>
         "\n    case M.update_note(id) do\n      {:ok, _} -> s\n      {:error, _} -> s\n    end\n  end",
       [5], []},
      {Buenzli.Credo.SwallowedChangesetError, [context_prefix: "Acme.", trust_specs: true],
       "@spec update_note(map()) :: :ok | {:error, :gone}\n  def form(cs), do: to_form(cs)\n  " <>
         @event <>
         "\n    case M.update_note(id) do\n      {:ok, _} -> s\n      {:error, _} -> s\n    end\n  end",
       [], []}
    ]

    for {{check, params, body, own, other}, row} <- Enum.with_index(@own),
        {mod, lines} <- [{"Acme.Clock", own}, {"__MODULE__", own}, {"Other", other}] do
      @check check
      @params params
      @code "defmodule Acme.Clock do\n  #{String.replace(body, "M.", mod <> ".")}\nend\n"
      @lines lines

      test "row #{row}: #{inspect(check)} with a call on `#{mod}`" do
        issues = @code |> to_source_file("lib/clock.ex") |> run_check(@check, @params)
        assert Enum.map(issues, & &1.line_no) == @lines
      end
    end

    # The two readings of an own-name call, for the checks with `calls:` and `locals:` rows.
    @row %{name: "sql", id: "UNSAFE-03"}
    for {check, wrap} <- [
          {Buenzli.Credo.ForbiddenCall, :rules},
          {Buenzli.Credo.UnsafeApi, :categories}
        ],
        mod <- ["", "__MODULE__.", "Acme.Clock."] do
      @check check
      @wrap wrap
      @call mod <> "now()"

      test "#{inspect(check)} matches `#{@call}` with a `locals:` row, once with both kinds" do
        for row <- [%{locals: [:now]}, %{locals: [:now], calls: ["Acme.Clock.now"]}] do
          issues =
            "defmodule Acme.Clock do\n  def run, do: #{@call}\nend\n"
            |> to_source_file("lib/clock.ex")
            |> run_check(@check, both_kinds(@wrap, Map.merge(@row, row)))

          assert [%{line_no: 2}] = issues
        end
      end
    end

    defp both_kinds(:rules, row), do: [rules: [Map.delete(row, :name)]]

    # UnsafeApi names its `locals:` by string.
    defp both_kinds(:categories, row),
      do: [detectors: [], categories: [%{row | locals: ["now"]}]]
  end

  describe "LowTrustEventGate" do
    defp gate_issues(body) do
      """
      defmodule MyAppWeb.Page do
        def on_mount(:guest, _p, _session, s) do
          #{body}
        end

        def gate(s, _o \\\\ []), do: attach_hook(s, :gate, :handle_event, &deny/3)
        def pass(s), do: {:cont, s}
      end
      """
      |> to_source_file("lib/page.ex")
      |> run_check(Buenzli.Credo.LowTrustEventGate)
    end

    test "a helper that attaches the hook covers the mount by each spelling of its call" do
      for call <- ["gate(s)", "gate(s, [])", "__MODULE__.gate(s)", "MyAppWeb.Page.gate(s)"] do
        assert gate_issues("{:cont, #{call}}") == [], call
      end

      assert [_] = gate_issues("{:cont, Other.gate(s)}")
    end

    test "a capture passed on is a value, not the return" do
      for capture <- ["&pass/1", "&__MODULE__.pass/1"] do
        assert gate_issues("watch(s, #{capture})\n    {:halt, s}") == [], capture
      end

      assert [_] = gate_issues("pass(s)")
    end
  end

  test "NoApplicationPutEnvInTests accepts an undo helper by each spelling of its call" do
    calls = ["undo()", "undo([])", "__MODULE__.undo()", "MyApp.SampleTest.undo()"]

    for undo <- Enum.map(calls, &"fn -> #{&1} end") ++ ["&undo/0", "&__MODULE__.undo/0"] do
      issues =
        """
        defmodule MyApp.SampleTest do
          use ExUnit.Case

          test "a" do
            Application.put_env(:my_app, :mode, :fast)
            on_exit(#{undo})
          end

          def undo(_opts \\\\ []), do: Application.delete_env(:my_app, :mode)
        end
        """
        |> to_source_file("test/sample_test.exs")
        |> run_check(Buenzli.Credo.NoApplicationPutEnvInTests)

      assert [%{line_no: 5}] = issues
    end
  end

  describe "NoApplicationPutEnvInTests and a helper that takes the saved value" do
    defp restore_issues(undo) do
      """
      defmodule MyApp.SampleTest do
        use ExUnit.Case

        test "a" do
          old = Application.get_env(:my_app, :mode)
          Application.put_env(:my_app, :mode, :fast)
          on_exit(fn -> #{undo} end)
        end

        def restore(value) do
          Application.put_env(:my_app, :mode, value)
        rescue
          _error -> :ok
        end
      end
      """
      |> to_source_file("test/sample_test.exs")
      |> run_check(Buenzli.Credo.NoApplicationPutEnvInTests)
      |> Enum.map(& &1.line_no)
      |> Enum.sort()
    end

    test "a helper with a `rescue` part is followed, its own head is not a call" do
      assert restore_issues("restore(old)") == [6]
    end

    test "a capture shows no saved value, so the put in the helper stays reported" do
      assert restore_issues("Enum.each([old], &restore/1)") == [6, 11]
    end
  end
end

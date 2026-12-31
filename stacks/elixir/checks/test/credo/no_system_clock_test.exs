defmodule Buenzli.Credo.NoSystemClockTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoSystemClock

  defp check(code), do: code |> to_source_file() |> run_check(NoSystemClock)

  test "flags DateTime.utc_now, Date.utc_today and :os.system_time" do
    """
    defmodule Sample do
      def a, do: DateTime.utc_now()
      def b, do: Date.utc_today()
      def c, do: :os.system_time(:second)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  # the default `calls:`, listed again so that an entry dropped from the default fails
  for call <- [
        "DateTime.utc_now",
        "NaiveDateTime.utc_now",
        "NaiveDateTime.local_now",
        "Date.utc_today",
        "Time.utc_now",
        "System.os_time",
        "System.system_time",
        ":os.system_time",
        ":erlang.system_time",
        ":calendar.universal_time",
        ":calendar.local_time",
        "DateTime.now",
        "DateTime.now!",
        ":os.timestamp",
        ":erlang.timestamp",
        ":erlang.universaltime",
        ":erlang.localtime"
      ] do
    test "flags #{call} by default" do
      "defmodule Sample do\n  def a, do: #{unquote(call)}()\nend\n"
      |> check()
      |> assert_issue()
    end
  end

  test "accepts TimeSource and monotonic time" do
    """
    defmodule Sample do
      alias MyApp.TimeSource
      def a, do: TimeSource.utc_now()
      def b, do: System.monotonic_time(:millisecond)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a reasoned clock-ok marker exempts; a bare marker does not" do
    """
    defmodule Sample do
      # clock-ok: audit timestamp must be real time
      def a, do: DateTime.utc_now()
      # clock-ok:
      def b, do: DateTime.utc_now()
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 5 end)
  end

  test "accepts a listed legacy `# system-clock: <reason>` alias (none by default)" do
    """
    defmodule Sample do
      def a do
        # system-clock: token validity, a frozen dev clock would lock you out.
        DateTime.utc_now()
      end

      def b do
        # system-clock:
        DateTime.utc_now()
      end
    end
    """
    |> to_source_file()
    |> run_check(NoSystemClock, marker_aliases: ["system-clock"])
    |> assert_issue(fn issue -> assert issue.line_no == 9 end)
  end

  test "the legacy alias exempts nothing unless configured" do
    """
    defmodule Sample do
      def a do
        # system-clock: token validity
        DateTime.utc_now()
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "test_scope: a test file is checked only when its source matches" do
    frozen = "defmodule T do\n  setup do: Clock.freeze()\n  def a, do: DateTime.utc_now()\nend\n"
    free = "defmodule T do\n  def a, do: DateTime.utc_now()\nend\n"

    run = fn code, path, params ->
      code |> to_source_file(path) |> run_check(NoSystemClock, params)
    end

    assert_issue(run.(frozen, "test/a_test.exs", test_scope: ~r/Clock\.freeze/))
    refute_issues(run.(free, "test/a_test.exs", test_scope: ~r/Clock\.freeze/))
    assert_issue(run.(free, "lib/a.ex", test_scope: ~r/Clock\.freeze/))
    assert_issue(run.(free, "test/a_test.exs", []))
  end

  test "alias __MODULE__.X does not crash the check" do
    """
    defmodule Sample do
      alias __MODULE__.State
      alias __MODULE__.{A, B}

      def a, do: State.new(DateTime.utc_now())
      def b, do: A.run(B)
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 5 end)
  end

  for form <- [
        "alias DateTime, as: DT, warn: false",
        "alias DateTime, warn: false, as: DT",
        "alias DateTime, as: D\n  alias D, as: DT"
      ] do
    test "`#{inspect(form)}`: a read through DT is reported" do
      "defmodule Sample do\n  #{unquote(form)}\n  def a, do: DT.utc_now()\nend\n"
      |> check()
      |> assert_issue(fn issue -> assert issue.message =~ "utc_now" end)
    end
  end

  describe "test_scope:" do
    defp scoped(scope, source) do
      "defmodule S do\n  #{source}\n  def a, do: DateTime.utc_now()\nend\n"
      |> to_source_file("test/my_app/s_test.exs")
      |> run_check(NoSystemClock, test_scope: scope)
    end

    test "a string is read as the regex it spells" do
      assert [_] = scoped("freeze", "# freeze")
      assert [] = scoped("freeze", "")
    end

    test "a bad value gives one notice per run, not one per file" do
      code = "defmodule S do\n  def a, do: DateTime.utc_now()\nend\n"

      ["test/a_test.exs", "test/b_test.exs"]
      |> Enum.map(&to_source_file(code, &1))
      |> run_check(NoSystemClock, test_scope: ["freeze"])
      |> assert_issue(fn issue -> assert issue.message =~ ":test_scope" end)
    end

    for scope <- [["freeze"], :freeze, "("] do
      test "#{inspect(scope)} gives the one config notice on line 1" do
        assert [%{line_no: 1, message: message}] = scoped(unquote(scope), "# freeze")
        assert message =~ ":test_scope"
      end
    end
  end

  test "a call through the alias of an Erlang module is read" do
    """
    defmodule Sample do
      alias :os, as: Clock
      def a, do: Clock.system_time(:second)
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 3 end)
  end

  describe "a clock the caller can replace (ELX-03)" do
    for {name, code} <- [
          {"a default argument", "def a(now \\\\ DateTime.utc_now()), do: now"},
          {"a call inside a default argument",
           "def a(at \\\\ DateTime.add(DateTime.utc_now(), -1)), do: at"},
          {"a default in a head without a body",
           "def a(now \\\\ DateTime.utc_now())\n  def a(now), do: now"},
          {"the fallback of a parameter", "def a(now), do: now || DateTime.utc_now()"},
          {"the fallback of a parameter bound in the head",
           "def a(%S{} = s, at) do\n    at = at || DateTime.add(DateTime.utc_now(), -1)\n    {s, at}\n  end"},
          {"the fallback of an option", "def a(opts), do: opts[:now] || DateTime.utc_now()"},
          {"the fallback of a parameter of a private function",
           "defp a(now), do: now || DateTime.utc_now()"},
          {"the fallback of a parameter of a guarded function",
           "def a(now) when is_atom(now), do: now || DateTime.utc_now()"},
          {"the fallback of Keyword.get",
           "def a(opts), do: Keyword.get(opts, :now) || DateTime.utc_now()"},
          {"the fallback of Map.get",
           "def a(args), do: Map.get(args, :now) || DateTime.utc_now()"},
          {"the default of Keyword.get",
           "def a(opts), do: Keyword.get(opts, :now, DateTime.utc_now())"},
          {"the default of Map.get", "def a(args), do: Map.get(args, :now, DateTime.utc_now())"},
          {"the default of a piped Keyword.get",
           "def a(opts), do: opts |> Keyword.get(:at, DateTime.utc_now()) |> trunc()"},
          {"the default of Keyword.get_lazy",
           "def a(opts), do: Keyword.get_lazy(opts, :now, &DateTime.utc_now/0)"},
          {"the default of Map.get_lazy",
           "def a(opts), do: Map.get_lazy(opts, :now, fn -> DateTime.utc_now() end)"},
          {"the default of Keyword.pop",
           "def a(opts), do: Keyword.pop(opts, :now, DateTime.utc_now())"},
          {"the default of Keyword.pop_lazy",
           "def a(opts), do: Keyword.pop_lazy(opts, :now, fn -> DateTime.utc_now() end)"},
          {"in a clause with rescue",
           "def a(now) do\n    now || DateTime.utc_now()\n  rescue\n    _ -> :error\n  end"}
        ] do
      test "accepts #{name}" do
        "defmodule Sample do\n  #{unquote(code)}\nend\n" |> check() |> refute_issues()
      end
    end

    for {name, code} <- [
          {"the fallback of a value the function computes",
           "def a(id), do: cached(id) || DateTime.utc_now()"},
          {"the fallback of a local that is no parameter",
           "def a(id) do\n    seen = lookup(id)\n    seen || DateTime.utc_now()\n  end"},
          {"the fallback of another module's get",
           "def a(opts), do: Cache.get(opts, :now) || DateTime.utc_now()"},
          {"the fallback of a get from something computed",
           "def a, do: Map.get(state(), :now) || DateTime.utc_now()"},
          {"a value put into an option",
           "def a(opts), do: Keyword.put(opts, :now, DateTime.utc_now())"},
          {"the fallback of a local named like the function",
           "def a(id) do\n    a = lookup(id)\n    a || DateTime.utc_now()\n  end"},
          {"the fallback of a local named like a function without arguments",
           "def a do\n    a = lookup()\n    a || DateTime.utc_now()\n  end"},
          {"the fallback of a local named like a guarded function without arguments",
           "def a when @on do\n    a = lookup()\n    a || DateTime.utc_now()\n  end"},
          {"the fallback of a call named like a parameter",
           "def a(cached), do: cached(1) || DateTime.utc_now()"},
          {"the fallback of a record field",
           "def a(user), do: user.seen_at || DateTime.utc_now()"},
          {"the left side of a fallback", "def a(x), do: DateTime.utc_now() || x"},
          {"the default of a map that is no parameter",
           "def a, do: Map.get(state(), :now, DateTime.utc_now())"},
          {"another argument of Keyword.get",
           "def a(opts), do: Keyword.get(opts, DateTime.utc_now(), :x)"},
          {"the default of another module's get",
           "def a(opts), do: Cache.get(opts, :now, DateTime.utc_now())"},
          {"a read in the body beside a default", "def a(x \\\\ 1), do: {x, DateTime.utc_now()}"}
        ] do
      test "flags #{name}" do
        "defmodule Sample do\n  #{unquote(code)}\nend\n" |> check() |> assert_issue()
      end
    end

    test "flags the fallback of a parameter of another function" do
      """
      defmodule Sample do
        def a(now), do: now
        def b(id), do: now || DateTime.utc_now()
      end
      """
      |> check()
      |> assert_issue()
    end
  end
end

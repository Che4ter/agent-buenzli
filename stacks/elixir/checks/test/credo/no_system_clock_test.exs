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
end

defmodule Buenzli.Credo.NoStatePeekTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoStatePeek

  defp check(code), do: code |> to_source_file() |> run_check(NoStatePeek)

  test "flags field access, map match and Map.get on :sys.get_state" do
    """
    defmodule SampleTest do
      def a(pid), do: :sys.get_state(pid).events
      def b(pid), do: %{events: _} = :sys.get_state(pid)
      def c(pid), do: pid |> :sys.get_state() |> Map.get(:events)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  test "accepts :sys.get_state as a sync barrier" do
    """
    defmodule SampleTest do
      def a(pid), do: _ = :sys.get_state(pid)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours state-peek-ok" do
    """
    defmodule SampleTest do
      # state-peek-ok: socket size budget, there is no public size API
      def a(pid), do: :sys.get_state(pid).socket
    end
    """
    |> check()
    |> refute_issues()
  end

  test "accepts a listed `# internal:` alias with a reason, also above a multi-line block" do
    """
    defmodule SampleTest do
      # internal: sweeper task and timer are private process state
      defp await_idle(pid), do: TestWait.until(fn -> assert :sys.get_state(pid).task == nil end)

      test "x", %{pid: pid} do
        # internal: the timer ref is private;
        # no public call returns it
        assert %{timer: _} = :sys.get_state(pid)
        # internal:
        assert %{timer: _} = :sys.get_state(pid)
      end
    end
    """
    |> to_source_file()
    |> run_check(NoStatePeek, marker_aliases: ["internal"])
    |> assert_issue(fn issue -> assert issue.line_no == 10 end)
  end

  test "the `# internal:` spelling exempts nothing unless configured" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        # internal: private
        assert %{timer: _} = :sys.get_state(pid)
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "state = :sys.get_state(pid) then state.field is flagged on the use line" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        state = :sys.get_state(pid)
        assert state.events == []
        assert state[:timer] == nil
        assert Map.get(state, :task) == nil
        assert get_in(state, [:socket]) == nil
      end
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert Enum.map(issues, & &1.line_no) == [4, 5, 6, 7]
    end)
  end

  test "%{socket: s} = state is flagged, also when bound through then/2" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        state = :sys.get_state(pid) |> then(& &1)
        assert %{socket: _s} = state
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "%State{} = state struct pattern on a bound state is flagged" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        state = :sys.get_state(pid)
        assert %Sample.State{} = state
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "a bound state passed whole to a public helper is not flagged" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        state = :sys.get_state(pid)
        assert Helper.valid?(state)
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "state-peek-ok on the binding line exempts its uses" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        # state-peek-ok: socket size budget, there is no public size API
        state = :sys.get_state(pid)
        assert state.socket
        assert %{socket: _} = state
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a marker alias exempts on the binding line and on the use line" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        # internal: socket size budget
        state = :sys.get_state(pid)
        assert state.socket
      end

      test "y", %{pid: pid} do
        other = :sys.get_state(pid)
        # internal: socket size budget
        assert other.socket
        assert other.events == []
      end
    end
    """
    |> to_source_file()
    |> run_check(NoStatePeek, marker_aliases: ["internal"])
    |> assert_issue(fn issue -> assert issue.line_no == 12 end)
  end

  test "state-peek-ok on the use line exempts only that use" do
    """
    defmodule SampleTest do
      test "x", %{pid: pid} do
        state = :sys.get_state(pid)
        # state-peek-ok: socket size budget, there is no public size API
        assert state.socket
        assert state.events == []
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 6 end)
  end

  describe "follow_helpers (default on)" do
    defp follow(code, on? \\ true),
      do: code |> to_source_file() |> run_check(NoStatePeek, follow_helpers: on?)

    @helper_code """
    defmodule SampleTest do
      defp state_of(pid), do: :sys.get_state(pid)

      test "x", %{pid: pid} do
        assert state_of(pid).events == []
      end
    end
    """

    test "default params: a get_state helper call is reported" do
      @helper_code
      |> to_source_file()
      |> run_check(NoStatePeek)
      |> assert_issue(fn issue -> assert issue.line_no == 5 end)
    end

    test "follow_helpers: false does not follow a get_state helper" do
      @helper_code
      |> follow(false)
      |> refute_issues()
    end

    test "follow_helpers reports the call of a get_state helper" do
      @helper_code
      |> follow()
      |> assert_issue(fn issue -> assert issue.line_no == 5 end)
    end

    test "follow_helpers reports a helper whose result is bound and read" do
      """
      defmodule SampleTest do
        defp state_of(pid) do
          flush()
          :sys.get_state(pid)
        end

        test "x", %{pid: pid} do
          state = state_of(pid)
          assert state.events == []
        end
      end
      """
      |> follow()
      |> assert_issue(fn issue -> assert issue.line_no == 9 end)
    end

    test "a helper whose get_state is not the last expression is not followed" do
      """
      defmodule SampleTest do
        defp barrier(pid) do
          :sys.get_state(pid)
          :ok
        end

        test "x", %{pid: pid} do
          assert barrier(pid) == :ok
          assert barrier(pid).events == []
        end
      end
      """
      |> follow()
      |> refute_issues()
    end

    test "a call of a different arity is not followed" do
      """
      defmodule SampleTest do
        defp state_of(pid), do: :sys.get_state(pid)

        test "x", %{pid: pid} do
          assert state_of(pid, 1).events == []
        end
      end
      """
      |> follow()
      |> refute_issues()
    end

    test "state-peek-ok on the call line silences a followed call" do
      """
      defmodule SampleTest do
        defp state_of(pid), do: :sys.get_state(pid)

        test "x", %{pid: pid} do
          # state-peek-ok: socket size budget
          assert state_of(pid).events == []
        end
      end
      """
      |> follow()
      |> refute_issues()
    end

    test "state-peek-ok on the helper silences its callers" do
      """
      defmodule SampleTest do
        # state-peek-ok: one audited accessor
        defp state_of(pid), do: :sys.get_state(pid)

        test "x", %{pid: pid} do
          assert state_of(pid).events == []
        end
      end
      """
      |> follow()
      |> refute_issues()
    end

    test "the helper definition is reported as before" do
      """
      defmodule SampleTest do
        defp events(pid), do: :sys.get_state(pid).events
      end
      """
      |> follow()
      |> assert_issue()
    end
  end

  test "a helper marked with a marker alias covers its callers" do
    src = ~S"""
    defmodule ATest do
      use ExUnit.Case
      # internal: the helper test reads the count
      defp state(pid), do: :sys.get_state(pid)

      test "x" do
        assert state(self()).count == 1
      end
    end
    """

    assert [] ==
             src
             |> to_source_file("test/a_test.exs")
             |> run_check(NoStatePeek, marker_aliases: ["internal"])
  end
end

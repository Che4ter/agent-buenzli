defmodule PhoenixGuardrails.Credo.NoStatePeekTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoStatePeek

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
end

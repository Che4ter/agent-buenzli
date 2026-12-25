defmodule Buenzli.Credo.NoPrivateWaitHelperTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoPrivateWaitHelper

  defp check(code), do: code |> to_source_file() |> run_check(NoPrivateWaitHelper)

  test "flags private polling helpers once per function" do
    """
    defmodule SampleTest do
      defp eventually(fun, n \\\\ 50), do: fun.() || eventually(fun, n - 1)
      defp wait_for_state(pid) do
        Process.sleep(10)
        pid
      end
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts unrelated names" do
    """
    defmodule SampleTest do
      defp waiting_text(n), do: n
      defp build_wait_list(n), do: n
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours wait-ok" do
    """
    defmodule SampleTest do
      # wait-ok: waits for an external OS process with no message to monitor
      defp await_port(port), do: await_port(port)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a named wrapper of the shared helper is fine" do
    """
    defmodule SampleTest do
      alias MyApp.TestWait
      defp await_idle(pid), do: TestWait.until(fn -> assert idle?(pid) end)
      defp await_other(pid), do: if(idle?(pid), do: :ok, else: await_other(pid))
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "a synchronous call, a :sys.get_state barrier or a timed receive is no polling" do
    """
    defmodule SampleTest do
      defp wait_for_call(pid) do
        _ = GenServer.call(pid, :ping)
        :ok
      end

      defp await_barrier(pid), do: _ = :sys.get_state(pid)

      defp await_reply(ref) do
        receive do
          {^ref, reply} -> reply
        after
          500 -> flunk("no reply")
        end
      end

      defp await_termination(pid) do
        ref = Process.monitor(pid)
        assert_receive {:DOWN, ^ref, :process, _, _}
      end

      defp await_quiet(ref), do: refute_receive({^ref, _})
      defp await_park, do: Process.sleep(:infinity)
      defp await_piped_park, do: :infinity |> Process.sleep()
      defp await_timer_park, do: :timer.sleep(:infinity)

      defp await_park_receive do
        receive do
        after
          :infinity -> :ok
        end
      end

      defp await_rows(list), do: Enum.map(list, & &1)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a loop that a message drives is no polling" do
    """
    defmodule SampleTest do
      defp await_all([ref | rest]) do
        assert_receive {^ref, _}
        await_all(rest)
      end

      defp await_all([]), do: :ok

      defp await_done(ref) do
        receive do
          {^ref, :progress} -> await_done(ref)
          {^ref, :done} -> :ok
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "flags every form of sleep, also piped and in a local function it calls" do
    """
    defmodule SampleTest do
      defp await_slow(ref) do
        Process.sleep(100)
        assert_receive {^ref, _}
      end

      defp await_erlang(ref), do: :timer.sleep(ref)
      defp await_piped, do: 100 |> Process.sleep()

      defp await_receive do
        receive do
        after
          100 -> :ok
        end
      end

      defp await_nested(ref), do: pause(ref)
      defp pause(ref), do: settle(ref)
      defp settle(_ref), do: Process.sleep(10)
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert Enum.sort(Enum.map(issues, & &1.line_no)) == [2, 7, 8, 10, 17]
    end)
  end

  test "flags a loop without a message: recursion, also indirect or in a helper, and a Stream" do
    """
    defmodule SampleTest do
      defp await_self(pid), do: if(idle?(pid), do: :ok, else: await_self(pid))
      defp await_indirect(pid), do: again(pid)
      defp again(pid), do: if(idle?(pid), do: :ok, else: await_indirect(pid))
      defp await_delegated(pid), do: loop(pid, 5)
      defp loop(pid, n), do: idle?(pid) || loop(pid, n - 1)
      defp await_own(pid), do: idle?(pid) || __MODULE__.await_own(pid)
      defp await_capture(list), do: Enum.map(list, &await_capture/1)
      defp await_received(ref), do: assert_received({^ref, _}) || await_received(ref)
      defp await_refuted(ref), do: refute_receive(ref, 10) && await_refuted(ref)
      defp await_stream(pid), do: Stream.repeatedly(fn -> idle?(pid) end) |> Enum.find(& &1)
      defp await_iterate(pid), do: Stream.iterate(pid, & &1) |> Enum.find(&idle?/1)
      defp await_cycle(pid), do: Stream.cycle([pid]) |> Enum.find(&idle?/1)
      defp await_interval(pid), do: Stream.interval(10) |> Enum.find(fn _ -> idle?(pid) end)
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert Enum.sort(Enum.map(issues, & &1.line_no)) == [2, 3, 5, 7, 8, 9, 10, 11, 12, 13, 14]
    end)
  end
end

defmodule PhoenixGuardrails.Credo.ExitCatchAllTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.ExitCatchAll

  defp check(code), do: code |> to_source_file() |> run_check(ExitCatchAll)

  test "flags a bare call and a wrapper that catches only some exits" do
    """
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
    """
    |> check()
    |> assert_issues(fn issues -> assert Enum.map(issues, & &1.line_no) == [4, 7] end)
  end

  test "accepts a function-level catch-all and a try with :exit, reason" do
    """
    defmodule Sample do
      use GenServer

      defp call(code, msg) do
        GenServer.call(via(code), msg, 5000)
      catch
        :exit, {:noproc, _} -> {:error, :not_running}
        :exit, _other -> {:error, :unavailable}
      end

      def ping(pid) do
        try do
          GenServer.call(pid, :ping)
        catch
          kind, reason -> {:error, {kind, reason}}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "ignores non-owner modules (GenServerCallInOwner covers them) and honours exit-ok" do
    """
    defmodule Client do
      def status(pid), do: GenServer.call(pid, :status)
    end

    defmodule Sample do
      use GenServer
      # exit-ok: test-only helper, a crash is the assertion
      def await_boot(pid), do: GenServer.call(pid, :await_boot)
    end
    """
    |> check()
    |> refute_issues()
  end
end

defmodule PhoenixGuardrails.Credo.NoPrivateWaitHelperTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoPrivateWaitHelper

  defp check(code), do: code |> to_source_file() |> run_check(NoPrivateWaitHelper)

  test "flags private polling helpers once per function" do
    """
    defmodule SampleTest do
      defp eventually(fun, n \\\\ 50), do: fun.() || eventually(fun, n - 1)
      defp wait_for_state(pid), do: pid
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
      defp await_port(port), do: port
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
end

defmodule PhoenixGuardrails.Credo.GenServerCallInOwnerTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.GenServerCallInOwner

  test "flags a call outside the owner" do
    """
    defmodule Sample.Client do
      def ask(pid), do: GenServer.call(pid, :ask)
      def tell(pid), do: GenServer.cast(pid, :tell)
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner)
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts a call inside a use GenServer module" do
    """
    defmodule Sample.Server do
      use GenServer
      def ask(pid), do: GenServer.call(pid, :ask, 1000)
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner)
    |> refute_issues()
  end

  test "accepts a call inside a module with the GenServer behaviour" do
    """
    defmodule Sample.Server do
      @behaviour GenServer
      def ask(pid), do: GenServer.multi_call([node()], pid, :ask)
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner)
    |> refute_issues()
  end

  test "ignores other GenServer functions" do
    """
    defmodule Sample.Client do
      def stop(pid), do: GenServer.stop(pid)
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner)
    |> refute_issues()
  end

  test "does not flag a nested owner module under a non-owner outer module" do
    """
    defmodule Sample.Outer do
      defmodule Server do
        use GenServer
        def ask(pid), do: GenServer.call(pid, :ask)
      end
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner)
    |> refute_issues()
  end

  test "reports a call in nested non-owner modules once" do
    """
    defmodule Sample.Outer do
      defmodule Inner do
        def ask(pid), do: GenServer.call(pid, :ask)
      end
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner)
    |> assert_issue()
  end
end

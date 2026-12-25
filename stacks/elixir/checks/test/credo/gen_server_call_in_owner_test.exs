defmodule Buenzli.Credo.GenServerCallInOwnerTest do
  use Credo.Test.Case

  alias Buenzli.Credo.GenServerCallInOwner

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

  describe "server_uses" do
    @wrapper """
    defmodule Sample.Server do
      use Sample.Wrapper
      def ask(pid), do: GenServer.call(pid, :ask)
    end
    """

    test "a wrapper listed in server_uses is an owner" do
      @wrapper
      |> to_source_file()
      |> run_check(GenServerCallInOwner, server_uses: [GenServer, Sample.Wrapper])
      |> refute_issues()
    end

    test "default: use GenServer only" do
      @wrapper
      |> to_source_file()
      |> run_check(GenServerCallInOwner)
      |> assert_issue()
    end

    test "default: a module with use Phoenix.Channel is an owner (a channel is a GenServer)" do
      """
      defmodule Sample.Channel do
        use Phoenix.Channel, log_join: false
        def ask(pid), do: GenServer.call(pid, :ask)
        def handle_call(:ask, _from, socket), do: {:reply, :ok, socket}
      end
      """
      |> to_source_file()
      |> run_check(GenServerCallInOwner)
      |> refute_issues()
    end

    test "use __MODULE__.Base neither crashes nor makes an owner" do
      """
      defmodule Sample.Server do
        use __MODULE__.Base
        def ask(pid), do: GenServer.call(pid, :ask)
      end
      """
      |> to_source_file()
      |> run_check(GenServerCallInOwner)
      |> assert_issue()
    end

    test "an unlisted use with options still does not make an owner" do
      """
      defmodule Sample.Server do
        use Sample.Other, name: :x
        def ask(pid), do: GenServer.call(pid, :ask)
      end
      """
      |> to_source_file()
      |> run_check(GenServerCallInOwner, server_uses: [Sample.Wrapper])
      |> assert_issue()
    end
  end

  test "an aliased `use` of a wrapper makes the module an owner" do
    """
    defmodule Sample.A do
      alias Sample.Wrapper
      use Wrapper

      def a(pid), do: GenServer.call(pid, :a)
    end

    defmodule Sample.B do
      alias GenServer, as: GS
      use GS

      def b(pid), do: GenServer.call(pid, :b)
    end

    defmodule Sample.C do
      alias GenServer, as: GS
      @behaviour GS

      def c(pid), do: GenServer.call(pid, :c)
    end
    """
    |> to_source_file()
    |> run_check(GenServerCallInOwner, server_uses: [GenServer, Sample.Wrapper])
    |> refute_issues()
  end
end

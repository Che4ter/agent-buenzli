defmodule Buenzli.Credo.InfinityNeedsReasonTest do
  use Credo.Test.Case

  alias Buenzli.Credo.InfinityNeedsReason

  defp run(source, params \\ []) do
    source |> to_source_file() |> run_check(InfinityNeedsReason, params)
  end

  test "GenServer.call with :infinity and no marker reports, citing OTP-07" do
    [issue] =
      run("""
      defmodule MyApp.Client do
        def call(pid), do: GenServer.call(pid, :work, :infinity)
      end
      """)

    assert issue.message =~ "OTP-07"
    assert issue.line_no == 2
  end

  test "Task.await and Task.yield with :infinity report, also through a pipe" do
    assert [_, _] =
             run("""
             defmodule MyApp.Client do
               def a(t), do: Task.await(t, :infinity)
               def b(t), do: t |> Task.yield(:infinity)
             end
             """)
  end

  test "a timeout: :infinity keyword in a configured call reports" do
    source = """
    defmodule MyApp.Client do
      def a(t), do: MyApp.Wait.until(t, timeout: :infinity)
    end
    """

    assert [] == run(source)
    assert [_] = run(source, calls: ["MyApp.Wait.until"])
  end

  test "a trailing marker with a reason, or one in the comment block above, passes" do
    assert [] ==
             run("""
             defmodule MyApp.Client do
               def a(p), do: GenServer.call(p, :x, :infinity) # infinity-ok: the owner replies after each batch
             end
             """)

    assert [] ==
             run("""
             defmodule MyApp.Client do
               def a(p) do
                 # why this call has no deadline
                 # infinity-ok: the upload is bounded by the transfer size
                 GenServer.call(p, :x, :infinity)
               end
             end
             """)
  end

  test "a plain comment, an empty reason or a blank-line gap still reports" do
    for gap <- ["# no deadline here\n", "# infinity-ok:\n", "# infinity-ok: far away\n\n"] do
      assert [_] =
               run("""
               defmodule MyApp.Client do
                 def a(p) do
                   #{gap}    GenServer.call(p, :x, :infinity)
                 end
               end
               """),
             inspect(gap)
    end
  end

  test "an integer timeout, Task.async_stream and a non-listed call are not reported" do
    assert [] ==
             run("""
             defmodule MyApp.Client do
               def a(p), do: GenServer.call(p, :x, 5_000)
               def b(l), do: Task.async_stream(l, &f/1, timeout: :infinity)
               def c(p), do: Agent.stop(p, :normal, :infinity)
             end
             """)
  end

  test "an aliased module is resolved" do
    assert [_] =
             run("""
             defmodule MyApp.Client do
               alias GenServer, as: GS
               def a(p), do: GS.call(p, :x, :infinity)
             end
             """)
  end

  describe "the timeout position" do
    test ":infinity as the message of a call is not a wait without a deadline" do
      assert [] ==
               run("""
               defmodule MyApp.Client do
                 def a(p), do: GenServer.call(p, :infinity)
                 def b(p), do: p |> GenServer.call(:infinity)
               end
               """)
    end

    test "GenServer.call reports in the third position, piped or not" do
      assert [_, _] =
               run("""
               defmodule MyApp.Client do
                 def a(p), do: GenServer.call(p, :ping, :infinity)
                 def b(p), do: p |> GenServer.call(:ping, :infinity)
               end
               """)
    end

    test "the batch waits and the Agent calls report at their timeout position" do
      source = """
      defmodule MyApp.Client do
        def a(ts), do: Task.await_many(ts, :infinity)
        def b(ts), do: Task.yield_many(ts, :infinity)
        def c(n), do: GenServer.multi_call(n, :name, :req, :infinity)
        def d(ag), do: Agent.get(ag, & &1, :infinity)
        def e(ag), do: Agent.update(ag, & &1, :infinity)
        def f(ag), do: Agent.get_and_update(ag, &{&1, &1}, :infinity)
      end
      """

      assert length(run(source)) == 6
    end

    test "the same calls with a finite timeout, or :infinity in another position, pass" do
      assert [] ==
               run("""
               defmodule MyApp.Client do
                 def a(ts), do: Task.await_many(ts, 1_000)
                 def b(ag), do: Agent.get(ag, :infinity)
                 def c(ag), do: Agent.update(ag, :infinity)
                 def d(n), do: GenServer.multi_call(:name, :infinity)
                 def e(ts), do: Task.await_many(:infinity)
               end
               """)
    end

    test "timeout positions are per arity: multi_call/3 has none, the Agent MFA forms do" do
      assert [] ==
               run("""
               defmodule MyApp.Client do
                 def a(), do: GenServer.multi_call([node()], MyApp.S, :infinity)
                 def b(ag), do: Agent.get(ag, MyApp.M, :f, [:infinity])
                 def c(ag), do: Agent.update(ag, MyApp.M, :f, :infinity)
               end
               """)

      assert [_, _, _] =
               run("""
               defmodule MyApp.Client do
                 def a(ag), do: Agent.get(ag, MyApp.M, :f, [], :infinity)
                 def b(ag), do: Agent.update(ag, MyApp.M, :f, [], :infinity)
                 def c(ag), do: Agent.get_and_update(ag, MyApp.M, :f, [], :infinity)
               end
               """)
    end

    test "a reason marker exempts the new calls too" do
      assert [] ==
               run("""
               defmodule MyApp.Client do
                 def a(ts) do
                   # infinity-ok: every task is bounded by its own deadline
                   Task.await_many(ts, :infinity)
                 end
               end
               """)
    end

    test "a configured {pattern, index} names the timeout position" do
      source = """
      defmodule MyApp.Client do
        def a(t), do: MyApp.Wait.until(:infinity, t)
        def b(t), do: MyApp.Wait.until(t, :infinity)
      end
      """

      assert [%{line_no: 2}] = run(source, calls: [{"MyApp.Wait.until", 0}])
    end
  end

  test "alias __MODULE__.X does not crash the check" do
    assert [%{line_no: 5}] =
             run("""
             defmodule MyApp.Client do
               alias __MODULE__.State
               alias __MODULE__.{A, B}

               def call(pid), do: GenServer.call(pid, State.new(A, B), :infinity)
             end
             """)
  end

  describe "stop and the Erlang call" do
    test "GenServer.stop/3, Supervisor.stop/3 and :gen_server.call/3 with :infinity are flagged" do
      """
      defmodule Sample do
        def a(pid), do: GenServer.stop(pid, :normal, :infinity)
        def b(sup), do: Supervisor.stop(sup, :normal, :infinity)
        def c(pid), do: :gen_server.call(pid, :ping, :infinity)
        def d(pid), do: GenServer.stop(pid, :normal, 5_000)
        def e(pid), do: :gen_server.call(pid, :infinity)
      end
      """
      |> to_source_file()
      |> run_check(InfinityNeedsReason)
      |> assert_issues(fn issues ->
        assert issues |> Enum.map(& &1.line_no) |> Enum.sort() == [2, 3, 4]
      end)
    end
  end

  describe "timeout_keyword (opt-in)" do
    @code """
    defmodule Sample do
      def a, do: Repo.transaction(fn -> :ok end, timeout: :infinity)
      def b(s), do: Task.async_stream(s, &work/1, timeout: :infinity)
      def c, do: Repo.transaction(fn -> :ok end, timeout: 15_000)
    end
    """

    test "is off by default" do
      @code |> to_source_file() |> run_check(InfinityNeedsReason) |> refute_issues()
    end

    test "flags a `timeout: :infinity` keyword of any call but Task.async_stream" do
      @code
      |> to_source_file()
      |> run_check(InfinityNeedsReason, timeout_keyword: true)
      |> assert_issue(fn issue -> assert issue.line_no == 2 end)
    end

    test "flags a call of the own module by its name like one of another module" do
      for mod <- ["Acme.Clock", "__MODULE__", "Acme.Other"] do
        """
        defmodule Acme.Clock do
          def run(x), do: #{mod}.go(x, timeout: :infinity)
        end
        """
        |> run(timeout_keyword: true)
        |> assert_issue(fn issue -> assert issue.line_no == 2 end)
      end
    end

    test "does not read a tag, a function head or a bare call" do
      """
      defmodule Sample do
        @tag timeout: :infinity
        def go(x, timeout: :infinity), do: x
        def run(x), do: go(x, timeout: :infinity)
      end
      """
      |> run(timeout_keyword: true)
      |> refute_issues()
    end
  end
end

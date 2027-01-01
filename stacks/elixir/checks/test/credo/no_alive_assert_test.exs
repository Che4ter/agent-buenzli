defmodule Buenzli.Credo.NoAliveAssertTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoAliveAssert

  defp check(code, file \\ "test/sample_test.exs"),
    do: code |> to_source_file(file) |> run_check(NoAliveAssert)

  defp in_test(body, head \\ "") do
    """
    defmodule SampleTest do
      #{head}
      test "x", %{pid: pid} do
    #{body}
      end
    end
    """
  end

  defp lines(issues), do: issues |> Enum.map(& &1.line_no) |> Enum.sort()

  test "flags assert and refute, on the assert line" do
    """
    assert Process.alive?(pid)
    refute Process.alive?(pid)
    assert Process.alive?(pid), "still running"
    assert pid |> Process.alive?()
    """
    |> in_test()
    |> check()
    |> then(fn issues ->
      assert lines(issues) == [4, 5, 6, 7]
      assert [%{trigger: "assert", message: message}, %{trigger: "refute"} | _] = issues
      assert message =~ "TEST-01"
      assert message =~ "assert_receive {:DOWN"
      assert message =~ "synchronous call"
    end)
  end

  test "flags negations and comparisons with a boolean" do
    for expr <- [
          "!Process.alive?(pid)",
          "not Process.alive?(pid)",
          "Process.alive?(pid) == false",
          "false == Process.alive?(pid)",
          "Process.alive?(pid) === true",
          "Process.alive?(pid) != true",
          "true !== Process.alive?(pid)",
          "false = Process.alive?(pid)"
        ] do
      assert [%{line_no: 4}] = "assert #{expr}" |> in_test() |> check()
    end
  end

  test "flags a variable bound in the line before" do
    for {bind, use} <- [
          {"alive = Process.alive?(pid)", "assert alive"},
          {"alive = Process.alive?(pid)", "refute alive"},
          {"alive = Process.alive?(pid)", "assert alive == false"},
          {"dead = not Process.alive?(pid)", "assert dead, \"gone\""}
        ] do
      assert [%{line_no: 5}] = "#{bind}\n#{use}" |> in_test() |> check()
    end
  end

  test "reports one issue for two calls in one assertion line" do
    "alive = Process.alive?(pid)\nassert Process.alive?(pid) == true"
    |> in_test()
    |> check()
    |> assert_issue()
  end

  test "reads an alias of Process and ignores another module of that name" do
    assert [_] = "assert P.alive?(pid)" |> in_test("alias Process, as: P") |> check()

    "assert Process.alive?(pid)"
    |> in_test("alias Sample.Process")
    |> check()
    |> refute_issues()
  end

  test "reads support files" do
    """
    defmodule Sample.Helpers do
      def stop(pid) do
        GenServer.stop(pid)
        refute Process.alive?(pid)
      end
    end
    """
    |> check("test/support/helpers.ex")
    |> assert_issue()
  end

  test "passes what asserts nothing about alive?" do
    for body <- [
          "if Process.alive?(pid), do: GenServer.stop(pid)",
          "on_exit(fn -> Process.alive?(pid) && GenServer.stop(pid) end)",
          "assert_receive {:DOWN, _, :process, ^pid, _}",
          "assert Process.whereis(Sample) == pid",
          "assert Sample.alive?(pid)",
          "assert alive?(pid)",
          "assert pid == self()",
          # bound again in between
          "alive = Process.alive?(pid)\nalive = ready?(alive)\nassert alive",
          # another variable
          "alive = Process.alive?(pid)\nassert ready",
          # bound to something else
          "alive = Sample.ready?(pid)\nassert alive",
          # no assertion on the variable
          "alive = Process.alive?(pid)\nrecord(alive)",
          # a call, not the variable
          "alive = Process.alive?(pid)\nassert alive()",
          # compared with no boolean
          "assert running == Process.alive?(pid)",
          "assert Sample.status(Process.alive?(pid)) == :up"
        ] do
      body |> in_test() |> check() |> refute_issues()
    end
  end

  test "marker alive-ok with a reason exempts its own line only" do
    """
    # alive-ok: a parked task takes no call
    assert Process.alive?(pid)
    assert Process.alive?(pid) # alive-ok: a parked task takes no call
    assert Process.alive?(pid)
    # alive-ok:
    assert Process.alive?(pid)
    """
    |> in_test()
    |> check()
    |> then(&assert(lines(&1) == [7, 9]))
  end
end

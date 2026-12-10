defmodule Buenzli.Credo.NoProcessSleepTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoProcessSleep

  test "flags Process.sleep" do
    """
    defmodule Sample do
      def run, do: Process.sleep(10)
    end
    """
    |> to_source_file()
    |> run_check(NoProcessSleep)
    |> assert_issue()
  end

  test "flags :timer.sleep" do
    """
    defmodule Sample do
      def run, do: :timer.sleep(10)
    end
    """
    |> to_source_file()
    |> run_check(NoProcessSleep)
    |> assert_issue()
  end

  test "sleep(:infinity) parks a process and is not reported, in lib and in test" do
    for file <- ["lib/sample.ex", "test/sample_test.exs"] do
      """
      defmodule Sample do
        def park, do: Process.sleep(:infinity)
        def park2, do: :timer.sleep(:infinity)
        def park3, do: :infinity |> Process.sleep()
      end
      """
      |> to_source_file(file)
      |> run_check(NoProcessSleep)
      |> refute_issues()
    end
  end

  test "a variable timeout is still reported" do
    """
    defmodule Sample do
      def run(t), do: Process.sleep(t)
    end
    """
    |> to_source_file()
    |> run_check(NoProcessSleep)
    |> assert_issue()
  end

  test "ignores Process.send_after" do
    """
    defmodule Sample do
      def run, do: Process.send_after(self(), :x, 10)
    end
    """
    |> to_source_file()
    |> run_check(NoProcessSleep)
    |> refute_issues()
  end

  test "ignores sleep in comments and strings" do
    """
    defmodule Sample do
      # Process.sleep(10) is not used
      def run, do: assert("Process.sleep" != "")
    end
    """
    |> to_source_file()
    |> run_check(NoProcessSleep)
    |> refute_issues()
  end

  describe "tests (TEST-01)" do
    @sleeping """
    defmodule MyApp.ThingTest do
      use ExUnit.Case
      test "t", do: Process.sleep(10)
    end
    """

    test "a sleep in a test file cites TEST-01, test/support included" do
      for file <- ["test/my_app/thing_test.exs", "test/support/helper.ex"] do
        [issue] = @sleeping |> to_source_file(file) |> run_check(NoProcessSleep)
        assert issue.message =~ "TEST-01", file
      end
    end

    test "a sleep in lib points to Process.send_after/3" do
      [issue] = @sleeping |> to_source_file("lib/my_app/thing.ex") |> run_check(NoProcessSleep)
      assert issue.message =~ "send_after"
    end

    test "allowed_files exempts a file by path suffix" do
      @sleeping
      |> to_source_file("test/my_app/deadline_test.exs")
      |> run_check(NoProcessSleep, allowed_files: ["my_app/deadline_test.exs"])
      |> refute_issues()

      assert [_] =
               @sleeping
               |> to_source_file("test/my_app/other_test.exs")
               |> run_check(NoProcessSleep, allowed_files: ["my_app/deadline_test.exs"])
    end

    test "the suffix matches whole path segments" do
      assert [_] =
               @sleeping
               |> to_source_file("test/my_app/other_deadline_test.exs")
               |> run_check(NoProcessSleep, allowed_files: ["deadline_test.exs"])

      @sleeping
      |> to_source_file("test/my_app/deadline_test.exs")
      |> run_check(NoProcessSleep, allowed_files: ["deadline_test.exs"])
      |> refute_issues()
    end
  end
end

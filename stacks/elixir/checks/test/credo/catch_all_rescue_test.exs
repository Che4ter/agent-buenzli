defmodule Buenzli.Credo.CatchAllRescueTest do
  use Credo.Test.Case

  alias Buenzli.Credo.CatchAllRescue

  defp check(code), do: code |> to_source_file() |> run_check(CatchAllRescue)

  test "flags rescue of a bare variable" do
    """
    defmodule Sample do
      def run do
        work()
      rescue
        e -> {:error, e}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a rescue that ends by re-raising the same exception is not reported" do
    """
    defmodule Sample do
      def a do
        work()
      rescue
        e -> reraise e, __STACKTRACE__
      end

      def b do
        work()
      rescue
        e ->
          cleanup()
          reraise(e, __STACKTRACE__)
      end

      def c do
        work()
      rescue
        error ->
          File.rm(tmp())
          raise error
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a rescue that raises something else, or re-raises before other work, is reported" do
    assert [_, _, _] =
             """
             defmodule Sample do
               def a do
                 work()
               rescue
                 e -> raise ArgumentError, Exception.message(e)
               end

               def b do
                 work()
               rescue
                 _ -> reraise RuntimeError, __STACKTRACE__
               end

               def c do
                 work()
               rescue
                 e ->
                   if bad?(), do: reraise(e, __STACKTRACE__)
                   :ok
               end
             end
             """
             |> check()
  end

  test "flags rescue _" do
    """
    defmodule Sample do
      def run do
        try do
          work()
        rescue
          _ -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts rescue-ok" do
    """
    defmodule Sample do
      def run do
        work()
      rescue
        # rescue-ok: readiness probe
        _ -> :error
      end

      def other do
        work()
      rescue
        e -> {:error, e}  # rescue-ok: process boundary
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "accepts the FP-05 form in the comment block above the clause" do
    """
    defmodule Sample do
      def run do
        work()
      rescue
        # rescue-ok: parser boundary: a malformed upload must not crash the job
        # (logged and returned as an error)
        _ -> :error
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a rescue-ok without a boundary does not count" do
    """
    defmodule Sample do
      def run do
        work()
      rescue
        # rescue-ok:
        _ -> :error
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "ignores rescue e in [ArgumentError]" do
    """
    defmodule Sample do
      def run do
        work()
      rescue
        e in [ArgumentError] -> {:error, e}
        %RuntimeError{} -> :error
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "`e in _` is a catch-all too, unless it re-raises" do
    code = fn body ->
      "defmodule S do\n  def run do\n    work()\n  rescue\n    e in _ -> #{body}\n  end\nend\n"
    end

    code.("{:error, e}") |> check() |> assert_issue()
    code.("reraise e, __STACKTRACE__") |> check() |> refute_issues()
  end
end

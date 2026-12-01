defmodule PhoenixGuardrails.Credo.CatchAllRescueTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.CatchAllRescue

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
end

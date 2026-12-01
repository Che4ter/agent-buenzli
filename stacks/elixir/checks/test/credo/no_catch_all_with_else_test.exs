defmodule PhoenixGuardrails.Credo.NoCatchAllWithElseTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.CatchAllElse
  alias PhoenixGuardrails.Credo.NoCatchAllWithElse

  defp check(code), do: code |> to_source_file() |> run_check(NoCatchAllWithElse)

  test "a trailing catch-all is reported once: by CatchAllElse, not again here" do
    code = """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id), {:ok, x} <- use(row) do
          x
        else
          {:error, :not_found} -> :gone
          {:error, _} -> :error
        end
      end
    end
    """

    code |> check() |> refute_issues()

    code
    |> to_source_file()
    |> run_check(CatchAllElse)
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "flags an unused bare variable, accepts a pass-through" do
    """
    defmodule Sample do
      def a(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          :error -> :gone
          other -> :failed
        end
      end

      def b(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          :error -> :gone
          other -> other
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "honours else-ok and CatchAllElse's disable with a reason" do
    """
    defmodule Sample do
      def b(text) do
        with {:ok, n} <- parse(text) do
          n
        else
          :empty -> nil
          # else-ok: documented parser fallback, any malformed input is nil
          _ -> nil
        end
      end

      def persistent?(dir) do
        with {:ok, %File.Stat{major_device: d}} <- File.stat(dir) do
          d != 0
        else
          {:ok, %File.Stat{}} -> false
          # a failed stat means not persistent; the posix reason changes nothing for the caller.
          # credo:disable-for-next-line PhoenixGuardrails.Credo.CatchAllElse
          _ -> false
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a CatchAllElse disable without a reason line is reported" do
    """
    defmodule Sample do
      def persistent?(dir) do
        with {:ok, stat} <- File.stat(dir) do
          stat
        else
          :none -> false
          # credo:disable-for-next-line PhoenixGuardrails.Credo.CatchAllElse
          _ -> false
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue ->
      assert issue.line_no == 8
      assert issue.message =~ "without a reason"
    end)
  end
end

defmodule PhoenixGuardrails.Credo.CatchAllElseTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.CatchAllElse

  defp check(code), do: code |> to_source_file() |> run_check(CatchAllElse)

  test "flags a lone `_ ->` else" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          _ -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags `{:error, _} ->` that discards the reason" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, _} -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags `{:error, _reason} ->` with an underscore-prefixed name" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, _reason} -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags a trailing `_ ->` in a multi-clause else" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, :not_found} -> :gone
          _other -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags a trailing `{:error, _} ->` in a multi-clause else" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, :not_found} -> :gone
          {:error, _} -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts named reasons and a bound pass-through" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, :not_found} -> :gone
          {:error, %Ecto.Changeset{} = changeset} -> {:invalid, changeset}
          {:error, reason} -> {:error, reason}
        end
      end

      def other(id) do
        with {:ok, row} <- fetch(id), do: row
      end

      def third(x) do
        case x do
          _ -> :ok
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end
end

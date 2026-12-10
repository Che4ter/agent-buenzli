defmodule Buenzli.Credo.NoFunctionInAssignsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoFunctionInAssigns

  defp check(code), do: code |> to_source_file() |> run_check(NoFunctionInAssigns)

  test "flags fn and captures in assign/3, assign/2 keyword and map forms" do
    """
    defmodule Sample do
      def a(socket, id), do: assign(socket, :on_refresh, fn s -> {s, id} end)
      def b(socket), do: socket |> assign(on_tick: &tick/1, count: 1)
      def c(socket), do: assign(socket, %{role_label: &label/2})
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  test "accepts assign_new and update initializers and plain data" do
    """
    defmodule Sample do
      def a(socket) do
        socket
        |> assign_new(:roles, fn -> [] end)
        |> update(:count, &(&1 + 1))
        |> assign(:count, 1)
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a literal fn that captures no variable is not reported" do
    """
    defmodule Sample do
      def a(socket), do: assign(socket, :on_tick, fn -> :ok end)
      def b(socket), do: assign(socket, :on_map, fn x, _y -> Map.get(x, :k, @default) end)
      def c(socket), do: assign(socket, %{fmt: fn n -> m = n * 2; m + 1 end})
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a literal fn that captures a variable is reported" do
    """
    defmodule Sample do
      def a(socket, id), do: assign(socket, :on_tick, fn -> send(self(), id) end)
      def b(socket, y), do: assign(socket, :on_map, fn x -> x + y end)
      def c(socket, id), do: assign(socket, :on_pin, fn ^id -> :ok end)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  test "honours fn-assign-ok" do
    """
    defmodule Sample do
      # fn-assign-ok: a JS command builder, never compared
      def a(socket), do: assign(socket, :toggle, &toggle/1)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "an assign call that is itself captured, its value the capture argument, stores nothing" do
    """
    defmodule Sample do
      def a(socket), do: update_row(socket, id, &assign(socket, :row, &1))
      def b(socket), do: Enum.map(rows, &assign(socket, :row, &1))
      def c(socket), do: Enum.reduce(rows, socket, &assign(&2, :row, &1))
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a captured function stored next to a capture argument is still reported" do
    """
    defmodule Sample do
      def a(socket), do: update_row(socket, id, &assign(&1, :toggle, &toggle/1))
      def b(socket), do: assign(socket, :toggle, &toggle/1)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end
end

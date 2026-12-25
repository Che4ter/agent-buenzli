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

  test "a local bound only to a constant is no capture" do
    """
    defmodule Sample do
      @units ["a", "b"]

      def a(socket) do
        limit = 10
        units = @units
        columns = [name: "Name", size: {1, 2}]
        assign(socket, :fmt, fn x -> {x, limit, units, columns} end)
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a private function has its own constants" do
    """
    defmodule Sample do
      defp a(socket) do
        limit = 10
        assign(socket, :fmt, fn -> limit end)
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "the constants of a function end with it" do
    """
    defmodule Sample do
      def a do
        limit = 10
        limit
      end

      defp b do
        other = 1
        other
      end

      defmacro c(socket, other) do
        assign(socket, :fmt, fn -> other end)
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a local that may differ between renders is a capture" do
    """
    defmodule Sample do
      def computed(socket) do
        limit = socket.assigns.limit
        assign(socket, :fmt, fn x -> {x, limit} end)
      end

      def rebound(socket, more) do
        limit = 10
        limit = limit + more
        assign(socket, :fmt, fn x -> {x, limit} end)
      end

      def destructured(socket) do
        limit = 10
        {limit, _} = socket.assigns.page
        assign(socket, :fmt, fn x -> {x, limit} end)
      end

      def map_destructured(socket) do
        limit = 10
        %{limit: limit} = socket.assigns
        assign(socket, :fmt, fn x -> {x, limit} end)
      end

      def matched(socket) do
        limit = 10

        case socket.assigns.page do
          limit -> assign(socket, :fmt, fn x -> {x, limit} end)
        end
      end

      def generated(socket) do
        limit = 10
        with limit <- socket.assigns.page, do: assign(socket, :fmt, fn -> limit end)
      end

      def from_head(socket, limit) do
        socket = assign(socket, :fmt, fn -> limit end)
        limit = 10
        {socket, limit}
      end

      def guarded(socket, limit) when limit > 0 do
        assign(socket, :fmt, fn -> limit end)
      end

      def interpolated(socket, id) do
        label = "row-\#{id}"
        assign(socket, :fmt, fn -> label end)
      end

      def constant_elsewhere do
        other = 1
        other
      end

      def not_here(socket, other), do: assign(socket, :fmt, fn -> other end)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 10 end)
  end
end

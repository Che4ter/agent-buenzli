defmodule PhoenixGuardrails.Credo.NoFunctionInAssignsTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoFunctionInAssigns

  defp check(code), do: code |> to_source_file() |> run_check(NoFunctionInAssigns)

  test "flags fn and captures in assign/3, assign/2 keyword and map forms" do
    """
    defmodule Sample do
      def a(socket), do: assign(socket, :on_refresh, fn s -> s end)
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
end
